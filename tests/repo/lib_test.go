package repo

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Mutation check for the errexit trap: a shell function called from if, &&,
// || or ! runs with set -e off, so a failing command inside it would not
// fail a drill step built that way. scripts/lib.sh's step must record the
// failure of a command in the middle of a function.
func TestDrillStepFailsWhenAnInnerCommandFails(t *testing.T) {
	lib, err := filepath.Abs(filepath.Join("..", "..", "scripts", "lib.sh"))
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	script := `set -eu
drill=mutation out="$OUT" run_id=r cli=true
. "$LIB"
inner() { false; echo "after the failing command"; }
# The trap itself: called from ||, inner's failure is lost.
masked=0
inner >/dev/null || masked=$?
echo "masked=$masked"
step inner inner
step outer-true true
echo "done"
`
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(os.Environ(), "OUT="+out, "LIB="+lib)
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sh: %v\n%s", err, b)
	}
	got := string(b)
	if !strings.Contains(got, "masked=0") {
		t.Fatalf("the shell did not show the trap (want masked=0):\n%s", got)
	}
	steps, _ := os.ReadFile(filepath.Join(out, "steps.txt"))
	if !strings.Contains(string(steps), "mutation: inner -> exit status 1\n") || !strings.Contains(string(steps), "mutation: outer-true -> exit status 0\n") {
		t.Fatalf("steps.txt:\n%s", steps)
	}
	if strings.Contains(string(mustRead(t, filepath.Join(out, "inner.txt"))), "after the failing command") {
		t.Fatal("the step ran on past the failing command")
	}
	if !strings.Contains(got, "done") {
		t.Fatalf("a failed step stopped the drill (expect does that):\n%s", got)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
