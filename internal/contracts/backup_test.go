package contracts

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func backupFixture(t *testing.T) (string, BackupManifest) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "records.dump")
	if err := os.WriteFile(path, []byte("PGDMP pretend custom-format archive bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum, err := FileChecksum(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, BackupManifest{BackupID: "b1", Environment: "local", SchemaVersion: 1, BackupTimestamp: time.Now(), MaxAcknowledgedID: 9,
		RowCounts: map[string]int64{"records": 9, "receipts": 9}, LogicalChecksum: "sha256:" + strings.Repeat("0", 64),
		ArtifactChecksum: sum}
}

// Covers AE5: one flipped byte or another schema version fails before any
// restore; the intact artifact passes (the control).
func TestVerifyBackup(t *testing.T) {
	path, m := backupFixture(t)
	if err := VerifyBackup(path, m, 1); err != nil {
		t.Fatalf("the intact backup: %v", err)
	}
	b, _ := os.ReadFile(path)
	b[10] ^= 0x01
	corrupt := filepath.Join(t.TempDir(), "corrupt.dump")
	_ = os.WriteFile(corrupt, b, 0o600)
	if err := VerifyBackup(corrupt, m, 1); !errors.Is(err, ErrArtifactChecksum) {
		t.Fatalf("one flipped byte: %v", err)
	}
	wrong := m
	wrong.SchemaVersion = 2
	if err := VerifyBackup(path, wrong, 1); !errors.Is(err, ErrSchemaVersion) {
		t.Fatalf("schema version 2 against a version 1 target: %v", err)
	}
	broken := m
	broken.ArtifactChecksum = "md5:abc"
	if err := VerifyBackup(path, broken, 1); !errors.Is(err, ErrBackupManifest) {
		t.Fatalf("a malformed checksum: %v", err)
	}
}
