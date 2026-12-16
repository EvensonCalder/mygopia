package kopia

import (
	"errors"
	"strings"
	"testing"
)

func TestFormatStartupExitErrorNeverPrintsNilVerb(t *testing.T) {
	cases := []struct {
		name     string
		waitErr  error
		lastLine string
		wantSub  string
	}{
		{
			name:     "nil waitErr without stderr",
			waitErr:  nil,
			lastLine: "",
			wantSub:  "exited unexpectedly during startup",
		},
		{
			name:     "nil waitErr with stderr",
			waitErr:  nil,
			lastLine: "http: server closed idle connection",
			wantSub:  "http: server closed idle connection",
		},
		{
			name:     "non-nil waitErr with stderr",
			waitErr:  errors.New("exit status 1"),
			lastLine: "unable to open repository",
			wantSub:  "exit status 1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := formatStartupExitError(tc.waitErr, tc.lastLine)
			if err == nil {
				t.Fatal("expected non-nil error")
			}
			msg := err.Error()
			if strings.Contains(msg, "%!") {
				t.Fatalf("error message contains broken format verb: %q", msg)
			}
			if !strings.Contains(msg, tc.wantSub) {
				t.Fatalf("expected %q to contain %q", msg, tc.wantSub)
			}
		})
	}
}

func TestPickErrorSummaryLinePrefersPanicOverStackFrame(t *testing.T) {
	lines := []string{
		"Server will close when stdin is closed...",
		"panic: runtime error: invalid memory address or nil pointer dereference",
		"[signal SIGSEGV: segmentation violation]",
		"github.com/studio-b12/gowebdav.(*negoAuth).Verify(...)",
		"golang.org/x/sync@v0.21.0/errgroup/errgroup.go:78 +0x98",
	}
	got := pickErrorSummaryLine(lines)
	want := "panic: runtime error: invalid memory address or nil pointer dereference"
	if got != want {
		t.Fatalf("pickErrorSummaryLine = %q, want %q", got, want)
	}
}
