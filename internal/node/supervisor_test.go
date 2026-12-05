package node

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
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
	case "orphan":
		// Start a child in the same process group that outlives this
		// leader, write its PID, and exit.
		self, _ := os.Executable()
		cmd := exec.Command(self)
		cmd.Env = []string{"NODE_TEST_HELPER=sleep"}
		if err := cmd.Start(); err != nil {
			os.Exit(2)
		}
		_ = os.WriteFile(os.Getenv("HELPER_OUT"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
		os.Exit(0)
	case "dump-env":
		_ = os.WriteFile(os.Getenv("HELPER_OUT"), []byte(strings.Join(os.Environ(), "\n")), 0o600)
		os.Exit(0)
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

// A child that outlives the release's leader process is killed by Stop.
func TestStopKillsChildrenThatOutliveTheLeader(t *testing.T) {
	out := filepath.Join(t.TempDir(), "pid")
	p, err := StartProcess(helper(t, "orphan", "HELPER_OUT="+out))
	if err != nil {
		t.Fatal(err)
	}
	<-p.Exited()
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(string(b))
	if syscall.Kill(pid, 0) != nil {
		t.Fatalf("child %d is not running before Stop", pid)
	}
	p.Stop(0, time.Second)
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		// Reaped by init, or a zombie of this test's own children: either
		// way it must stop running.
		var ws syscall.WaitStatus
		if wpid, _ := syscall.Wait4(pid, &ws, syscall.WNOHANG, nil); wpid == pid {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("child %d survived Stop", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
