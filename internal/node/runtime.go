package node

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"ch.local/cloud-developer-platform/internal/contracts"
)

// Config is the real runtime's configuration.
type Config struct {
	StateDir string
	// Services lists the services the node can run, in order; a service's
	// position fixes its slot ports.
	Services []string
	SlotBase int
	Limits   ExtractLimits
}

// RealRuntime runs releases as child processes of the node.
type RealRuntime struct {
	cfg     Config
	secrets *Secrets
	proxies map[string]*Proxy

	mu    sync.Mutex
	procs map[string]*Process

	// OnExit, when set, is called when a release process exits without
	// having been stopped.
	OnExit func(rel *Release)
}

// NewRealRuntime returns the runtime and one proxy per configured service.
func NewRealRuntime(cfg Config, secrets *Secrets) *RealRuntime {
	rt := &RealRuntime{cfg: cfg, secrets: secrets, proxies: map[string]*Proxy{}, procs: map[string]*Process{}}
	for _, s := range cfg.Services {
		rt.proxies[s] = NewProxy()
	}
	return rt
}

// Proxy returns the proxy of a configured service, or nil.
func (rt *RealRuntime) Proxy(service string) *Proxy { return rt.proxies[service] }

// slotPorts returns the loopback main and admin ports of a service's slot.
func (rt *RealRuntime) slotPorts(service, slot string) (int, int, error) {
	for i, s := range rt.cfg.Services {
		if s == service {
			base := rt.cfg.SlotBase + i*10
			if slot == "b" {
				base += 2
			}
			return base, base + 1, nil
		}
	}
	return 0, 0, fmt.Errorf("service %s has no proxy port on this node", service)
}

func (rt *RealRuntime) releaseDir(rel *Release) string {
	_, n, _ := strings.Cut(rel.ReleaseID, "/")
	return filepath.Join(rt.cfg.StateDir, "releases", rel.ServiceID, n)
}

const releaseMarker = ".node-release"

// SecretVersions implements Runtime.
func (rt *RealRuntime) SecretVersions(_ context.Context, names []string) (map[string]int, error) {
	return rt.secrets.Versions(names)
}

type entrypoint struct {
	Path string   `json:"path"`
	Args []string `json:"args"`
}

// Pull implements Runtime: a fresh release directory, marked as created by
// the node, holding the extracted image under root/.
func (rt *RealRuntime) Pull(ctx context.Context, rel *Release) error {
	if _, _, err := rt.slotPorts(rel.ServiceID, rel.Slot); err != nil {
		return err
	}
	dir := rt.releaseDir(rel)
	if err := os.MkdirAll(filepath.Dir(dir), 0o750); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o750); err != nil {
		return err
	}
	marker, err := os.OpenFile(filepath.Join(dir, releaseMarker), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	_, err = marker.WriteString(rel.ReleaseID)
	if cerr := marker.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	root := filepath.Join(dir, "root")
	if err := os.Mkdir(root, 0o750); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	img, err := PullAndExtract(ctx, rel.Manifest.Image, root, rt.cfg.Limits)
	if err != nil {
		return err
	}
	return writeJSONFile(filepath.Join(dir, "entrypoint.json"), entrypoint{Path: img.Entrypoint, Args: img.Args})
}

func usesDatabase(m *contracts.Manifest) bool {
	for _, ref := range m.SecretRefs {
		if pairOf(strings.TrimPrefix(ref, "secret://")) {
			return true
		}
	}
	return false
}

func (rt *RealRuntime) baseEnv(rel *Release) []string {
	var env []string
	keys := make([]string, 0, len(rel.Manifest.Env))
	for k := range rel.Manifest.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		env = append(env, k+"="+rel.Manifest.Env[k])
	}
	// Declared resources are not enforced on the local node; the Go
	// runtime is told about them so the process behaves as if they were.
	if b, ok := rel.Manifest.Resources.Limits.Memory.Bytes(); ok {
		env = append(env, "GOMEMLIMIT="+strconv.FormatInt(b, 10))
	}
	if m, ok := rel.Manifest.Resources.Limits.CPU.MilliCPU(); ok {
		env = append(env, "GOMAXPROCS="+strconv.FormatInt(max(1, (m+999)/1000), 10))
	}
	return env
}

// Start implements Runtime: database setup, migrate with the owner
// credential (in a directory outside the release root, removed after), then
// the release process in its slot with only its own credential.
func (rt *RealRuntime) Start(ctx context.Context, rel *Release) error {
	dir := rt.releaseDir(rel)
	var ep entrypoint
	if err := readJSONFile(filepath.Join(dir, "entrypoint.json"), &ep); err != nil {
		return err
	}
	root := filepath.Join(dir, "root")
	bin := filepath.Join(root, ep.Path)
	main, admin, err := rt.slotPorts(rel.ServiceID, rel.Slot)
	if err != nil {
		return err
	}
	logPath := filepath.Join(dir, "process.log")
	if usesDatabase(rel.Manifest) {
		if err := rt.secrets.EnsureDatabase(ctx, rel.ServiceID); err != nil {
			return fmt.Errorf("database setup: %w", err)
		}
		if err := rt.migrate(ctx, rel, bin, root, logPath); err != nil {
			return err
		}
		if err := rt.secrets.RestrictMigrations(ctx, rel.ServiceID); err != nil {
			return fmt.Errorf("restricting the migrations table: %w", err)
		}
	}
	secretEnv, err := rt.secrets.Materialize(rel.ServiceID, rel.Manifest.SecretRefs, filepath.Join(dir, "secrets"), rel.DBUser)
	if err != nil {
		return err
	}
	env := append(rt.baseEnv(rel), secretEnv...)
	env = append(env, fmt.Sprintf("LISTEN_ADDR=127.0.0.1:%d", main), fmt.Sprintf("ADMIN_ADDR=127.0.0.1:%d", admin))
	p, err := StartProcess(ProcSpec{Path: bin, Args: ep.Args, Dir: root, Env: env, Log: logPath})
	if err != nil {
		return err
	}
	rt.mu.Lock()
	rt.procs[rel.ReleaseID] = p
	rt.mu.Unlock()
	go rt.watch(rel, p)
	return nil
}

// watch notices a release process that exits without being stopped: it
// closes the proxy if that process was serving it and tells the engine.
func (rt *RealRuntime) watch(rel *Release, p *Process) {
	<-p.Exited()
	rt.mu.Lock()
	own := rt.procs[rel.ReleaseID] == p
	if own {
		delete(rt.procs, rel.ReleaseID)
	}
	rt.mu.Unlock()
	if !own {
		return // Stop removed it first: an intended stop
	}
	if main, _, err := rt.slotPorts(rel.ServiceID, rel.Slot); err == nil {
		if px := rt.proxies[rel.ServiceID]; px != nil && px.Target() != nil && px.Target().Host == fmt.Sprintf("127.0.0.1:%d", main) {
			px.Set(nil)
		}
	}
	if rt.OnExit != nil {
		rt.OnExit(rel)
	}
}

// Alive implements Runtime.
func (rt *RealRuntime) Alive(rel *Release) bool {
	p := rt.proc(rel.ReleaseID)
	if p == nil {
		return false
	}
	select {
	case <-p.Exited():
		return false
	default:
		return true
	}
}

func (rt *RealRuntime) migrate(ctx context.Context, rel *Release, bin, root, logPath string) error {
	ownerFile, cleanup, err := rt.secrets.OwnerFile(rel.ServiceID, filepath.Join(rt.cfg.StateDir, "tmp"))
	if err != nil {
		return err
	}
	defer cleanup()
	owner := rt.secrets.Owner(rel.ServiceID)
	env := append(append(rt.baseEnv(rel), "DATABASE_USER="+owner, "DATABASE_PASSWORD_FILE="+ownerFile), rt.secrets.Endpoint(rel.ServiceID)...)
	p, err := StartProcess(ProcSpec{Path: bin, Args: []string{"migrate"}, Dir: root, Env: env, Log: logPath})
	if err != nil {
		return err
	}
	select {
	case <-p.Exited():
	case <-time.After(time.Minute):
		p.Stop(0, 5*time.Second)
	case <-ctx.Done():
		p.Stop(0, 5*time.Second)
	}
	if code := p.ExitCode(); code != 0 {
		return &ExitError{Code: code}
	}
	return nil
}

func (rt *RealRuntime) proc(id string) *Process {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.procs[id]
}

// Probe implements Runtime: GET the readiness path every 250 ms until it
// answers 200, the process exits, or the timeout passes.
func (rt *RealRuntime) Probe(ctx context.Context, rel *Release, timeout time.Duration) error {
	p := rt.proc(rel.ReleaseID)
	if p == nil {
		return errors.New("release is not running")
	}
	main, _, err := rt.slotPorts(rel.ServiceID, rel.Slot)
	if err != nil {
		return err
	}
	target := fmt.Sprintf("http://127.0.0.1:%d%s", main, rel.Manifest.ReadinessPath)
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	deadline := time.After(timeout)
	last := "no answer"
	for {
		select {
		case <-p.Exited():
			return &ExitError{Code: p.ExitCode()}
		case <-deadline:
			return fmt.Errorf("readiness did not pass within %s (last: %s)", timeout, last)
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if resp, err := client.Get(target); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			last = resp.Status
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// Switch implements Runtime.
func (rt *RealRuntime) Switch(service string, rel *Release) {
	main, _, err := rt.slotPorts(service, rel.Slot)
	if err != nil {
		return
	}
	u, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", main))
	if p := rt.proxies[service]; p != nil {
		p.Set(u)
	}
}

// Stop implements Runtime and removes the release's secret files.
func (rt *RealRuntime) Stop(_ context.Context, rel *Release, drain bool) error {
	rt.mu.Lock()
	p := rt.procs[rel.ReleaseID]
	delete(rt.procs, rel.ReleaseID)
	rt.mu.Unlock()
	if p != nil {
		d := time.Duration(0)
		if drain {
			d = 5 * time.Second
		}
		p.Stop(d, 10*time.Second)
	}
	return os.RemoveAll(filepath.Join(rt.releaseDir(rel), "secrets"))
}

// Destroy implements Runtime. Each kind removes only what the node can show
// it created; anything else is an error, never a silent skip.
func (rt *RealRuntime) Destroy(ctx context.Context, svc *Service, step *DestroyStep) error {
	switch step.Kind {
	case "process":
		slot := step.Name[strings.LastIndex(step.Name, "/")+1:]
		if p := rt.proxies[svc.ID]; p != nil {
			p.Set(nil)
		}
		// The serving release drains like any other stop, so requests in
		// flight finish before the process goes.
		for _, r := range svc.Releases {
			if r.Slot == slot {
				if err := rt.Stop(ctx, r, r.ReleaseID == svc.Serving); err != nil {
					return err
				}
			}
		}
		return nil
	case "rootfs":
		rel := svc.release(step.Name)
		if rel == nil {
			return fmt.Errorf("no release %s in the record", step.Name)
		}
		return removeMarkedDir(rt.releaseDir(rel), rel.ReleaseID)
	case "registry-manifest":
		return DeleteManifest(ctx, step.Name)
	case "database":
		kept, err := rt.secrets.DropDatabase(ctx, svc.ID)
		return databaseStep(step, kept, err)
	}
	return fmt.Errorf("unknown destroy step %s", step.Kind)
}

// removeMarkedDir removes dir only if it holds the node's marker naming
// owner. A missing directory counts as removed.
func removeMarkedDir(dir, owner string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory; not removing it", dir)
	}
	f, err := os.OpenFile(filepath.Join(dir, releaseMarker), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return fmt.Errorf("%s has no node marker; not removing it: %w", dir, err)
	}
	b := make([]byte, 256)
	n, _ := f.Read(b)
	f.Close()
	if string(b[:n]) != owner {
		return fmt.Errorf("%s is marked for another release; not removing it", dir)
	}
	return os.RemoveAll(dir)
}

// databaseStep records the database step's outcome. Objects the node did
// not create are retained. A server that cannot be reached (postgres down,
// or restore-db already removed) does not hold the destroy: the step is
// retained with the reason, and the node keeps its record of what it
// created there, so a later setup or destroy on that server finds it.
func databaseStep(step *DestroyStep, kept []string, err error) error {
	switch {
	case errors.Is(err, ErrServerUnreachable):
		step.State, step.Detail = StepKept, "the database server could not be reached; the node keeps its record of what it created there (destroy again once it is up)"
		return nil
	case err != nil:
		return err
	case len(kept) > 0:
		step.State, step.Detail = StepKept, "the node did not create "+strings.Join(kept, ", ")+"; left in place"
	}
	return nil
}

// Alias implements Rotator.
func (rt *RealRuntime) Alias(service string) bool { return rt.secrets.Alias(service) }

// PrepareDatabase implements DatabasePreparer.
func (rt *RealRuntime) PrepareDatabase(ctx context.Context, service string) error {
	return rt.secrets.EnsureDatabase(ctx, service)
}

// AdminCall sends a request to the admin listener of rel's slot and returns
// the status and body (at most 64 KiB). Only the node reaches that listener.
func (rt *RealRuntime) AdminCall(ctx context.Context, rel *Release, method, path string, body []byte) (int, []byte, error) {
	_, admin, err := rt.slotPorts(rel.ServiceID, rel.Slot)
	if err != nil {
		return 0, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, fmt.Sprintf("http://127.0.0.1:%d%s", admin, path), bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, b, err
}

// Rotation implements Rotator.
func (rt *RealRuntime) BeginRotation(ctx context.Context, service string) (string, error) {
	return rt.secrets.BeginRotation(ctx, service)
}

// FinishRotation implements Rotator.
func (rt *RealRuntime) FinishRotation(ctx context.Context, service, member string, ok bool) error {
	return rt.secrets.FinishRotation(ctx, service, member, ok)
}

// StopAll stops every release process without draining; the node is
// shutting down and reconcile relaunches serving releases on the next boot.
func (rt *RealRuntime) StopAll() {
	rt.mu.Lock()
	procs := rt.procs
	rt.procs = map[string]*Process{}
	rt.mu.Unlock()
	for _, p := range procs {
		p.Stop(0, 5*time.Second)
	}
}
