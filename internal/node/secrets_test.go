package node

import (
	"context"

	"ch.local/cloud-developer-platform/internal/contracts"
	"errors"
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
			drop, keep := NewSecrets(t.TempDir(), t.TempDir(), t.TempDir(), "postgres").dropPlan(&secretState{Created: c.created}, "records")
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

// A restore instance uses its identity's roles, database and secrets on its
// own server; its created objects are recorded under that host and never
// confused with the live server's.
func TestRestoreTargetUsesItsIdentityOnItsServer(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"records-db-app-a", "records-db-app-b", "records-db-owner"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("v-"+n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := NewSecrets(dir, t.TempDir(), t.TempDir(), "postgres")
	s.SetTarget("records-restore", DBTarget{Host: "restore-db", SuperuserFile: "/x", Identity: "records"})
	if !s.Alias("records-restore") || s.Alias("records") {
		t.Fatal("alias")
	}
	if v, err := s.Version("records-restore-db-app"); err != nil || v != 1 {
		t.Fatalf("version of the alias: %v %v", v, err)
	}
	// The migrate run gets the same pinned endpoint as the release.
	if got := strings.Join(s.Endpoint("records-restore"), " "); got != "DATABASE_HOST=restore-db DATABASE_PORT=5432 DATABASE_NAME=records" {
		t.Fatalf("endpoint %q", got)
	}
	if got := strings.Join(s.Endpoint("records"), " "); got != "DATABASE_HOST=postgres DATABASE_PORT=5432 DATABASE_NAME=records" {
		t.Fatalf("live endpoint %q", got)
	}
	if o := s.Owner("records-restore"); o != "records_owner" {
		t.Fatalf("owner %s", o)
	}
	if m, _ := s.ActiveMember("records-restore"); m != "records_app_a" {
		t.Fatalf("active member %s", m)
	}
	env, err := s.Materialize("records-restore", map[string]string{"DATABASE_PASSWORD_FILE": "secret://records-restore-db-app"}, t.TempDir(), "")
	joined := strings.Join(env, " ")
	if err != nil || !strings.Contains(joined, "DATABASE_USER=records_app_a") || !strings.Contains(joined, "DATABASE_HOST=restore-db") ||
		!strings.Contains(joined, "DATABASE_NAME=records") || !strings.Contains(joined, "DATABASE_PORT=5432") {
		t.Fatalf("materialize %v %v", env, err)
	}
	// The live service gets the live server, whatever its manifest says.
	env, err = s.Materialize("records", map[string]string{"DATABASE_PASSWORD_FILE": "secret://records-db-app"}, t.TempDir(), "")
	if err != nil || !strings.Contains(strings.Join(env, " "), "DATABASE_HOST=postgres") {
		t.Fatalf("materialize records %v %v", env, err)
	}
	// Live-server objects (unprefixed) do not count as the restore
	// server's, and the restore target also drops the platform_ops role it
	// created there.
	st := &secretState{Created: []string{"database:records", "role:records_owner", "restore-db/database:records", "restore-db/role:platform_ops"}}
	drop, keep := s.dropPlan(st, "records-restore")
	if strings.Join(drop, " ") != "database:records role:platform_ops" ||
		strings.Join(keep, " ") != "role:records_app_a role:records_app_b role:records_app role:records_owner" {
		t.Fatalf("drop %v keep %v", drop, keep)
	}
	drop, _ = s.dropPlan(st, "records")
	if strings.Join(drop, " ") != "database:records role:records_owner" {
		t.Fatalf("live drop %v", drop)
	}
}

// A server that refuses connections does not fail the destroy: the database
// step is retained and the node keeps its record of what it created there.
func TestDropDatabaseOnAnUnreachableServerIsRetained(t *testing.T) {
	boot := t.TempDir()
	_ = os.WriteFile(filepath.Join(boot, "postgres-superuser"), []byte("pw"), 0o600)
	s := NewSecrets(t.TempDir(), boot, t.TempDir(), "127.0.0.1") // nothing listens on 127.0.0.1:5432 here
	if err := s.update(func(st *secretState) { st.addCreated("database:records") }); err != nil {
		t.Fatal(err)
	}
	_, err := s.DropDatabase(context.Background(), "records")
	if !errors.Is(err, ErrServerUnreachable) {
		t.Fatalf("drop on a closed port: %v", err)
	}
	st, _ := s.snapshot()
	if !st.created("database:records") {
		t.Fatal("the record of the created database was dropped")
	}
	step := &DestroyStep{Kind: "database", Name: "records", State: StepPending}
	if err := databaseStep(step, nil, err); err != nil || step.State != StepKept || !strings.Contains(step.Detail, "could not be reached") {
		t.Fatalf("step %+v err %v", step, err)
	}
	// Other errors still fail the step; objects the node did not make are
	// retained.
	if err := databaseStep(&DestroyStep{}, nil, errors.New("boom")); err == nil {
		t.Fatal("an error was swallowed")
	}
	kept := &DestroyStep{}
	if err := databaseStep(kept, []string{"role:records_owner"}, nil); err != nil || kept.State != StepKept {
		t.Fatalf("kept %+v", kept)
	}
}

// The migrate run gets the database endpoint from the service's target, not
// from the manifest (which may not set it, ID87): for the restore instance,
// restore-db and the identity's database, as the owner role.
func TestMigrateGetsThePinnedEndpoint(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"records-db-owner", "records-db-app-a", "records-db-app-b"} {
		_ = os.WriteFile(filepath.Join(dir, n), []byte("v-"+n), 0o600)
	}
	sec := NewSecrets(dir, t.TempDir(), t.TempDir(), "postgres")
	sec.SetTarget("records-restore", DBTarget{Host: "restore-db", SuperuserFile: "/x", Identity: "records"})
	rt := NewRealRuntime(Config{StateDir: t.TempDir(), Services: []string{"records", "records-restore"}}, sec)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "env")
	rel := &Release{ReleaseRecord: contracts.ReleaseRecord{ServiceID: "records-restore", ReleaseID: "records-restore/r1"},
		Manifest: &contracts.Manifest{Env: map[string]string{"NODE_TEST_HELPER": "dump-env", "HELPER_OUT": out}}}
	if err := rt.migrate(context.Background(), rel, self, t.TempDir(), filepath.Join(t.TempDir(), "log")); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out)
	for _, want := range []string{"DATABASE_HOST=restore-db", "DATABASE_PORT=5432", "DATABASE_NAME=records", "DATABASE_USER=records_owner"} {
		if !strings.Contains("\n"+string(b)+"\n", "\n"+want+"\n") {
			t.Errorf("migrate's environment lacks %s:\n%s", want, b)
		}
	}
}
