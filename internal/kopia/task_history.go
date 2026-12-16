// @scope.file kopia.task_history
// @hash sha256:ef3b7dfb49128887
// @implements spec.kopia_engine sha256:44f993b3db7e5386
// @ref default kopia.manager sha256:c3304fcdd20012d4
// @ref default kopia.types sha256:06dd81559d688041
// Persistent per-repository task summary and log history store surviving app restarts.

package kopia

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	maxPersistedTasksPerRepo = 200
	maxPersistedLogEntries   = 2000
)

// TaskHistoryRecord stores a completed/failed/canceled Kopia task along with its captured logs.
type TaskHistoryRecord struct {
	Task    TaskInfo       `json:"task"`
	Logs    []TaskLogEntry `json:"logs,omitempty"`
	SavedAt time.Time      `json:"savedAt"`
}

// TaskHistoryStore persists bounded per-repository task summaries and logs on disk.
type TaskHistoryStore struct {
	dir     string
	mu      sync.RWMutex
	byRepo  map[string][]TaskHistoryRecord
	loaded  map[string]bool
	fetching map[string]bool
}

var secretLogRe = regexp.MustCompile(`(?i)\b(password|passwd|secret|token|access[_-]?key|secret[_-]?key|authorization)\s*[:=]\s*("[^"]*"|'[^']*'|\S+)`)

func sanitizeLogMessage(msg string) string {
	if msg == "" {
		return msg
	}
	return secretLogRe.ReplaceAllString(msg, "$1=[REDACTED]")
}

func sanitizeTaskLogs(logs []TaskLogEntry) []TaskLogEntry {
	if len(logs) == 0 {
		return nil
	}
	start := 0
	if len(logs) > maxPersistedLogEntries {
		start = len(logs) - maxPersistedLogEntries
	}
	out := make([]TaskLogEntry, 0, len(logs)-start)
	for _, entry := range logs[start:] {
		entry.Text = sanitizeLogMessage(entry.Text)
		out = append(out, entry)
	}
	return out
}

// ShouldPersistTask reports whether task t should be saved to disk history.
// Successful internal Repository/Open|Connect|Disconnect tasks are omitted to avoid noise,
// while all real tasks (Backup, Restore, Maintenance, Estimate, etc.) and any failed task are retained.
func ShouldPersistTask(t TaskInfo) bool {
	if strings.TrimSpace(t.ID) == "" || t.IsRunning() {
		return false
	}
	if isInternalLifecycleTask(t) && strings.EqualFold(t.Status, "SUCCESS") {
		return false
	}
	return true
}

// NewTaskHistoryStore creates a disk-backed task history store in dir.
func NewTaskHistoryStore(dir string) *TaskHistoryStore {
	return &TaskHistoryStore{
		dir:      strings.TrimSpace(dir),
		byRepo:   make(map[string][]TaskHistoryRecord),
		loaded:   make(map[string]bool),
		fetching: make(map[string]bool),
	}
}

func sanitizeRepoFilename(repoID string) string {
	if repoID == "" {
		return "default"
	}
	var b strings.Builder
	b.Grow(len(repoID))
	for _, r := range repoID {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func (s *TaskHistoryStore) filePath(repoID string) string {
	if s == nil || s.dir == "" || repoID == "" {
		return ""
	}
	return filepath.Join(s.dir, sanitizeRepoFilename(repoID)+".json")
}

func (s *TaskHistoryStore) ensureLoadedLocked(repoID string) {
	if s.loaded[repoID] {
		return
	}
	s.loaded[repoID] = true
	path := s.filePath(repoID)
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return
	}
	var recs []TaskHistoryRecord
	if err := json.Unmarshal(raw, &recs); err != nil {
		return
	}
	sortTaskHistoryRecords(recs)
	if len(recs) > maxPersistedTasksPerRepo {
		recs = recs[:maxPersistedTasksPerRepo]
	}
	s.byRepo[repoID] = recs
}

func sortTaskHistoryRecords(recs []TaskHistoryRecord) {
	slices.SortFunc(recs, func(a, b TaskHistoryRecord) int {
		if c := b.Task.StartTime.Time.Compare(a.Task.StartTime.Time); c != 0 {
			return c
		}
		return cmp.Compare(b.Task.ID, a.Task.ID)
	})
}

func sortTaskInfosNewestFirst(tasks []TaskInfo) {
	slices.SortFunc(tasks, func(a, b TaskInfo) int {
		// Running tasks always float to top, then newest start time first.
		aRun, bRun := a.IsRunning(), b.IsRunning()
		if aRun != bRun {
			if aRun {
				return -1
			}
			return 1
		}
		if c := b.StartTime.Time.Compare(a.StartTime.Time); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})
}

// Records returns a copy of all persisted task records for repoID, newest first.
func (s *TaskHistoryStore) Records(repoID string) []TaskHistoryRecord {
	if s == nil || repoID == "" {
		return nil
	}
	s.mu.Lock()
	s.ensureLoadedLocked(repoID)
	out := slices.Clone(s.byRepo[repoID])
	s.mu.Unlock()
	return out
}

// MergeWithLive merges live kopia server tasks with persisted historical tasks for repoID,
// deduplicating by Task.ID (live takes precedence) and sorting newest first.
func (s *TaskHistoryStore) MergeWithLive(repoID string, live []TaskInfo) []TaskInfo {
	if s == nil || repoID == "" {
		out := slices.Clone(live)
		sortTaskInfosNewestFirst(out)
		return out
	}
	s.mu.Lock()
	s.ensureLoadedLocked(repoID)
	hist := s.byRepo[repoID]
	seen := make(map[string]struct{}, len(live)+len(hist))
	out := make([]TaskInfo, 0, len(live)+len(hist))
	for _, t := range live {
		if t.ID != "" {
			seen[t.ID] = struct{}{}
		}
		out = append(out, t)
	}
	for _, rec := range hist {
		if rec.Task.ID != "" {
			if _, ok := seen[rec.Task.ID]; ok {
				continue
			}
			seen[rec.Task.ID] = struct{}{}
		}
		out = append(out, rec.Task)
	}
	s.mu.Unlock()
	sortTaskInfosNewestFirst(out)
	return out
}

// Logs returns persisted log entries for taskID in repoID.
func (s *TaskHistoryStore) Logs(repoID, taskID string) ([]TaskLogEntry, bool) {
	if s == nil || repoID == "" || taskID == "" {
		return nil, false
	}
	s.mu.Lock()
	s.ensureLoadedLocked(repoID)
	defer s.mu.Unlock()
	for _, rec := range s.byRepo[repoID] {
		if rec.Task.ID == taskID {
			return slices.Clone(rec.Logs), true
		}
	}
	return nil, false
}

// NeedsLogCapture returns true if taskID is finished, persistable, has no captured logs yet,
// and no capture goroutine is already in flight for it.
func (s *TaskHistoryStore) NeedsLogCapture(repoID string, task TaskInfo) bool {
	if s == nil || repoID == "" || !ShouldPersistTask(task) {
		return false
	}
	key := repoID + "\x00" + task.ID
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked(repoID)
	if s.fetching[key] {
		return false
	}
	for _, rec := range s.byRepo[repoID] {
		if rec.Task.ID == task.ID && len(rec.Logs) > 0 && rec.Task.Status == task.Status {
			return false
		}
	}
	s.fetching[key] = true
	return true
}

// ReleaseLogCapture clears the in-flight log-capture marker for taskID.
func (s *TaskHistoryStore) ReleaseLogCapture(repoID, taskID string) {
	if s == nil || repoID == "" || taskID == "" {
		return
	}
	key := repoID + "\x00" + taskID
	s.mu.Lock()
	delete(s.fetching, key)
	s.mu.Unlock()
}

func flexTimeEqual(a, b *FlexTime) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Time.Equal(b.Time)
}

// Upsert saves or updates a task record (and optional logs) and atomically writes the repo's history file.
func (s *TaskHistoryStore) Upsert(repoID string, task TaskInfo, logs []TaskLogEntry) error {
	if s == nil || repoID == "" || !ShouldPersistTask(task) {
		return nil
	}
	task.ErrorMessage = sanitizeLogMessage(task.ErrorMessage)
	task.ProgressInfo = sanitizeLogMessage(task.ProgressInfo)
	cleanLogs := sanitizeTaskLogs(logs)

	s.mu.Lock()
	s.ensureLoadedLocked(repoID)
	recs := s.byRepo[repoID]
	found := false
	changed := false
	for i := range recs {
		if recs[i].Task.ID == task.ID {
			found = true
			if recs[i].Task.Status != task.Status ||
				!flexTimeEqual(recs[i].Task.EndTime, task.EndTime) ||
				recs[i].Task.ErrorMessage != task.ErrorMessage ||
				recs[i].Task.ProgressInfo != task.ProgressInfo {
				recs[i].Task = task
				recs[i].SavedAt = time.Now().UTC()
				changed = true
			}
			if len(cleanLogs) > 0 && len(cleanLogs) != len(recs[i].Logs) {
				recs[i].Logs = cleanLogs
				recs[i].SavedAt = time.Now().UTC()
				changed = true
			}
			break
		}
	}
	if !found {
		recs = append(recs, TaskHistoryRecord{
			Task:    task,
			Logs:    cleanLogs,
			SavedAt: time.Now().UTC(),
		})
		changed = true
	}
	if !changed {
		s.mu.Unlock()
		return nil
	}
	sortTaskHistoryRecords(recs)
	if len(recs) > maxPersistedTasksPerRepo {
		recs = recs[:maxPersistedTasksPerRepo]
	}
	s.byRepo[repoID] = recs
	payload, err := json.Marshal(recs)
	path := s.filePath(repoID)
	s.mu.Unlock()

	if err != nil || path == "" {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// RemoveRepo deletes persisted task history for repoID.
func (s *TaskHistoryStore) RemoveRepo(repoID string) {
	if s == nil || repoID == "" {
		return
	}
	s.mu.Lock()
	delete(s.byRepo, repoID)
	delete(s.loaded, repoID)
	path := s.filePath(repoID)
	s.mu.Unlock()
	if path != "" {
		_ = os.Remove(path)
	}
}
