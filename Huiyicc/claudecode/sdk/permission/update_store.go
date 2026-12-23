package permission

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/Huiyicc/claudecode/sdk/config"
	"github.com/Huiyicc/claudecode/sdk/storage"
)

const maxPermissionSettingsBytes = 8 << 20

// ErrUpdateRollback means a failed batch could not fully restore disk state.
// Callers must report it even if cancellation initiated the rollback.
var ErrUpdateRollback = errors.New("permission settings rollback failed")

type permissionSettingsFile struct {
	path          string
	updates       []Update
	before, after []byte
	existed       bool
	mode          os.FileMode
}

// PersistUpdates is the compatibility entry point for synchronous callers.
// A batch now fails together instead of continuing after a failed operation.
func PersistUpdates(updates []Update, cwd string) []error {
	if err := PersistUpdatesContext(context.Background(), updates, cwd, nil); err != nil {
		return []error{err}
	}
	return nil
}

// PersistUpdatesContext locks canonical targets in path order and prepares all
// files before replacing any. finalize is the last fallible action (e.g. plan
// state persistence); on error, settings are restored while locks remain held.
// It must not acquire settings locks or publish state on failure. Each replace
// is atomic on supported local filesystems. This is NOT a crash-atomic
// transaction across multiple files; rollback failures are included in errors.
func PersistUpdatesContext(ctx context.Context, updates []Update, cwd string, finalize func() error) error {
	return persistUpdates(ctx, updates, cwd, finalize, storage.WriteFile)
}

func persistUpdates(ctx context.Context, updates []Update, cwd string, finalize func() error, write func(string, []byte, os.FileMode) error) error {
	if err := ValidateUpdates(updates); err != nil {
		return err
	}
	files := map[string]*permissionSettingsFile{}
	originals := map[string]string{}
	for _, update := range updates {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !SupportsPersistence(update.Destination) {
			continue
		}
		path := settingsPathFor(update.Destination, cwd)
		canonical, err := storage.CanonicalPath(path)
		if err != nil {
			return fmt.Errorf("resolve permission settings %s: %w", path, err)
		}
		key := settingsPathKey(canonical)
		originals[path] = key
		file := files[key]
		if file == nil {
			file = &permissionSettingsFile{path: canonical, mode: 0600}
			files[key] = file
		}
		file.updates = append(file.updates, update)
	}
	keys := make([]string, 0, len(files))
	for key := range files {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var unlocks []func()
	defer func() {
		for i := len(unlocks) - 1; i >= 0; i-- {
			unlocks[i]()
		}
	}()
	for _, key := range keys {
		file := files[key]
		if err := os.MkdirAll(filepath.Dir(file.path), 0700); err != nil {
			return fmt.Errorf("prepare permission settings: %w", err)
		}
		unlock, err := storage.Lock(ctx, file.path+".permission.lock")
		if err != nil {
			return fmt.Errorf("lock permission settings: %w", err)
		}
		unlocks = append(unlocks, unlock)
	}
	// Existing symlinks/junctions are supported, but a changed target during
	// lock acquisition must not silently switch the file being updated.
	for original, key := range originals {
		resolved, err := storage.CanonicalPath(original)
		if err != nil || settingsPathKey(resolved) != key {
			return fmt.Errorf("permission settings target changed while acquiring lock: %s", original)
		}
	}
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := files[key].prepare(); err != nil {
			return fmt.Errorf("prepare permission settings %s: %w", files[key].path, err)
		}
	}
	var committed []*permissionSettingsFile
	rollback := func(cause error) error {
		for i := len(committed) - 1; i >= 0; i-- {
			file := committed[i]
			var err error
			if file.existed {
				err = write(file.path, file.before, file.mode)
			} else {
				err = os.Remove(file.path)
				if os.IsNotExist(err) {
					err = nil
				}
			}
			if err != nil {
				cause = errors.Join(cause, fmt.Errorf("%w for %s: %w", ErrUpdateRollback, file.path, err))
			}
		}
		return cause
	}
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return rollback(err)
		}
		file := files[key]
		if err := write(file.path, file.after, file.mode); err != nil {
			return rollback(fmt.Errorf("save permission settings %s: %w", file.path, err))
		}
		committed = append(committed, file)
	}
	if err := ctx.Err(); err != nil {
		return rollback(err)
	}
	if finalize != nil {
		if err := finalize(); err != nil {
			return rollback(err)
		}
	}
	return nil
}

func settingsPathKey(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

func settingsPathFor(destination, cwd string) string {
	switch destination {
	case SourceUser:
		return config.UserSettingsPath()
	case SourceProject:
		return config.ProjectSettingsPath(cwd)
	case SourceLocal:
		return config.LocalSettingsPath(cwd)
	}
	return ""
}

func (file *permissionSettingsFile) prepare() error {
	info, err := os.Lstat(file.path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("settings must be a regular file")
		}
		f, err := os.Open(file.path)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err = f.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() > maxPermissionSettingsBytes {
			return fmt.Errorf("settings must be a regular file of at most 8 MiB")
		}
		file.before, err = io.ReadAll(io.LimitReader(f, maxPermissionSettingsBytes+1))
		if err != nil {
			return err
		}
		if len(file.before) > maxPermissionSettingsBytes {
			return fmt.Errorf("settings exceed 8 MiB")
		}
		file.existed, file.mode = true, info.Mode().Perm()
	}
	data := map[string]json.RawMessage{}
	if len(strings.TrimSpace(string(file.before))) > 0 {
		if err := json.Unmarshal(file.before, &data); err != nil || data == nil {
			return fmt.Errorf("settings must be a JSON object")
		}
	}
	perms := map[string]json.RawMessage{}
	if raw, ok := data["permissions"]; ok {
		if err := json.Unmarshal(raw, &perms); err != nil || perms == nil {
			return fmt.Errorf("permissions must be a JSON object")
		}
	}
	lists := map[string][]string{}
	for _, key := range []string{"allow", "ask", "deny", "additionalDirectories"} {
		if raw, ok := perms[key]; ok {
			var entries []json.RawMessage
			if err := decodeArray(raw, &entries); err != nil {
				return fmt.Errorf("permissions.%s: %w", key, err)
			}
			for _, entry := range entries {
				var value string
				if err := decodeString(entry, &value); err != nil {
					return fmt.Errorf("permissions.%s entries: %w", key, err)
				}
				lists[key] = append(lists[key], value)
			}
		}
	}
	beforeRules := len(lists["allow"]) + len(lists["ask"]) + len(lists["deny"])
	beforeDirs := len(lists["additionalDirectories"])
	for _, u := range file.updates {
		switch u.Type {
		case "addRules", "replaceRules", "removeRules":
			lists[u.Behavior] = updateList(lists[u.Behavior], ruleStrings(u.Rules), u.Type, normalizeRuleEntry)
			perms[u.Behavior], _ = json.Marshal(lists[u.Behavior])
		case "addDirectories", "removeDirectories":
			lists["additionalDirectories"] = updateList(lists["additionalDirectories"], u.Directories, u.Type, func(s string) string { return s })
			perms["additionalDirectories"], _ = json.Marshal(lists["additionalDirectories"])
		case "setMode":
			perms["defaultMode"], _ = json.Marshal(u.Mode)
		}
	}
	rules := len(lists["allow"]) + len(lists["ask"]) + len(lists["deny"])
	if rules > maxUpdateEntries && rules > beforeRules || len(lists["additionalDirectories"]) > maxUpdateEntries && len(lists["additionalDirectories"]) > beforeDirs {
		return fmt.Errorf("permission settings limit reached (%d rules/directories per file)", maxUpdateEntries)
	}
	data["permissions"], err = json.Marshal(perms)
	if err != nil {
		return err
	}
	file.after, err = json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	file.after = append(file.after, '\n')
	if len(file.after) > maxPermissionSettingsBytes {
		return fmt.Errorf("updated settings exceed 8 MiB")
	}
	return nil
}
