package background

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Huiyicc/claudecode/sdk/storage"
	"github.com/google/uuid"
)

type record struct {
	Version      int  `json:"version"`
	Info         Info `json:"task"`
	Acknowledged bool `json:"acknowledged"`
}

func (m *Manager) save(t *task) error {
	data, err := json.Marshal(record{Version: 1, Info: t.info, Acknowledged: t.acknowledged})
	if err != nil {
		return err
	}
	return storage.WriteFile(filepath.Join(m.dir, t.info.ID+".json"), data, 0600)
}

func (m *Manager) restore() error {
	dir, err := os.Open(m.dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		entries, err := dir.ReadDir(64)
		if err != nil && err != io.EOF {
			return err
		}
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			if len(m.tasks) >= maxTasks {
				return fmt.Errorf("too many saved background tasks")
			}
			if err := m.restoreTask(entry.Name()); err != nil {
				return fmt.Errorf("loading background task %s: %w", entry.Name(), err)
			}
		}
		if err == io.EOF {
			break
		}
	}
	return nil
}

func (m *Manager) restoreTask(name string) error {
	id := strings.TrimSuffix(name, ".json")
	prefix, taskType := "bash_", "local_bash"
	if strings.HasPrefix(id, "agent_") {
		prefix, taskType = "agent_", "local_agent"
	}
	parsed, err := uuid.Parse(strings.TrimPrefix(id, prefix))
	if err != nil || id != prefix+parsed.String() {
		return fmt.Errorf("invalid task ID")
	}
	f, err := os.OpenInRoot(m.dir, name)
	if err != nil {
		return err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return err
	}
	if !stat.Mode().IsRegular() || stat.Size() > 256<<10 {
		return fmt.Errorf("invalid task metadata file")
	}
	var rec record
	d := json.NewDecoder(io.LimitReader(f, 256<<10))
	if err := d.Decode(&rec); err != nil {
		return err
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return fmt.Errorf("trailing task metadata")
	}
	// Windows prohibits replacing an open file. Release the reader before
	// atomically recording recovery of an interrupted task.
	if err := f.Close(); err != nil {
		return err
	}
	i := &rec.Info
	if rec.Version != 1 || i.ID != id || i.Type != taskType || i.StartedAt.IsZero() || len(i.Description) > 64<<10 || len(i.Summary) > 16<<10 || len(i.Error) > 16<<10 || len(i.AgentID) > 256 || len(i.ToolUseID) > 256 {
		return fmt.Errorf("invalid task metadata")
	}
	switch i.Status {
	case "running":
		if rec.Acknowledged || i.Retrieved {
			return fmt.Errorf("running task was acknowledged or retrieved")
		}
	case "completed", "failed", "stopped", "timed_out", "interrupted":
		if i.FinishedAt == nil {
			return fmt.Errorf("task has no completion time")
		}
	default:
		return fmt.Errorf("invalid task status")
	}
	// Never follow paths from metadata, or restart/reclaim a PID from a prior run.
	i.OutputPath, i.Output = filepath.Join(m.dir, id+".output"), ""
	t := &task{info: *i, acknowledged: rec.Acknowledged, done: make(chan struct{})}
	close(t.done)
	if i.Status == "running" {
		now := time.Now().UTC()
		t.info.Status, t.info.Error, t.info.FinishedAt = "interrupted", "session ended before the task finished", &now
		if err := m.save(t); err != nil {
			return err
		}
	}
	m.tasks[id] = t
	return nil
}
