// Package store keeps records and their idempotency receipts in PostgreSQL.
//
// A write inserts the record, then its receipt with ON CONFLICT DO NOTHING,
// in one transaction (plan KTD10). If the key already has a receipt, the
// transaction rolls back, discarding the new record, and the stored receipt
// decides: the same request hash replays the original response, a different
// one is a conflict. A competing write with the same key waits on the
// receipt's unique index until the holder commits or rolls back.
package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// SchemaVersion is the schema this binary needs: its highest migration.
const SchemaVersion = 1

// commitTimeout bounds a commit that runs detached from the request.
const commitTimeout = 5 * time.Second

var (
	// ErrConflict: the idempotency key was used with a different request.
	ErrConflict = errors.New("idempotency key reused with a different request")
	// ErrNotFound: no record with that ID.
	ErrNotFound = errors.New("record not found")
	// ErrUnavailable: the database could not be reached.
	ErrUnavailable = errors.New("database unavailable")
	// ErrSchemaMismatch: the database is not at SchemaVersion.
	ErrSchemaMismatch = errors.New("schema version mismatch")
	// ErrTimeout: the write ran out of time, usually waiting for another
	// transaction that holds the same idempotency key.
	ErrTimeout = errors.New("write timed out")
)

// Record is one stored record.
type Record struct {
	ID            int64
	Payload       []byte // JSON as PostgreSQL returns it from jsonb
	SchemaVersion int
	CreatedAt     time.Time
}

// CreateRequest is one idempotent write. Render builds the response body
// from the new record; the bytes are stored in the receipt and returned
// unchanged on every replay.
type CreateRequest struct {
	Key     string
	Hash    string
	Payload []byte
	Render  func(Record) ([]byte, error)
}

// CreateResult is the response to return. Replayed is true when it comes
// from an earlier write with the same key and request.
type CreateResult struct {
	Replayed bool
	Response []byte
}

// Store is the PostgreSQL store.
type Store struct {
	pool *pgxpool.Pool
}

// New returns a store on pool.
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Create writes a record and its receipt, or replays or refuses per the
// stored receipt. The response is acknowledged only after the commit.
func (s *Store) Create(ctx context.Context, req CreateRequest) (CreateResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return CreateResult{}, classify("begin", err)
	}
	defer func() {
		// Bounded and detached, like the commit: a request that hit its
		// deadline still gets its transaction rolled back.
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
		defer cancel()
		_ = tx.Rollback(rbCtx)
	}()

	rec := Record{Payload: req.Payload, SchemaVersion: SchemaVersion}
	if err := tx.QueryRow(ctx,
		`INSERT INTO records (payload, schema_version) VALUES ($1, $2) RETURNING id, created_at`,
		string(req.Payload), SchemaVersion).Scan(&rec.ID, &rec.CreatedAt); err != nil {
		return CreateResult{}, classify("insert record", err)
	}
	response, err := req.Render(rec)
	if err != nil {
		return CreateResult{}, fmt.Errorf("render response: %w", err)
	}
	tag, err := tx.Exec(ctx,
		`INSERT INTO receipts (idempotency_key, request_hash, record_id, response) VALUES ($1, $2, $3, $4)
		 ON CONFLICT (idempotency_key) DO NOTHING`,
		req.Key, req.Hash, rec.ID, response)
	if err != nil {
		return CreateResult{}, classify("insert receipt", err)
	}
	if tag.RowsAffected() == 1 {
		// The commit is not tied to the client: a client that goes away
		// mid-commit must not leave the outcome to a race with cancellation.
		commitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
		defer cancel()
		if err := tx.Commit(commitCtx); err != nil {
			return CreateResult{}, classify("commit", err)
		}
		return CreateResult{Response: response}, nil
	}

	// The key already has a committed receipt: discard this record.
	if err := tx.Rollback(ctx); err != nil {
		return CreateResult{}, classify("rollback", err)
	}
	var storedHash string
	var stored []byte
	if err := s.pool.QueryRow(ctx,
		`SELECT request_hash, response FROM receipts WHERE idempotency_key = $1`, req.Key).Scan(&storedHash, &stored); err != nil {
		return CreateResult{}, classify("read receipt", err)
	}
	if storedHash != req.Hash {
		return CreateResult{}, ErrConflict
	}
	return CreateResult{Replayed: true, Response: stored}, nil
}

// Get reads one record.
func (s *Store) Get(ctx context.Context, id int64) (Record, error) {
	var r Record
	var payload string
	err := s.pool.QueryRow(ctx,
		`SELECT id, payload::text, schema_version, created_at FROM records WHERE id = $1`, id).
		Scan(&r.ID, &payload, &r.SchemaVersion, &r.CreatedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Record{}, ErrNotFound
	case err != nil:
		return Record{}, classify("read record", err)
	}
	r.Payload = []byte(payload)
	return r, nil
}

// Ready checks, within ctx, that the database answers and is at
// SchemaVersion.
func (s *Store) Ready(ctx context.Context) error {
	var version int
	err := s.pool.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM schema_migrations`).Scan(&version)
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr) && pgErr.Code == "42P01": // undefined_table
		return fmt.Errorf("no schema_migrations table: %w", ErrSchemaMismatch)
	case err != nil:
		return fmt.Errorf("%v: %w", err, ErrUnavailable)
	case version != SchemaVersion:
		return fmt.Errorf("database at version %d, binary needs %d: %w", version, SchemaVersion, ErrSchemaMismatch)
	}
	return nil
}

// classify marks errors that callers answer with 503: time limits
// (ErrTimeout), and errors that mean the database could not be reached
// (ErrUnavailable): any error that is not a PostgreSQL error (network,
// closed connection) and PostgreSQL errors of class 08 (connection
// exception) and 57 (operator intervention: shutdown, restart). Other
// PostgreSQL errors are failures of the statement itself.
func classify(op string, err error) error {
	var pgErr *pgconn.PgError
	isPg := errors.As(err, &pgErr)
	// The request's deadline, the role's lock_timeout (55P03) or its
	// statement_timeout (57014): the write ran out of time.
	if errors.Is(err, context.DeadlineExceeded) || (isPg && (pgErr.Code == "55P03" || pgErr.Code == "57014")) {
		return fmt.Errorf("%s: %w: %w", op, err, ErrTimeout)
	}
	if isPg && !strings.HasPrefix(pgErr.Code, "08") && !strings.HasPrefix(pgErr.Code, "57") {
		return fmt.Errorf("%s: %w", op, err)
	}
	return fmt.Errorf("%s: %w: %w", op, err, ErrUnavailable)
}

// Migrate applies the embedded migrations above the database's version, in
// order, in one transaction serialised by an advisory lock. It returns the
// versions it applied; a second run applies nothing.
func Migrate(ctx context.Context, conn *pgx.Conn) ([]int, error) {
	migrations, err := loadMigrations()
	if err != nil {
		return nil, err
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('records-migrate'))`); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version integer PRIMARY KEY, name text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return nil, err
	}
	var current int
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM schema_migrations`).Scan(&current); err != nil {
		return nil, err
	}
	if current > SchemaVersion {
		return nil, fmt.Errorf("database at version %d is newer than this binary (%d): %w", current, SchemaVersion, ErrSchemaMismatch)
	}
	var applied []int
	for _, m := range migrations {
		if m.version <= current {
			continue
		}
		if _, err := tx.Exec(ctx, m.sql); err != nil {
			return nil, fmt.Errorf("migration %s: %w", m.name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version, name) VALUES ($1, $2)`, m.version, m.name); err != nil {
			return nil, err
		}
		applied = append(applied, m.version)
	}
	return applied, tx.Commit(ctx)
}

type migration struct {
	version int
	name    string
	sql     string
}

// loadMigrations reads NNNN_name.sql files in version order and checks they
// run 1..SchemaVersion with no gap.
func loadMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, e := range entries {
		prefix, _, ok := strings.Cut(e.Name(), "_")
		version, err := strconv.Atoi(prefix)
		if !ok || err != nil {
			return nil, fmt.Errorf("migration file %q is not NNNN_name.sql", e.Name())
		}
		sql, err := migrationFiles.ReadFile("migrations/" + e.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version, e.Name(), string(sql)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	for i, m := range out {
		if m.version != i+1 {
			return nil, fmt.Errorf("migrations must be numbered 1..n without gaps; found %s at position %d", m.name, i+1)
		}
	}
	if len(out) != SchemaVersion {
		return nil, fmt.Errorf("%d migrations embedded but SchemaVersion is %d", len(out), SchemaVersion)
	}
	return out, nil
}
