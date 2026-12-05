package contracts

import (
	"regexp"
	"testing"
)

// Go's RE2 is the authority for every pattern in this package (the JSON
// Schema copies them for editors; ECMAScript's $ also matches only at the end
// of input without the m flag). Every pattern is anchored with ^...$ and
// must refuse a valid value with a line break, NUL or separator appended or
// prefixed (CLAUDE.md: regex anchors differ by engine).
func TestPatternsRefuseAdversarialCorpus(t *testing.T) {
	corpus := []string{"\n", "\r", "\r\n", "\x00", "\u0085", "\u2028", "\u2029", "\t", " "}
	for name, c := range map[string]struct {
		re   *regexp.Regexp
		good string
	}{
		"serviceId":  {serviceIDPattern, "records"},
		"repository": {repoPattern, "registry:5000/ch/records"},
		"digest":     {digestPattern, knownDigest},
		"httpPath":   {httpPathPattern, "/readyz"},
		"envName":    {envNamePattern, "DATABASE_HOST"},
		"secretRef":  {secretRefPattern, "secret://records-db-app"},
		"cpu milli":  {cpuMilli, "500m"},
		"cpu cores":  {cpuCores, "0.5"},
		"memory":     {memoryBytes, "256Mi"},
		"integer":    {plainInteger, "8080"},
	} {
		if !c.re.MatchString(c.good) {
			t.Errorf("%s: refuses its valid example %q", name, c.good)
		}
		for _, bad := range corpus {
			for _, v := range []string{c.good + bad, bad + c.good, c.good[:1] + bad + c.good[1:]} {
				if c.re.MatchString(v) {
					t.Errorf("%s: accepts %q", name, v)
				}
			}
		}
	}
}
