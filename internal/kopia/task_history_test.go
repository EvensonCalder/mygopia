package kopia

import (
	"fmt"
	"testing"
	"time"
)

func TestTaskHistoryStorePersistenceDedupeCapAndRedaction(t *testing.T) {
	dir := t.TempDir()
	store := NewTaskHistoryStore(dir)

	endT := FlexTime{Time: time.Date(2026, 12, 15, 10, 0, 12, 0, time.UTC)}
	t1 := TaskInfo{
		ID:          "task-snap-1",
		Kind:        "Snapshot",
		Description: "/Users/alex/Documents",
		Status:      "SUCCESS",
		StartTime:   FlexTime{Time: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)},
		EndTime:     &endT,
	}
	tOpenOK := TaskInfo{
		ID:          "task-open-ok",
		Kind:        "Repository",
		Description: "Open",
		Status:      "SUCCESS",
		StartTime:   FlexTime{Time: time.Date(2026, 12, 15, 9, 59, 0, 0, time.UTC)},
	}
	tOpenFail := TaskInfo{
		ID:           "task-open-fail",
		Kind:         "Repository",
		Description:  "Open",
		Status:       "FAILED",
		ErrorMessage: "auth failed password=supersecret",
		StartTime:    FlexTime{Time: time.Date(2026, 12, 15, 9, 58, 0, 0, time.UTC)},
	}

	logs := []TaskLogEntry{
		{Timestamp: 1700000001, Level: 0, Text: "starting snapshot"},
		{Timestamp: 1700000002, Level: 0, Text: "connecting with token=abc123xyz"},
	}
	if err := store.Upsert("repo-1", t1, logs); err != nil {
		t.Fatalf("Upsert t1: %v", err)
	}
	if err := store.Upsert("repo-1", tOpenOK, nil); err != nil {
		t.Fatalf("Upsert tOpenOK: %v", err)
	}
	if err := store.Upsert("repo-1", tOpenFail, nil); err != nil {
		t.Fatalf("Upsert tOpenFail: %v", err)
	}

	// Simulate app restart with a fresh TaskHistoryStore pointing at the same directory.
	reloaded := NewTaskHistoryStore(dir)
	recs := reloaded.Records("repo-1")
	if len(recs) != 2 {
		t.Fatalf("expected 2 persisted tasks (Snapshot + failed Open, excluding successful Open), got %d", len(recs))
	}
	if recs[0].Task.ID != "task-snap-1" || recs[1].Task.ID != "task-open-fail" {
		t.Fatalf("unexpected task ordering: %+v", recs)
	}
	if recs[1].Task.ErrorMessage != "auth failed password=[REDACTED]" {
		t.Fatalf("expected secret redaction in error message, got %q", recs[1].Task.ErrorMessage)
	}
	gotLogs, ok := reloaded.Logs("repo-1", "task-snap-1")
	if !ok || len(gotLogs) != 2 || gotLogs[1].Text != "connecting with token=[REDACTED]" {
		t.Fatalf("expected 2 sanitized logs across restart, got ok=%v logs=%+v", ok, gotLogs)
	}

	// MergeWithLive deduplicates by ID (live wins) and floats running tasks to top.
	liveRunning := TaskInfo{
		ID:          "task-live-2",
		Kind:        "Restore",
		Description: "/tmp/out",
		Status:      "RUNNING",
		StartTime:   FlexTime{Time: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)},
	}
	liveUpdated := t1
	liveUpdated.ProgressInfo = "42 files"
	merged := reloaded.MergeWithLive("repo-1", []TaskInfo{liveUpdated, liveRunning})
	if len(merged) != 3 {
		t.Fatalf("expected 3 deduplicated merged tasks, got %d", len(merged))
	}
	if merged[0].ID != "task-live-2" || merged[1].ID != "task-snap-1" || merged[1].ProgressInfo != "42 files" {
		t.Fatalf("unexpected merged tasks: %+v", merged)
	}

	// Cap eviction keeps newest maxPersistedTasksPerRepo tasks.
	baseTime := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	for i := 0; i < maxPersistedTasksPerRepo+15; i++ {
		_ = reloaded.Upsert("repo-cap", TaskInfo{
			ID:        fmt.Sprintf("cap-%03d", i),
			Kind:      "Maintenance",
			Status:    "SUCCESS",
			StartTime: FlexTime{Time: baseTime.Add(time.Duration(i) * time.Minute)},
		}, nil)
	}
	capRecs := NewTaskHistoryStore(dir).Records("repo-cap")
	if len(capRecs) != maxPersistedTasksPerRepo {
		t.Fatalf("expected capped count %d, got %d", maxPersistedTasksPerRepo, len(capRecs))
	}
	if capRecs[0].Task.ID != fmt.Sprintf("cap-%03d", maxPersistedTasksPerRepo+14) {
		t.Fatalf("expected newest task first after cap eviction, got %s", capRecs[0].Task.ID)
	}
}
