package contracts

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
)

// Backup verification errors (plan R25, AE5). Each one means no recovery
// may be declared from the artifact.
var (
	ErrArtifactChecksum = errors.New("artifact_checksum_mismatch")
	ErrSchemaVersion    = errors.New("schema_version_mismatch")
	ErrBackupManifest   = errors.New("invalid_backup_manifest")
)

var sha256Hex = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// FileChecksum is "sha256:<hex>" of a file's bytes.
func FileChecksum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// VerifyBackup checks an artifact against its manifest before any restore:
// the manifest is complete, the artifact's bytes match its checksum, and its
// schema version is the one the target service runs. It reads the whole
// artifact.
func VerifyBackup(artifact string, m BackupManifest, targetSchemaVersion int) error {
	switch {
	case m.BackupID == "" || m.SchemaVersion <= 0 || m.BackupTimestamp.IsZero() || m.MaxAcknowledgedID < 0 ||
		!sha256Hex.MatchString(m.ArtifactChecksum) || !sha256Hex.MatchString(m.LogicalChecksum) || len(m.RowCounts) == 0:
		return fmt.Errorf("%w: a required field is missing or malformed", ErrBackupManifest)
	case m.SchemaVersion != targetSchemaVersion:
		return fmt.Errorf("%w: the backup holds schema version %d, the target runs %d", ErrSchemaVersion, m.SchemaVersion, targetSchemaVersion)
	}
	sum, err := FileChecksum(artifact)
	if err != nil {
		return err
	}
	if sum != m.ArtifactChecksum {
		return fmt.Errorf("%w: the artifact's bytes do not match the manifest", ErrArtifactChecksum)
	}
	return nil
}
