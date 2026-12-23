package instructions

import (
	"context"

	"github.com/Huiyicc/claudecode/sdk/config"
	"github.com/Huiyicc/claudecode/sdk/hooks"
)

// NotifyLoaded is an audit event, never a permission decision or model input.
// Run with the caller's cancellation and hook timeout so subprocesses remain
// supervised. No goroutine outlives the session when it exits during a hook.
func NotifyLoaded(ctx context.Context, executor *hooks.Executor, file config.FileInfo, reason string) {
	if !executor.Has(hooks.EventInstructionsLoaded) {
		return
	}
	if file.Parent != "" {
		reason = "include"
	}
	if file.TriggerPath != "" && len(file.Globs) > 0 {
		reason = "path_glob_match"
	}
	executor.Execute(ctx, hooks.EventInstructionsLoaded, hooks.Input{
		FilePath: file.Path, MemoryType: string(file.Type), LoadReason: reason,
		Globs: file.Globs, TriggerFilePath: file.TriggerPath, ParentFilePath: file.Parent,
	}, 0)
}
