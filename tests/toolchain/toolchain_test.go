// Package toolchain checks that the dev image carries every pinned tool at the
// version pinned in the Dockerfile. It runs inside `dev`.
package toolchain

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// pins reads `ARG NAME=value` lines from the Dockerfile, the only place the
// tool versions are written down.
func pins(t *testing.T) map[string]string {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got := map[string]string{}
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if name, value, ok := strings.Cut(strings.TrimPrefix(line, "ARG "), "="); ok && strings.HasPrefix(line, "ARG ") {
			got[name] = value
		}
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestPinnedToolVersions(t *testing.T) {
	p := pins(t)
	tools := []struct {
		pin  string
		args []string
		want func(v string) string // expected substring of the output
	}{
		{"GO_VERSION", []string{"go", "version"}, func(v string) string { return "go" + v + " " }},
		{"KO_VERSION", []string{"ko", "version"}, func(v string) string { return v }},
		{"GGCR_VERSION", []string{"crane", "version"}, func(v string) string { return v }},
		{"HELM_VERSION", []string{"helm", "version", "--short"}, func(v string) string { return "v" + v + "+" }},
		{"KUBECONFORM_VERSION", []string{"kubeconform", "-v"}, func(v string) string { return "v" + v }},
		{"PROMETHEUS_VERSION", []string{"promtool", "--version"}, func(v string) string { return "version " + v + " " }},
		{"GOLANGCI_LINT_VERSION", []string{"golangci-lint", "--version"}, func(v string) string { return "version " + v + " " }},
		{"ACTIONLINT_VERSION", []string{"actionlint", "-version"}, func(v string) string { return v }},
		{"PG_CLIENT_VERSION", []string{"pg_dump", "--version"}, func(v string) string { return "(PostgreSQL) 17." }},
	}
	for _, tool := range tools {
		t.Run(tool.args[0], func(t *testing.T) {
			v, ok := p[tool.pin]
			if !ok || v == "" {
				t.Fatalf("Dockerfile has no ARG %s", tool.pin)
			}
			out, err := exec.Command(tool.args[0], tool.args[1:]...).CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %v\n%s", tool.args, err, out)
			}
			if want := tool.want(v); !strings.Contains(string(out), want) {
				t.Fatalf("%v printed %q, want it to contain %q (pin %s=%s)", tool.args, out, want, tool.pin, v)
			}
			t.Logf("%s", strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0])
		})
	}
	if want := "go" + p["GO_VERSION"]; runtime.Version() != want {
		t.Fatalf("test binary built by %s, want %s", runtime.Version(), want)
	}
}

// The pg_dump major must match the PostgreSQL server (17), and the Debian
// package version must be the pinned one.
func TestPgDumpPackagePin(t *testing.T) {
	v := pins(t)["PG_CLIENT_VERSION"]
	out, err := exec.Command("dpkg-query", "-W", "-f=${Version}", "postgresql-client-17").CombinedOutput()
	if err != nil {
		t.Fatalf("dpkg-query: %v\n%s", err, out)
	}
	if string(out) != v {
		t.Fatalf("postgresql-client-17 is %q, want %q", out, v)
	}
}

// Files the dev user creates in the bind mount belong to the host user, so
// the host can edit, commit and delete them.
func TestRunsAsHostUser(t *testing.T) {
	want := os.Getenv("HOST_UID")
	if want == "" {
		t.Fatal("HOST_UID is not set; run through docker compose")
	}
	f, err := os.CreateTemp(".", ".owner-check-")
	if err != nil {
		t.Fatal(err)
	}
	name := f.Name()
	f.Close()
	defer os.Remove(name)
	if got := uidOf(t, name); got != want {
		t.Fatalf("file created in the bind mount is owned by uid %s, want host uid %s", got, want)
	}
	if got := strings.TrimSpace(run(t, "id", "-u")); got != want {
		t.Fatalf("id -u = %s, want %s", got, want)
	}
}

func uidOf(t *testing.T, path string) string {
	t.Helper()
	return strings.TrimSpace(run(t, "stat", "-c", "%u", path))
}

func run(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return string(out)
}

// dev holds operator credentials only: ops-secrets is mounted read-only, and
// the bootstrap and node secret volumes are not mounted at all (plan KTD9).
func TestDevSeesOnlyOpsSecrets(t *testing.T) {
	mounts, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		t.Fatal(err)
	}
	mounted := map[string]string{} // mount point -> mount options
	for _, line := range strings.Split(string(mounts), "\n") {
		f := strings.Fields(line)
		if len(f) > 5 && strings.HasPrefix(f[4], "/secrets") {
			mounted[f[4]] = f[5]
		}
	}
	if opts, ok := mounted["/secrets/ops"]; !ok || !strings.HasPrefix(opts, "ro") {
		t.Fatalf("/secrets/ops mount options %q (mounted=%v), want read-only", opts, ok)
	}
	if len(mounted) != 1 {
		t.Fatalf("secret mounts %v, want only /secrets/ops", mounted)
	}
	for _, name := range []string{"platform-ops", "restore-db-superuser", "node-admin-token"} {
		if b, err := os.ReadFile("/secrets/ops/" + name); err != nil || len(b) == 0 {
			t.Errorf("cannot read ops secret %s: %v", name, err)
		}
	}
	for _, dir := range []string{"/secrets/bootstrap", "/secrets/node"} {
		entries, _ := os.ReadDir(dir)
		if len(entries) != 0 {
			t.Errorf("%s is visible in dev with %d entries", dir, len(entries))
		}
	}
	if err := os.WriteFile("/secrets/ops/write-probe", []byte("x"), 0o600); err == nil {
		os.Remove("/secrets/ops/write-probe")
		t.Fatal("dev could write into ops-secrets")
	}
}
