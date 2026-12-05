//go:build integration

// Package integration runs against the compose postgres from inside dev.
package integration

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// connect logs in as platform_ops, the only database role dev has a
// credential for (plan KTD9).
func connect(t *testing.T, ctx context.Context, db string) *pgx.Conn {
	t.Helper()
	pw, err := os.ReadFile("/secrets/ops/platform-ops")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := pgx.ParseConfig(fmt.Sprintf("host=postgres user=platform_ops dbname=%s sslmode=disable", db))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Password = string(pw)
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("platform_ops cannot log in to %s: %v", db, err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func TestPlatformOpsRole(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn := connect(t, ctx, "postgres")

	var super, createdb bool
	if err := conn.QueryRow(ctx, `SELECT rolsuper, rolcreatedb FROM pg_roles WHERE rolname = current_user`).Scan(&super, &createdb); err != nil {
		t.Fatal(err)
	}
	if super || !createdb {
		t.Fatalf("platform_ops rolsuper=%v rolcreatedb=%v, want false/true", super, createdb)
	}
	var roles string
	if err := conn.QueryRow(ctx, `SELECT coalesce(string_agg(b.rolname, ','), '') FROM pg_auth_members m JOIN pg_roles b ON b.oid = m.roleid JOIN pg_roles r ON r.oid = m.member WHERE r.rolname = current_user`).Scan(&roles); err != nil {
		t.Fatal(err)
	}
	if roles != "" {
		t.Fatalf("platform_ops is a member of %q, want no roles (no pg_read_all_data)", roles)
	}
	t.Logf("logged in as platform_ops with the ops-secrets password: rolsuper=%v rolcreatedb=%v member of roles=%q", super, createdb, roles)

	t.Run("creates and drops a database", func(t *testing.T) {
		name := fmt.Sprintf("m0_ops_check_%d", time.Now().UnixNano())
		if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
			t.Fatal(err)
		}
		other := connect(t, ctx, name)
		if _, err := other.Exec(ctx, "CREATE TABLE t (id int)"); err != nil {
			t.Fatalf("cannot use its own database: %v", err)
		}
		// DROP DATABASE refuses while a session is connected to it.
		if err := other.Close(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, "DROP DATABASE "+name); err != nil {
			t.Fatal(err)
		}
		t.Logf("created database %s, created a table in it, dropped it", name)
	})

	// pg_authid holds every role's password verifier.
	t.Run("cannot read password verifiers", func(t *testing.T) {
		var n int
		err := conn.QueryRow(ctx, "SELECT count(*) FROM pg_authid WHERE rolpassword IS NOT NULL").Scan(&n)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Fatalf("SELECT from pg_authid returned %v (count %d), want insufficient_privilege (42501)", err, n)
		}
		t.Logf("SELECT FROM pg_authid: SQLSTATE %s (%s)", pgErr.Code, pgErr.Message)
	})

	// platform_canary is owned by postgres (deploy/compose/postgres-init).
	t.Run("reads but cannot write a table it does not own", func(t *testing.T) {
		var n int
		if err := conn.QueryRow(ctx, "SELECT count(*) FROM platform_canary").Scan(&n); err != nil {
			t.Fatalf("the table-level SELECT grant should allow reading: %v", err)
		}
		_, err := conn.Exec(ctx, "INSERT INTO platform_canary (note) VALUES ('platform_ops write')")
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Fatalf("insert returned %v, want insufficient_privilege (42501)", err)
		}
		var after int
		if err := conn.QueryRow(ctx, "SELECT count(*) FROM platform_canary").Scan(&after); err != nil {
			t.Fatal(err)
		}
		if after != n {
			t.Fatalf("row count changed from %d to %d", n, after)
		}
		t.Logf("INSERT INTO platform_canary: SQLSTATE %s (%s); row count %d before, %d after", pgErr.Code, pgErr.Message, n, after)
	})
}
