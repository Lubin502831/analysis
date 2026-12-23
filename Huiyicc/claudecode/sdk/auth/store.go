package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Huiyicc/claudecode/sdk/storage"
	"github.com/google/uuid"
)

const MaxSecretBytes = 8192
const APIKey = "api-key"
const Bearer = "bearer"

var ErrNotFound = errors.New("no saved credential for this API origin")

type Credential struct {
	Kind   string `json:"kind"`
	Secret string `json:"-"`
	Origin string `json:"origin"`
	Source string `json:"source"`
}

type Record struct {
	Version int       `json:"version"`
	ID      string    `json:"id"`
	Origin  string    `json:"origin"`
	Kind    string    `json:"kind"`
	Backend string    `json:"backend"`
	Created time.Time `json:"created"`
	Sealed  []byte    `json:"sealed,omitempty"`
}

// Store is scoped to a configuration directory AND an exact API origin.
// The manifest contains metadata and, on Windows, DPAPI ciphertext only.
type Store struct{ Dir string }

func ValidateSecret(kind, value string) error {
	if kind != APIKey && kind != Bearer {
		return fmt.Errorf("credential kind must be api-key or bearer")
	}
	if len(value) == 0 || len(value) > MaxSecretBytes {
		return fmt.Errorf("credential must contain 1–8192 bytes")
	}
	for _, b := range []byte(value) {
		if b < 33 || b > 126 {
			return fmt.Errorf("credential must contain printable ASCII without whitespace")
		}
	}
	return nil
}

func (s Store) path(endpoint string) (string, string, error) {
	_, origin, err := Endpoint(endpoint)
	if err != nil {
		return "", "", err
	}
	if s.Dir == "" {
		return "", "", fmt.Errorf("credential storage directory is not configured")
	}
	digest := sha256.Sum256([]byte(origin))
	return filepath.Join(s.Dir, "auth", hex.EncodeToString(digest[:])+".json"), origin, nil
}

func readRecord(path, origin string) (Record, error) {
	r, _, err := readRecordVersion(path, origin)
	return r, err
}

func readRecordVersion(path, origin string) (Record, *storage.FileVersion, error) {
	data, version, err := storage.ReadFileVersion(context.Background(), path, 64*1024)
	if os.IsNotExist(err) {
		return Record{}, nil, ErrNotFound
	}
	if err != nil {
		return Record{}, nil, fmt.Errorf("cannot read credential metadata")
	}
	var r Record
	if json.Unmarshal(data, &r) != nil || r.Version != 1 || r.Origin != origin || r.ID == "" || r.Backend != backendName() || (r.Kind != APIKey && r.Kind != Bearer) {
		return Record{}, nil, fmt.Errorf("invalid or unsupported credential metadata")
	}
	return r, version, nil
}

// Status reads metadata only. It does not run helpers, unlock a keychain or
// contact any network endpoint. Presence is not proof of remote validity.
func (s Store) Status(endpoint string) (Record, error) {
	path, origin, err := s.path(endpoint)
	if err != nil {
		return Record{}, err
	}
	r, err := readRecord(path, origin)
	r.Sealed = nil
	return r, err
}

func (s Store) locked(ctx context.Context, endpoint string) (string, string, func(), error) {
	path, origin, err := s.path(endpoint)
	if err != nil {
		return "", "", nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", "", nil, err
	}
	release, err := storage.Lock(ctx, path+".lock")
	return path, origin, release, err
}

func (s Store) Save(ctx context.Context, endpoint, kind, secret string) error {
	if err := ValidateSecret(kind, secret); err != nil {
		return err
	}
	path, origin, release, err := s.locked(ctx, endpoint)
	if err != nil {
		return err
	}
	defer release()
	old, oldErr := readRecord(path, origin)
	if oldErr != nil && !errors.Is(oldErr, ErrNotFound) {
		return oldErr
	}
	r := Record{Version: 1, ID: uuid.NewString(), Origin: origin, Kind: kind, Backend: backendName(), Created: time.Now().UTC()}
	r.Sealed, err = seal(ctx, path, r.ID, secret)
	if err != nil {
		return err
	}
	data, _ := json.MarshalIndent(r, "", "  ")
	if err := storage.WriteFile(path, data, 0600); err != nil {
		_ = removeSecret(ctx, path, r.ID)
		return fmt.Errorf("cannot publish saved credential: %w", err)
	}
	if oldErr == nil {
		_ = removeSecret(ctx, path, old.ID)
	}
	return nil
}

func (s Store) Load(ctx context.Context, endpoint string) (Credential, error) {
	// Do not create directories or lock files when no record exists.
	path, origin, err := s.path(endpoint)
	if err != nil {
		return Credential{}, err
	}
	if _, err := readRecord(path, origin); err != nil {
		return Credential{}, err
	}
	release, err := storage.Lock(ctx, path+".lock")
	if err != nil {
		return Credential{}, err
	}
	defer release()
	r, err := readRecord(path, origin)
	if err != nil {
		return Credential{}, err
	}
	secret, err := unseal(ctx, path, r.ID, r.Sealed)
	if err != nil {
		return Credential{}, err
	}
	if err := ValidateSecret(r.Kind, secret); err != nil {
		return Credential{}, fmt.Errorf("saved credential is invalid")
	}
	return Credential{Kind: r.Kind, Secret: secret, Origin: origin, Source: "saved (" + r.Backend + ")"}, nil
}

func (s Store) Delete(ctx context.Context, endpoint string) error {
	path, _, err := s.path(endpoint)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil
	}
	path, origin, release, err := s.locked(ctx, endpoint)
	if err != nil {
		return err
	}
	defer release()
	r, version, err := readRecordVersion(path, origin)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := removeSecret(ctx, path, r.ID); err != nil {
		return err
	}
	return storage.DeleteFile(ctx, path, version)
}

func ExternalSource(apiKey, token string, helper bool) string {
	switch {
	case token != "":
		return "ANTHROPIC_AUTH_TOKEN"
	case apiKey != "":
		return "ANTHROPIC_API_KEY"
	case helper:
		return "apiKeyHelper"
	default:
		return "none"
	}
}

// serviceID prevents separate CLAUDE_CONFIG_DIR installations from sharing or
// removing each other's native keychain entries.
func serviceID(path string) string {
	abs, _ := filepath.Abs(path)
	digest := sha256.Sum256([]byte(strings.ToLower(filepath.VolumeName(abs)) + abs))
	return "claudecode-go-" + hex.EncodeToString(digest[:])
}
