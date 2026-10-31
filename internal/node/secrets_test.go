package node

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// DropDatabase drops only what the node recorded creating; everything else
// of the service's names is left for the step to report as retained.
func TestDropPlanDropsOnlyWhatTheNodeCreated(t *testing.T) {
	cases := []struct {
		name          string
		created       []string
		drop, keepAll string
	}{
		{"nothing created", nil, "", "database:records role:records_app_a role:records_app_b role:records_app role:records_owner"},
		{"crash after the first CREATE", []string{"role:records_owner"}, "role:records_owner", "database:records role:records_app_a role:records_app_b role:records_app"},
		{"everything", []string{"role:records_owner", "database:records", "role:records_app", "role:records_app_a", "role:records_app_b"},
			"database:records role:records_app_a role:records_app_b role:records_app role:records_owner", ""},
		{"another service's objects", []string{"database:records_restore", "role:records_restore_owner"}, "", "database:records role:records_app_a role:records_app_b role:records_app role:records_owner"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			drop, keep := dropPlan(&secretState{Created: c.created}, "records")
			if strings.Join(drop, " ") != c.drop || strings.Join(keep, " ") != c.keepAll {
				t.Fatalf("drop %v keep %v", drop, keep)
			}
		})
	}
}

func TestRemoveMarkedDirRemovesOnlyItsOwnRelease(t *testing.T) {
	root := t.TempDir()
	mk := func(name, marker string) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Join(dir, "app"), 0o755); err != nil {
			t.Fatal(err)
		}
		if marker != "" {
			if err := os.WriteFile(filepath.Join(dir, releaseMarker), []byte(marker), 0o640); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	own := mk("r1", "records/r1")
	if err := removeMarkedDir(own, "records/r1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(own); !os.IsNotExist(err) {
		t.Fatalf("own release left: %v", err)
	}
	if err := removeMarkedDir(own, "records/r1"); err != nil {
		t.Fatalf("an absent directory is already removed: %v", err)
	}
	for _, c := range []struct{ dir, owner, want string }{
		{mk("unmarked", ""), "records/r2", "no node marker"},
		{mk("other", "records/r9"), "records/r3", "marked for another release"},
	} {
		if err := removeMarkedDir(c.dir, c.owner); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: %v", c.dir, err)
		}
		if _, err := os.Stat(c.dir); err != nil {
			t.Fatalf("%s was removed", c.dir)
		}
	}
	file := filepath.Join(root, "file")
	_ = os.WriteFile(file, nil, 0o640)
	if err := removeMarkedDir(file, "records/r4"); err == nil {
		t.Fatal("removed a file")
	}
	linked := mk("linked", "")
	if err := os.Symlink(filepath.Join(own+"-x"), filepath.Join(linked, releaseMarker)); err != nil {
		t.Fatal(err)
	}
	if err := removeMarkedDir(linked, "records/r5"); err == nil {
		t.Fatal("followed a marker symlink")
	}
}
