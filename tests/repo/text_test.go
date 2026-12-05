// Package repo checks properties of the tracked files themselves.
package repo

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// allowRaw lists tracked text files that may hold raw control or format
// characters, with the reason. It is empty: escapes in source are written
// as escapes, never as the characters themselves.
var allowRaw = map[string]string{}

// No tracked text file holds a raw control (Cc, other than tab and newline),
// format (Cf: bidi overrides, zero-width characters, the BOM), line (Zl) or
// paragraph (Zp) separator character: such characters hide or reorder what
// a reviewer sees.
func TestTrackedTextHasNoHiddenCharacters(t *testing.T) {
	root := filepath.Join("..", "..")
	out, err := exec.Command("git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	checked := 0
	for _, name := range strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		if _, ok := allowRaw[name]; ok {
			continue
		}
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
			continue // binary
		}
		checked++
		line := 1
		for _, r := range string(b) {
			switch {
			case r == '\n':
				line++
			case r == '\t':
			case unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp):
				t.Errorf("%s:%d: raw U+%04X", name, line, r)
			}
		}
	}
	if checked == 0 {
		t.Fatal("checked no files")
	}
	t.Logf("%d tracked text files checked", checked)
}
