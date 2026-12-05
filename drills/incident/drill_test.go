package incident

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestConfig(t *testing.T) {
	c, err := LoadConfig("config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	r := c.Report()
	if r.Warmup != 6*time.Minute || r.AlertBound != 10*time.Minute || r.Window != time.Minute || r.MinAttempts != 20 || r.CleanWindows != 5 || r.RecoveryBound != 15*time.Minute {
		t.Fatalf("declared config %+v, want plan R20 and KTD13", r)
	}
	b, _ := os.ReadFile("config.yaml")
	bad := filepath.Join(t.TempDir(), "c.yaml")
	_ = os.WriteFile(bad, append(b, []byte("extra: 1\n")...), 0o644)
	if _, err := LoadConfig(bad); err == nil {
		t.Fatal("an unknown key was accepted")
	}
}
