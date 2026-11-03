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
