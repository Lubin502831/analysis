// Package tasks implements durable task and Todo state shared by session agents.
package tasks

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/Huiyicc/claudecode/sdk/storage"
)

const (
	Pending    = "pending"
	InProgress = "in_progress"
	Completed  = "completed"
)

type Task struct {
	ID          string         `json:"id"`
	Subject     string         `json:"subject"`
	Description string         `json:"description"`
	ActiveForm  string         `json:"activeForm,omitempty"`
	Status      string         `json:"status"`
	Owner       string         `json:"owner,omitempty"`
	Blocks      []string       `json:"blocks"`
	BlockedBy   []string       `json:"blockedBy"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}

type Todo struct {
	Content    string `json:"content"`
	Status     string `json:"status"`
	ActiveForm string `json:"activeForm"`
}

type CreateInput struct {
	Subject     string         `json:"subject"`
	Description string         `json:"description"`
	ActiveForm  string         `json:"activeForm,omitempty"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}
type UpdateInput struct {
	TaskID       string         `json:"taskId"`
	Subject      *string        `json:"subject,omitempty"`
	Description  *string        `json:"description,omitempty"`
	ActiveForm   *string        `json:"activeForm,omitempty"`
	Status       string         `json:"status,omitempty"`
	Owner        *string        `json:"owner,omitempty"`
	AddBlocks    []string       `json:"addBlocks,omitempty"`
	AddBlockedBy []string       `json:"addBlockedBy,omitempty"`
	Metadata     map[string]any `json:"metadata,omitempty"`
}

type Snapshot struct {
	Revision uint64 `json:"revision"`
	Tasks    []Task `json:"tasks"`
	Todos    []Todo `json:"todos"`
}
type document struct {
	Version int `json:"version"`
	NextID  int `json:"nextId"`
	Snapshot
}

type Store struct {
	mu   sync.Mutex
	path string
}

func Open(directory, sessionID string) (*Store, error) {
	if sessionID == "" || strings.ContainsAny(sessionID, `/\: .`) {
		return nil, fmt.Errorf("invalid task session ID")
	}
	directory = filepath.Join(directory, sessionID)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	return &Store{path: filepath.Join(directory, "state.json")}, nil
}

func (s *Store) transact(ctx context.Context, change func(*document) error) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	unlock, err := storage.Lock(ctx, s.path+".lock")
	if err != nil {
		return Snapshot{}, err
	}
	defer unlock()
	doc := document{Version: 1, NextID: 1, Snapshot: Snapshot{Tasks: []Task{}, Todos: []Todo{}}}
	var data []byte
	f, err := os.Open(s.path)
	if err != nil && !os.IsNotExist(err) {
		return Snapshot{}, err
	}
	if err == nil {
		data, err = io.ReadAll(io.LimitReader(f, (4<<20)+1))
		f.Close()
		if err != nil {
			return Snapshot{}, err
		}
	}
	if len(data) > 4<<20 {
		return Snapshot{}, fmt.Errorf("task state exceeds 4 MiB")
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &doc); err != nil {
			return Snapshot{}, fmt.Errorf("invalid task state: %w", err)
		}
		if doc.Version != 1 || doc.NextID < 1 {
			return Snapshot{}, fmt.Errorf("unsupported task state version or ID counter")
		}
		if err := validate(&doc); err != nil {
			return Snapshot{}, fmt.Errorf("invalid task state: %w", err)
		}
	}
	if change != nil {
		if err := change(&doc); err != nil {
			return Snapshot{}, err
		}
		if err := validate(&doc); err != nil {
			return Snapshot{}, err
		}
		doc.Revision++
		data, err = json.Marshal(doc)
		if err != nil {
			return Snapshot{}, err
		}
		if len(data) > 4<<20 {
			return Snapshot{}, fmt.Errorf("task state exceeds 4 MiB")
		}
		if err := storage.WriteFile(s.path, data, 0600); err != nil {
			return Snapshot{}, err
		}
	}
	return doc.Snapshot, nil
}

func (s *Store) Snapshot(ctx context.Context) (Snapshot, error) { return s.transact(ctx, nil) }

func (s *Store) Create(ctx context.Context, input CreateInput, checks ...func(Task) error) (Task, Snapshot, error) {
	var created Task
	snapshot, err := s.transact(ctx, func(d *document) error {
		if len(d.Tasks) >= 1000 {
			return fmt.Errorf("task limit reached (1000)")
		}
		created = Task{ID: strconv.Itoa(d.NextID), Subject: input.Subject, Description: input.Description, ActiveForm: input.ActiveForm, Status: Pending, Blocks: []string{}, BlockedBy: []string{}, Metadata: input.Metadata}
		d.NextID++
		d.Tasks = append(d.Tasks, created)
		for _, check := range checks {
			if err := check(created); err != nil {
				return err
			}
		}
		return nil
	})
	return created, snapshot, err
}

func (s *Store) Update(ctx context.Context, input UpdateInput, checks ...func(Task) error) (Snapshot, error) {
	return s.transact(ctx, func(d *document) error {
		index := -1
		for i := range d.Tasks {
			if d.Tasks[i].ID == input.TaskID {
				index = i
				break
			}
		}
		if index < 0 {
			return fmt.Errorf("task %s not found", input.TaskID)
		}
		if input.Status == "deleted" {
			d.Tasks = append(d.Tasks[:index], d.Tasks[index+1:]...)
			for i := range d.Tasks {
				d.Tasks[i].Blocks = without(d.Tasks[i].Blocks, input.TaskID)
				d.Tasks[i].BlockedBy = without(d.Tasks[i].BlockedBy, input.TaskID)
			}
			return nil
		}
		task := &d.Tasks[index]
		previousStatus := task.Status
		if input.Subject != nil {
			task.Subject = *input.Subject
		}
		if input.Description != nil {
			task.Description = *input.Description
		}
		if input.ActiveForm != nil {
			task.ActiveForm = *input.ActiveForm
		}
		if input.Owner != nil {
			task.Owner = *input.Owner
		}
		if input.Status != "" {
			task.Status = input.Status
		}
		if task.Metadata == nil {
			task.Metadata = map[string]any{}
		}
		for key, value := range input.Metadata {
			if value == nil {
				delete(task.Metadata, key)
			} else {
				task.Metadata[key] = value
			}
		}
		addEdge := func(from, to string) error {
			var source, target *Task
			for i := range d.Tasks {
				if d.Tasks[i].ID == from {
					source = &d.Tasks[i]
				}
				if d.Tasks[i].ID == to {
					target = &d.Tasks[i]
				}
			}
			if source == nil || target == nil {
				return fmt.Errorf("dependency task does not exist: %s -> %s", from, to)
			}
			source.Blocks = addUnique(source.Blocks, to)
			target.BlockedBy = addUnique(target.BlockedBy, from)
			return nil
		}
		for _, id := range input.AddBlocks {
			if err := addEdge(input.TaskID, id); err != nil {
				return err
			}
		}
		for _, id := range input.AddBlockedBy {
			if err := addEdge(id, input.TaskID); err != nil {
				return err
			}
		}
		if task.Status == Completed && previousStatus != Completed {
			if err := validate(d); err != nil {
				return err
			}
			for _, check := range checks {
				if err := check(*task); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (s *Store) SetTodos(ctx context.Context, todos []Todo) (Snapshot, error) {
	return s.transact(ctx, func(d *document) error {
		if err := ValidateTodos(todos); err != nil {
			return err
		}
		allCompleted := true
		for _, todo := range todos {
			allCompleted = allCompleted && todo.Status == Completed
		}
		d.Todos = append([]Todo{}, todos...)
		if allCompleted {
			d.Todos = []Todo{}
		}
		return nil
	})
}

func ValidateTodos(todos []Todo) error {
	if len(todos) > 1000 {
		return fmt.Errorf("todo limit reached (1000)")
	}
	active := 0
	for _, todo := range todos {
		if strings.TrimSpace(todo.Content) == "" || strings.TrimSpace(todo.ActiveForm) == "" || !validStatus(todo.Status) {
			return fmt.Errorf("each todo requires content, activeForm and a valid status")
		}
		if todo.Status == InProgress {
			active++
		}
	}
	if active > 1 {
		return fmt.Errorf("only one todo may be in_progress at a time")
	}
	return nil
}

func validate(d *document) error {
	if err := ValidateTodos(d.Todos); err != nil {
		return err
	}
	tasks := make(map[string]*Task, len(d.Tasks))
	for i := range d.Tasks {
		task := &d.Tasks[i]
		id, err := strconv.Atoi(task.ID)
		if err != nil || id < 1 || id >= d.NextID || tasks[task.ID] != nil {
			return fmt.Errorf("invalid or duplicate task ID %s", task.ID)
		}
		if strings.TrimSpace(task.Subject) == "" || !validStatus(task.Status) {
			return fmt.Errorf("task %s requires a subject and valid status", task.ID)
		}
		tasks[task.ID] = task
	}
	visiting, visited := map[string]bool{}, map[string]bool{}
	var visit func(string) error
	visit = func(id string) error {
		if visiting[id] {
			return fmt.Errorf("task dependencies contain a cycle at %s", id)
		}
		if visited[id] {
			return nil
		}
		visiting[id] = true
		for _, dependency := range tasks[id].BlockedBy {
			prior := tasks[dependency]
			if prior == nil {
				return fmt.Errorf("dependency task %s not found", dependency)
			}
			if err := visit(dependency); err != nil {
				return err
			}
			if tasks[id].Status != Pending && prior.Status != Completed {
				return fmt.Errorf("task %s is blocked by unfinished task %s", id, dependency)
			}
		}
		visiting[id] = false
		visited[id] = true
		return nil
	}
	for _, task := range d.Tasks {
		if err := visit(task.ID); err != nil {
			return err
		}
	}
	sort.Slice(d.Tasks, func(i, j int) bool {
		a, _ := strconv.Atoi(d.Tasks[i].ID)
		b, _ := strconv.Atoi(d.Tasks[j].ID)
		return a < b
	})
	return nil
}

func validStatus(status string) bool {
	return status == Pending || status == InProgress || status == Completed
}
func addUnique(values []string, id string) []string {
	for _, value := range values {
		if value == id {
			return values
		}
	}
	return append(values, id)
}
func without(values []string, id string) []string {
	result := []string{}
	for _, value := range values {
		if value != id {
			result = append(result, value)
		}
	}
	return result
}
