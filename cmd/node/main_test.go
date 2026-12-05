package main

import (
	"strings"
	"testing"
)

func TestParseServicesRefusesBadAndCollidingIDs(t *testing.T) {
	if got, err := parseServices("records=8080,records-restore=8081"); err != nil || len(got) != 2 {
		t.Fatalf("the default: %v %v", got, err)
	}
	for spec, want := range map[string]string{
		"Records=8080":                     "not a service ID",
		"records_x=8080":                   "not a service ID",
		"-records=8080":                    "not a service ID",
		"records-=8080":                    "not a service ID",
		strings.Repeat("r", 41) + "=8080":  "not a service ID",
		"base=8080":                        "reserved",
		"records-drillbad=8080":            "reserved",
		"records=8080,records=8081":        "collides",
		"records=8080,records-db=8081":     "collides",
		"records-db=8081,records=8080":     "collides",
		"records=8080,records-db-app=8081": "collides",
		"records-db-app=8081,records=8080": "collides",
		"records=80":                       "not name=port",
	} {
		if _, err := parseServices(spec); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want an error containing %q", spec, err, want)
		}
	}
}

func TestParseDBTargets(t *testing.T) {
	services := []string{"records", "records-restore"}
	got, err := parseDBTargets("records-restore=restore-db:records:/secrets/ops/restore-db-superuser", services)
	if err != nil || got["records-restore"].Host != "restore-db" || got["records-restore"].Identity != "records" {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []string{
		"records-restore=restore-db:records",
		"records-restore=restore-db:billing:/x",
		"other=restore-db:records:/x",
		"records=restore-db:records:/x",
		"records-restore=:records:/x",
		"records-restore=restore-db:records:relative",
	} {
		if _, err := parseDBTargets(bad, services); err == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
}
