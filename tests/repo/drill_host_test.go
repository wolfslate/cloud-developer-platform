package repo

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// dockerShimForDrill fakes the docker CLI for scripts/drill.sh. Containers
// are files under $SHIM/c, volumes under $SHIM/v; every change is logged to
// $SHIM/log.
const dockerShimForDrill = `#!/bin/sh
S=$SHIM
case $1 in
  version) echo 29 ;;
  info) echo "12 CPUs, 1 bytes" ;;
  inspect)
    if [ "$2" = -f ]; then fmt=$3; n=$4; else fmt=; n=$2; fi
    [ -e "$S/c/$n" ] || exit 1
    case $fmt in
      *Running*) cat "$S/c/$n" ;;
      *ExitCode*) echo 0 ;;
      *OOMKilled*) echo "OOMKilled=false RestartCount=0" ;;
      *) echo "{}" ;;
    esac ;;
  logs) ;;
  kill) n=$4; echo false > "$S/c/$n"; pg=down; [ ! -e "$S/c/postgres" ] || pg=up; echo "kill TERM $n postgres=$pg" >> "$S/log" ;;
  rm) shift; [ "$1" != -f ] || shift; rm -f "$S/c/$1"; echo "rm $1" >> "$S/log" ;;
  ps) [ ! -e "$S/c/restore-db" ] || echo restore-db ;;
  exec) printf 'oom 0\noom_kill 0\n' ;;
  volume)
    case $2 in
      inspect) [ -e "$S/v/$3" ] ;;
      rm) rm "$S/v/$3"; echo "volume rm $3" >> "$S/log" ;;
    esac ;;
  compose)
    shift
    case "$*" in
      "version --short") echo 2 ;;
      "run -d --name "*) n=$4; echo true > "$S/c/$n"; echo "run $n" >> "$S/log" ;;
      "run --rm dev "*) echo "verify $*" >> "$S/log"
        if [ "${VERIFY_LEFT:-}" ]; then echo "LEFTOVER: $VERIFY_LEFT"; exit 1; fi
        echo "verified clean: shim" ;;
      "--profile restore up -d --wait restore-db") echo true > "$S/c/restore-db"; touch "$S/v/p_restore-data"; echo "up restore-db" >> "$S/log" ;;
      "--profile restore rm -sf restore-db") rm -f "$S/c/restore-db"; echo "rm restore-db" >> "$S/log" ;;
      "stop postgres") rm -f "$S/c/postgres"; echo "stop postgres" >> "$S/log" ;;
      "up -d --wait postgres") echo true > "$S/c/postgres"; echo "start postgres" >> "$S/log" ;;
      *) echo "shim: unexpected compose $*" >> "$S/log"; exit 9 ;;
    esac ;;
  *) echo "shim: unexpected $*" >> "$S/log"; exit 9 ;;
esac
`

type hostRun struct {
	t    *testing.T
	shim string
	work string
	cmd  *exec.Cmd
}

func startDrillHost(t *testing.T, preexistingRestoreDB bool, env ...string) *hostRun {
	t.Helper()
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	h := &hostRun{t: t, shim: t.TempDir(), work: t.TempDir()}
	for _, d := range []string{"bin", "c", "v"} {
		_ = os.MkdirAll(filepath.Join(h.shim, d), 0o755)
	}
	_ = os.WriteFile(filepath.Join(h.shim, "bin", "docker"), []byte(dockerShimForDrill), 0o755)
	_ = os.WriteFile(filepath.Join(h.shim, "c", "postgres"), []byte("true\n"), 0o644)
	// The container baseline is stack-baseline.sh's own concern (tested
	// apart); here it is a stub in the work directory.
	_ = os.MkdirAll(filepath.Join(h.work, "scripts"), 0o755)
	_ = os.WriteFile(filepath.Join(h.work, "scripts", "stack-baseline.sh"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	if preexistingRestoreDB {
		_ = os.WriteFile(filepath.Join(h.shim, "c", "restore-db"), []byte("true\n"), 0o644)
		_ = os.WriteFile(filepath.Join(h.shim, "v", "p_restore-data"), nil, 0o644)
	}
	h.cmd = exec.Command("sh", filepath.Join(root, "scripts", "drill.sh"), "fault-outage")
	h.cmd.Dir = h.work
	h.cmd.Env = append(os.Environ(), "PATH="+filepath.Join(h.shim, "bin")+":"+os.Getenv("PATH"), "SHIM="+h.shim,
		"COMPOSE_PROJECT_NAME=p")
	h.cmd.Env = append(h.cmd.Env, env...)
	if err := h.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.cmd.Process.Kill(); _, _ = h.cmd.Process.Wait() })
	return h
}

func (h *hostRun) hostDir() string {
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if m, _ := filepath.Glob(filepath.Join(h.work, "runs", "fault-outage-*", "host")); len(m) == 1 {
			if _, err := os.Stat(filepath.Join(h.shim, "c")); err == nil && h.logged("run ch-cdp-drill-") {
				return m[0]
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	h.t.Fatal("the driver never started")
	return ""
}

// request asks for a host step and returns its done line.
func (h *hostRun) request(n int, action string) string {
	dir := h.hostDir()
	base := filepath.Join(dir, strings.Join([]string{"0", string(rune('0' + n)), "-", action}, ""))
	_ = os.WriteFile(base+".request", []byte(action+"\n"), 0o644)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(base + ".done"); err == nil {
			return string(b)
		}
		time.Sleep(50 * time.Millisecond)
	}
	h.t.Fatalf("host step %s not done", action)
	return ""
}

func (h *hostRun) logged(s string) bool {
	b, _ := os.ReadFile(filepath.Join(h.shim, "log"))
	return strings.Contains(string(b), s)
}

func (h *hostRun) exists(kind, name string) bool {
	_, err := os.Stat(filepath.Join(h.shim, kind, name))
	return err == nil
}

// abort sends SIGTERM mid-poll and returns the exit status.
func (h *hostRun) abort() int {
	_ = h.cmd.Process.Signal(syscall.SIGTERM)
	err := h.cmd.Wait()
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode()
	}
	return 0
}

// An abort mid-poll leaves postgres running, the driver gone, and a
// restore-db the run did not create untouched (which restore-db-up also
// refuses to adopt).
func TestDrillHostAbortRestoresWhatItChangedOnly(t *testing.T) {
	h := startDrillHost(t, true)
	if done := h.request(1, "postgres-stop"); !strings.HasPrefix(done, "status=0 ") {
		t.Fatalf("postgres-stop: %s", done)
	}
	if done := h.request(2, "restore-db-up"); !strings.HasPrefix(done, "status=1 ") {
		t.Fatalf("restore-db-up over an existing restore-db: %s", done)
	}
	if code := h.abort(); code == 0 {
		t.Fatal("an aborted drill exited 0")
	}
	if !h.exists("c", "postgres") || !h.logged("start postgres") {
		t.Fatal("postgres was left stopped")
	}
	for _, c := range []string{"restore-db"} {
		if !h.exists("c", c) || !h.exists("v", "p_restore-data") || h.logged("rm restore-db") || h.logged("volume rm") {
			t.Fatalf("the pre-existing %s was touched", c)
		}
	}
	if m, _ := filepath.Glob(filepath.Join(h.shim, "c", "ch-cdp-drill-*")); len(m) != 0 {
		t.Fatalf("the driver container is left: %v", m)
	}
}

// A restore-db this run created is removed on abort, with its volume.
func TestDrillHostAbortRemovesTheRestoreDBItCreated(t *testing.T) {
	h := startDrillHost(t, false)
	if done := h.request(1, "restore-db-up"); !strings.HasPrefix(done, "status=0 ") {
		t.Fatalf("restore-db-up: %s", done)
	}
	h.abort()
	if h.exists("c", "restore-db") || h.exists("v", "p_restore-data") {
		t.Fatal("the restore-db this run created was left")
	}
	if h.logged("stop postgres") || h.logged("start postgres") {
		t.Fatal("postgres was touched although this run never stopped it")
	}
	facts, _ := filepath.Glob(filepath.Join(h.work, "runs", "*", "host", "restore-db-facts.txt"))
	if len(facts) != 1 {
		t.Fatal("restore-db's memory and restart facts were not recorded before removal")
	}
}

// On Ctrl-C the driver is asked to stop (SIGTERM, so its own cleanup runs)
// before its container is removed, and the run is then verified clean.
func TestDrillHostStopsTheDriverGracefullyAndVerifies(t *testing.T) {
	h := startDrillHost(t, false)
	h.hostDir()
	_ = h.cmd.Process.Signal(syscall.SIGINT)
	err := h.cmd.Wait()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() == 0 {
		t.Fatalf("an interrupted drill: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(h.shim, "log"))
	log := string(b)
	kill, rm, verify := strings.Index(log, "kill TERM ch-cdp-drill-"), strings.Index(log, "rm ch-cdp-drill-"), strings.Index(log, "verify ")
	if kill < 0 || rm < kill || verify < rm || !strings.Contains(log[verify:], "verify-clean") {
		t.Fatalf("want SIGTERM, then removal, then verify-clean:\n%s", log)
	}
}

// An interrupt after postgres-stop starts postgres again before the driver
// is signalled, so the driver's destroy reaches the database and drops the
// run's database and roles (ID96).
func TestDrillHostStartsPostgresBeforeTheDriverUnwinds(t *testing.T) {
	h := startDrillHost(t, false)
	if done := h.request(1, "postgres-stop"); !strings.HasPrefix(done, "status=0 ") {
		t.Fatalf("postgres-stop: %s", done)
	}
	if code := h.abort(); code == 0 {
		t.Fatal("an aborted drill exited 0")
	}
	b, _ := os.ReadFile(filepath.Join(h.shim, "log"))
	log := string(b)
	start, kill := strings.Index(log, "start postgres"), strings.Index(log, "kill TERM ch-cdp-drill-")
	if start < 0 || kill < 0 || start > kill || !strings.Contains(log, " postgres=up\n") || strings.Contains(log, " postgres=down") {
		t.Fatalf("want postgres started before the driver is signalled, and up when it is:\n%s", log)
	}
}

// Whatever a run leaves behind is reported and fails the run.
func TestDrillHostReportsLeftovers(t *testing.T) {
	h := startDrillHost(t, false, "VERIFY_LEFT=the node still holds state for records")
	h.hostDir()
	if code := h.abort(); code == 0 {
		t.Fatal("exit 0 despite leftovers")
	}
	logs, _ := filepath.Glob(filepath.Join(h.work, "runs", "*", "host.log"))
	b, _ := os.ReadFile(logs[0])
	if !strings.Contains(string(b), "LEFTOVERS after run") || !strings.Contains(string(b), "LEFTOVER: the node still holds state for records") {
		t.Fatalf("host.log:\n%s", b)
	}
}
