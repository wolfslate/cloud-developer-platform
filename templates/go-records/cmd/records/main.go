// Command records is the record service template.
//
//	records          serve the API (the image's default)
//	records migrate  apply the embedded schema migrations and exit
//
// Configuration comes only from the environment (plan KTD1, KTD9):
// LISTEN_ADDR and ADMIN_ADDR, LOG_LEVEL, DATABASE_HOST, DATABASE_PORT, DATABASE_NAME,
// DATABASE_USER, and DATABASE_PASSWORD_FILE, the path of a file holding the
// password. The password itself is never in the environment or the logs.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"

	"ch.local/cloud-developer-platform/templates/go-records/internal/api"
	"ch.local/cloud-developer-platform/templates/go-records/internal/store"
)

func main() {
	// LOG_LEVEL (debug, info, warn, error) is the manifest's configuration.
	var level slog.Level
	if err := level.UnmarshalText([]byte(env("LOG_LEVEL", "info"))); err != nil {
		level = slog.LevelInfo
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})))
	var err error
	switch {
	case len(os.Args) == 1 || (len(os.Args) == 2 && os.Args[1] == "serve"):
		err = serve()
	case len(os.Args) == 2 && os.Args[1] == "migrate":
		err = migrate()
	default:
		fmt.Fprintln(os.Stderr, "usage: records [serve|migrate]")
		os.Exit(2)
	}
	if err != nil {
		slog.Error("records failed", "error", err)
		os.Exit(1)
	}
}

// connConfig builds the connection settings from the environment.
func connConfig() (*pgx.ConnConfig, error) {
	cfg, err := pgx.ParseConfig("")
	if err != nil {
		return nil, err
	}
	cfg.Host = env("DATABASE_HOST", "localhost")
	port, err := strconv.ParseUint(env("DATABASE_PORT", "5432"), 10, 16)
	if err != nil {
		return nil, fmt.Errorf("DATABASE_PORT: %w", err)
	}
	cfg.Port = uint16(port)
	cfg.Database = os.Getenv("DATABASE_NAME")
	cfg.User = os.Getenv("DATABASE_USER")
	if cfg.Database == "" || cfg.User == "" {
		return nil, errors.New("DATABASE_NAME and DATABASE_USER are required")
	}
	if path := os.Getenv("DATABASE_PASSWORD_FILE"); path != "" {
		pw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("DATABASE_PASSWORD_FILE: %w", err)
		}
		cfg.Password = strings.TrimRight(string(pw), "\r\n")
	}
	cfg.RuntimeParams["application_name"] = "records"
	cfg.ConnectTimeout = 5 * time.Second
	return cfg, nil
}

func migrate() error {
	cfg, err := connConfig()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	applied, err := store.Migrate(ctx, conn)
	if err != nil {
		return err
	}
	slog.Info("migrations applied", "applied", applied, "schemaVersion", store.SchemaVersion)
	return nil
}

func serve() error {
	cfg, err := connConfig()
	if err != nil {
		return err
	}
	poolCfg, err := pgxpool.ParseConfig("")
	if err != nil {
		return err
	}
	poolCfg.ConnConfig = cfg
	poolCfg.MaxConns = 8
	// The pool connects lazily, so the service starts and reports not ready
	// while the database is down.
	pool, err := pgxpool.NewWithConfig(context.Background(), poolCfg)
	if err != nil {
		return err
	}
	defer pool.Close()

	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}), poolCollector{pool})
	srv := api.New(store.New(pool), reg)

	public := newServer(env("LISTEN_ADDR", ":8080"), srv.Handler())
	admin := newServer(env("ADMIN_ADDR", "127.0.0.1:8081"), srv.AdminHandler())
	errs := make(chan error, 2)
	for _, s := range []*http.Server{public, admin} {
		go func() {
			slog.Info("listening", "addr", s.Addr)
			if err := s.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				errs <- err
			}
		}()
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	select {
	case err := <-errs:
		return err
	case sig := <-stop:
		slog.Info("shutting down", "signal", sig.String())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return errors.Join(public.Shutdown(ctx), admin.Shutdown(ctx))
}

// newServer bounds every phase of a connection, so a slow or stalled client
// cannot hold a request open past the handlers' own deadlines.
func newServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// poolCollector exports the connection pool's state.
type poolCollector struct{ pool *pgxpool.Pool }

var (
	poolAcquired = prometheus.NewDesc("records_db_pool_acquired_conns", "Connections in use.", nil, nil)
	poolIdle     = prometheus.NewDesc("records_db_pool_idle_conns", "Idle connections.", nil, nil)
	poolTotal    = prometheus.NewDesc("records_db_pool_total_conns", "Open connections.", nil, nil)
	poolMax      = prometheus.NewDesc("records_db_pool_max_conns", "Connection limit.", nil, nil)
)

func (poolCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- poolAcquired
	ch <- poolIdle
	ch <- poolTotal
	ch <- poolMax
}

func (c poolCollector) Collect(ch chan<- prometheus.Metric) {
	st := c.pool.Stat()
	ch <- prometheus.MustNewConstMetric(poolAcquired, prometheus.GaugeValue, float64(st.AcquiredConns()))
	ch <- prometheus.MustNewConstMetric(poolIdle, prometheus.GaugeValue, float64(st.IdleConns()))
	ch <- prometheus.MustNewConstMetric(poolTotal, prometheus.GaugeValue, float64(st.TotalConns()))
	ch <- prometheus.MustNewConstMetric(poolMax, prometheus.GaugeValue, float64(st.MaxConns()))
}
