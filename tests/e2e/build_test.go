//go:build e2e

// Package e2e runs inside dev against the compose registry (make up first).
package e2e

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
)

const repoRoot = "../.."

// koBuild runs scripts/ko-build.sh and returns the pushed image reference,
// which always ends in @sha256:<digest>.
func koBuild(t *testing.T, id string, env ...string) string {
	t.Helper()
	cmd := exec.Command("scripts/ko-build.sh", id)
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("ko-build.sh %s: %v\n%s", id, err, stderr.String())
	}
	ref := strings.TrimSpace(string(out))
	if _, err := name.NewDigest(ref, name.Insecure); err != nil {
		t.Fatalf("ko-build.sh %s printed %q, not a digest reference: %v", id, ref, err)
	}
	return ref
}

func digestOf(ref string) string { return ref[strings.LastIndex(ref, "@")+1:] }

// The second build uses an empty Go build cache, so an equal digest comes
// from the inputs, not from reusing the first build's objects.
func TestSameCommitGivesSameDigest(t *testing.T) {
	t.Logf("commit %s", git(t, "rev-parse", "HEAD"))
	first := koBuild(t, "records")
	second := koBuild(t, "records", "GOCACHE="+t.TempDir())
	t.Logf("build 1: %s", first)
	t.Logf("build 2 (empty GOCACHE): %s", second)
	if digestOf(first) != digestOf(second) {
		t.Fatalf("digests differ: %s vs %s", first, second)
	}
}

func TestDrillbadBuildDiffersAndCarriesItsTag(t *testing.T) {
	good := koBuild(t, "records")
	bad := koBuild(t, "records-drillbad")
	t.Logf("records:          %s", good)
	t.Logf("records-drillbad: %s", bad)
	if digestOf(good) == digestOf(bad) {
		t.Fatalf("records-drillbad has the same digest as records: %s", digestOf(bad))
	}
	if !strings.Contains(buildInfo(t, bad), "-tags=drillbad") {
		t.Fatal("records-drillbad binary was not built with -tags=drillbad")
	}
	if strings.Contains(buildInfo(t, good), "drillbad") {
		t.Fatal("records binary mentions drillbad")
	}
}

func TestPullByDigest(t *testing.T) {
	ref := koBuild(t, "records")
	d, err := name.NewDigest(ref, name.Insecure)
	if err != nil {
		t.Fatal(err)
	}
	img, err := remote.Image(d)
	if err != nil {
		t.Fatalf("pull %s: %v", ref, err)
	}
	got, err := img.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != d.DigestStr() {
		t.Fatalf("pulled digest %s, asked for %s", got, d.DigestStr())
	}

	missing := fmt.Sprintf("%s@sha256:%x", d.Context(), sha256.Sum256([]byte("no such image")))
	md, err := name.NewDigest(missing, name.Insecure)
	if err != nil {
		t.Fatal(err)
	}
	_, err = remote.Image(md)
	var terr *transport.Error
	if !errors.As(err, &terr) || terr.StatusCode != http.StatusNotFound {
		t.Fatalf("pull of unknown digest returned %v, want a 404 transport error", err)
	}
	t.Logf("unknown digest: %v", err)
}

// The base image is served from the local registry at the digest .ko.yaml pins.
func TestBaseIsMirrored(t *testing.T) {
	base := koYAMLBase(t)
	d, err := name.NewDigest(base, name.Insecure)
	if err != nil {
		t.Fatalf(".ko.yaml base %q: %v", base, err)
	}
	desc, err := remote.Head(d)
	if err != nil {
		t.Fatalf("base %s is not in the local registry: %v", base, err)
	}
	if desc.Digest.String() != d.DigestStr() {
		t.Fatalf("registry has %s for %s", desc.Digest, base)
	}
}

// buildInfo pulls the image by digest, extracts the ko binary and returns
// `go version -m` for it.
func buildInfo(t *testing.T, ref string) string {
	t.Helper()
	d, err := name.NewDigest(ref, name.Insecure)
	if err != nil {
		t.Fatal(err)
	}
	img, err := remote.Image(d)
	if err != nil {
		t.Fatal(err)
	}
	rc := mutate.Extract(img)
	defer func() { _ = rc.Close() }()
	tr := tar.NewReader(rc)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			t.Fatalf("%s has no ko-app/records", ref)
		}
		if err != nil {
			t.Fatal(err)
		}
		// ko writes this entry with an absolute path.
		if strings.TrimLeft(path.Clean(h.Name), "/") != "ko-app/records" {
			continue
		}
		bin := filepath.Join(t.TempDir(), "records")
		f, err := os.OpenFile(bin, os.O_CREATE|os.O_WRONLY, 0o755)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(f, tr); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("go", "version", "-m", bin).CombinedOutput()
		if err != nil {
			t.Fatalf("go version -m: %v\n%s", err, out)
		}
		return string(out)
	}
}

func koYAMLBase(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot, ".ko.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "defaultBaseImage: "); ok {
			return strings.TrimSpace(v)
		}
	}
	t.Fatal(".ko.yaml has no defaultBaseImage")
	return ""
}

func git(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}
