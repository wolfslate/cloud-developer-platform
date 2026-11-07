package repo

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The exec bit lives only in the git index on this mount (core.fileMode is
// false), so every script must be committed 100755, except the sourced
// scripts/lib.sh (100644). `git commit -- <paths>` has dropped it before.
func TestScriptsAreExecutableInTheIndex(t *testing.T) {
	out, err := exec.Command("git", "-C", filepath.Join("..", ".."), "ls-files", "-s", "--", "bin", "scripts").Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		mode, rest, _ := strings.Cut(line, " ")
		_, path, _ := strings.Cut(rest, "\t")
		want := "100755"
		if path == "scripts/lib.sh" {
			want = "100644"
		}
		if mode != want {
			t.Errorf("%s is %s in the index, want %s", path, mode, want)
		}
		n++
	}
	if n < 10 {
		t.Fatalf("only %d files under bin/ and scripts/", n)
	}
}
