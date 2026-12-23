// Package runtimeenv carries immutable environment snapshots across sessions.
// Only entrypoints capture the host environment; overlays never change it.
package runtimeenv

import (
	"context"
	"fmt"
	"maps"
	"os"
	"runtime"
	"sort"
	"strings"
)

type Environment struct {
	values map[string]string
}

// Capture freezes the process environment at an entrypoint.
func Capture() *Environment {
	values := make(map[string]string)
	for _, entry := range os.Environ() {
		if key, value, ok := strings.Cut(entry, "="); ok && key != "" {
			values[normalize(key)] = value
		}
	}
	return &Environment{values: values}
}

// New creates a complete environment, including an explicitly empty one.
// It does not inherit credentials or other values from the host.
func New(values map[string]string) (*Environment, error) {
	return (&Environment{}).Overlay(values)
}

// Overlay returns an independent immutable snapshot. A nil receiver captures
// the host once, for compatibility with callers outside a session.
func (e *Environment) Overlay(values map[string]string) (*Environment, error) {
	if e == nil {
		e = Capture()
	}
	merged := maps.Clone(e.values)
	if merged == nil {
		merged = make(map[string]string, len(values))
	}
	seen := make(map[string]bool, len(values))
	for key, value := range values {
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, '\x00') {
			return nil, fmt.Errorf("invalid environment variable %q", key)
		}
		key = normalize(key)
		if seen[key] {
			return nil, fmt.Errorf("duplicate environment variable %q", key)
		}
		seen[key] = true
		merged[key] = value
	}
	return &Environment{values: merged}, nil
}

// Lookup and Get retain the legacy process defaults for a nil receiver.
// Session constructors must supply a non-nil snapshot.
func (e *Environment) Lookup(key string) (string, bool) {
	if e == nil {
		return os.LookupEnv(key)
	}
	value, ok := e.values[normalize(key)]
	return value, ok
}

func (e *Environment) Get(key string) string {
	value, _ := e.Lookup(key)
	return value
}

// Environ returns an owned, deterministic slice suitable for exec.Cmd.Env.
func (e *Environment) Environ() []string {
	if e == nil {
		return os.Environ()
	}
	keys := make([]string, 0, len(e.values))
	for key := range e.values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]string, 0, len(keys))
	for _, key := range keys {
		result = append(result, key+"="+e.values[key])
	}
	return result
}

// Optional keeps existing standalone helper APIs while accepting a session
// environment explicitly. No supplied environment means the legacy defaults.
func Optional(values ...*Environment) *Environment {
	if len(values) > 0 {
		return values[0]
	}
	return nil
}

type contextKey struct{}

func WithContext(ctx context.Context, env *Environment) context.Context {
	if env == nil {
		return ctx
	}
	return context.WithValue(ctx, contextKey{}, env)
}

func FromContext(ctx context.Context) *Environment {
	env, _ := ctx.Value(contextKey{}).(*Environment)
	return env
}

func normalize(key string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(key)
	}
	return key
}
