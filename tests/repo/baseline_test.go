package repo

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A docker shim for scripts/stack-baseline.sh: containers live in files
// under $SHIM/c/<id> ("service id started_at running oomkilled exitcode"),
// $SHIM/running lists the running IDs, and `docker compose up` runs
// $SHIM/up.sh and exits with its status.
const dockerShim = `#!/bin/sh
case $1 in
  ps) cat "$SHIM/running"; case "$*" in *"-a --filter status=created"*) cat "$SHIM/stopped" 2>/dev/null ;; esac; true ;;
  inspect)
    shift; fmt=$2; shift 2
    for id in "$@"; do
      [ -f "$SHIM/c/$id" ] || exit 1
      set -- $(cat "$SHIM/c/$id")
      case $fmt in *State.Running*) echo "$4 $5 $6" ;; *) echo "$1 $2 $3" ;; esac
    done ;;
  compose) sh "$SHIM/up.sh" ;;
  *) exit 2 ;;
esac
`

// Regression test: a `make up` that fails still created containers; the
// baseline must record them. Before the fix the failed up exited before
// writing, and the next (unchanged) up kept the stale entry of a container
// that no longer existed, which check-compose then reported as replaced.
func TestBaselineRecordsContainersOfAFailedUp(t *testing.T) {
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	work := t.TempDir()
	shim := t.TempDir()
	bin := filepath.Join(shim, "bin")
	for _, d := range []string{bin, filepath.Join(shim, "c"), filepath.Join(work, "runs")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, body string, mode os.FileMode) {
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(bin, "docker"), dockerShim, 0o755)
	// A stale entry from an earlier stack, whose container is gone.
	write(filepath.Join(work, "runs", ".stack-baseline-p"), "registry old 2026-01-01T00:00:00Z\n", 0o644)
	write(filepath.Join(shim, "running"), "", 0o644)
	// The first up creates container new1 and then fails (another service
	// did not become healthy).
	write(filepath.Join(shim, "up.sh"), `echo new1 > "$SHIM/running"; echo "registry new1 2026-10-12T14:00:00Z true false 0" > "$SHIM/c/new1"; exit 1`, 0o644)
	up := func() (int, string) {
		cmd := exec.Command("sh", filepath.Join(root, "scripts", "stack-baseline.sh"), "up")
		cmd.Dir = work
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "SHIM="+shim, "COMPOSE_PROJECT_NAME=p")
		out, err := cmd.CombinedOutput()
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode(), string(out)
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, string(out)
	}
	if code, out := up(); code == 0 {
		t.Fatalf("a failed compose up passed:\n%s", out)
	}
	write(filepath.Join(shim, "up.sh"), "exit 0", 0o644)
	if code, out := up(); code != 0 {
		t.Fatalf("second up: %d\n%s", code, out)
	}
	b, _ := os.ReadFile(filepath.Join(work, "runs", ".stack-baseline-p"))
	if strings.TrimSpace(string(b)) != "registry new1 2026-10-12T14:00:00Z" {
		t.Fatalf("baseline %q, want the container the failed up created", b)
	}
}

// A failed up can leave a container created but not started; the baseline
// records it too (docker ps -a), so a later up does not keep a stale entry.
func TestBaselineRecordsACreatedButStoppedContainer(t *testing.T) {
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	work, shim := t.TempDir(), t.TempDir()
	bin := filepath.Join(shim, "bin")
	for _, d := range []string{bin, filepath.Join(shim, "c"), filepath.Join(work, "runs")} {
		_ = os.MkdirAll(d, 0o755)
	}
	_ = os.WriteFile(filepath.Join(bin, "docker"), []byte(dockerShim), 0o755)
	_ = os.WriteFile(filepath.Join(work, "runs", ".stack-baseline-p"), []byte("grafana old 2026-01-01T00:00:00Z\n"), 0o644)
	_ = os.WriteFile(filepath.Join(shim, "running"), nil, 0o644)
	_ = os.WriteFile(filepath.Join(shim, "up.sh"), []byte(`echo g2 > "$SHIM/stopped"; echo "grafana g2 0001-01-01T00:00:00Z false false 0" > "$SHIM/c/g2"; exit 1`), 0o644)
	cmd := exec.Command("sh", filepath.Join(root, "scripts", "stack-baseline.sh"), "up")
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "SHIM="+shim, "COMPOSE_PROJECT_NAME=p")
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("a failed up passed:\n%s", out)
	}
	b, _ := os.ReadFile(filepath.Join(work, "runs", ".stack-baseline-p"))
	if strings.TrimSpace(string(b)) != "grafana g2 0001-01-01T00:00:00Z" {
		t.Fatalf("baseline %q, want the created-but-stopped container", b)
	}
}
