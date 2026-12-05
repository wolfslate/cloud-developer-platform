package node

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"ch.local/cloud-developer-platform/internal/scram"
)

// Secrets manages the credentials the node holds (plan KTD9). Values live
// only in files: node-secrets (application and owner passwords) and
// bootstrap-secrets (the live superuser). PostgreSQL receives SCRAM
// verifiers, never a plaintext password; nothing here logs a value.
//
// A reference secret://<svc>-db-app names a rotating pair of login roles,
// <db>_app_a and <db>_app_b, members of the NOLOGIN group <db>_app; one is
// active at a time. Any other reference secret://<name> is the file
// node-secrets/<name>.
type Secrets struct {
	dir          string // node-secrets
	bootstrapDir string // bootstrap-secrets
	stateFile    string
	dbHost       string
	targets      map[string]DBTarget // services whose database is elsewhere

	mu sync.Mutex
}

// DBTarget is where a service's database lives (plan KTD14). By default it
// is the live server, with the service's own roles, database and secrets. A
// restore instance (records-restore) uses another server and the roles,
// database and secrets of the service it restores, its identity, because
// pg_restore preserves ownership and grants by role name.
type DBTarget struct {
	Host          string // PostgreSQL host
	SuperuserFile string // that server's superuser password file
	Identity      string // the service whose roles, database and secrets it uses
}

// SetTarget places service's database on another server under identity.
func (s *Secrets) SetTarget(service string, t DBTarget) {
	if s.targets == nil {
		s.targets = map[string]DBTarget{}
	}
	s.targets[service] = t
}

func (s *Secrets) target(service string) DBTarget {
	if t, ok := s.targets[service]; ok {
		return t
	}
	return DBTarget{Host: s.dbHost, SuperuserFile: filepath.Join(s.bootstrapDir, "postgres-superuser"), Identity: service}
}

// Owner is the owner role a service's migrations run as: its identity's.
func (s *Secrets) Owner(service string) string {
	_, owner, _, _ := dbNames(s.target(service).Identity)
	return owner
}

// Endpoint is the database endpoint a service's processes get (the release
// and its migrate run): its target's host and its identity's database. It
// never comes from the manifest, which may not set these names (ID87).
func (s *Secrets) Endpoint(service string) []string {
	t := s.target(service)
	db, _, _, _ := dbNames(t.Identity)
	return []string{"DATABASE_HOST=" + t.Host, "DATABASE_PORT=5432", "DATABASE_NAME=" + db}
}

// Alias reports whether service runs under another service's identity.
func (s *Secrets) Alias(service string) bool { return s.target(service).Identity != service }

// alias maps a secret name of a restore instance to its identity's name:
// records-restore-db-app is records-db-app.
func (s *Secrets) alias(name string) string {
	for svc, t := range s.targets {
		if rest, ok := strings.CutPrefix(name, svc+"-"); ok && t.Identity != svc {
			return t.Identity + "-" + rest
		}
	}
	return name
}

// key names a created object in the node's record. Objects on the live
// server keep the unprefixed key; others carry their host.
func (s *Secrets) key(t DBTarget, kind, name string) string {
	if t.Host == s.dbHost {
		return kind + ":" + name
	}
	return t.Host + "/" + kind + ":" + name
}

type secretState struct {
	Versions map[string]int          `json:"versions"`          // secret name -> current version
	Active   map[string]string       `json:"active"`            // pair name -> "a" or "b"
	Rotating map[string]string       `json:"rotating"`          // pair name -> member being rotated in
	Created  []string                `json:"created"`           // databases and roles the node created
	Retired  map[string]RetiredCheck `json:"retired,omitempty"` // pair name -> the last retired member's login check
}

// RetiredCheck is the node's own proof, after a rotation, that the retired
// member can no longer log in with the password it had (plan U14).
type RetiredCheck struct {
	Member  string `json:"member"`
	Refused bool   `json:"refused"`
	Code    string `json:"code"` // SQLSTATE of the refusal (28000 or 28P01)
	At      string `json:"at"`
}

// dbTimeout bounds every database setup, teardown or rotation step.
const dbTimeout = 30 * time.Second

// NewSecrets returns the store.
func NewSecrets(dir, bootstrapDir, stateDir, dbHost string) *Secrets {
	return &Secrets{dir: dir, bootstrapDir: bootstrapDir, stateFile: filepath.Join(stateDir, "secrets.json"), dbHost: dbHost}
}

func (s *Secrets) load() (*secretState, error) {
	st := &secretState{}
	err := readJSONFile(s.stateFile, st)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if st.Versions == nil {
		st.Versions = map[string]int{}
	}
	if st.Active == nil {
		st.Active = map[string]string{}
	}
	if st.Rotating == nil {
		st.Rotating = map[string]string{}
	}
	return st, err
}

// snapshot reads the state. The lock covers only file access, never a
// network call (a slow database must not block the API).
func (s *Secrets) snapshot() (*secretState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

// update applies fn to the stored state and saves it.
func (s *Secrets) update(fn func(st *secretState)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return err
	}
	fn(st)
	return writeJSONFile(s.stateFile, st)
}

func (st *secretState) created(item string) bool {
	for _, c := range st.Created {
		if c == item {
			return true
		}
	}
	return false
}

func (st *secretState) addCreated(item string) {
	if !st.created(item) {
		st.Created = append(st.Created, item)
	}
}

func (st *secretState) removeCreated(item string) {
	out := st.Created[:0]
	for _, c := range st.Created {
		if c != item {
			out = append(out, c)
		}
	}
	st.Created = out
}

var secretNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// pairOf reports whether name is a rotating database pair.
func pairOf(name string) bool { return strings.HasSuffix(name, "-db-app") }

func (s *Secrets) readValue(name string) (string, error) {
	if !secretNamePattern.MatchString(name) {
		return "", fmt.Errorf("invalid secret name: %w", ErrSecretMissing)
	}
	f, err := os.OpenFile(filepath.Join(s.dir, name), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", fmt.Errorf("secret %s: %w", name, ErrSecretMissing)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("secret %s is not a regular file: %w", name, ErrSecretMissing)
	}
	b := make([]byte, 4096)
	n, _ := f.Read(b)
	v := strings.TrimRight(string(b[:n]), "\r\n")
	if v == "" {
		return "", fmt.Errorf("secret %s is empty: %w", name, ErrSecretMissing)
	}
	return v, nil
}

// Version returns the current version of a secret, or an error wrapping
// ErrSecretMissing. It never returns the value.
func (s *Secrets) Version(name string) (int, error) {
	st, err := s.snapshot()
	if err != nil {
		return 0, err
	}
	return s.version(st, s.alias(name))
}

func (s *Secrets) version(st *secretState, name string) (int, error) {
	if pairOf(name) {
		for _, m := range []string{"-a", "-b"} {
			if _, err := s.readValue(name + m); err != nil {
				return 0, err
			}
		}
		if _, err := s.readValue(strings.TrimSuffix(name, "-app") + "-owner"); err != nil {
			return 0, err
		}
	} else if _, err := s.readValue(name); err != nil {
		return 0, err
	}
	if v := st.Versions[name]; v > 0 {
		return v, nil
	}
	return 1, nil
}

// Versions implements Runtime.SecretVersions.
func (s *Secrets) Versions(names []string) (map[string]int, error) {
	st, err := s.snapshot()
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, n := range names {
		v, err := s.version(st, s.alias(n))
		if err != nil {
			return nil, err
		}
		out[n] = v
	}
	return out, nil
}

// dbNames derives the database and role names of a service.
func dbNames(service string) (db, owner, group string, members [2]string) {
	db = strings.ReplaceAll(service, "-", "_")
	return db, db + "_owner", db + "_app", [2]string{db + "_app_a", db + "_app_b"}
}

// ActiveMember returns the login role a release of service connects as.
func (s *Secrets) ActiveMember(service string) (string, error) {
	st, err := s.snapshot()
	if err != nil {
		return "", err
	}
	identity := s.target(service).Identity
	_, _, _, members := dbNames(identity)
	if st.Active[identity+"-db-app"] == "b" {
		return members[1], nil
	}
	return members[0], nil
}

// Materialize writes the release's secret files under dir (0600) and returns
// the environment entries that point at them: NAME=<path> for each
// secretRefs entry, plus DATABASE_USER for a database pair. dbUser, when set,
// overrides the active member (a rotation release).
func (s *Secrets) Materialize(service string, refs map[string]string, dir, dbUser string) ([]string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	active, err := s.ActiveMember(service)
	if err != nil {
		return nil, err
	}
	if dbUser != "" {
		active = dbUser
	}
	var env []string
	for envName, ref := range refs {
		name := s.alias(strings.TrimPrefix(ref, "secret://"))
		file := name
		if pairOf(name) {
			// The member's file: <svc>-db-app-a or -b, after the role's suffix.
			file = name + "-" + active[len(active)-1:]
			env = append(append(env, "DATABASE_USER="+active), s.Endpoint(service)...)
		}
		value, err := s.readValue(file)
		if err != nil {
			return nil, err
		}
		path := filepath.Join(dir, envName)
		if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
			return nil, err
		}
		env = append(env, envName+"="+path)
	}
	return env, nil
}

// OwnerFile writes the owner password for a migrate run into a fresh
// directory under tmpRoot (outside every release root) and returns the file
// and a cleanup that removes the directory. CleanOwnerFiles removes any left
// by a node that died during migrate.
func (s *Secrets) OwnerFile(service, tmpRoot string) (string, func(), error) {
	value, err := s.readValue(s.target(service).Identity + "-db-owner")
	if err != nil {
		return "", func() {}, err
	}
	if err := os.MkdirAll(tmpRoot, 0o700); err != nil {
		return "", func() {}, err
	}
	dir, err := os.MkdirTemp(tmpRoot, "migrate-")
	if err != nil {
		return "", func() {}, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	path := filepath.Join(dir, "owner-password")
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		cleanup()
		return "", func() {}, err
	}
	return path, cleanup, nil
}

// CleanOwnerFiles removes migrate-* directories under tmpRoot, which only
// OwnerFile creates; it runs at boot, before any migrate can.
func CleanOwnerFiles(tmpRoot string) error {
	dirs, err := filepath.Glob(filepath.Join(tmpRoot, "migrate-*"))
	if err != nil {
		return err
	}
	for _, d := range dirs {
		if info, err := os.Lstat(d); err == nil && info.IsDir() {
			if err := os.RemoveAll(d); err != nil {
				return err
			}
		}
	}
	return nil
}

// ErrServerUnreachable: the database server did not accept a connection.
var ErrServerUnreachable = errors.New("database server unreachable")

// superuser connects to the live PostgreSQL as its superuser.
func (s *Secrets) superuser(ctx context.Context, db string) (*pgx.Conn, error) {
	return s.superuserAt(ctx, s.target(""), db)
}

// superuserAt connects to t's server as its superuser.
func (s *Secrets) superuserAt(ctx context.Context, t DBTarget, db string) (*pgx.Conn, error) {
	b, err := os.ReadFile(t.SuperuserFile)
	if err != nil {
		return nil, fmt.Errorf("superuser password: %w", err)
	}
	cfg, err := pgx.ParseConfig(fmt.Sprintf("host=%s user=postgres dbname=%s sslmode=disable connect_timeout=5", t.Host, db))
	if err != nil {
		return nil, err
	}
	cfg.Password = strings.TrimRight(string(b), "\r\n")
	cfg.RuntimeParams["application_name"] = "node"
	return pgx.ConnectConfig(ctx, cfg)
}

var verifierPattern = regexp.MustCompile(`^SCRAM-SHA-256\$[0-9]+:[A-Za-z0-9+/=]+\$[A-Za-z0-9+/=]+:[A-Za-z0-9+/=]+$`)

// verifierOf computes a SCRAM verifier for a secret file and checks its
// shape, since it is spliced into DDL (roles cannot take bind parameters).
func (s *Secrets) verifierOf(name string) (string, error) {
	value, err := s.readValue(name)
	if err != nil {
		return "", err
	}
	return verifierFor(value)
}

func verifierFor(value string) (string, error) {
	v, err := scram.Verifier(value)
	if err != nil {
		return "", err
	}
	if !verifierPattern.MatchString(v) {
		return "", errors.New("unexpected verifier shape")
	}
	return v, nil
}

func id(n string) string { return pgx.Identifier{n}.Sanitize() }

func exists(ctx context.Context, conn *pgx.Conn, query, name string) (bool, error) {
	var ok bool
	err := conn.QueryRow(ctx, query, name).Scan(&ok)
	return ok, err
}

const (
	roleExists     = `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`
	databaseExists = `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`
)

// EnsureDatabase creates the service's roles and database if they are
// missing, sets the passwords from the secret files, and grants (ID13,
// ID28): the app group SELECT and INSERT on tables and USAGE, SELECT on
// sequences that the owner creates; platform_ops SELECT on both. A member
// logs in when it is the active one or the one a rotation is bringing in. The
// node records each role and database it is about to create before creating
// it, so a crash can leave a record without the object (dropped IF EXISTS
// later) but never an object without a record. Safe to run before every
// release.
func (s *Secrets) EnsureDatabase(ctx context.Context, service string) error {
	ctx, cancel := context.WithTimeout(ctx, dbTimeout)
	defer cancel()
	t := s.target(service)
	db, owner, group, members := dbNames(t.Identity)
	pair := t.Identity + "-db-app"
	st, err := s.snapshot()
	if err != nil {
		return err
	}
	active, rotating := st.Active[pair], st.Rotating[pair]
	if active == "" {
		active = "a"
	}
	ownerV, err := s.verifierOf(t.Identity + "-db-owner")
	if err != nil {
		return err
	}
	conn, err := s.superuserAt(ctx, t, "postgres")
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.Background()) }()
	ensureRole := func(name, attrs string, settings ...string) error {
		ok, err := exists(ctx, conn, roleExists, name)
		if err != nil {
			return err
		}
		verb := "ALTER"
		if !ok {
			verb = "CREATE"
			if err := s.update(func(st *secretState) { st.addCreated(s.key(t, "role", name)) }); err != nil {
				return err
			}
		}
		if _, err := conn.Exec(ctx, verb+" ROLE "+id(name)+" "+attrs); err != nil {
			return err
		}
		for _, set := range settings {
			if _, err := conn.Exec(ctx, "ALTER ROLE "+id(name)+" SET "+set); err != nil {
				return err
			}
		}
		return nil
	}
	// The database grants read access to platform_ops (ID13). The live
	// server's init script creates it; on another server (a restore target)
	// the node creates it without login, so the dump's grants restore.
	if t.Host != s.dbHost {
		if err := ensureRole("platform_ops", "NOLOGIN"); err != nil {
			return err
		}
	}
	// Bound what a session can wait for or run (CLAUDE.md, PostgreSQL
	// privilege hygiene). An application lock wait gives up before the
	// service's own 5 s write deadline; migrations get more room.
	if err := ensureRole(owner, "LOGIN PASSWORD '"+ownerV+"'", "lock_timeout = '10s'", "statement_timeout = '60s'"); err != nil {
		return err
	}
	if err := ensureRole(group, "NOLOGIN"); err != nil {
		return err
	}
	for i, m := range members {
		letter := string("ab"[i])
		v, err := s.verifierOf(pair + "-" + letter)
		if err != nil {
			return err
		}
		login := "NOLOGIN"
		if letter == active || letter == rotating {
			login = "LOGIN"
		}
		if err := ensureRole(m, login+" PASSWORD '"+v+"'", "lock_timeout = '4s'", "statement_timeout = '10s'"); err != nil {
			return err
		}
		if _, err := conn.Exec(ctx, "GRANT "+id(group)+" TO "+id(m)); err != nil {
			return err
		}
	}
	ok, err := exists(ctx, conn, databaseExists, db)
	if err != nil {
		return err
	}
	if !ok {
		if err := s.update(func(st *secretState) { st.addCreated(s.key(t, "database", db)) }); err != nil {
			return err
		}
		if _, err := conn.Exec(ctx, "CREATE DATABASE "+id(db)+" OWNER "+id(owner)+" TEMPLATE template0"); err != nil {
			return err
		}
	}

	dbc, err := s.superuserAt(ctx, t, db)
	if err != nil {
		return err
	}
	defer func() { _ = dbc.Close(context.Background()) }()
	for _, stmt := range []string{
		"REVOKE ALL ON DATABASE " + id(db) + " FROM PUBLIC",
		"GRANT CONNECT ON DATABASE " + id(db) + " TO " + id(owner) + ", " + id(group) + ", platform_ops",
		"GRANT USAGE ON SCHEMA public TO " + id(group) + ", platform_ops",
		"ALTER DEFAULT PRIVILEGES FOR ROLE " + id(owner) + " IN SCHEMA public GRANT SELECT, INSERT ON TABLES TO " + id(group),
		"ALTER DEFAULT PRIVILEGES FOR ROLE " + id(owner) + " IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO " + id(group),
		"ALTER DEFAULT PRIVILEGES FOR ROLE " + id(owner) + " IN SCHEMA public GRANT SELECT ON TABLES TO platform_ops",
		"ALTER DEFAULT PRIVILEGES FOR ROLE " + id(owner) + " IN SCHEMA public GRANT SELECT ON SEQUENCES TO platform_ops",
		"GRANT SELECT, INSERT ON ALL TABLES IN SCHEMA public TO " + id(group),
		"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO " + id(group),
		"GRANT SELECT ON ALL TABLES IN SCHEMA public TO platform_ops",
		"GRANT SELECT ON ALL SEQUENCES IN SCHEMA public TO platform_ops",
	} {
		if _, err := dbc.Exec(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

// RestrictMigrations takes back the app group's write access to the
// migrations table, which the default privileges gave it when migrate
// created the table: only the owner records schema versions.
func (s *Secrets) RestrictMigrations(ctx context.Context, service string) error {
	ctx, cancel := context.WithTimeout(ctx, dbTimeout)
	defer cancel()
	t := s.target(service)
	db, _, group, _ := dbNames(t.Identity)
	conn, err := s.superuserAt(ctx, t, db)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.Background()) }()
	_, err = conn.Exec(ctx, "DO $$ BEGIN IF to_regclass('public.schema_migrations') IS NOT NULL THEN "+
		"REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON public.schema_migrations FROM "+id(group)+"; END IF; END $$")
	return err
}

// dropPlan splits a service's database objects on its server into those the
// node's record says it created (to drop, database first) and the rest (to
// keep). Items are "kind:name".
func (s *Secrets) dropPlan(st *secretState, service string) (drop, keep []string) {
	t := s.target(service)
	db, owner, group, members := dbNames(t.Identity)
	items := []string{"database:" + db, "role:" + members[0], "role:" + members[1], "role:" + group, "role:" + owner}
	if t.Host != s.dbHost {
		items = append(items, "role:platform_ops")
	}
	for _, item := range items {
		kind, name, _ := strings.Cut(item, ":")
		if st.created(s.key(t, kind, name)) {
			drop = append(drop, item)
		} else {
			keep = append(keep, item)
		}
	}
	return drop, keep
}

// DropDatabase removes the service's database and the roles the node created
// for it, and nothing else (delete only what you provably created). It
// returns the objects of the service's names that exist but that the node
// did not create, which it left in place.
func (s *Secrets) DropDatabase(ctx context.Context, service string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, dbTimeout)
	defer cancel()
	st, err := s.snapshot()
	if err != nil {
		return nil, err
	}
	t := s.target(service)
	drop, keep := s.dropPlan(st, service)
	conn, err := s.superuserAt(ctx, t, "postgres")
	var connectErr *pgconn.ConnectError
	if errors.As(err, &connectErr) {
		return nil, fmt.Errorf("%w: %s", ErrServerUnreachable, t.Host)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close(context.Background()) }()
	for _, item := range drop {
		kind, name, _ := strings.Cut(item, ":")
		stmt := "DROP ROLE IF EXISTS " + id(name)
		if kind == "database" {
			stmt = "DROP DATABASE IF EXISTS " + id(name) + " WITH (FORCE)"
		}
		if _, err := conn.Exec(ctx, stmt); err != nil {
			return nil, err
		}
		if err := s.update(func(st *secretState) { st.removeCreated(s.key(t, kind, name)) }); err != nil {
			return nil, err
		}
	}
	var kept []string
	for _, item := range keep {
		kind, name, _ := strings.Cut(item, ":")
		q := roleExists
		if kind == "database" {
			q = databaseExists
		}
		ok, err := exists(ctx, conn, q, name)
		if err != nil {
			return nil, err
		}
		if ok {
			kept = append(kept, item)
		}
	}
	if t.Identity != service {
		return kept, nil // the identity's pair state belongs to the identity
	}
	pair := service + "-db-app"
	err = s.update(func(st *secretState) {
		delete(st.Active, pair)
		delete(st.Versions, pair)
		delete(st.Rotating, pair)
	})
	return kept, err
}

// loginRefused tries to log in as member with password and reports whether
// the server refused it for authentication (SQLSTATE class 28).
func (s *Secrets) loginRefused(ctx context.Context, service, member, password string) RetiredCheck {
	t := s.target(service)
	db, _, _, _ := dbNames(t.Identity)
	c := RetiredCheck{Member: member, At: time.Now().UTC().Format("2006-01-02T15:04:05.000Z")}
	cfg, err := pgx.ParseConfig(fmt.Sprintf("host=%s dbname=%s sslmode=disable connect_timeout=5", t.Host, db))
	if err != nil {
		c.Code = "config"
		return c
	}
	cfg.User, cfg.Password = member, password
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err == nil {
		_ = conn.Close(context.Background())
		return c
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, "28") {
		c.Refused, c.Code = true, pgErr.Code
		return c
	}
	c.Code = "connect_error" // neither accepted nor refused for authentication
	return c
}

// RetiredLogin returns the last retired-login check of a pair, if any.
func (s *Secrets) RetiredLogin(name string) (RetiredCheck, bool) {
	st, err := s.snapshot()
	if err != nil {
		return RetiredCheck{}, false
	}
	c, ok := st.Retired[s.alias(name)]
	return c, ok
}

// BeginRotation brings in the inactive member of the pair: it records the
// rotation first (so EnsureDatabase keeps that member able to log in), then
// writes a new password for it and sets it. It returns the member's role
// name. The active member keeps working until FinishRotation (KTD9 step 6).
func (s *Secrets) BeginRotation(ctx context.Context, service string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, dbTimeout)
	defer cancel()
	_, _, _, members := dbNames(service)
	pair := service + "-db-app"
	st, err := s.snapshot()
	if err != nil {
		return "", err
	}
	letter := "b"
	if st.Active[pair] == "b" {
		letter = "a"
	}
	if r := st.Rotating[pair]; r != "" {
		letter = r // resume an interrupted rotation with the same member
	}
	member := members[0]
	if letter == "b" {
		member = members[1]
	}
	if err := s.update(func(st *secretState) { st.Rotating[pair] = letter }); err != nil {
		return "", err
	}
	value, err := randomPassword()
	if err != nil {
		return "", err
	}
	file := filepath.Join(s.dir, pair+"-"+letter)
	if err := writeAtomic(file, []byte(value)); err != nil {
		return "", err
	}
	if err := os.Chmod(file, 0o640); err != nil {
		return "", err
	}
	v, err := verifierFor(value)
	if err != nil {
		return "", err
	}
	conn, err := s.superuser(ctx, "postgres")
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(ctx, "ALTER ROLE "+id(member)+" LOGIN PASSWORD '"+v+"'"); err != nil {
		return "", err
	}
	return member, nil
}

// FinishRotation records the outcome. On success the new member becomes
// active, the secret's version increases, and the retired member loses its
// login and gets a random password. On failure the new member loses its
// login again and the active member is unchanged.
func (s *Secrets) FinishRotation(ctx context.Context, service, newMember string, ok bool) error {
	ctx, cancel := context.WithTimeout(ctx, dbTimeout)
	defer cancel()
	_, _, _, members := dbNames(service)
	pair := service + "-db-app"
	retire, newLetter := newMember, "b"
	if newMember == members[0] {
		newLetter = "a"
	}
	if ok {
		retire = members[0]
		if newLetter == "a" {
			retire = members[1]
		}
	}
	value, err := randomPassword()
	if err != nil {
		return err
	}
	v, err := verifierFor(value)
	if err != nil {
		return err
	}
	conn, err := s.superuser(ctx, "postgres")
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.Background()) }()
	// The retired member's last password, to prove below that it no longer
	// logs in.
	retireLetter := retire[len(retire)-1:]
	oldValue, oldErr := s.readValue(pair + "-" + retireLetter)
	if _, err := conn.Exec(ctx, "ALTER ROLE "+id(retire)+" NOLOGIN PASSWORD '"+v+"'"); err != nil {
		return err
	}
	var check *RetiredCheck
	if ok && oldErr == nil {
		c := s.loginRefused(ctx, service, retire, oldValue)
		check = &c
	}
	if err := s.update(func(st *secretState) {
		delete(st.Rotating, pair)
		if ok {
			st.Active[pair] = newLetter
			if st.Versions[pair] == 0 {
				st.Versions[pair] = 1
			}
			st.Versions[pair]++
		}
		if check != nil {
			if st.Retired == nil {
				st.Retired = map[string]RetiredCheck{}
			}
			st.Retired[pair] = *check
		}
	}); err != nil {
		return err
	}
	if check != nil && !check.Refused {
		return fmt.Errorf("the retired member %s still logs in with its previous password", retire)
	}
	return nil
}

func randomPassword() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
