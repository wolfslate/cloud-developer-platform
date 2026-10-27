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

	"github.com/jackc/pgx/v5"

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

	mu sync.Mutex
}

type secretState struct {
	Versions map[string]int    `json:"versions"` // secret name -> current version
	Active   map[string]string `json:"active"`   // pair name -> "a" or "b"
	Created  []string          `json:"created"`  // databases and roles the node created
}

// NewSecrets returns the store.
func NewSecrets(dir, bootstrapDir, stateDir, dbHost string) *Secrets {
	return &Secrets{dir: dir, bootstrapDir: bootstrapDir, stateFile: filepath.Join(stateDir, "secrets.json"), dbHost: dbHost}
}

func (s *Secrets) load() (*secretState, error) {
	st := &secretState{Versions: map[string]int{}, Active: map[string]string{}}
	err := readJSONFile(s.stateFile, st)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	return st, err
}

func (s *Secrets) save(st *secretState) error { return writeJSONFile(s.stateFile, st) }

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
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version(name)
}

func (s *Secrets) version(name string) (int, error) {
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
	st, err := s.load()
	if err != nil {
		return 0, err
	}
	if v := st.Versions[name]; v > 0 {
		return v, nil
	}
	return 1, nil
}

// Versions implements Runtime.SecretVersions.
func (s *Secrets) Versions(names []string) (map[string]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for _, n := range names {
		v, err := s.version(n)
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
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return "", err
	}
	_, _, _, members := dbNames(service)
	if st.Active[service+"-db-app"] == "b" {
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
		name := strings.TrimPrefix(ref, "secret://")
		file := name
		if pairOf(name) {
			// The member's file: <svc>-db-app-a or -b, after the role's suffix.
			file = name + "-" + active[len(active)-1:]
			env = append(env, "DATABASE_USER="+active)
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
// and a cleanup that removes the directory.
func (s *Secrets) OwnerFile(service, tmpRoot string) (string, func(), error) {
	value, err := s.readValue(service + "-db-owner")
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

// superuser connects to the live PostgreSQL as its superuser.
func (s *Secrets) superuser(ctx context.Context, db string) (*pgx.Conn, error) {
	b, err := os.ReadFile(filepath.Join(s.bootstrapDir, "postgres-superuser"))
	if err != nil {
		return nil, fmt.Errorf("superuser password: %w", err)
	}
	cfg, err := pgx.ParseConfig(fmt.Sprintf("host=%s user=postgres dbname=%s sslmode=disable connect_timeout=5", s.dbHost, db))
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

// EnsureDatabase creates the service's roles and database if they are
// missing, sets the passwords from the secret files, and grants (ID13,
// ID28): records_app SELECT and INSERT on tables and USAGE, SELECT on
// sequences that records_owner creates; platform_ops SELECT on both. It is
// safe to run before every release.
func (s *Secrets) EnsureDatabase(ctx context.Context, service string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	db, owner, group, members := dbNames(service)
	st, err := s.load()
	if err != nil {
		return err
	}
	active := "a"
	if st.Active[service+"-db-app"] == "b" {
		active = "b"
	}
	ownerV, err := s.verifierOf(service + "-db-owner")
	if err != nil {
		return err
	}
	conn, err := s.superuser(ctx, "postgres")
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.Background()) }()
	id := func(n string) string { return pgx.Identifier{n}.Sanitize() }
	exists := func(q, n string) (bool, error) {
		var ok bool
		err := conn.QueryRow(ctx, q, n).Scan(&ok)
		return ok, err
	}
	created := map[string]bool{}
	for _, c := range st.Created {
		created[c] = true
	}
	ensureRole := func(name, attrs string) error {
		ok, err := exists(`SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, name)
		if err != nil {
			return err
		}
		verb := "ALTER"
		if !ok {
			verb = "CREATE"
			created["role:"+name] = true
		}
		_, err = conn.Exec(ctx, verb+" ROLE "+id(name)+" "+attrs)
		return err
	}
	if err := ensureRole(owner, "LOGIN PASSWORD '"+ownerV+"'"); err != nil {
		return err
	}
	if err := ensureRole(group, "NOLOGIN"); err != nil {
		return err
	}
	for i, m := range members {
		letter := string("ab"[i])
		v, err := s.verifierOf(service + "-db-app-" + letter)
		if err != nil {
			return err
		}
		login := "NOLOGIN"
		if letter == active {
			login = "LOGIN"
		}
		if err := ensureRole(m, login+" PASSWORD '"+v+"'"); err != nil {
			return err
		}
		if _, err := conn.Exec(ctx, "GRANT "+id(group)+" TO "+id(m)); err != nil {
			return err
		}
		// Bound what one application session can wait for or run
		// (CLAUDE.md, PostgreSQL privilege hygiene): a lock wait gives up
		// before the service's own 5 s write deadline.
		for _, set := range []string{"lock_timeout = '4s'", "statement_timeout = '10s'"} {
			if _, err := conn.Exec(ctx, "ALTER ROLE "+id(m)+" SET "+set); err != nil {
				return err
			}
		}
	}
	ok, err := exists(`SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, db)
	if err != nil {
		return err
	}
	if !ok {
		if _, err := conn.Exec(ctx, "CREATE DATABASE "+id(db)+" OWNER "+id(owner)+" TEMPLATE template0"); err != nil {
			return err
		}
		created["database:"+db] = true
	}
	st.Created = st.Created[:0]
	for c := range created {
		st.Created = append(st.Created, c)
	}
	if err := s.save(st); err != nil {
		return err
	}

	dbc, err := s.superuser(ctx, db)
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

// DropDatabase removes the service's database and the roles the node
// created for it, and nothing else (delete only what you provably created).
func (s *Secrets) DropDatabase(ctx context.Context, service string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return err
	}
	db, owner, group, members := dbNames(service)
	created := map[string]bool{}
	for _, c := range st.Created {
		created[c] = true
	}
	conn, err := s.superuser(ctx, "postgres")
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.Background()) }()
	id := func(n string) string { return pgx.Identifier{n}.Sanitize() }
	if created["database:"+db] {
		if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+id(db)+" WITH (FORCE)"); err != nil {
			return err
		}
		delete(created, "database:"+db)
	}
	for _, r := range []string{members[0], members[1], group, owner} {
		if created["role:"+r] {
			if _, err := conn.Exec(ctx, "DROP ROLE IF EXISTS "+id(r)); err != nil {
				return err
			}
			delete(created, "role:"+r)
		}
	}
	st.Created = st.Created[:0]
	for c := range created {
		st.Created = append(st.Created, c)
	}
	delete(st.Active, service+"-db-app")
	delete(st.Versions, service+"-db-app")
	return s.save(st)
}

// BeginRotation sets a new password on the inactive member of the pair and
// lets it log in. It returns that member's role name. The active member
// keeps working until FinishRotation (KTD9 step 6).
func (s *Secrets) BeginRotation(ctx context.Context, service string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return "", err
	}
	_, _, _, members := dbNames(service)
	pair := service + "-db-app"
	inactive, letter := members[1], "b"
	if st.Active[pair] == "b" {
		inactive, letter = members[0], "a"
	}
	value, err := randomPassword()
	if err != nil {
		return "", err
	}
	if err := writeAtomic(filepath.Join(s.dir, pair+"-"+letter), []byte(value)); err != nil {
		return "", err
	}
	if err := os.Chmod(filepath.Join(s.dir, pair+"-"+letter), 0o640); err != nil {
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
	if _, err := conn.Exec(ctx, "ALTER ROLE "+pgx.Identifier{inactive}.Sanitize()+" LOGIN PASSWORD '"+v+"'"); err != nil {
		return "", err
	}
	return inactive, nil
}

// FinishRotation records the outcome. On success the new member becomes
// active, the secret's version increases, and the retired member loses its
// login and gets a random password. On failure the new member loses its
// login again and the active member is unchanged.
func (s *Secrets) FinishRotation(ctx context.Context, service, newMember string, ok bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return err
	}
	_, _, _, members := dbNames(service)
	pair := service + "-db-app"
	retire := newMember
	if ok {
		retire = members[0]
		st.Active[pair] = "b"
		if newMember == members[0] {
			retire = members[1]
			st.Active[pair] = "a"
		}
		if st.Versions[pair] == 0 {
			st.Versions[pair] = 1
		}
		st.Versions[pair]++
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
	if _, err := conn.Exec(ctx, "ALTER ROLE "+pgx.Identifier{retire}.Sanitize()+" NOLOGIN PASSWORD '"+v+"'"); err != nil {
		return err
	}
	return s.save(st)
}

func randomPassword() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
