// Package restore is `make restore-drill` (plan U13, KTD14): back up the
// records database at a quiet boundary, restore it into a separate empty
// server, deploy a test instance of the service against it, verify it, and
// measure RTO and RPO.
package restore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"ch.local/cloud-developer-platform/internal/report"
)

// Record and Receipt are the rows the logical checksum covers, in a form
// both servers produce identically.
type Record struct {
	ID            int64
	SchemaVersion int
	Payload       string // payload::text (jsonb's normalised text)
	CreatedAt     time.Time
}

// Receipt is one idempotency receipt.
type Receipt struct {
	Key         string
	RequestHash string
	RecordID    int64
	Response    []byte
	CreatedAt   time.Time
}

// Summary is what the drill compares between source and target (R23).
type Summary struct {
	Records       int64             `json:"records"`
	Receipts      int64             `json:"receipts"`
	MaxID         int64             `json:"maxId"`
	SequenceLast  int64             `json:"sequenceLast"`
	SchemaVersion int               `json:"schemaVersion"`
	Checksum      string            `json:"checksum"`
	IDs           []int64           `json:"-"`
	Responses     map[string][]byte `json:"-"` // receipt key -> stored response
}

// Checksum is SHA-256 over the records in ID order, then the receipts in key
// order (bytewise), each row as one tab-separated line with the timestamps
// in UTC nanoseconds and the response in hex (KTD14 step 3).
type Checksum struct{ h hash.Hash }

// NewChecksum starts a checksum.
func NewChecksum() *Checksum { return &Checksum{h: sha256.New()} }

// AddRecord adds a record row.
func (c *Checksum) AddRecord(r Record) {
	fmt.Fprintf(c.h, "records\t%d\t%d\t%s\t%s\n", r.ID, r.SchemaVersion, r.Payload, r.CreatedAt.UTC().Format(time.RFC3339Nano))
}

// AddReceipt adds a receipt row.
func (c *Checksum) AddReceipt(r Receipt) {
	fmt.Fprintf(c.h, "receipts\t%s\t%s\t%d\t%s\t%s\n", r.Key, r.RequestHash, r.RecordID, hex.EncodeToString(r.Response), r.CreatedAt.UTC().Format(time.RFC3339Nano))
}

// Sum is "sha256:<hex>".
func (c *Checksum) Sum() string { return "sha256:" + hex.EncodeToString(c.h.Sum(nil)) }

// Summarise reads both tables, the sequence and the schema version over one
// connection, inside one read-only repeatable-read transaction, so every
// figure describes the same snapshot.
func Summarise(ctx context.Context, conn *pgx.Conn) (Summary, error) {
	var s Summary
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return s, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	c := NewChecksum()
	rows, err := tx.Query(ctx, `SELECT id, schema_version, payload::text, created_at FROM records ORDER BY id`)
	if err != nil {
		return s, err
	}
	for rows.Next() {
		var r Record
		if err := rows.Scan(&r.ID, &r.SchemaVersion, &r.Payload, &r.CreatedAt); err != nil {
			return s, err
		}
		c.AddRecord(r)
		s.Records++
		s.IDs = append(s.IDs, r.ID)
		if r.ID > s.MaxID {
			s.MaxID = r.ID
		}
	}
	if err := rows.Err(); err != nil {
		return s, err
	}
	s.Responses = map[string][]byte{}
	rows, err = tx.Query(ctx, `SELECT idempotency_key, request_hash, record_id, response, created_at FROM receipts ORDER BY idempotency_key COLLATE "C"`)
	if err != nil {
		return s, err
	}
	for rows.Next() {
		var r Receipt
		if err := rows.Scan(&r.Key, &r.RequestHash, &r.RecordID, &r.Response, &r.CreatedAt); err != nil {
			return s, err
		}
		c.AddReceipt(r)
		s.Receipts++
		s.Responses[r.Key] = r.Response
	}
	if err := rows.Err(); err != nil {
		return s, err
	}
	s.Checksum = c.Sum()
	var seq string
	if err := tx.QueryRow(ctx, `SELECT pg_get_serial_sequence('records', 'id')`).Scan(&seq); err != nil {
		return s, err
	}
	var last int64
	var called bool
	if err := tx.QueryRow(ctx, `SELECT last_value, is_called FROM `+pgx.Identifier{seqSchema(seq), seqName(seq)}.Sanitize()).Scan(&last, &called); err != nil {
		return s, err
	}
	if called {
		s.SequenceLast = last
	}
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM schema_migrations`).Scan(&s.SchemaVersion); err != nil {
		return s, err
	}
	return s, nil
}

// seqSchema and seqName split pg_get_serial_sequence's "schema.name".
func seqSchema(q string) string {
	for i := 0; i < len(q); i++ {
		if q[i] == '.' {
			return q[:i]
		}
	}
	return "public"
}

func seqName(q string) string {
	for i := 0; i < len(q); i++ {
		if q[i] == '.' {
			return q[i+1:]
		}
	}
	return q
}

// Compare checks the target against the source boundary (R23): schema
// version, record identities (and the missing ones by ID), row counts, the
// logical checksum and the sequence state.
func Compare(src, dst Summary) []report.Check {
	missing, extra := diffIDs(src.IDs, dst.IDs)
	checks := []report.Check{
		{Name: "schema version", Pass: src.SchemaVersion == dst.SchemaVersion, Detail: fmt.Sprintf("source %d, target %d", src.SchemaVersion, dst.SchemaVersion)},
		{Name: "record identities", Pass: len(missing) == 0 && len(extra) == 0, Detail: fmt.Sprintf("%d IDs; missing on the target %s; extra on the target %s", len(src.IDs), ids(missing), ids(extra))},
		{Name: "row counts", Pass: src.Records == dst.Records && src.Receipts == dst.Receipts, Detail: fmt.Sprintf("records %d/%d, receipts %d/%d (source/target)", src.Records, dst.Records, src.Receipts, dst.Receipts)},
		{Name: "logical checksum", Pass: src.Checksum == dst.Checksum, Detail: fmt.Sprintf("source %s, target %s", src.Checksum, dst.Checksum)},
		{Name: "sequence state", Pass: dst.SequenceLast >= src.MaxID && dst.SequenceLast >= src.SequenceLast, Detail: fmt.Sprintf("target sequence at %d, source max ID %d, source sequence %d", dst.SequenceLast, src.MaxID, src.SequenceLast)},
	}
	return checks
}

func diffIDs(a, b []int64) (onlyA, onlyB []int64) {
	in := func(xs []int64) map[int64]bool {
		m := map[int64]bool{}
		for _, x := range xs {
			m[x] = true
		}
		return m
	}
	ma, mb := in(a), in(b)
	for _, x := range a {
		if !mb[x] {
			onlyA = append(onlyA, x)
		}
	}
	for _, x := range b {
		if !ma[x] {
			onlyB = append(onlyB, x)
		}
	}
	sort.Slice(onlyA, func(i, j int) bool { return onlyA[i] < onlyA[j] })
	sort.Slice(onlyB, func(i, j int) bool { return onlyB[i] < onlyB[j] })
	return onlyA, onlyB
}

func ids(xs []int64) string {
	if len(xs) == 0 {
		return "none"
	}
	return fmt.Sprint(xs)
}
