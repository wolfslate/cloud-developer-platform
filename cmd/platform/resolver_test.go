package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ch.local/cloud-developer-platform/internal/contracts"
)

const digest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// fakeRegistry answers the Docker registry API for one known digest.
func fakeRegistry(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v2/":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodHead && r.URL.Path == "/v2/ch/records/manifests/"+digest:
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Docker-Content-Digest", digest)
			w.Header().Set("Content-Length", "2")
			w.WriteHeader(http.StatusOK)
		default:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errors":[{"code":"MANIFEST_UNKNOWN","message":"manifest unknown"}]}`))
		}
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

func closedAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

func TestRegistryResolver(t *testing.T) {
	host := fakeRegistry(t)
	r := liveResolver{}
	ctx := context.Background()
	if err := r.ImageExists(ctx, host+"/ch/records@"+digest); err != nil {
		t.Fatalf("known digest: %v", err)
	}
	other := "sha256:" + strings.Repeat("b", 64)
	if err := r.ImageExists(ctx, host+"/ch/records@"+other); !errors.Is(err, contracts.ErrNotFound) {
		t.Fatalf("unknown digest: got %v, want ErrNotFound", err)
	}
	if err := r.ImageExists(ctx, closedAddr(t)+"/ch/records@"+digest); !errors.Is(err, contracts.ErrUnreachable) {
		t.Fatalf("closed port: got %v, want ErrUnreachable", err)
	}
}

func TestNodeResolver(t *testing.T) {
	var gotAuth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = append(gotAuth, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/v1/secrets/records-db-app":
			_, _ = w.Write([]byte(`{"name":"records-db-app","version":1}`))
		case "/v1/secrets/broken":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("admin-token-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := liveResolver{nodeURL: srv.URL, tokenFile: token}
	ctx := context.Background()
	if err := r.SecretExists(ctx, "records-db-app"); err != nil {
		t.Fatalf("known secret: %v", err)
	}
	if err := r.SecretExists(ctx, "missing"); !errors.Is(err, contracts.ErrNotFound) {
		t.Fatalf("unknown secret: got %v, want ErrNotFound", err)
	}
	if err := r.SecretExists(ctx, "broken"); !errors.Is(err, contracts.ErrUnreachable) {
		t.Fatalf("server error: got %v, want ErrUnreachable", err)
	}
	if gotAuth[0] != "Bearer admin-token-value" {
		t.Fatalf("Authorization %q, want the token from the file", gotAuth[0])
	}
	down := liveResolver{nodeURL: "http://" + closedAddr(t), tokenFile: token}
	if err := down.SecretExists(ctx, "records-db-app"); !errors.Is(err, contracts.ErrUnreachable) {
		t.Fatalf("closed port: got %v, want ErrUnreachable", err)
	}
	noToken := liveResolver{nodeURL: srv.URL, tokenFile: filepath.Join(t.TempDir(), "absent")}
	if err := noToken.SecretExists(ctx, "records-db-app"); !errors.Is(err, contracts.ErrUnreachable) || strings.Contains(err.Error(), "admin-token-value") {
		t.Fatalf("missing token file: got %v, want ErrUnreachable", err)
	}
}
