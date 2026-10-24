package node

import (
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// TestMain doubles as a helper process: NODE_TEST_HELPER selects what the
// re-executed test binary does.
func TestMain(m *testing.M) {
	switch os.Getenv("NODE_TEST_HELPER") {
	case "exit":
		code, _ := strconv.Atoi(os.Getenv("HELPER_CODE"))
		os.Exit(code)
	case "sleep":
		time.Sleep(time.Hour)
	case "ignore-term":
		signal.Ignore(syscall.SIGTERM)
		time.Sleep(time.Hour)
	case "env":
		_ = os.WriteFile(os.Getenv("HELPER_OUT"), []byte(os.Getenv("ONLY")+"|"+os.Getenv("HOME")), 0o600)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func helper(t *testing.T, mode string, env ...string) ProcSpec {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return ProcSpec{Path: self, Dir: t.TempDir(), Env: append([]string{"NODE_TEST_HELPER=" + mode}, env...), Log: filepath.Join(t.TempDir(), "log")}
}

func TestProcessExitCodeAndEnvironment(t *testing.T) {
	p, err := StartProcess(helper(t, "exit", "HELPER_CODE=3"))
	if err != nil {
		t.Fatal(err)
	}
	<-p.Exited()
	if p.ExitCode() != 3 {
		t.Fatalf("exit code %d", p.ExitCode())
	}
	out := filepath.Join(t.TempDir(), "out")
	p, err = StartProcess(helper(t, "env", "HELPER_OUT="+out, "ONLY=yes"))
	if err != nil {
		t.Fatal(err)
	}
	<-p.Exited()
	if b, _ := os.ReadFile(out); string(b) != "yes|" {
		t.Fatalf("the process saw %q; it must get only the given environment", b)
	}
}

func TestStopDrainsThenTerminates(t *testing.T) {
	p, err := StartProcess(helper(t, "sleep"))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	p.Stop(200*time.Millisecond, 5*time.Second)
	if took := time.Since(start); took < 200*time.Millisecond || took > 4*time.Second {
		t.Fatalf("stop took %v", took)
	}
	select {
	case <-p.Exited():
	default:
		t.Fatal("still running")
	}
}

func TestStopKillsAfterGrace(t *testing.T) {
	p, err := StartProcess(helper(t, "ignore-term"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // let it install the handler
	start := time.Now()
	p.Stop(0, 300*time.Millisecond)
	if took := time.Since(start); took < 300*time.Millisecond {
		t.Fatalf("killed before the grace period: %v", took)
	}
	if p.ExitCode() != -1 {
		t.Fatalf("exit code %d, want -1 (signal)", p.ExitCode())
	}
}
