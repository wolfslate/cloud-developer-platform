package fault

import "testing"

func TestConfig(t *testing.T) {
	c, err := LoadConfig("config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if c.OutageSeconds != 30 || c.RotationMaxFailures != 0 {
		t.Fatalf("declared config %+v, want a 30 s outage (plan U14) and a rotation target of 0 failures", c)
	}
}
