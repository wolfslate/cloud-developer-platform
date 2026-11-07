package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Outcome classes (KTD11). Every class but invalid is a valid attempt and
// counts toward the SLI; a valid attempt that is not ok is a failure.
const (
	OutcomeOK        = "ok"
	OutcomeHTTPError = "http_error"
	OutcomeTimeout   = "timeout"
	OutcomeConnError = "conn_error"
	OutcomeInvalid   = "invalid"
)

// Outcomes lists every class, in the order metrics are initialised.
var Outcomes = []string{OutcomeOK, OutcomeHTTPError, OutcomeTimeout, OutcomeConnError, OutcomeInvalid}

// Valid reports whether an outcome counts toward the SLI.
func Valid(outcome string) bool { return outcome != OutcomeInvalid }

// Attempt is one request, one JSONL line.
type Attempt struct {
	Type      string `json:"type"` // "attempt"
	RunID     string `json:"run_id"`
	Seq       int64  `json:"seq"` // valid attempts: 1, 2, ...; invalid ones: their own sequence
	Op        string `json:"op"`  // create, read, invalid
	Key       string `json:"key,omitempty"`
	StartTS   string `json:"start_ts"`
	EndTS     string `json:"end_ts"`
	Status    int    `json:"status"` // HTTP status; 0 when there was none
	Outcome   string `json:"outcome"`
	LatencyMS int64  `json:"latency_ms"`
	RecordID  int64  `json:"record_id,omitempty"`
	Detail    string `json:"detail,omitempty"` // a fixed reason code, never response text
}

// Event marks a run's start, pause, resume, phase or stop.
type Event struct {
	Type  string `json:"type"` // "event"
	RunID string `json:"run_id"`
	Event string `json:"event"`
	TS    string `json:"ts"`
	Phase string `json:"phase,omitempty"`
	Seq   int64  `json:"seq"` // the last valid sequence number started
}

// Stamp formats a time as RFC 3339 UTC with milliseconds.
func Stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// AttemptLog appends one JSON object per line to runs/<run-id>/attempts.jsonl.
// Lines are written whole under a lock, so concurrent attempts never
// interleave.
type AttemptLog struct {
	mu   sync.Mutex
	f    *os.File
	path string
}

// OpenAttemptLog creates the run's directory and file; it refuses an
// existing run directory, so two runs never share a file.
func OpenAttemptLog(runsDir, runID string) (*AttemptLog, error) {
	dir := filepath.Join(runsDir, runID)
	if err := os.Mkdir(dir, 0o750); err != nil {
		return nil, fmt.Errorf("run directory: %w", err)
	}
	path := filepath.Join(dir, "attempts.jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return nil, err
	}
	return &AttemptLog{f: f, path: path}, nil
}

// Write appends v as one line.
func (l *AttemptLog) Write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, err = l.f.Write(append(b, '\n'))
	return err
}

// Close syncs and closes the file.
func (l *AttemptLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.f.Sync(); err != nil {
		_ = l.f.Close()
		return err
	}
	return l.f.Close()
}

// Path is the file's path.
func (l *AttemptLog) Path() string { return l.path }
