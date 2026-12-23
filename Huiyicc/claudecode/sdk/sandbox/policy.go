// Package sandbox enforces the process boundary independently of permission
// decisions. Linux follows sandbox-runtime's bwrap, proxy and seccomp design.
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"github.com/Huiyicc/claudecode/sdk/storage"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

type Mode string

const (
	ModeOff      Mode = "off"
	ModeOptional Mode = "optional"
	ModeRequired Mode = "required"
)

var ErrUnavailable = errors.New("system sandbox is unavailable")

type Policy struct {
	Mode                                       Mode
	ReadPaths, WritePaths, DenyRead, DenyWrite []string
	AllowedDomains, DeniedDomains, Environment []string
	AllowLocalBinding                          bool
	TempDir, CWD                               string
}
type Capability struct {
	Platform  string `json:"platform"`
	Backend   string `json:"backend"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}
type Executor struct {
	policy     Policy
	capability Capability
	backend    string
}
type contextKey struct{}

func WithExecutor(ctx context.Context, e *Executor) context.Context {
	return context.WithValue(ctx, contextKey{}, e)
}
func FromContext(ctx context.Context) *Executor {
	e, _ := ctx.Value(contextKey{}).(*Executor)
	return e
}
func New(p Policy) (*Executor, error) {
	if p.Mode == "" {
		p.Mode = ModeOff
	}
	if p.Mode != ModeOff && p.Mode != ModeOptional && p.Mode != ModeRequired {
		return nil, fmt.Errorf("invalid sandbox mode %q", p.Mode)
	}
	e := &Executor{policy: p, capability: Capability{Platform: runtime.GOOS, Backend: "none", Available: true}}
	if p.Mode == ModeOff {
		return e, nil
	}
	var err error
	p.CWD, err = filepath.Abs(p.CWD)
	if err != nil {
		return nil, err
	}
	for _, domain := range append(append([]string{}, p.AllowedDomains...), p.DeniedDomains...) {
		if !validDomainPattern(domain) {
			return nil, fmt.Errorf("invalid sandbox domain %q", domain)
		}
	}
	e.policy = p
	e.capability, e.backend = probe()
	if !e.capability.Available && p.Mode == ModeRequired {
		return nil, fmt.Errorf("%w: %s", ErrUnavailable, e.capability.Reason)
	}
	return e, nil
}
func (e *Executor) Policy() Policy {
	if e == nil {
		return Policy{Mode: ModeOff}
	}
	return e.policy
}
func (e *Executor) Capability() Capability {
	if e == nil {
		return Capability{Platform: runtime.GOOS, Backend: "none", Available: true}
	}
	return e.capability
}
func (e *Executor) Enabled() bool {
	return e != nil && e.policy.Mode != ModeOff && e.capability.Available
}
func Probe() Capability { c, _ := probe(); return c }

// Apply is called immediately before Start, after the caller finished assigning
// environment and streams. Cleanup lives as long as the process, including the
// network proxy. A backend execution error never starts a second bare process.
func (e *Executor) Apply(cmd *exec.Cmd) (func(), error) {
	if e == nil || e.policy.Mode == ModeOff {
		return func() {}, nil
	}
	if !e.capability.Available {
		if e.policy.Mode == ModeRequired {
			return nil, ErrUnavailable
		}
		return func() {}, nil // optional absence is reported by the session bootstrap
	}
	return e.apply(cmd)
}

// WithWritePaths/WithEnvironment are for trusted adapters (PDF scratch output
// and explicit MCP env), never for model-provided tool inputs.
func (e *Executor) WithWritePaths(paths ...string) *Executor {
	if e == nil {
		return nil
	}
	clone := *e
	clone.policy.WritePaths = append(append([]string{}, e.policy.WritePaths...), paths...)
	return &clone
}
func (e *Executor) WithEnvironment(names ...string) *Executor {
	if e == nil {
		return nil
	}
	clone := *e
	clone.policy.Environment = append(append([]string{}, e.policy.Environment...), names...)
	return &clone
}

func (e *Executor) CheckPath(path string, write bool) error {
	if !e.Enabled() {
		return nil
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(e.policy.CWD, path)
	}
	real, err := storage.CanonicalPath(path)
	if err != nil {
		return err
	}
	contains := func(root string) bool {
		if strings.HasPrefix(root, "~/") {
			home, _ := os.UserHomeDir()
			root = filepath.Join(home, root[2:])
		}
		if !filepath.IsAbs(root) {
			root = filepath.Join(e.policy.CWD, root)
		}
		root, err = storage.CanonicalPath(root)
		if err != nil {
			return false
		}
		rel, relErr := filepath.Rel(root, real)
		return relErr == nil && (rel == "." || filepath.IsLocal(rel))
	}
	for _, root := range e.policy.DenyRead {
		if contains(root) {
			return fmt.Errorf("sandbox denies access to %s", path)
		}
	}
	if write {
		for _, root := range e.policy.DenyWrite {
			if contains(root) {
				return fmt.Errorf("sandbox denies writing %s", path)
			}
		}
		for _, root := range append([]string{e.policy.CWD}, e.policy.WritePaths...) {
			if contains(root) {
				return nil
			}
		}
		return fmt.Errorf("sandbox write path is outside the allowed directories: %s", path)
	}
	return nil
}

// ProtectHostState adds existing credential stores and repository execution
// configuration to the policy; these paths cannot be changed by shell tools.
func ProtectHostState(p *Policy, stateDir string) {
	if p.Mode == ModeOff {
		return
	}
	home, _ := os.UserHomeDir()
	for _, path := range []string{stateDir, filepath.Join(home, ".ssh"), filepath.Join(home, ".aws"), filepath.Join(home, ".azure"), filepath.Join(home, ".gnupg"), filepath.Join(home, ".kube"), filepath.Join(home, ".netrc"), filepath.Join(home, ".git-credentials"), filepath.Join(home, ".npmrc"), filepath.Join(home, ".pypirc")} {
		if _, err := os.Stat(path); err == nil {
			p.DenyRead = append(p.DenyRead, path)
		}
	}
	for _, name := range []string{".git", ".claude"} {
		path := filepath.Join(p.CWD, name)
		if _, err := os.Stat(path); err == nil {
			p.DenyWrite = append(p.DenyWrite, path)
		}
	}
}
func filterEnv(values, extra []string) []string {
	if values == nil {
		values = os.Environ()
	}
	allow := map[string]bool{}
	for _, s := range strings.Fields("PATH HOME USER LOGNAME SHELL LANG LANGUAGE TERM COLORTERM TZ TMPDIR TMP TEMP SYSTEMROOT WINDIR COMSPEC PATHEXT CLAUDE_PROJECT_DIR") {
		allow[s] = true
	}
	for _, s := range extra {
		allow[s] = true
	}
	out := map[string]string{}
	for _, s := range values {
		k, v, ok := strings.Cut(s, "=")
		if ok && (allow[k] || strings.HasPrefix(k, "LC_")) {
			out[k] = v
		}
	}
	keys := make([]string, 0, len(out))
	for k := range out {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	result := make([]string, 0, len(keys))
	for _, k := range keys {
		result = append(result, k+"="+out[k])
	}
	return result
}

// Reject unimplemented restrictions instead of silently accepting a weaker
// policy. In particular allowLocalBinding never enables outbound networking.
func ParseSettings(raw map[string]any, cwd string) (Policy, error) {
	p := Policy{Mode: ModeOff, CWD: cwd}
	if raw == nil {
		return p, nil
	}
	boolean := func(m map[string]any, k string) (bool, error) {
		v, exists := m[k]
		if !exists {
			return false, nil
		}
		b, ok := v.(bool)
		if !ok {
			return false, fmt.Errorf("sandbox.%s must be a boolean", k)
		}
		return b, nil
	}
	enabled, err := boolean(raw, "enabled")
	if err != nil {
		return p, err
	}
	if !enabled {
		return p, nil
	}
	p.Mode = ModeOptional
	required, err := boolean(raw, "failIfUnavailable")
	if err != nil {
		return p, err
	}
	if required {
		p.Mode = ModeRequired
	}
	if v, ok := raw["mode"]; ok {
		s, ok := v.(string)
		if !ok {
			return p, fmt.Errorf("sandbox.mode must be a string")
		}
		p.Mode = Mode(s)
		if p.Mode != ModeOff && p.Mode != ModeOptional && p.Mode != ModeRequired {
			return p, fmt.Errorf("sandbox.mode must be off, optional or required")
		}
	}
	known := map[string]bool{"enabled": true, "mode": true, "failIfUnavailable": true, "filesystem": true, "network": true, "environment": true}
	for k := range raw {
		if !known[k] {
			return p, fmt.Errorf("sandbox.%s is not supported by this backend; remove it or keep sandbox disabled", k)
		}
	}
	object := func(key string) (map[string]any, error) {
		v, exists := raw[key]
		if !exists {
			return nil, nil
		}
		m, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("sandbox.%s must be an object", key)
		}
		return m, nil
	}
	fs, err := object("filesystem")
	if err != nil {
		return p, err
	}
	for k, v := range fs {
		list, err := stringList(v)
		if err != nil {
			return p, fmt.Errorf("sandbox.filesystem.%s: %w", k, err)
		}
		switch k {
		case "allowWrite":
			p.WritePaths = list
		case "denyWrite":
			p.DenyWrite = list
		case "denyRead":
			p.DenyRead = list
		case "allowRead":
			p.ReadPaths = list
		default:
			return p, fmt.Errorf("unsupported sandbox.filesystem.%s", k)
		}
	}
	network, err := object("network")
	if err != nil {
		return p, err
	}
	for k, v := range network {
		if k == "allowLocalBinding" {
			p.AllowLocalBinding, err = boolean(network, k)
		} else {
			var list []string
			list, err = stringList(v)
			switch k {
			case "allowedDomains":
				p.AllowedDomains = list
			case "deniedDomains":
				p.DeniedDomains = list
			default:
				return p, fmt.Errorf("unsupported sandbox.network.%s", k)
			}
		}
		if err != nil {
			return p, err
		}
	}
	if v, ok := raw["environment"]; ok {
		p.Environment, err = stringList(v)
		if err != nil {
			return p, err
		}
	}
	p.WritePaths = append(p.WritePaths, cwd)
	return p, nil
}
func stringList(v any) ([]string, error) {
	if list, ok := v.([]string); ok {
		return append([]string{}, list...), nil
	}
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("must be an array of strings")
	}
	var out []string
	for _, v := range list {
		s, ok := v.(string)
		if !ok || s == "" || strings.ContainsRune(s, 0) {
			return nil, fmt.Errorf("must contain nonempty strings without NUL")
		}
		out = append(out, s)
	}
	return out, nil
}
