// Package toolchain checks that the dev image carries every pinned tool at the
// version pinned in the Dockerfile. It runs inside `dev`.
package toolchain

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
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
	defer func() { _ = f.Close() }()
	got := map[string]string{}
	s := bufio.NewScanner(f)
	for s.Scan() {
		arg, ok := strings.CutPrefix(strings.TrimSpace(s.Text()), "ARG ")
		if !ok {
			continue
		}
		if name, value, ok := strings.Cut(arg, "="); ok {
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

// dev runs as the host user, so files it creates belong to the host user.
// HOST_UID comes from the same compose variable as the container's user, so
// this cannot prove the variable was propagated; check-compose compares the
// container's user with the host's own `id -u`.
func TestRunsAsHostUser(t *testing.T) {
	want := os.Getenv("HOST_UID")
	if want == "" {
		t.Fatal("HOST_UID is not set; run through docker compose")
	}
	if got := strconv.Itoa(os.Geteuid()); got != want {
		t.Fatalf("effective uid %s, want HOST_UID %s", got, want)
	}
	t.Logf("effective uid %d, HOST_UID %s", os.Geteuid(), want)

	// The named-volume mount points sit on a real Linux filesystem, so their
	// owners are meaningful.
	for _, dir := range []string{"/home/dev/.cache", "/home/dev/go/pkg/mod"} {
		if got := uidOf(t, dir); got != want {
			t.Errorf("%s is owned by uid %s, want %s", dir, got, want)
		}
		t.Logf("%s owned by uid %s", dir, uidOf(t, dir))
	}

	t.Run("bind mount file owner", func(t *testing.T) {
		if fs := mountFSType(t, "/workspace"); fs == "fuseblk" || fs == "ntfs" || fs == "ntfs3" || fs == "vfat" {
			t.Skipf("/workspace is %s: the mount options fix every file's owner, so ownership proves nothing here", fs)
		}
		f, err := os.CreateTemp(".", ".owner-check-")
		if err != nil {
			t.Fatal(err)
		}
		name := f.Name()
		f.Close()
		defer func() { _ = os.Remove(name) }()
		if got := uidOf(t, name); got != want {
			t.Fatalf("file created in the bind mount is owned by uid %s, want host uid %s", got, want)
		}
	})
}

// mountFSType returns the filesystem type of the mount at mountPoint.
func mountFSType(t *testing.T, mountPoint string) string {
	t.Helper()
	for _, m := range mountInfo(t) {
		if m.point == mountPoint {
			return m.fsType
		}
	}
	t.Fatalf("%s is not a mount point", mountPoint)
	return ""
}

type mount struct{ point, options, fsType string }

// mountInfo parses /proc/self/mountinfo: field 5 is the mount point, field 6
// its options, and the filesystem type follows the "-" separator.
func mountInfo(t *testing.T) []mount {
	t.Helper()
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		t.Fatal(err)
	}
	var out []mount
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		for i := 6; i < len(f)-1; i++ {
			if f[i] == "-" {
				out = append(out, mount{point: f[4], options: f[5], fsType: f[i+1]})
				break
			}
		}
	}
	return out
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
	mounted := map[string]string{} // mount point -> mount options
	for _, m := range mountInfo(t) {
		if strings.HasPrefix(m.point, "/secrets") {
			mounted[m.point] = m.options
		}
	}
	t.Logf("secret mounts in dev (mount point: options): %v", mounted)
	if opts, ok := mounted["/secrets/ops"]; !ok || !strings.HasPrefix(opts, "ro,") {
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
		t.Logf("%s: %d entries", dir, len(entries))
	}
	err := os.WriteFile("/secrets/ops/write-probe", []byte("x"), 0o600)
	if err == nil {
		_ = os.Remove("/secrets/ops/write-probe")
		t.Fatal("dev could write into ops-secrets")
	}
	t.Logf("write into /secrets/ops: %v", err)
}
