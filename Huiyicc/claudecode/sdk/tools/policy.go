package tools

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/Huiyicc/claudecode/sdk/permission"
)

// CheckExecutionPolicy is checked independently of hooks, allow rules and
// rewritten inputs. Permission modes are not an OS sandbox.
func CheckExecutionPolicy(tool Tool, input map[string]any, ctx *Context) error {
	if ctx != nil && (tool.Name() == "Write" || tool.Name() == "Edit") && ctx.IsMemoryPath != nil {
		path, _ := input["file_path"].(string)
		path = ResolvePath(path, ctx)
		if strings.EqualFold(filepath.Ext(path), ".md") && ctx.IsMemoryPath(path) {
			if ctx.MemoryEnabled != nil && !ctx.MemoryEnabled() {
				return fmt.Errorf("automatic memory is disabled")
			}
			// Like TS internal writable paths, memory may be maintained in plan
			// mode. The normal permission ladder (including deny) still runs.
			return nil
		}
	}
	if ctx != nil && ctx.Sandbox != nil {
		name := tool.Name()
		key := ""
		switch name {
		case "Read", "Write", "Edit":
			key = "file_path"
		case "NotebookEdit":
			key = "notebook_path"
		case "Glob", "Grep":
			key = "path"
		}
		if key != "" {
			path, _ := input[key].(string)
			if path == "" {
				path = ctx.CWD
			}
			path = ResolvePath(path, ctx)
			internalRead := tool.IsReadOnly(input) && ctx.IsMemoryPath != nil && ctx.IsMemoryPath(path)
			if err := ctx.Sandbox.CheckPath(path, !tool.IsReadOnly(input)); err != nil && !internalRead {
				return err
			}
		}
		if name == "WebFetch" && ctx.Sandbox.Enabled() {
			raw, _ := input["url"].(string)
			u, err := url.Parse(raw)
			if err != nil || !ctx.Sandbox.AllowsHost(u.Hostname()) {
				return fmt.Errorf("sandbox network policy denies this WebFetch host")
			}
		}
	}
	if ctx == nil || ctx.Permissions == nil || ctx.Permissions.CurrentMode() != permission.ModePlan {
		return nil
	}
	name := tool.Name()
	if (name == "Write" || name == "Edit") && ctx.AgentID == "" && ctx.Plan != nil {
		path, _ := input["file_path"].(string)
		if ctx.Plan.AllowsWrite(ResolvePath(path, ctx), ctx.CWD) {
			return nil
		}
	}
	// Skills may execute preprocessing shell commands; defer them until the
	// plan is approved. Delegated agents inherit plan restrictions separately.
	if tool.IsReadOnly(input) && name != "Skill" {
		return nil
	}
	return fmt.Errorf("plan mode permits exploration and changes to the plan file only; %s is blocked until the user approves ExitPlanMode", name)
}
