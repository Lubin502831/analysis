package tools

import (
	"container/list"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Huiyicc/claudecode/sdk/storage"
)

// Match fileStateCache.ts defaults. Bytes also account for path keys; a small
// substring must never keep a larger source allocation alive in this cache.
const MaxReadFileEntries = 100
const MaxReadFileBytes = 25 << 20

// ReadFileState is a bounded LRU of content the model has actually seen.
// Eviction requires a fresh Read before Edit/Write and cannot grant authority.
type ReadFileState struct {
	mu                          sync.Mutex
	files                       map[string]*list.Element
	order                       list.List // Most recently accessed first.
	bytes, maxEntries, maxBytes int
	boundary                    string
}

// MatchesFile accepts ordinary ranged reads only when their whole-file
// fingerprint is still valid. Legacy full-content entries (for example project
// instructions) must compare content; a timestamp alone never grants a write.
func (e ReadFileEntry) MatchesFile(raw []byte, version *storage.FileVersion) bool {
	if e.IsPartialView {
		return false
	}
	if e.Version != nil {
		return e.Version.Equal(version)
	}
	return !e.HasOffset && strings.ReplaceAll(string(raw), "\r\n", "\n") == strings.ReplaceAll(e.Content, "\r\n", "\n")
}

type readStateItem struct {
	path  string
	entry ReadFileEntry
	size  int
}

func NewReadFileState() *ReadFileState {
	return newReadFileState(MaxReadFileEntries, MaxReadFileBytes)
}

func newReadFileState(entries, bytes int) *ReadFileState {
	return &ReadFileState{files: map[string]*list.Element{}, maxEntries: entries, maxBytes: bytes}
}

func (r *ReadFileState) Set(path string, entry ReadFileEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	path = filepath.Clean(path)
	if previous := r.files[path]; previous != nil {
		r.remove(previous)
	}
	size := len(path) + max(1, len(entry.Content))
	if size > r.maxBytes || r.maxEntries <= 0 {
		return
	}
	for len(r.files) >= r.maxEntries || r.bytes+size > r.maxBytes {
		r.remove(r.order.Back())
	}
	item := readStateItem{path: strings.Clone(path), entry: entry, size: size}
	item.entry.Content = strings.Clone(entry.Content)
	r.files[item.path] = r.order.PushFront(item)
	r.bytes += size
}

func (r *ReadFileState) remove(element *list.Element) {
	item := element.Value.(readStateItem)
	delete(r.files, item.path)
	r.bytes -= item.size
	r.order.Remove(element)
}

func (r *ReadFileState) Get(path string) (ReadFileEntry, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if element := r.files[filepath.Clean(path)]; element != nil {
		r.order.MoveToFront(element)
		return element.Value.(readStateItem).entry, true
	}
	return ReadFileEntry{}, false
}

func (r *ReadFileState) Delete(path string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if element := r.files[filepath.Clean(path)]; element != nil {
		r.remove(element)
	}
}

// Clear invalidates all model-visible file versions after restore or rewind.
func (r *ReadFileState) Clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.files = map[string]*list.Element{}
	r.order.Init()
	r.bytes = 0
}

// HasRead observes presence without changing the eviction order (LRU.has).
func (r *ReadFileState) HasRead(path string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.files[filepath.Clean(path)] != nil
}

// MarkRead records a write-tool edit (no offset, not eligible for Read dedup).
func (r *ReadFileState) MarkRead(path string, ts int64) {
	r.Set(path, ReadFileEntry{Timestamp: ts})
}

// SyncCompactBoundary clears reads that no longer exist in model context.
// Repeated turns in the same compacted conversation keep their current cache.
func (r *ReadFileState) SyncCompactBoundary(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id != r.boundary {
		r.files = map[string]*list.Element{}
		r.order.Init()
		r.bytes, r.boundary = 0, id
	}
}

// Stats reports the retained cache size without exposing mutable entries.
func (r *ReadFileState) Stats() (entries, bytes int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.files), r.bytes
}

// Snapshot returns independent entry values in most-recently-used order.
// Strings are immutable; callers can select files without touching LRU order.
func (r *ReadFileState) Snapshot() []ReadFileSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := make([]ReadFileSnapshot, 0, len(r.files))
	for element := r.order.Front(); element != nil; element = element.Next() {
		item := element.Value.(readStateItem)
		result = append(result, ReadFileSnapshot{Path: item.path, Entry: item.entry})
	}
	return result
}

type ReadFileSnapshot struct {
	Path  string
	Entry ReadFileEntry
}
