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

// newRoot lays out <tmp>/secrets/{bootstrap,node,ops} and an empty
// <tmp>/pgdata volume, and treats every directory as a separate mount (a
// temp dir cannot hold real mounts; TestIsMountOnPlainDirectory covers the
// real check).
func newRoot(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "secrets")
	for _, d := range []string{root, filepath.Join(root, "bootstrap"), filepath.Join(root, "node"), filepath.Join(root, "ops"), filepath.Join(base, "pgdata")} {
		if err := os.Mkdir(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	saved := isMount
	isMount = func(string) (bool, error) { return true, nil }
	t.Cleanup(func() { isMount = saved })
	return root
}

func pgVolume(root string) string { return filepath.Join(filepath.Dir(root), "pgdata") }

// initCluster makes the pg-data volume look like PostgreSQL has initialised it.
func initCluster(t *testing.T, root string) {
	t.Helper()
	if err := os.Mkdir(filepath.Join(pgVolume(root), "pgdata"), 0o700); err != nil {
		t.Fatal(err)
	}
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
	"ops/loadgen-control-token",
}

func TestGeneratesEveryValueOnce(t *testing.T) {
	root := newRoot(t)
	if err := initSecrets(root, pgVolume(root)); err != nil {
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

	initCluster(t, root)
	if err := initSecrets(root, pgVolume(root)); err != nil {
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
	if err := initSecrets(root, pgVolume(root)); err != nil {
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
	if err := initSecrets(root, pgVolume(root)); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, root)
	if err := os.Remove(filepath.Join(root, "bootstrap/platform-ops.scram")); err != nil {
		t.Fatal(err)
	}
	if err := initSecrets(root, pgVolume(root)); err != nil {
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

// The dev image pre-creates every mount point, so a volume missing from
// compose shows up as a plain directory. Writing there would lose the values
// with the container.
func TestUnmountedVolumeFails(t *testing.T) {
	for _, dir := range []string{"bootstrap", "node", "ops", "pgdata"} {
		t.Run(dir, func(t *testing.T) {
			root := newRoot(t)
			isMount = func(p string) (bool, error) { return filepath.Base(p) != dir, nil }
			err := initSecrets(root, pgVolume(root))
			if err == nil || !strings.Contains(err.Error(), "not a mounted volume") || !strings.Contains(err.Error(), dir) {
				t.Fatalf("got %v, want an error naming %s as not a mounted volume", err, dir)
			}
			if files := snapshot(t, root); len(files) != 0 {
				t.Fatalf("wrote %v before refusing", keys(files))
			}
		})
	}
}

func TestMissingVolumeDirectoryFails(t *testing.T) {
	root := newRoot(t)
	if err := os.Remove(filepath.Join(root, "node")); err != nil {
		t.Fatal(err)
	}
	err := initSecrets(root, pgVolume(root))
	if err == nil || !strings.Contains(err.Error(), "node") {
		t.Fatalf("got %v, want an error naming the missing node directory", err)
	}
}

// The real check: a plain subdirectory shares its parent's device.
func TestIsMountOnPlainDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "plain")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	got, err := isMount(dir)
	if err != nil || got {
		t.Fatalf("isMount(plain subdirectory) = %v, %v; want false, nil", got, err)
	}
	if got, err := isMount("/proc"); err != nil || !got {
		t.Fatalf("isMount(/proc) = %v, %v; want true, nil", got, err)
	}
}

// Once PostgreSQL has initialised its cluster, it holds the superuser
// password and the platform_ops verifier. New values would not reach it, so
// secretsinit refuses instead of writing values that silently do not work.
func TestInitializedClusterRefusesNewDatabaseCredentials(t *testing.T) {
	for _, lost := range []string{"bootstrap/postgres-superuser", "ops/platform-ops"} {
		t.Run(lost, func(t *testing.T) {
			root := newRoot(t)
			if err := initSecrets(root, pgVolume(root)); err != nil {
				t.Fatal(err)
			}
			initCluster(t, root)
			if err := os.Remove(filepath.Join(root, lost)); err != nil {
				t.Fatal(err)
			}
			err := initSecrets(root, pgVolume(root))
			if err == nil || !strings.Contains(err.Error(), lost) || !strings.Contains(err.Error(), "down -v") {
				t.Fatalf("got %v, want a refusal naming %s and pointing to down -v", err, lost)
			}
			if _, err := os.Lstat(filepath.Join(root, lost)); err == nil {
				t.Fatalf("%s was regenerated", lost)
			}
		})
	}
}

// With no cluster yet, an existing verifier still pins the password: a new
// platform_ops password would not match it.
func TestVerifierWithoutPasswordIsRefused(t *testing.T) {
	root := newRoot(t)
	if err := initSecrets(root, pgVolume(root)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "ops/platform-ops")); err != nil {
		t.Fatal(err)
	}
	err := initSecrets(root, pgVolume(root))
	if err == nil || !strings.Contains(err.Error(), "bootstrap/platform-ops.scram") || !strings.Contains(err.Error(), "ops/platform-ops") {
		t.Fatalf("got %v, want an error naming both files", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "ops/platform-ops")); err == nil {
		t.Fatal("ops/platform-ops was regenerated")
	}
}

func TestVerifierMismatchFails(t *testing.T) {
	root := newRoot(t)
	if err := initSecrets(root, pgVolume(root)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ops/platform-ops"), []byte("a-different-password"), 0o640); err != nil {
		t.Fatal(err)
	}
	err := initSecrets(root, pgVolume(root))
	if err == nil || !strings.Contains(err.Error(), "does not match") ||
		!strings.Contains(err.Error(), "bootstrap/platform-ops.scram") || !strings.Contains(err.Error(), "ops/platform-ops") {
		t.Fatalf("got %v, want a mismatch error naming both files", err)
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
	err := initSecrets(root, pgVolume(root))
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
