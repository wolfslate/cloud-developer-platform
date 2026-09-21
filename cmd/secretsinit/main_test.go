package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func newRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"bootstrap", "node", "ops"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func snapshot(t *testing.T, root string) map[string][]byte {
	t.Helper()
	got := map[string][]byte{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		b, err := os.ReadFile(p)
		got[rel] = b
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

var wantFiles = []string{
	"bootstrap/postgres-superuser",
	"bootstrap/platform-ops.scram",
	"node/records-db-owner",
	"node/records-db-app-a",
	"node/records-db-app-b",
	"ops/platform-ops",
	"ops/restore-db-superuser",
	"ops/node-admin-token",
}

func TestGeneratesEveryValueOnce(t *testing.T) {
	root := newRoot(t)
	if err := initSecrets(root); err != nil {
		t.Fatal(err)
	}
	first := snapshot(t, root)
	if len(first) != len(wantFiles) {
		t.Fatalf("got files %v, want %v", keys(first), wantFiles)
	}
	seen := map[string]string{}
	for _, name := range wantFiles {
		v, ok := first[name]
		if !ok {
			t.Fatalf("%s was not written", name)
		}
		info, err := os.Lstat(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode() != 0o640 {
			t.Errorf("%s has mode %v, want -rw-r-----", name, info.Mode())
		}
		if strings.HasSuffix(name, ".scram") {
			continue
		}
		if !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).Match(v) {
			t.Errorf("%s = %q, want 43 base64url characters (256 random bits)", name, v)
		}
		if other, dup := seen[string(v)]; dup {
			t.Errorf("%s and %s hold the same value", name, other)
		}
		seen[string(v)] = name
	}

	if err := initSecrets(root); err != nil {
		t.Fatal(err)
	}
	second := snapshot(t, root)
	for name, v := range first {
		if !bytes.Equal(second[name], v) {
			t.Errorf("second run changed %s", name)
		}
	}
	if len(second) != len(first) {
		t.Errorf("second run left %v, want %v", keys(second), keys(first))
	}
}

// The platform_ops verifier is the only form of that password postgres sees.
// It must be a SCRAM-SHA-256 verifier of the password in ops/.
func TestPlatformOpsVerifierMatchesPassword(t *testing.T) {
	root := newRoot(t)
	if err := initSecrets(root); err != nil {
		t.Fatal(err)
	}
	files := snapshot(t, root)
	verifier := string(files["bootstrap/platform-ops.scram"])
	if !regexp.MustCompile(`^SCRAM-SHA-256\$4096:[A-Za-z0-9+/]+={0,2}\$[A-Za-z0-9+/]+={0,2}:[A-Za-z0-9+/]+={0,2}$`).MatchString(verifier) {
		t.Fatalf("verifier %q is not in PostgreSQL's SCRAM-SHA-256 format", verifier)
	}
	if strings.Contains(verifier, string(files["ops/platform-ops"])) {
		t.Fatal("verifier contains the plaintext password")
	}
	if !checkVerifier(t, verifier, string(files["ops/platform-ops"])) {
		t.Fatal("verifier does not match ops/platform-ops")
	}
	if checkVerifier(t, verifier, string(files["ops/restore-db-superuser"])) {
		t.Fatal("verifier also matches a different password")
	}
}

// A verifier lost on its own is rebuilt from the existing password; the
// password itself is never replaced.
func TestVerifierIsRebuiltFromExistingPassword(t *testing.T) {
	root := newRoot(t)
	if err := initSecrets(root); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, root)
	if err := os.Remove(filepath.Join(root, "bootstrap/platform-ops.scram")); err != nil {
		t.Fatal(err)
	}
	if err := initSecrets(root); err != nil {
		t.Fatal(err)
	}
	after := snapshot(t, root)
	if !bytes.Equal(after["ops/platform-ops"], before["ops/platform-ops"]) {
		t.Fatal("password changed")
	}
	if !checkVerifier(t, string(after["bootstrap/platform-ops.scram"]), string(after["ops/platform-ops"])) {
		t.Fatal("rebuilt verifier does not match the existing password")
	}
}

// A volume that is not mounted shows up as a missing directory. Writing into
// the container's own filesystem would lose the values silently.
func TestMissingVolumeDirectoryFails(t *testing.T) {
	root := newRoot(t)
	if err := os.Remove(filepath.Join(root, "node")); err != nil {
		t.Fatal(err)
	}
	err := initSecrets(root)
	if err == nil || !strings.Contains(err.Error(), "node") {
		t.Fatalf("got %v, want an error naming the missing node directory", err)
	}
}

// Something already at a secret's path that is not a regular file is never
// followed, replaced or deleted.
func TestForeignEntryAtSecretPathIsLeftAlone(t *testing.T) {
	root := newRoot(t)
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "ops/node-admin-token")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	err := initSecrets(root)
	if err == nil || !strings.Contains(err.Error(), "ops/node-admin-token") {
		t.Fatalf("got %v, want an error naming ops/node-admin-token", err)
	}
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Fatalf("symlink target was changed to %q", b)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("symlink was replaced or removed: %v %v", info, err)
	}
}

func keys(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// checkVerifier recomputes RFC 5802 StoredKey and ServerKey from the
// verifier's salt and iteration count, independently of the code under test.
func checkVerifier(t *testing.T, verifier, password string) bool {
	t.Helper()
	m := regexp.MustCompile(`^SCRAM-SHA-256\$(\d+):([^$]+)\$([^:]+):(.+)$`).FindStringSubmatch(verifier)
	if m == nil {
		t.Fatalf("cannot parse verifier %q", verifier)
	}
	iter, _ := strconv.Atoi(m[1])
	salt, err := base64.StdEncoding.DecodeString(m[2])
	if err != nil {
		t.Fatal(err)
	}
	salted, err := pbkdf2.Key(sha256.New, password, salt, iter, sha256.Size)
	if err != nil {
		t.Fatal(err)
	}
	mac := func(key []byte, msg string) []byte {
		h := hmac.New(sha256.New, key)
		h.Write([]byte(msg))
		return h.Sum(nil)
	}
	stored := sha256.Sum256(mac(salted, "Client Key"))
	return base64.StdEncoding.EncodeToString(stored[:]) == m[3] &&
		base64.StdEncoding.EncodeToString(mac(salted, "Server Key")) == m[4]
}
