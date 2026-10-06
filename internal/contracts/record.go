package contracts

import "time"

// The release record and backup manifest are written by the local node (U6)
// and the restore drill (U13). Their fields follow the source contracts
// (deployment record, backup manifest); docs/decisions/0001 lists them.

// Release phases (plan KTD2).
const (
	PhasePending    = "pending"
	PhasePulling    = "pulling"
	PhaseStarting   = "starting"
	PhaseProbing    = "probing"
	PhaseSwitching  = "switching"
	PhaseServing    = "serving"
	PhaseFailed     = "failed"
	PhaseSuperseded = "superseded"
	PhaseRolledBack = "rolled-back"
)

// ReleaseRecord is one release of one service (the source doc's deployment
// record).
type ReleaseRecord struct {
	Environment     string            `json:"environment"`
	ServiceID       string            `json:"serviceId"`
	ReleaseID       string            `json:"releaseId"`
	PreviousRelease string            `json:"previousRelease,omitempty"`
	Kind            string            `json:"kind"` // deploy, rollback or rotation
	Source          string            `json:"source,omitempty"`
	ManifestHash    string            `json:"manifestHash"`
	ImageDigest     string            `json:"imageDigest"`
	RenderedHash    string            `json:"renderedHash"`
	ConfigRevision  string            `json:"configRevision"`
	SecretVersions  map[string]int    `json:"secretVersions,omitempty"`
	Phase           string            `json:"phase"`
	FailureReason   string            `json:"failureReason,omitempty"`
	Timestamps      map[string]string `json:"timestamps"` // phase -> RFC 3339 UTC
}

// BackupManifest describes one logical backup (KTD14).
type BackupManifest struct {
	BackupID          string           `json:"backupId"`
	Environment       string           `json:"environment"`
	SchemaVersion     int              `json:"schemaVersion"`
	BackupTimestamp   time.Time        `json:"backupTimestamp"`
	MaxAcknowledgedID int64            `json:"maxAcknowledgedId"`
	RowCounts         map[string]int64 `json:"rowCounts"`
	LogicalChecksum   string           `json:"logicalChecksum"`
	ArtifactChecksum  string           `json:"artifactChecksum"`
}
