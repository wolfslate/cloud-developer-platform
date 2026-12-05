// Package node is the local node: an unprivileged runtime that stands in for
// a cluster (plan KTD1-KTD5). It pulls service images by digest, runs them
// as child processes in two slots per service, gates traffic on readiness,
// and records every release before it moves traffic.
package node

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"ch.local/cloud-developer-platform/internal/contracts"
	"ch.local/cloud-developer-platform/internal/safejson"
)

// Release is one release of a service: the contract's release record plus
// what the node needs to run it again (the manifest as deployed, the slot,
// the login role). It never holds a secret value.
type Release struct {
	contracts.ReleaseRecord
	Manifest *contracts.Manifest `json:"manifest"`
	Slot     string              `json:"slot,omitempty"`
	ExitCode *int                `json:"exitCode,omitempty"`
	DBUser   string              `json:"dbUser,omitempty"`
	RunID    string              `json:"runId,omitempty"` // the run whose operation created it
}

func (r *Release) setPhase(phase, at string) {
	r.Phase = phase
	if r.Timestamps == nil {
		r.Timestamps = map[string]string{}
	}
	r.Timestamps[phase] = at
}

// copyContent gives r the content of src: what runs and with which
// configuration (rollback and rotation reuse it).
func (r *Release) copyContent(src *Release) {
	r.Manifest, r.ManifestHash, r.ImageDigest = src.Manifest, src.ManifestHash, src.ImageDigest
	r.RenderedHash, r.ConfigRevision = src.RenderedHash, src.ConfigRevision
}

func (r *Release) reachedServing() bool { return r.Timestamps[contracts.PhaseServing] != "" }

// content identifies what a release runs (KTD4): digest and configuration.
func (r *Release) content() string { return r.ImageDigest + "|" + r.ConfigRevision }

// Operation is one asynchronous lifecycle call (KTD3).
type Operation struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Service   string `json:"service"`
	State     string `json:"state"`
	ReleaseID string `json:"releaseId,omitempty"`
	ErrorCode string `json:"errorCode,omitempty"`
	Error     string `json:"error,omitempty"`
	RunID     string `json:"runId,omitempty"`
	Started   string `json:"started"`
	Finished  string `json:"finished,omitempty"`
}

// Operation states.
const (
	OpRunning   = "running"
	OpSucceeded = "succeeded"
	OpFailed    = "failed"
)

// Service is everything the node knows about one service.
type Service struct {
	ID       string        `json:"id"`
	Next     int           `json:"next"`
	Serving  string        `json:"serving,omitempty"`
	Releases []*Release    `json:"releases"`
	Op       *Operation    `json:"op,omitempty"`
	Destroy  *DestroyState `json:"destroy,omitempty"`
	// Images are the images platform build recorded for this service: the
	// only registry manifests a destroy may delete (ID47).
	Images []string `json:"images,omitempty"`
}

func (s *Service) release(id string) *Release {
	for _, r := range s.Releases {
		if r.ReleaseID == id {
			return r
		}
	}
	return nil
}

func (s *Service) serving() *Release { return s.release(s.Serving) }

// Store keeps one JSON file per service. Every write is atomic: a temp file
// in the same directory, fsync, rename, fsync of the directory (KTD2).
type Store struct {
	dir string
	mu  sync.Mutex
}

// NewStore keeps state under dir.
func NewStore(dir string) *Store { return &Store{dir: dir} }

var serviceIDPattern = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`)

func (s *Store) path(id string) (string, error) {
	if !serviceIDPattern.MatchString(id) {
		return "", fmt.Errorf("invalid service ID")
	}
	return filepath.Join(s.dir, "services", id+".json"), nil
}

// Load returns the service, or nil when the node has never seen it.
func (s *Store) Load(id string) (*Service, error) {
	p, err := s.path(id)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var svc Service
	if err := safejson.DecodeLoose(b, &svc); err != nil {
		return nil, fmt.Errorf("state of %s: %w", id, err)
	}
	return &svc, nil
}

// Save writes the service atomically.
func (s *Store) Save(svc *Service) error {
	p, err := s.path(svc.ID)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(svc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(p, append(b, '\n'))
}

// Remove deletes a service's state file after a completed destroy.
func (s *Store) Remove(id string) error {
	p, err := s.path(id)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return syncDir(filepath.Dir(p))
}

// List returns the IDs of every service with state.
func (s *Store) List() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, "services"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".json"); ok && serviceIDPattern.MatchString(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// NextOpID returns a new operation ID, unique across restarts.
func (s *Store) NextOpID() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := filepath.Join(s.dir, "op-seq")
	n := 0
	if b, err := os.ReadFile(p); err == nil {
		n, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	n++
	if err := writeAtomic(p, []byte(strconv.Itoa(n)+"\n")); err != nil {
		return "", err
	}
	return fmt.Sprintf("op-%d", n), nil
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func writeJSONFile(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(b, '\n'))
}

func readJSONFile(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return safejson.DecodeLoose(b, v)
}
