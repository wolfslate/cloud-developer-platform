package restore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"go.yaml.in/yaml/v3"

	"ch.local/cloud-developer-platform/internal/contracts"
	"ch.local/cloud-developer-platform/internal/drill"
	"ch.local/cloud-developer-platform/internal/report"
	"ch.local/cloud-developer-platform/internal/safejson"
)

// Config is drills/restore/config.yaml.
type Config struct {
	Service             string `yaml:"service"`
	RestoreService      string `yaml:"restoreService"`
	RTOSeconds          int    `yaml:"rtoSeconds"`
	RPOSeconds          int    `yaml:"rpoSeconds"`
	FailureDelaySeconds int    `yaml:"failureDelaySeconds"`
	DrainTimeoutSeconds int    `yaml:"drainTimeoutSeconds"`
	WarmupSeconds       int    `yaml:"warmupSeconds"`
	BackupDir           string `yaml:"backupDir"`
	RestoreURL          string `yaml:"restoreUrl"`
}

// LoadConfig reads the declared configuration strictly.
func LoadConfig(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if c.Service != "records" || c.RestoreService != "records-restore" || c.RTOSeconds <= 0 || c.RPOSeconds <= 0 ||
		c.FailureDelaySeconds <= 0 || c.DrainTimeoutSeconds <= 0 || c.WarmupSeconds <= 0 || !filepath.IsAbs(c.BackupDir) || c.RestoreURL == "" {
		return c, fmt.Errorf("%s: every value must be set (service records, restoreService records-restore, an absolute backupDir)", path)
	}
	return c, nil
}

// Report converts the declared configuration for the report builder.
func (c Config) Report() report.RestoreConfig {
	s := func(n int) time.Duration { return time.Duration(n) * time.Second }
	return report.RestoreConfig{RTO: s(c.RTOSeconds), RPO: s(c.RPOSeconds), FailureDelay: s(c.FailureDelaySeconds), DrainTimeout: s(c.DrainTimeoutSeconds)}
}

// Timeline holds the raw readings the report is built from, besides the
// JSONL.
type Timeline struct {
	RunID             string                   `json:"runId"`
	Config            Config                   `json:"config"`
	RestorePoint      time.Time                `json:"restorePoint"`
	MaxAcknowledgedID int64                    `json:"maxAcknowledgedId"`
	FailureTS         time.Time                `json:"failureTs"`
	Steps             map[string]time.Time     `json:"steps"`
	VerifiedTS        time.Time                `json:"verifiedTs"`
	Checks            []report.Check           `json:"checks"`
	Negatives         []report.Check           `json:"negatives"`
	Retained          []string                 `json:"retained"`
	Source            Summary                  `json:"source"`
	Target            Summary                  `json:"target"`
	Manifest          contracts.BackupManifest `json:"manifest"`
	PromStartBefore   float64                  `json:"promStartBefore"`
	PromStartAfter    float64                  `json:"promStartAfter"`
	CountsBefore      map[string]float64       `json:"countsBefore"`
	CountsAfter       map[string]float64       `json:"countsAfter"`
	Meta              map[string]string        `json:"meta"`
}

// Drain waits until inflight reports 0, polling every `every`; it fails when
// writes stay in flight for longer than timeout (KTD14 step 2).
func Drain(ctx context.Context, inflight func() (int64, error), timeout, every time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		n, err := inflight()
		if err == nil && n == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("in-flight writes unknown after %s: %w", timeout, err)
			}
			return fmt.Errorf("%d writes still in flight after %s", n, timeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(every):
		}
	}
}

type creds struct {
	pgpass string // a PGPASSFILE for pg_dump and pg_restore
	opsPW  string
	rdbPW  string
}

func loadCreds(dir string) (*creds, error) {
	read := func(name string) (string, error) {
		b, err := os.ReadFile(filepath.Join("/secrets/ops", name))
		return strings.TrimRight(string(b), "\r\n"), err
	}
	ops, err := read("platform-ops")
	if err != nil {
		return nil, err
	}
	rdb, err := read("restore-db-superuser")
	if err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, "pgpass-*")
	if err != nil {
		return nil, err
	}
	_, err = fmt.Fprintf(f, "postgres:5432:records:platform_ops:%s\nrestore-db:5432:*:postgres:%s\n", ops, rdb)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o600)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return nil, err
	}
	return &creds{pgpass: f.Name(), opsPW: ops, rdbPW: rdb}, nil
}

func (c *creds) source(ctx context.Context) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig("host=postgres user=platform_ops dbname=records sslmode=disable connect_timeout=5")
	if err != nil {
		return nil, err
	}
	cfg.Password = c.opsPW
	return pgx.ConnectConfig(ctx, cfg)
}

func (c *creds) target(ctx context.Context, db string) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig("host=restore-db user=postgres sslmode=disable connect_timeout=5 dbname=" + db)
	if err != nil {
		return nil, err
	}
	cfg.Password = c.rdbPW
	return pgx.ConnectConfig(ctx, cfg)
}

// pgTool runs pg_dump or pg_restore as a recorded step, with PGPASSFILE and
// nothing secret on its command line.
func (c *creds) pgTool(e *drill.Env, name string, args ...string) (int, string) {
	return e.StepEnv(name, []string{"PGPASSFILE=" + c.pgpass}, args...)
}

// Run is the drill. It returns an error unless the report's outcome is PASS.
func Run(ctx context.Context, e *drill.Env, cfg Config) (err error) {
	tl := Timeline{RunID: e.RunID, Config: cfg, Steps: map[string]time.Time{}}
	svc, rsvc := cfg.Service, cfg.RestoreService
	session, err := e.Begin(svc, rsvc)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := session.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()
	defer func() {
		if derr := e.DestroyIfKnown(svc, "-"+svc); derr != nil && err == nil {
			err = derr
		}
	}()
	created := filepath.Join(e.Root, "services", svc)
	tmp, err := os.MkdirTemp("", "restore-drill-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	cr, err := loadCreds(tmp)
	if err != nil {
		return err
	}
	backupDir := filepath.Join(cfg.BackupDir, e.RunID)
	if err := os.MkdirAll(filepath.Join(backupDir, "negative"), 0o750); err != nil {
		return err
	}
	for _, step := range [][]string{
		{"build", "platform", "build", svc},
		{"deploy", "platform", "deploy", "services/" + svc + "/service.yaml"},
	} {
		if _, err := e.MustStep(0, step[0], step[1:]...); err != nil {
			return err
		}
	}
	if tl.PromStartBefore, err = e.PromStart(); err != nil {
		return err
	}
	if tl.CountsBefore, err = e.LoadCounters(); err != nil {
		return err
	}
	if err := e.StartLoad(); err != nil {
		return err
	}
	stopped := false
	defer func() {
		if !stopped {
			_, _ = e.LoadCall("stop")
		}
	}()
	if err := e.LoadPhase("warmup"); err != nil {
		return err
	}
	if err := drill.Sleep(ctx, time.Duration(cfg.WarmupSeconds)*time.Second); err != nil {
		return err
	}

	// 1. Negative cases first, outside the RTO clock, on a backup of their own.
	if err := e.LoadPhase("negative-cases"); err != nil {
		return err
	}
	negDump := filepath.Join(backupDir, "negative", "records.dump")
	if code, _ := cr.pgTool(e, "negative-pg-dump", "pg_dump", "-Fc", "-h", "postgres", "-U", "platform_ops", "-d", "records", "-f", negDump); code != 0 {
		return e.Fail("pg_dump for the negative cases exited %d", code)
	}
	negManifest, err := manifestFor(ctx, cr, negDump, e.RunID+"-negative")
	if err != nil {
		return err
	}
	tl.Negatives, err = negatives(ctx, e, cr, negDump, negManifest, filepath.Join(backupDir, "negative"))
	if err != nil {
		return err
	}

	// 2. Quiet the writes: pause the client, close the gate, drain.
	if err := e.LoadPhase("drain"); err != nil {
		return err
	}
	if _, err := e.LoadCall("pause"); err != nil {
		return err
	}
	if err := e.Node(http.MethodPost, "/v1/services/"+svc+"/write-gate", map[string]bool{"open": false}, nil); err != nil {
		return e.Fail("closing the write gate: %v", err)
	}
	gateOpen := false
	defer func() {
		if !gateOpen {
			_ = e.Node(http.MethodPost, "/v1/services/"+svc+"/write-gate", map[string]bool{"open": true}, nil)
		}
	}()
	inflight := func() (int64, error) {
		var v struct {
			Inflight int64 `json:"inflight"`
		}
		err := e.Node(http.MethodGet, "/v1/services/"+svc+"/inflight", nil, &v)
		return v.Inflight, err
	}
	if err := Drain(ctx, inflight, time.Duration(cfg.DrainTimeoutSeconds)*time.Second, 200*time.Millisecond); err != nil {
		return e.Fail("drain: %v; aborting before the backup", err)
	}

	// 3. The boundary, then 4. the backup.
	tl.RestorePoint = time.Now().UTC()
	src, err := withConn(ctx, cr.source, Summarise)
	if err != nil {
		return e.Fail("source summary: %v", err)
	}
	tl.Source, tl.MaxAcknowledgedID = src, src.MaxID
	e.Logf("boundary: %d records, %d receipts, max ID %d, %s", src.Records, src.Receipts, src.MaxID, src.Checksum)
	dump := filepath.Join(backupDir, "records.dump")
	if code, _ := cr.pgTool(e, "pg-dump", "pg_dump", "-Fc", "-h", "postgres", "-U", "platform_ops", "-d", "records", "-f", dump); code != 0 {
		return e.Fail("pg_dump exited %d", code)
	}
	if tl.Manifest, err = manifestFor(ctx, cr, dump, e.RunID); err != nil {
		return err
	}
	tl.Manifest.BackupTimestamp = tl.RestorePoint
	tl.Manifest.MaxAcknowledgedID, tl.Manifest.LogicalChecksum = src.MaxID, src.Checksum
	tl.Manifest.RowCounts = map[string]int64{"records": src.Records, "receipts": src.Receipts}
	mb, _ := json.MarshalIndent(tl.Manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(backupDir, "manifest.json"), append(mb, '\n'), 0o640); err != nil {
		return err
	}
	if err := e.Node(http.MethodPost, "/v1/services/"+svc+"/write-gate", map[string]bool{"open": true}, nil); err != nil {
		return e.Fail("opening the write gate: %v", err)
	}
	gateOpen = true
	if _, err := e.LoadCall("resume"); err != nil {
		return err
	}
	tl.Steps["gate open, load resumed"] = time.Now().UTC()
	if err := e.LoadPhase("after-backup"); err != nil {
		return err
	}

	// 5. The simulated failure, declared after the delay.
	if err := drill.Sleep(ctx, time.Duration(cfg.FailureDelaySeconds)*time.Second); err != nil {
		return err
	}
	tl.FailureTS = time.Now().UTC()
	if err := e.LoadPhase("failure-declared"); err != nil {
		return err
	}
	if _, err := e.LoadCall("pause"); err != nil {
		return err
	}
	e.Logf("failure declared at %s; RTO clock running", drill.Stamp(tl.FailureTS))

	// 6. The timed restore.
	if tl.Steps["restore-db up (host)"], err = e.HostStep(ctx, "restore-db-up"); err != nil {
		return err
	}
	defer func() {
		if _, herr := e.HostStep(context.Background(), "restore-db-remove"); herr != nil && err == nil {
			err = herr
		}
	}()
	if err := VerifyBefore(dump, tl.Manifest); err != nil {
		return e.Fail("the backup failed verification before the restore: %v", err)
	}
	tl.Steps["artifact and schema verified"] = time.Now().UTC()
	var op struct {
		ID string `json:"id"`
	}
	if err := e.Node(http.MethodPost, "/v1/services/"+rsvc+"/database", nil, &op); err != nil {
		return e.Fail("role setup on restore-db: %v", err)
	}
	if res, err := e.AwaitOp(op.ID, 2*time.Minute); err != nil || res["state"] != "succeeded" {
		return e.Fail("role setup on restore-db: %v %v", res, err)
	}
	tl.Steps["roles and empty database on restore-db"] = time.Now().UTC()
	if code, _ := cr.pgTool(e, "pg-restore", "pg_restore", "--exit-on-error", "--single-transaction", "-h", "restore-db", "-U", "postgres", "-d", "records", dump); code != 0 {
		return e.Fail("pg_restore exited %d", code)
	}
	tl.Steps["pg_restore done"] = time.Now().UTC()
	manifest, err := restoreManifest(filepath.Join(created, "service.yaml"), rsvc)
	if err != nil {
		return err
	}
	mpath := filepath.Join(e.Out, rsvc+".yaml")
	if err := os.WriteFile(mpath, manifest, 0o644); err != nil {
		return err
	}
	rel, _ := filepath.Rel(e.Root, mpath)
	// From the deploy on, the restore instance has state on the node: destroy
	// it whatever happens, before restore-db goes.
	defer func() {
		if derr := e.DestroyIfKnown(rsvc, "-"+rsvc); derr != nil && err == nil {
			err = derr
		}
	}()
	if _, err := e.MustStep(0, "deploy-restore", "platform", "deploy", rel); err != nil {
		return err
	}
	tl.Steps[rsvc+" serving"] = time.Now().UTC()

	// 7. Verification (R23).
	dst, err := withConn(ctx, func(ctx context.Context) (*pgx.Conn, error) { return cr.target(ctx, "records") }, Summarise)
	if err != nil {
		return e.Fail("target summary: %v", err)
	}
	tl.Target = dst
	tl.Checks = Compare(src, dst)
	var pair struct {
		ActiveMember string `json:"activeMember"`
	}
	if err := e.Node(http.MethodGet, "/v1/secrets/"+svc+"-db-app", nil, &pair); err != nil {
		return e.Fail("the active member: %v", err)
	}
	tl.Checks = append(tl.Checks, hygieneCheck(ctx, cr, pair.ActiveMember))
	tl.Checks = append(tl.Checks, replayChecks(e, cfg, src)...)
	tl.VerifiedTS = time.Now().UTC()
	tl.Steps["verification ended"] = tl.VerifiedTS

	// After the clock: the restore instance and its server go; the backup
	// stays.
	if err := e.LoadPhase("end"); err != nil {
		return err
	}
	if _, err := e.LoadCall("stop"); err != nil {
		return err
	}
	stopped = true
	if tl.CountsAfter, err = e.WaitIdleCounters(); err != nil {
		return err
	}
	if tl.PromStartAfter, err = e.PromStart(); err != nil {
		return err
	}
	if _, err := e.DownloadAttempts(); err != nil {
		return err
	}
	tl.Retained = []string{
		fmt.Sprintf("%s/records.dump and manifest.json on the backups volume (remove with: make purge-backups)", backupDir),
		fmt.Sprintf("%s/negative/ (the negative cases' artifacts; same removal)", backupDir),
	}
	tl.Meta = e.Conditions(map[string]string{
		"targets":       fmt.Sprintf("RTO %d s, RPO %d s, declared before the run", cfg.RTOSeconds, cfg.RPOSeconds),
		"failure delay": fmt.Sprintf("%d s after the load resumed", cfg.FailureDelaySeconds),
		"drain":         fmt.Sprintf("in-flight writes to 0 within %d s, through the node's write gate", cfg.DrainTimeoutSeconds),
		"backup":        "pg_dump -Fc as platform_ops (ID13 grants only); pg_restore --exit-on-error --single-transaction as restore-db's superuser",
		"artifact":      tl.Manifest.ArtifactChecksum,
		"load":          "open loop, 2 valid attempts per second (KTD11); paused for the drain and from the declared failure",
		"pg_dump":       toolVersion("pg_dump"),
		"pg_restore":    toolVersion("pg_restore"),
	})
	if err := e.WriteJSON("timeline.json", tl); err != nil {
		return err
	}
	r, err := Rebuild(e.Out)
	if err != nil {
		return err
	}
	e.Logf("outcome %s", r.Outcome)
	if r.Outcome != "PASS" {
		return e.Fail("drill outcome %s", r.Outcome)
	}
	return nil
}

func toolVersion(name string) string {
	out, err := exec.Command(name, "--version").Output()
	if err != nil {
		return "unavailable"
	}
	return strings.TrimSpace(string(out))
}

func withConn(ctx context.Context, connect func(context.Context) (*pgx.Conn, error), f func(context.Context, *pgx.Conn) (Summary, error)) (Summary, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	conn, err := connect(ctx)
	if err != nil {
		return Summary{}, err
	}
	defer func() { _ = conn.Close(context.Background()) }()
	return f(ctx, conn)
}

// manifestFor returns a manifest for the artifact: its checksum and the
// source's schema version, counts and logical checksum now.
func manifestFor(ctx context.Context, cr *creds, artifact, id string) (contracts.BackupManifest, error) {
	sum, err := contracts.FileChecksum(artifact)
	if err != nil {
		return contracts.BackupManifest{}, err
	}
	s, err := withConn(ctx, cr.source, Summarise)
	if err != nil {
		return contracts.BackupManifest{}, err
	}
	return contracts.BackupManifest{BackupID: id, Environment: "local", SchemaVersion: s.SchemaVersion, BackupTimestamp: time.Now().UTC(),
		MaxAcknowledgedID: s.MaxID, RowCounts: map[string]int64{"records": s.Records, "receipts": s.Receipts},
		LogicalChecksum: s.Checksum, ArtifactChecksum: sum}, nil
}

// VerifyBefore checks the artifact against its manifest and the schema
// version the deployed binary runs (1).
func VerifyBefore(artifact string, m contracts.BackupManifest) error {
	return contracts.VerifyBackup(artifact, m, binarySchemaVersion)
}

// binarySchemaVersion is the schema version of the record service binary
// the drill deploys (templates/go-records migrations).
const binarySchemaVersion = 1

// negatives runs the three negative cases (KTD14 step 1, R25): a corrupted
// copy and a wrong-schema manifest fail verification, and a restore without
// the role setup fails without a partial load. Each Check passes when the
// case failed as required.
func negatives(ctx context.Context, e *drill.Env, cr *creds, dump string, m contracts.BackupManifest, dir string) ([]report.Check, error) {
	var out []report.Check
	b, err := os.ReadFile(dump)
	if err != nil {
		return nil, err
	}
	corrupt := filepath.Join(dir, "records.corrupted.dump")
	b[len(b)/2] ^= 0x01
	if err := os.WriteFile(corrupt, b, 0o640); err != nil {
		return nil, err
	}
	err = VerifyBefore(corrupt, m)
	out = append(out, report.Check{Name: "corrupted artifact", Pass: errors.Is(err, contracts.ErrArtifactChecksum),
		Detail: fmt.Sprintf("byte %d flipped; verification: %v", len(b)/2, err)})
	wrong := m
	wrong.SchemaVersion = binarySchemaVersion + 1
	err = VerifyBefore(dump, wrong)
	out = append(out, report.Check{Name: "wrong schema version", Pass: errors.Is(err, contracts.ErrSchemaVersion),
		Detail: fmt.Sprintf("manifest names version %d against a version %d target; verification: %v", wrong.SchemaVersion, binarySchemaVersion, err)})
	for _, c := range out {
		e.Logf("negative case %s: failed as required %v (%s)", c.Name, c.Pass, c.Detail)
	}

	// Without the node's role setup, pg_restore must fail and leave nothing.
	if _, err := e.HostStep(ctx, "restore-db-up"); err != nil {
		return nil, err
	}
	noRoles := func() (report.Check, error) {
		c := report.Check{Name: "restore without roles"}
		conn, err := cr.target(ctx, "postgres")
		if err != nil {
			return c, err
		}
		defer func() { _ = conn.Close(context.Background()) }()
		if _, err := conn.Exec(ctx, "CREATE DATABASE noroles TEMPLATE template0"); err != nil {
			return c, err
		}
		code, output := cr.pgTool(e, "negative-pg-restore-without-roles", "pg_restore", "--exit-on-error", "--single-transaction", "-h", "restore-db", "-U", "postgres", "-d", "noroles", dump)
		tc, err := cr.target(ctx, "noroles")
		if err != nil {
			return c, err
		}
		var tables int
		err = tc.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname = 'public'`).Scan(&tables)
		_ = tc.Close(context.Background())
		if err != nil {
			return c, err
		}
		if _, err := conn.Exec(ctx, "DROP DATABASE noroles"); err != nil {
			return c, err
		}
		// The failure must be the missing role, not anything else.
		cause := strings.Contains(output, `role "records_owner" does not exist`)
		c.Pass = code != 0 && tables == 0 && cause
		c.Detail = fmt.Sprintf("pg_restore exited %d; cause role \"records_owner\" does not exist: %v; tables left in public: %d", code, cause, tables)
		return c, nil
	}
	c, err := noRoles()
	if _, herr := e.HostStep(ctx, "restore-db-remove"); herr != nil && err == nil {
		err = herr
	}
	if err != nil {
		return nil, err
	}
	out = append(out, c)
	return out, nil
}

// Hygiene is what the restored server's catalog says (read as its
// superuser): TEMPORARY on the records database, and the role settings.
type Hygiene struct {
	TempA, TempB, TempOps, TempPublic bool
	Settings                          map[string]string // role -> rolconfig, comma-joined
	CanLogin                          map[string]bool   // member role -> rolcanlogin
	Active                            string            // the active member, from the node
}

// Check judges the facts: TEMPORARY for nobody but the owner; the login
// members with lock_timeout 4s and statement_timeout 10s; the owner with
// 10s and 60s (CLAUDE.md, PostgreSQL privilege hygiene). A dump carries no
// database ACLs and a new cluster no role settings, so these hold only if
// the node re-applied them after pg_restore (ID83).
func (h Hygiene) Check() report.Check {
	has := func(role string, want ...string) bool {
		for _, w := range want {
			if !strings.Contains(h.Settings[role], w) {
				return false
			}
		}
		return true
	}
	// Only the active member may log in; the other (the member a rotation
	// retired, or the one never used yet) is NOLOGIN on the restored server.
	logins := h.Active != "" && h.CanLogin[h.Active]
	for _, m := range []string{"records_app_a", "records_app_b"} {
		if m != h.Active && h.CanLogin[m] {
			logins = false
		}
	}
	pass := logins && !h.TempA && !h.TempB && !h.TempOps && !h.TempPublic &&
		has("records_app_a", "lock_timeout=4s", "statement_timeout=10s") && has("records_app_b", "lock_timeout=4s", "statement_timeout=10s") &&
		has("records_owner", "lock_timeout=10s") &&
		(has("records_owner", "statement_timeout=60s") || has("records_owner", "statement_timeout=1min"))
	return report.Check{Name: "privilege hygiene after restore", Pass: pass,
		Detail: fmt.Sprintf("TEMPORARY on records: records_app_a %v, records_app_b %v, platform_ops %v, PUBLIC %v; settings %v; rolcanlogin %v with %s active (catalog read as restore-db's superuser)",
			h.TempA, h.TempB, h.TempOps, h.TempPublic, h.Settings, h.CanLogin, h.Active)}
}

// hygieneCheck reads the facts from the restored server and judges them;
// active is the member the node says is active.
func hygieneCheck(ctx context.Context, cr *creds, active string) report.Check {
	c := report.Check{Name: "privilege hygiene after restore"}
	conn, err := cr.target(ctx, "records")
	if err != nil {
		c.Detail = "connect: " + err.Error()
		return c
	}
	defer func() { _ = conn.Close(context.Background()) }()
	h := Hygiene{Settings: map[string]string{}, CanLogin: map[string]bool{}, Active: active}
	if err := conn.QueryRow(ctx, `SELECT has_database_privilege('records_app_a', 'records', 'TEMPORARY'),
		has_database_privilege('records_app_b', 'records', 'TEMPORARY'),
		has_database_privilege('platform_ops', 'records', 'TEMPORARY'),
		EXISTS (SELECT 1 FROM pg_database d, aclexplode(coalesce(d.datacl, acldefault('d', d.datdba))) a
		        WHERE d.datname = 'records' AND a.grantee = 0 AND a.privilege_type = 'TEMPORARY')`).Scan(&h.TempA, &h.TempB, &h.TempOps, &h.TempPublic); err != nil {
		c.Detail = "TEMPORARY: " + err.Error()
		return c
	}
	rows, err := conn.Query(ctx, `SELECT rolname, coalesce(array_to_string(rolconfig, ','), ''), rolcanlogin FROM pg_roles WHERE rolname IN ('records_app_a', 'records_app_b', 'records_owner') ORDER BY rolname`)
	if err != nil {
		c.Detail = "role settings: " + err.Error()
		return c
	}
	defer rows.Close()
	for rows.Next() {
		var name, cfg string
		var login bool
		if err := rows.Scan(&name, &cfg, &login); err != nil {
			c.Detail = "role settings: " + err.Error()
			return c
		}
		h.Settings[name] = cfg
		if name != "records_owner" {
			h.CanLogin[name] = login
		}
	}
	if err := rows.Err(); err != nil {
		c.Detail = "role settings: " + err.Error()
		return c
	}
	return h.Check()
}

// replayChecks: an acknowledged write replayed with its original key returns
// the original receipt, and a new write gets an ID above the restored ones.
func replayChecks(e *drill.Env, cfg Config, src Summary) []report.Check {
	raw, err := e.DownloadAttempts()
	if err != nil {
		return []report.Check{{Name: "acknowledged-write replay", Detail: "the client's JSONL: " + err.Error()}}
	}
	attempts, _, err := report.ParseJSONL(bytes.NewReader(raw), e.RunID)
	if err != nil {
		return []report.Check{{Name: "acknowledged-write replay", Detail: "the client's JSONL: " + err.Error()}}
	}
	var pick report.Attempt
	for _, a := range attempts {
		if a.Op == "create" && a.Outcome == "ok" && a.RecordID > 0 && a.RecordID <= src.MaxID && a.RecordID > pick.RecordID {
			pick = a
		}
	}
	var out []report.Check
	if pick.RecordID == 0 {
		return []report.Check{{Name: "acknowledged-write replay", Detail: "no acknowledged create before the restore point"}}
	}
	seq := strings.TrimPrefix(pick.Key, e.RunID+"-")
	body := fmt.Sprintf(`{"run":%q,"seq":%s}`, e.RunID, seq)
	status, hdr, resp, err := post(cfg.RestoreURL+"/v1/records", pick.Key, body)
	want := src.Responses[pick.Key]
	out = append(out, report.Check{Name: "acknowledged-write replay",
		Pass:   err == nil && status == 201 && hdr.Get("Idempotent-Replay") == "true" && bytes.Equal(resp, want) && len(want) > 0,
		Detail: fmt.Sprintf("key %s (record %d): status %d, Idempotent-Replay %q, response equal to the source receipt: %v, error %v", pick.Key, pick.RecordID, status, hdr.Get("Idempotent-Replay"), bytes.Equal(resp, want), err)})
	key := e.RunID + "-restore-new-write"
	status, hdr, resp, err = post(cfg.RestoreURL+"/v1/records", key, `{"restoreCheck":true}`)
	var created struct {
		ID int64 `json:"id"`
	}
	_ = safejson.DecodeLoose(resp, &created)
	out = append(out, report.Check{Name: "new write",
		Pass:   err == nil && status == 201 && hdr.Get("Idempotent-Replay") == "" && created.ID > src.MaxID,
		Detail: fmt.Sprintf("status %d, new ID %d, restored max ID %d, error %v", status, created.ID, src.MaxID, err)})
	return out
}

func post(url, key, body string) (int, http.Header, []byte, error) {
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, resp.Header, b, err
}

// restoreManifest derives the restore instance's manifest from the built
// one: its own service ID and its own secret reference (which the node
// resolves to the source's credentials, ID74). The node pins its database
// to restore-db from its target (ID87); a manifest cannot name a server.
func restoreManifest(path, rsvc string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s := string(b)
	for _, r := range [][2]string{
		{"\nserviceId: records\n", "\nserviceId: " + rsvc + "\n"},
		{"secret://records-db-app\n", "secret://" + rsvc + "-db-app\n"},
	} {
		if strings.Count(s, r[0]) != 1 {
			return nil, fmt.Errorf("%s: expected exactly one %q", path, strings.TrimSpace(r[0]))
		}
		s = strings.Replace(s, r[0], r[1], 1)
	}
	return []byte(s), nil
}

// Rebuild builds the report from a run directory's raw files alone.
func Rebuild(dir string) (report.RestoreReport, error) {
	var tl Timeline
	if err := drill.ReadTimeline(filepath.Join(dir, "timeline.json"), &tl); err != nil {
		return report.RestoreReport{}, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "attempts.jsonl"))
	if err != nil {
		return report.RestoreReport{}, err
	}
	attempts, events, err := report.ParseJSONL(bytes.NewReader(raw), tl.RunID)
	if err != nil {
		return report.RestoreReport{}, err
	}
	start, end, err := drill.RunBounds(events)
	if err != nil {
		return report.RestoreReport{}, err
	}
	r := report.BuildRestore(report.RestoreInput{Config: tl.Config.Report(), RunID: tl.RunID, Attempts: attempts, RestorePoint: tl.RestorePoint,
		MaxAcknowledgedID: tl.MaxAcknowledgedID, FailureTS: tl.FailureTS, Steps: tl.Steps, VerifiedTS: tl.VerifiedTS, Checks: tl.Checks,
		Negatives: tl.Negatives, Retained: tl.Retained, PromStartBefore: tl.PromStartBefore, PromStartAfter: tl.PromStartAfter,
		CountsBefore: tl.CountsBefore, CountsAfter: tl.CountsAfter, RunStart: start, RunEnd: end, Meta: tl.Meta})
	jb, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return r, err
	}
	if err := os.WriteFile(filepath.Join(dir, "report.json"), append(jb, '\n'), 0o644); err != nil {
		return r, err
	}
	return r, os.WriteFile(filepath.Join(dir, "report.md"), []byte(r.Markdown()), 0o644)
}
