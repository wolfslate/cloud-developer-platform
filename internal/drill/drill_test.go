package drill

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"ch.local/cloud-developer-platform/internal/report"
)

// RemoveCreated removes services/<svc> only when its marker names svc.
func TestRemoveCreatedNeedsTheMarker(t *testing.T) {
	root := t.TempDir()
	e := &Env{Root: root}
	mk := func(svc, marker string) string {
		dir := filepath.Join(root, "services", svc)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if marker != "" {
			_ = os.WriteFile(filepath.Join(dir, ".platform-created"), []byte(marker+"\n"), 0o644)
		}
		return dir
	}
	own, unmarked, other := mk("records", "records"), mk("mine", ""), mk("theirs", "records")
	e.RemoveCreated("records")
	e.RemoveCreated("mine")
	e.RemoveCreated("theirs")
	if _, err := os.Stat(own); !os.IsNotExist(err) {
		t.Fatal("the marked copy was kept")
	}
	for _, d := range []string{unmarked, other} {
		if _, err := os.Stat(d); err != nil {
			t.Fatalf("%s was removed without its own marker", d)
		}
	}
}

func TestRunBoundsNeedsStartAndStop(t *testing.T) {
	t0 := time.Date(2026, 10, 12, 10, 0, 0, 0, time.UTC)
	ev := []report.Event{{Name: "start", TS: t0}, {Name: "phase", TS: t0.Add(time.Second)}, {Name: "stop", TS: t0.Add(time.Minute)}}
	if s, e, err := RunBounds(ev); err != nil || !s.Equal(t0) || !e.Equal(t0.Add(time.Minute)) {
		t.Fatalf("%s %s %v", s, e, err)
	}
	if _, _, err := RunBounds(ev[:2]); err == nil {
		t.Fatal("no stop event accepted")
	}
	if _, _, err := RunBounds(ev[1:]); err == nil {
		t.Fatal("no start event accepted")
	}
}
