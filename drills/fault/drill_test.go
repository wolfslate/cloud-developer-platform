package fault

import (
	"testing"
	"time"
)

func TestConfig(t *testing.T) {
	c, err := LoadConfig("config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if c.OutageSeconds != 30 || c.RotationMaxFailures != 0 {
		t.Fatalf("declared config %+v, want a 30 s outage (plan U14) and a rotation target of 0 failures", c)
	}
}

func TestRetiredCheckMustBeThisRotations(t *testing.T) {
	started := time.Date(2026, 10, 12, 10, 0, 0, 0, time.UTC)
	after, before := "2026-10-12T10:00:05.000Z", "2026-10-12T09:00:00.000Z"
	if !RetiredCheckHolds(true, "records_app_a", after, "records_app_a", started) {
		t.Fatal("a refusal of the previously active member after the start does not hold")
	}
	for name, c := range map[string]struct {
		refused       bool
		member, at, a string
	}{
		"not refused":                   {false, "records_app_a", after, "records_app_a"},
		"another member":                {true, "records_app_b", after, "records_app_a"},
		"left from an earlier rotation": {true, "records_app_a", before, "records_app_a"},
		"no active member known":        {true, "records_app_a", after, ""},
		"unparsable time":               {true, "records_app_a", "yesterday", "records_app_a"},
	} {
		if RetiredCheckHolds(c.refused, c.member, c.at, c.a, started) {
			t.Errorf("%s: holds", name)
		}
	}
}
