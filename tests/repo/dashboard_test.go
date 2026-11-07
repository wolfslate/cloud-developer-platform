package repo

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// Every recording rule the dashboard queries is defined in the rules file,
// and every panel uses the provisioned Prometheus data source.
func TestDashboardQueriesKnownRules(t *testing.T) {
	root := filepath.Join("..", "..", "observability")
	rules, err := os.ReadFile(filepath.Join(root, "prometheus", "rules", "records.yml"))
	if err != nil {
		t.Fatal(err)
	}
	defined := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s+- record: (\S+)$`).FindAllStringSubmatch(string(rules), -1) {
		defined[m[1]] = true
	}
	b, err := os.ReadFile(filepath.Join(root, "grafana", "dashboards", "records.json"))
	if err != nil {
		t.Fatal(err)
	}
	var dash struct {
		UID    string `json:"uid"`
		Panels []struct {
			Title      string `json:"title"`
			Datasource struct {
				UID string `json:"uid"`
			} `json:"datasource"`
			Targets []struct {
				Expr string `json:"expr"`
			} `json:"targets"`
		} `json:"panels"`
	}
	if err := json.Unmarshal(b, &dash); err != nil {
		t.Fatal(err)
	}
	if dash.UID != "records" || len(dash.Panels) == 0 {
		t.Fatalf("dashboard uid %q with %d panels", dash.UID, len(dash.Panels))
	}
	used := 0
	for _, p := range dash.Panels {
		if p.Datasource.UID != "prometheus" || len(p.Targets) == 0 {
			t.Errorf("panel %q: data source %q, %d queries", p.Title, p.Datasource.UID, len(p.Targets))
		}
		for _, q := range p.Targets {
			for _, name := range regexp.MustCompile(`loadgen:[a-z0-9_:]+`).FindAllString(q.Expr, -1) {
				used++
				if !defined[name] {
					t.Errorf("panel %q queries %s, which no rule records", p.Title, name)
				}
			}
		}
	}
	if used == 0 {
		t.Fatal("the dashboard queries no recording rule")
	}
}
