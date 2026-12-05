package repo

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ch.local/cloud-developer-platform/drills/fault"
	"ch.local/cloud-developer-platform/drills/incident"
	"ch.local/cloud-developer-platform/drills/restore"
)

// Drift test (KTD13, ID85): every committed drill report is exactly what the
// current builder makes from that run's raw files. A change to a report's
// format means rebuilding the committed reports (scripts/rebuild-reports.sh
// writes nothing; `drill report` does), never editing them by hand.
func TestCommittedReportsRebuildFromRawData(t *testing.T) {
	runs, err := filepath.Glob(filepath.Join("..", "..", "docs", "evidence", "runs", "*"))
	if err != nil || len(runs) == 0 {
		t.Fatalf("no committed drill runs: %v", err)
	}
	for _, dir := range runs {
		id := filepath.Base(dir)
		t.Run(id, func(t *testing.T) {
			tmp := t.TempDir()
			for _, f := range []string{"timeline.json", "attempts.jsonl", "alert-polls.jsonl"} {
				b, err := os.ReadFile(filepath.Join(dir, f))
				if err != nil {
					if f == "alert-polls.jsonl" {
						continue
					}
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(tmp, f), b, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			switch {
			case strings.HasPrefix(id, "incident-"):
				_, err = incident.Rebuild(tmp)
			case strings.HasPrefix(id, "restore-"):
				_, err = restore.Rebuild(tmp)
			case strings.HasPrefix(id, "fault-"):
				_, err = fault.Rebuild(tmp)
			default:
				t.Fatalf("unknown drill kind")
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range []string{"report.json", "report.md"} {
				got, _ := os.ReadFile(filepath.Join(tmp, f))
				want, _ := os.ReadFile(filepath.Join(dir, f))
				if !bytes.Equal(got, want) {
					t.Errorf("%s differs from its rebuild", f)
				}
			}
		})
	}
}
