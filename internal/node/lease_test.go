package node

import (
	"errors"
	"testing"
	"time"
)

func TestLease(t *testing.T) {
	l := NewLeases(t.TempDir(), 60*time.Second)
	now := time.Date(2026, 10, 12, 10, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }

	if _, err := l.Acquire("run-1", "demo"); err != nil {
		t.Fatal(err)
	}
	_, err := l.Acquire("run-2", "drill")
	var held *HeldError
	if !errors.As(err, &held) || held.Holder.RunID != "run-1" {
		t.Fatalf("second acquire: %v, want HeldError naming run-1", err)
	}
	if err := l.Check(""); !errors.As(err, &held) {
		t.Fatalf("a deploy without the run ID: %v", err)
	}
	if err := l.Check("run-1"); err != nil {
		t.Fatalf("the holder's deploy: %v", err)
	}

	now = now.Add(59 * time.Second)
	if err := l.Heartbeat("run-1"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(59 * time.Second)
	if _, err := l.Acquire("run-2", "drill"); !errors.As(err, &held) {
		t.Fatalf("acquire 59 s after a heartbeat: %v", err)
	}

	now = now.Add(2 * time.Second) // 61 s since the last heartbeat
	lease, err := l.Acquire("run-2", "drill")
	if err != nil || lease.RunID != "run-2" {
		t.Fatalf("takeover of a stale lease: %+v %v", lease, err)
	}
	if err := l.Heartbeat("run-1"); err == nil {
		t.Fatal("the old holder can still heartbeat")
	}
	if err := l.Release("run-2"); err != nil {
		t.Fatal(err)
	}
	if l.Current() != nil || l.Check("") != nil {
		t.Fatal("lease still held after release")
	}
}
