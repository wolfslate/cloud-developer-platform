//go:build integration

package store_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"ch.local/cloud-developer-platform/templates/go-records/internal/api"
	"ch.local/cloud-developer-platform/templates/go-records/internal/canonjson"
	"ch.local/cloud-developer-platform/templates/go-records/internal/store"
	"ch.local/cloud-developer-platform/templates/go-records/internal/testutil"
)

// env is one migrated test database with the real API in front of it,
// reachable directly and through a drop proxy.
type env struct {
	t     *testing.T
	db    *testutil.Database
	pool  *pgxpool.Pool
	url   string // direct
	proxy *testutil.DropProxy
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db := testutil.NewDatabase(t)
	if _, err := store.Migrate(context.Background(), db.Conn(t)); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// The API has its own pool, so its sessions can be told apart from the
	// test's in pg_stat_activity.
	srv := httptest.NewServer(api.New(store.New(db.Pool(t, apiApp)), prometheus.NewRegistry()).Handler())
	t.Cleanup(srv.Close)
	return &env{t: t, db: db, pool: db.Pool(t, "records-test"), url: srv.URL, proxy: testutil.NewDropProxy(t, srv.Listener.Addr().String())}
}

const apiApp = "records-under-test"

// client never reuses a connection. Go's transport retries a request that
// carries an Idempotency-Key on its own when a reused connection fails, which
// would hide the lost response this test needs to see.
var client = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}

type response struct {
	status int
	replay string
	body   []byte
	err    error
}

func (r response) String() string {
	if r.err != nil {
		return "error: " + r.err.Error()
	}
	return fmt.Sprintf("%d replay=%q %s", r.status, r.replay, bytes.TrimSpace(r.body))
}

func post(base, key, body string) response {
	req, err := http.NewRequest(http.MethodPost, base+"/v1/records", strings.NewReader(body))
	if err != nil {
		return response{err: err}
	}
	req.Header.Set("Idempotency-Key", key)
	resp, err := client.Do(req)
	if err != nil {
		return response{err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	return response{status: resp.StatusCode, replay: resp.Header.Get("Idempotent-Replay"), body: b, err: err}
}

type counts struct{ records, receipts, orphans int }

func (e *env) counts() counts {
	e.t.Helper()
	var c counts
	err := e.pool.QueryRow(context.Background(), `SELECT
		(SELECT count(*) FROM records),
		(SELECT count(*) FROM receipts),
		(SELECT count(*) FROM records r WHERE NOT EXISTS (SELECT 1 FROM receipts x WHERE x.record_id = r.id))`).
		Scan(&c.records, &c.receipts, &c.orphans)
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

// row is one record joined with its receipt, as stored.
type row struct {
	id       int64
	payload  string
	hash     string
	response []byte
}

func (r row) String() string {
	return fmt.Sprintf("{id:%d payload:%s hash:%s response:%q}", r.id, r.payload, r.hash, r.response)
}

func (e *env) row(key string) row {
	e.t.Helper()
	var r row
	err := e.pool.QueryRow(context.Background(), `SELECT r.id, r.payload::text, x.request_hash, x.response
		FROM receipts x JOIN records r ON r.id = x.record_id WHERE x.idempotency_key = $1`, key).
		Scan(&r.id, &r.payload, &r.hash, &r.response)
	if err != nil {
		e.t.Fatalf("receipt %s: %v", key, err)
	}
	return r
}

func receiptID(t *testing.T, body []byte) int64 {
	t.Helper()
	var r struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatalf("receipt %q: %v", body, err)
	}
	return r.ID
}

// requestHash recomputes KTD10's hash independently of the API package.
func requestHash(t *testing.T, body string) (string, string) {
	t.Helper()
	canon, err := canonjson.Canonical([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(append([]byte("POST\n/v1/records\n"), canon...))
	return hex.EncodeToString(sum[:]), string(canon)
}

// Covers AE1: the write commits, its response is lost, and the client
// retries with the same key and body.
func TestRetryAfterLostResponse(t *testing.T) {
	e := newEnv(t)
	key, body := "ae1-lost-1", `{"n": 1, "who": "retry"}`
	dropped := e.proxy.DropNextResponse()
	first := post("http://"+e.proxy.Addr(), key, body)
	<-dropped
	diag := func() string {
		return fmt.Sprintf("key %s; first %v; dropped %q; counts %+v", key, first, e.proxy.Dropped(), e.counts())
	}
	if first.err == nil {
		t.Fatalf("the proxy did not lose the response: %s", diag())
	}
	if c := e.counts(); c != (counts{1, 1, 0}) {
		t.Fatalf("after the lost response: %s", diag())
	}
	stored := e.row(key)

	retry := post("http://"+e.proxy.Addr(), key, body)
	diag = func() string {
		return fmt.Sprintf("key %s; first %v; dropped %q; retry %v; stored receipt %q; counts %+v", key, first, e.proxy.Dropped(), retry, stored.response, e.counts())
	}
	if retry.status != http.StatusCreated || retry.replay != "true" {
		t.Fatalf("retry was not a 201 replay: %s", diag())
	}
	if !bytes.Equal(retry.body, stored.response) || receiptID(t, retry.body) != stored.id {
		t.Fatalf("retry returned a different receipt: %s", diag())
	}
	if !bytes.Contains(e.proxy.Dropped(), stored.response) {
		t.Fatalf("the lost response was not this receipt: %s", diag())
	}
	if c := e.counts(); c != (counts{1, 1, 0}) {
		t.Fatalf("after the retry: %s", diag())
	}
	t.Logf("key %s: first attempt lost its response (%v; proxy swallowed %d bytes containing the receipt); retry %d Idempotent-Replay=%s with the stored receipt for record %d; records=1 receipts=1 orphans=0",
		key, first.err, len(e.proxy.Dropped()), retry.status, retry.replay, stored.id)
}

// Covers AE1: the same key with different content is a conflict that
// changes nothing.
func TestKeyReuseWithDifferentContentConflicts(t *testing.T) {
	e := newEnv(t)
	key := "ae1-conflict-1"
	first := post(e.url, key, `{"n": 1}`)
	if first.status != http.StatusCreated {
		t.Fatalf("first write: %v", first)
	}
	before, beforeCounts := e.row(key), e.counts()
	second := post(e.url, key, `{"n": 2}`)
	after, afterCounts := e.row(key), e.counts()
	diag := fmt.Sprintf("key %s; first %v; second %v; row before %v after %v; counts before %+v after %+v", key, first, second, before, after, beforeCounts, afterCounts)
	var errBody struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(second.body, &errBody)
	if second.status != http.StatusConflict || errBody.Error != "idempotency_conflict" {
		t.Fatalf("second write was not a conflict: %s", diag)
	}
	if before.id != after.id || before.payload != after.payload || before.hash != after.hash || !bytes.Equal(before.response, after.response) {
		t.Fatalf("the record or receipt changed: %s", diag)
	}
	if afterCounts != (counts{1, 1, 0}) {
		t.Fatalf("rows changed or an orphan record exists: %s", diag)
	}
	t.Logf("key %s: second write with different content -> %d %s; record %d payload %s unchanged; records=1 receipts=1 orphans=0", key, second.status, errBody.Error, after.id, after.payload)
}

// holdReceipt opens a transaction that inserts a record and a receipt for
// key with the hash of body, and returns it uncommitted.
func (e *env) holdReceipt(key, body string) (context.Context, pgx.Tx, int64, []byte) {
	e.t.Helper()
	ctx := context.Background()
	hash, canon := requestHash(e.t, body)
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO records (payload, schema_version) VALUES ($1, 1) RETURNING id`, canon).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	resp := []byte(fmt.Sprintf(`{"id":%d,"heldBy":"test transaction"}`, id))
	if _, err := tx.Exec(ctx, `INSERT INTO receipts (idempotency_key, request_hash, record_id, response) VALUES ($1, $2, $3, $4)`, key, hash, id, resp); err != nil {
		e.t.Fatal(err)
	}
	return ctx, tx, id, resp
}

// waitForLockedAPI polls until one of the API's sessions waits on another
// transaction (the receipt holder), so the test checks the request's own
// wait, not any lock in the database. It gives up after 5 s.
func (e *env) waitForLockedAPI() (string, bool) {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var query string
		err := e.pool.QueryRow(context.Background(), `SELECT query FROM pg_stat_activity
			WHERE datname = $1 AND application_name = $2 AND wait_event_type = 'Lock' AND wait_event = 'transactionid'`,
			e.db.Name, apiApp).Scan(&query)
		if err == nil {
			return query, true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return "", false
}

// A request whose key is held by an open transaction waits on the receipt's
// unique index; it is not raced. The test forces the interleaving and
// checks the request is blocked on a lock before releasing it.
func TestCompetingWriteWaitsForReceiptHolder(t *testing.T) {
	for _, outcome := range []string{"commit", "commit-different-body", "rollback"} {
		t.Run(outcome, func(t *testing.T) {
			e := newEnv(t)
			key, body := "held-"+outcome, `{"n": 3}`
			heldBody := body
			if outcome == "commit-different-body" {
				heldBody = `{"n": 33}`
			}
			ctx, tx, heldID, heldResp := e.holdReceipt(key, heldBody)
			done := make(chan response, 1)
			go func() { done <- post(e.url, key, body) }()

			query, waiting := e.waitForLockedAPI()
			if !waiting {
				_ = tx.Rollback(ctx)
				t.Fatalf("key %s: the API never waited on the receipt holder (counts %+v)", key, e.counts())
			}
			time.Sleep(500 * time.Millisecond)
			select {
			case r := <-done:
				_ = tx.Rollback(ctx)
				t.Fatalf("key %s: the request returned while the receipt was held: %v", key, r)
			default:
			}

			var err error
			if outcome == "rollback" {
				err = tx.Rollback(ctx)
			} else {
				err = tx.Commit(ctx)
			}
			if err != nil {
				t.Fatal(err)
			}
			got := <-done
			c := e.counts()
			diag := fmt.Sprintf("key %s; holder %s record %d response %s; request %v; counts %+v", key, outcome, heldID, heldResp, got, c)
			switch outcome {
			case "commit":
				if got.status != http.StatusCreated || got.replay != "true" || !bytes.Equal(got.body, heldResp) {
					t.Fatalf("after the holder committed, the request did not replay its receipt: %s", diag)
				}
			case "commit-different-body":
				if got.status != http.StatusConflict || !bytes.Contains(got.body, []byte(`"idempotency_conflict"`)) {
					t.Fatalf("after the holder committed a different body, the request was not a conflict: %s", diag)
				}
				if r := e.row(key); r.id != heldID || !bytes.Equal(r.response, heldResp) {
					t.Fatalf("the holder's receipt changed: %v; %s", r, diag)
				}
			case "rollback":
				if got.status != http.StatusCreated || got.replay != "" || receiptID(t, got.body) == heldID {
					t.Fatalf("after the holder rolled back, the request did not create its own record: %s", diag)
				}
			}
			if c != (counts{1, 1, 0}) {
				t.Fatalf("rows: %s", diag)
			}
			t.Logf("key %s: API session waited on the holder (query %q) and was still waiting 500 ms later; holder %s; request -> %v; records=1 receipts=1 orphans=0",
				key, strings.Join(strings.Fields(query), " "), outcome, got)
		})
	}
}

// The database connection dies between the record insert and the receipt
// insert (the backend terminates itself from a test-only trigger). The client
// gets 503 database_unavailable with Retry-After, and nothing is stored.
func TestConnectionLossMidWriteIs503(t *testing.T) {
	e := newEnv(t)
	if _, err := e.pool.Exec(context.Background(), `
		CREATE FUNCTION terminate_self() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			PERFORM pg_terminate_backend(pg_backend_pid());
			RETURN NEW;
		END $$;
		CREATE TRIGGER terminate_self BEFORE INSERT ON receipts FOR EACH ROW
			WHEN (NEW.idempotency_key LIKE 'kill-conn-%') EXECUTE FUNCTION terminate_self();`); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, e.url+"/v1/records", strings.NewReader(`{"n": 6}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Idempotency-Key", "kill-conn-1")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	c := e.counts()
	diag := fmt.Sprintf("response %d Retry-After=%q %s; counts %+v", resp.StatusCode, resp.Header.Get("Retry-After"), bytes.TrimSpace(body), c)
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" || !bytes.Contains(body, []byte(`"database_unavailable"`)) || c != (counts{0, 0, 0}) {
		t.Fatalf("connection loss mid-write: %s", diag)
	}
	if ok := post(e.url, "after-kill", `{"n": 7}`); ok.status != http.StatusCreated {
		t.Fatalf("the pool did not recover: %v", ok)
	}
	t.Logf("key kill-conn-1: backend terminated between the inserts -> %s; next write %s", diag, "201")
}

// A failure between the record insert and the receipt insert leaves
// neither row. The trigger exists only in this test database (plan ID29).
func TestFailureBetweenRecordAndReceiptLeavesNothing(t *testing.T) {
	e := newEnv(t)
	_, err := e.pool.Exec(context.Background(), `
		CREATE FUNCTION inject_receipt_failure() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NOT EXISTS (SELECT 1 FROM records WHERE id = NEW.record_id) THEN
				RAISE EXCEPTION 'the record row was not inserted before the receipt';
			END IF;
			RAISE EXCEPTION 'injected failure between the record and receipt inserts';
		END $$;
		CREATE TRIGGER inject_receipt_failure BEFORE INSERT ON receipts FOR EACH ROW
			WHEN (NEW.idempotency_key LIKE 'inject-fail-%') EXECUTE FUNCTION inject_receipt_failure();`)
	if err != nil {
		t.Fatal(err)
	}
	key := "inject-fail-1"
	r := post(e.url, key, `{"n": 4}`)
	c := e.counts()
	diag := fmt.Sprintf("key %s; response %v; counts %+v", key, r, c)
	if r.status != http.StatusInternalServerError || c != (counts{0, 0, 0}) {
		t.Fatalf("failed write left rows or answered wrongly: %s", diag)
	}

	_, err = store.New(e.pool).Create(context.Background(), store.CreateRequest{Key: key, Hash: "h", Payload: []byte(`{}`),
		Render: func(store.Record) ([]byte, error) { return []byte(`{}`), nil }})
	if err == nil || !strings.Contains(err.Error(), "injected failure between the record and receipt inserts") {
		t.Fatalf("store error %v does not come from the injected failure", err)
	}
	if c := e.counts(); c != (counts{0, 0, 0}) {
		t.Fatalf("rows after the direct call: %+v", c)
	}
	if ok := post(e.url, "after-failure", `{"n": 5}`); ok.status != http.StatusCreated {
		t.Fatalf("a normal write after the failure: %v", ok)
	}
	t.Logf("key %s: %v; store error: %v; records=0 receipts=0 after the failure", key, r, err)
}

func schemaSnapshot(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var s string
	err := pool.QueryRow(context.Background(), `SELECT string_agg(table_name || '.' || column_name || ':' || data_type || ':' || is_nullable, ',' ORDER BY table_name, ordinal_position)
		FROM information_schema.columns WHERE table_schema = 'public'`).Scan(&s)
	if err != nil {
		t.Fatal(err)
	}
	var versions string
	if err := pool.QueryRow(context.Background(), `SELECT string_agg(version || ':' || name, ',' ORDER BY version) FROM schema_migrations`).Scan(&versions); err != nil {
		t.Fatal(err)
	}
	return s + " | " + versions
}

func TestMigrateTwiceChangesNothing(t *testing.T) {
	db := testutil.NewDatabase(t)
	pool := db.Pool(t, "records-test")
	first, err := store.Migrate(context.Background(), db.Conn(t))
	if err != nil || len(first) != 1 || first[0] != 1 {
		t.Fatalf("first migrate applied %v, %v", first, err)
	}
	before := schemaSnapshot(t, pool)
	second, err := store.Migrate(context.Background(), db.Conn(t))
	if err != nil || len(second) != 0 {
		t.Fatalf("second migrate applied %v, %v", second, err)
	}
	if after := schemaSnapshot(t, pool); after != before {
		t.Fatalf("schema changed:\nbefore %s\nafter  %s", before, after)
	}
	t.Logf("first migrate applied %v, second applied %v; schema: %s", first, second, before)
}

func TestReadinessAgainstARealDatabase(t *testing.T) {
	db := testutil.NewDatabase(t)
	s := store.New(db.Pool(t, "records-test"))
	ctx := context.Background()
	if err := s.Ready(ctx); !errors.Is(err, store.ErrSchemaMismatch) {
		t.Fatalf("unmigrated database: %v, want ErrSchemaMismatch", err)
	}
	if _, err := store.Migrate(ctx, db.Conn(t)); err != nil {
		t.Fatal(err)
	}
	if err := s.Ready(ctx); err != nil {
		t.Fatalf("migrated database: %v", err)
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	cfg, err := pgxpool.ParseConfig("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig = db.Config.Copy()
	cfg.ConnConfig.Host, cfg.ConnConfig.Port = "127.0.0.1", uint16(port)
	down, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer down.Close()
	tctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := store.New(down).Ready(tctx); !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("database not listening: %v, want ErrUnavailable", err)
	}
	t.Log("readiness: unmigrated -> schema mismatch; migrated -> ready; nothing listening -> unavailable")
}

// A write that waits for a receipt holder past its deadline answers 503
// write_timeout, not database_unavailable, and stores nothing of its own;
// the retry after the holder commits replays the holder's receipt.
func TestLockWaitPastTheDeadlineIsWriteTimeout(t *testing.T) {
	e := newEnv(t)
	key, body := "held-too-long", `{"n": 8}`
	ctx, tx, heldID, heldResp := e.holdReceipt(key, body)
	start := time.Now()
	got := post(e.url, key, body)
	took := time.Since(start)
	var errBody struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(got.body, &errBody)
	if got.status != http.StatusServiceUnavailable || errBody.Error != "write_timeout" || took < 4*time.Second {
		_ = tx.Rollback(ctx)
		t.Fatalf("key %s: %v after %v, want 503 write_timeout after the 5 s deadline", key, got, took)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if c := e.counts(); c != (counts{1, 1, 0}) {
		t.Fatalf("the timed-out write left rows: %+v", c)
	}
	retry := post(e.url, key, body)
	if retry.status != http.StatusCreated || retry.replay != "true" || !bytes.Equal(retry.body, heldResp) {
		t.Fatalf("retry after the holder committed: %v (holder record %d)", retry, heldID)
	}
	t.Logf("key %s: waited %v on the holder -> %v; after the holder committed the retry replayed its receipt; records=1 receipts=1 orphans=0", key, took.Round(time.Millisecond), got)
}
