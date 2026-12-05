// Package testutil holds helpers for the record service's integration
// tests. It is imported only by tests.
package testutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Database is one throwaway database on the compose postgres.
type Database struct {
	Name   string
	Config *pgx.ConnConfig
}

// opsConfig connects as platform_ops, the only role dev has a credential
// for (plan KTD9), using the password from ops-secrets.
func opsConfig(t *testing.T, db string) *pgx.ConnConfig {
	t.Helper()
	pw, err := os.ReadFile("/secrets/ops/platform-ops")
	if err != nil {
		t.Fatalf("integration tests run in dev with ops-secrets mounted: %v", err)
	}
	host := os.Getenv("PGHOST")
	if host == "" {
		host = "postgres"
	}
	cfg, err := pgx.ParseConfig(fmt.Sprintf("host=%s user=platform_ops dbname=%s sslmode=disable connect_timeout=5", host, db))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Password = strings.TrimSpace(string(pw))
	return cfg
}

// NewDatabase creates a database with a unique name for this test and drops
// that database, and only that one, when the test ends.
func NewDatabase(t *testing.T) *Database {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("records_it_%d_%s", time.Now().Unix(), hex.EncodeToString(suffix))
	admin, err := pgx.ConnectConfig(ctx, opsConfig(t, "postgres"))
	if err != nil {
		t.Fatalf("connect as platform_ops: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatalf("create database %s: %v", name, err)
	}
	_ = admin.Close(ctx)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		admin, err := pgx.ConnectConfig(ctx, opsConfig(t, "postgres"))
		if err != nil {
			t.Errorf("drop database %s: %v", name, err)
			return
		}
		defer func() { _ = admin.Close(ctx) }()
		if _, err := admin.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Errorf("drop database %s: %v", name, err)
		}
	})
	return &Database{Name: name, Config: opsConfig(t, name)}
}

// Pool opens a pool on the database, closed when the test ends. Its
// sessions carry application name app, so a test can find them in
// pg_stat_activity.
func (d *Database) Pool(t *testing.T, app string) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig = d.Config.Copy()
	cfg.ConnConfig.RuntimeParams["application_name"] = app
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// Conn opens one connection, closed when the test ends.
func (d *Database) Conn(t *testing.T) *pgx.Conn {
	t.Helper()
	conn, err := pgx.ConnectConfig(context.Background(), d.Config.Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}
