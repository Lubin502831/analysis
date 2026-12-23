package permission

import (
	"path/filepath"
	"strings"

	"github.com/Huiyicc/claudecode/sdk/config"
)

// PathRoots freezes the directories used by permission rules. These paths are
// configuration inputs, not a filesystem sandbox.
type PathRoots struct {
	HomeDir, ConfigDir, ManagedDir string
}

func pathRoots(roots ...PathRoots) PathRoots {
	var paths PathRoots
	if len(roots) > 0 {
		paths = roots[0]
	}
	if paths.HomeDir == "" {
		paths.HomeDir = config.HomeDir()
	}
	if paths.ConfigDir == "" {
		paths.ConfigDir = config.ConfigDir()
	}
	if paths.ManagedDir == "" {
		paths.ManagedDir = config.ManagedDir()
	}
	return paths
}

func (c *ToolContext) PathRoots() PathRoots {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.roots
}

// ResolvePath uses the session's initial directory for relative tool paths.
func (c *ToolContext) ResolvePath(path string) string {
	path = ExpandPath(strings.TrimSpace(path), c.PathRoots())
	if !filepath.IsAbs(path) {
		path = filepath.Join(c.OriginalCwd, path)
	}
	// Preserve suspicious absolute spelling (UNC and device paths) so the
	// permission ladder can reject it before canonicalization hides it.
	return path
}
