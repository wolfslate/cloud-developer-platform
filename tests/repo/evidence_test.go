package repo

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Mutation check for scripts/evidence.sh's context step: with a shim that
// fails one chosen call (git status, docker ps), the step must exit
// nonzero. The control run, with nothing failing, must exit 0, so the shims
// reach the assertion rather than failing earlier.
func TestEvidenceContextFailsWhenGitOrDockerFails(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	shims := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(shims, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// git passes through except for the call named in FAIL_CALL.
	write("git", "#!/bin/sh\n[ \"$FAIL_CALL\" = \"git $1\" ] && { echo 'shim: git '\"$1\"' fails' >&2; exit 128; }\nexec "+realGit+" \"$@\"\n")
	// docker answers what the step asks, except for the call in FAIL_CALL.
	write("docker", `#!/bin/sh
[ "$FAIL_CALL" = "docker $1" ] && { echo "shim: docker $1 fails" >&2; exit 1; }
case $1 in
  version) echo 29.0.0 ;;
  compose) echo "Docker Compose version shim" ;;
  ps) echo 0123456789ab ;;
esac
`)
	write("free", "#!/bin/sh\necho '              total'\necho 'Mem:             23'\n")
	for _, c := range []struct {
		fail string
		want string
	}{
		{"", "0"},
		{"git status", "nonzero"},
		{"docker ps", "nonzero"},
	} {
		out := t.TempDir()
		cmd := exec.Command("sh", "scripts/evidence.sh", out, "context")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "PATH="+shims+":"+os.Getenv("PATH"), "FAIL_CALL="+c.fail)
		b, _ := cmd.CombinedOutput()
		steps, err := os.ReadFile(filepath.Join(out, "steps.txt"))
		if err != nil {
			t.Fatalf("%q: no steps.txt: %v\n%s", c.fail, err, b)
		}
		line := strings.SplitN(string(steps), "\n", 2)[0]
		status := strings.TrimPrefix(line, "evidence: context -> exit status ")
		ok := (c.want == "0" && status == "0") || (c.want == "nonzero" && status != "0" && status != line)
		if !ok {
			ctx, _ := os.ReadFile(filepath.Join(out, "01-context.txt"))
			t.Fatalf("failing %q: %q, want exit status %s\n%s", c.fail, line, c.want, ctx)
		}
		t.Logf("failing %q: %s", c.fail, line)
	}
}
