package node

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"sync"
	"time"
)

// Lease makes one drill or end-to-end run exclusive on the node (KTD5). The
// holder heartbeats every 15 s; after 60 s without one, another run may take
// it over, and the takeover is logged.
type Lease struct {
	RunID     string `json:"runId"`
	Owner     string `json:"owner"`
	Acquired  string `json:"acquired"`
	Heartbeat string `json:"heartbeat"`
}

// HeldError is returned while another run holds the lease.
type HeldError struct{ Holder Lease }

func (e *HeldError) Error() string {
	return fmt.Sprintf("run %s (%s) holds the lease", e.Holder.RunID, e.Holder.Owner)
}

// Leases stores the node's single lease.
type Leases struct {
	path string
	ttl  time.Duration
	now  func() time.Time
	mu   sync.Mutex
}

// NewLeases keeps the lease under stateDir.
func NewLeases(stateDir string, ttl time.Duration) *Leases {
	return &Leases{path: filepath.Join(stateDir, "lease.json"), ttl: ttl, now: time.Now}
}

func (l *Leases) current() (*Lease, error) {
	var lease Lease
	err := readJSONFile(l.path, &lease)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && lease.RunID == "") {
		return nil, nil
	}
	return &lease, err
}

func (l *Leases) fresh(lease *Lease) bool {
	t, err := time.Parse(time.RFC3339Nano, lease.Heartbeat)
	return err == nil && l.now().Sub(t) < l.ttl
}

// Acquire takes the lease for runID. It refuses while another run holds a
// fresh lease and takes over a stale one. Acquiring a lease runID already
// holds refreshes it.
func (l *Leases) Acquire(runID, owner string) (*Lease, error) {
	if runID == "" {
		return nil, errors.New("a run ID is required")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, err := l.current()
	if err != nil {
		return nil, err
	}
	if cur != nil && cur.RunID != runID {
		if l.fresh(cur) {
			return nil, &HeldError{Holder: *cur}
		}
		slog.Warn("took over a stale run lease", "previous_run", cur.RunID, "previous_owner", cur.Owner, "last_heartbeat", cur.Heartbeat, "run", runID)
	}
	now := l.now().UTC().Format(time.RFC3339Nano)
	lease := &Lease{RunID: runID, Owner: owner, Acquired: now, Heartbeat: now}
	if cur != nil && cur.RunID == runID {
		lease.Acquired = cur.Acquired
	}
	return lease, writeJSONFile(l.path, lease)
}

// Heartbeat refreshes the holder's lease.
func (l *Leases) Heartbeat(runID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, err := l.current()
	if err != nil {
		return err
	}
	if cur == nil || cur.RunID != runID {
		return fmt.Errorf("run %s does not hold the lease", runID)
	}
	cur.Heartbeat = l.now().UTC().Format(time.RFC3339Nano)
	return writeJSONFile(l.path, cur)
}

// Release gives the lease up.
func (l *Leases) Release(runID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, err := l.current()
	if err != nil || cur == nil {
		return err
	}
	if cur.RunID != runID {
		return fmt.Errorf("run %s does not hold the lease", runID)
	}
	return writeJSONFile(l.path, Lease{})
}

// Check refuses a mutating call that does not carry the holder's run ID
// while a fresh lease is held.
func (l *Leases) Check(runID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, err := l.current()
	if err != nil || cur == nil || !l.fresh(cur) || cur.RunID == runID {
		return err
	}
	return &HeldError{Holder: *cur}
}

// Current returns the lease if it is held and fresh, or nil.
func (l *Leases) Current() *Lease {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, err := l.current()
	if err != nil || cur == nil || !l.fresh(cur) {
		return nil
	}
	return cur
}
