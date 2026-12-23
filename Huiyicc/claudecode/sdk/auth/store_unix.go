//go:build linux || darwin

package auth

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

func backendName() string {
	if runtime.GOOS == "darwin" {
		return "macos-keychain"
	}
	return "linux-secret-service"
}

type secretBuffer struct {
	bytes.Buffer
	overflow bool
}

func (b *secretBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.Len()+n > 32*1024 {
		b.overflow = true
		p = p[:max(0, 32*1024-b.Len())]
	}
	_, _ = b.Buffer.Write(p)
	return n, nil
}

func nativeSecret(ctx context.Context, input, executable string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.WaitDelay = time.Second
	cmd.Stdin = strings.NewReader(input)
	var output secretBuffer
	cmd.Stdout, cmd.Stderr = &output, io.Discard
	if err := cmd.Run(); err != nil || output.overflow {
		return "", fmt.Errorf("%s unavailable, locked or refused the credential operation; use environment credentials or unlock the native store", backendName())
	}
	return strings.TrimSpace(output.String()), nil
}

// security -i reads commands from stdin, avoiding secrets in process arguments.
// Credentials are validated to exclude control characters before interpolation.
func keychainQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func seal(ctx context.Context, path, id, secret string) ([]byte, error) {
	var err error
	if runtime.GOOS == "darwin" {
		// Match TS macOsKeychainStorage: hex avoids security(1)'s parser
		// ambiguities. Its stdin line buffer is only 4096 bytes. Do not move
		// oversized secrets to argv, where process monitors can recover them.
		command := "add-generic-password -U -s " + keychainQuote(serviceID(path)) + " -a " + keychainQuote(id) + " -X " + keychainQuote(hex.EncodeToString([]byte(secret))) + "\n"
		if len(command) > 4096-64 {
			return nil, fmt.Errorf("credential exceeds macOS security stdin limit; use environment injection")
		}
		_, err = nativeSecret(ctx, command, "/usr/bin/security", "-i")
	} else {
		_, err = nativeSecret(ctx, secret, "secret-tool", "store", "--label=Claude Code Go API credential", "service", serviceID(path), "account", id)
	}
	return nil, err
}

func unseal(ctx context.Context, path, id string, data []byte) (string, error) {
	if runtime.GOOS == "darwin" {
		return nativeSecret(ctx, "", "/usr/bin/security", "find-generic-password", "-s", serviceID(path), "-a", id, "-w")
	}
	return nativeSecret(ctx, "", "secret-tool", "lookup", "service", serviceID(path), "account", id)
}

func removeSecret(ctx context.Context, path, id string) error {
	var err error
	if runtime.GOOS == "darwin" {
		_, err = nativeSecret(ctx, "", "/usr/bin/security", "delete-generic-password", "-s", serviceID(path), "-a", id)
	} else {
		_, err = nativeSecret(ctx, "", "secret-tool", "clear", "service", serviceID(path), "account", id)
	}
	return err
}
