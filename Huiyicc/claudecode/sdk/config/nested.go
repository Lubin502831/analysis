package config

import (
	"path/filepath"

	"github.com/Huiyicc/claudecode/sdk/storage"
)

// MemoryPathKeys covers aliases for deduplication without treating an unrelated
// directory sharing a prefix as a descendant.
func MemoryPathKeys(path string) []string {
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute
	}
	keys := []string{normalizePathForComparison(path)}
	if real, err := storage.CanonicalPath(path); err == nil {
		key := normalizePathForComparison(real)
		if key != keys[0] {
			keys = append(keys, key)
		}
	}
	return keys
}

// LoadNestedMemory follows the public attachment order. Matching is injected
// by the caller so the configuration layer need not import permission policy.
func LoadNestedMemory(opts MemoryOptions, targets []string, match func([]string, string) bool) ([]FileInfo, error) {
	l := &memoryLoader{opts: &opts, processedPaths: map[string]bool{}}
	l.compileExcludes()
	managedDir, configDir := opts.ManagedDir, opts.ConfigDir
	if managedDir == "" {
		managedDir = ManagedDir()
	}
	if configDir == "" {
		configDir = ConfigDir()
	}
	var files []FileInfo
	for _, target := range targets {
		if !l.ready() {
			break
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(opts.Cwd, target)
		}
		trigger := target
		start := len(files)
		root := opts.Cwd
		if !memoryPathWithin(root, target) {
			root = ""
			if IsEnvTruthy(opts.Environment.Get("CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD")) {
				for _, candidate := range opts.AdditionalDirs {
					if memoryPathWithin(candidate, target) {
						root = candidate
						break
					}
				}
			}
		}
		// A relocated profile or symlinked workspace can be addressed through
		// its physical name. Match rules against the workspace-relative name.
		if root != "" && !pathWithin(root, target) {
			physicalRoot, err := storage.CanonicalPath(root)
			if err != nil {
				return nil, err
			}
			physicalTarget, err := storage.CanonicalPath(target)
			if err != nil {
				return nil, err
			}
			rel, err := filepath.Rel(physicalRoot, physicalTarget)
			if err != nil {
				return nil, err
			}
			target = filepath.Join(root, rel)
		}
		conditional := func(dir, base string, kind MemoryType, external bool) {
			relative, err := filepath.Rel(base, target)
			if err != nil || relative == "." || !pathWithin(base, target) {
				return
			}
			files = append(files, l.walkRules(dir, kind, external, map[string]bool{}, func(file FileInfo) bool {
				return len(file.Globs) > 0 && match != nil && match(file.Globs, filepath.ToSlash(relative))
			}, 0)...)
		}
		conditional(filepath.Join(managedDir, ".claude", "rules"), opts.Cwd, MemoryManaged, false)
		if !opts.DisableUserSource {
			conditional(filepath.Join(configDir, "rules"), opts.Cwd, MemoryUser, true)
		}
		if root != "" {
			for _, dir := range dirChainFromRoot(filepath.Dir(target)) {
				if normalizePathForComparison(dir) == normalizePathForComparison(root) || !pathWithin(root, dir) {
					continue
				}
				if !opts.DisableProjectSource {
					files = append(files, l.processFile(filepath.Join(dir, "CLAUDE.md"), MemoryProject, false, 0, "")...)
					files = append(files, l.processFile(filepath.Join(dir, ".claude", "CLAUDE.md"), MemoryProject, false, 0, "")...)
				}
				if !opts.DisableLocalSource {
					files = append(files, l.processFile(filepath.Join(dir, "CLAUDE.local.md"), MemoryLocal, false, 0, "")...)
				}
				if !opts.DisableProjectSource {
					rules := filepath.Join(dir, ".claude", "rules")
					files = append(files, l.processRules(rules, MemoryProject, false, map[string]bool{})...)
					conditional(rules, dir, MemoryProject, false)
				}
			}
		}
		if !opts.DisableProjectSource {
			for _, dir := range dirChainFromRoot(opts.Cwd) {
				conditional(filepath.Join(dir, ".claude", "rules"), dir, MemoryProject, false)
			}
			if root != "" && normalizePathForComparison(root) != normalizePathForComparison(opts.Cwd) {
				conditional(filepath.Join(root, ".claude", "rules"), root, MemoryProject, false)
			}
		}
		for i := start; i < len(files); i++ {
			files[i].TriggerPath = trigger
		}
	}
	return files, l.err
}
