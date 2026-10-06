package canonjson

import (
	"strings"
	"testing"
)

func mustCanon(t *testing.T, in string) string {
	t.Helper()
	out, err := Canonical([]byte(in))
	if err != nil {
		t.Fatalf("Canonical(%q): %v", in, err)
	}
	return string(out)
}

func TestKeyOrderAndWhitespaceDoNotMatter(t *testing.T) {
	a := mustCanon(t, `{"b": 2, "a": {"y": [1, 2, {"q": null}], "x": "é"}}`)
	b := mustCanon(t, "{\n  \"a\":{\"x\":\"\\u00e9\",\"y\":[1,2,{\"q\":null}]},\"b\":2\n}")
	if a != b {
		t.Fatalf("%s != %s", a, b)
	}
	if want := `{"a":{"x":"é","y":[1,2,{"q":null}]},"b":2}`; a != want {
		t.Fatalf("got %s, want %s", a, want)
	}
}

func TestDifferentValuesDiffer(t *testing.T) {
	for _, pair := range [][2]string{
		{`{"a":1}`, `{"a":2}`},
		{`{"a":"1"}`, `{"a":1}`},
		{`{"a":[1,2]}`, `{"a":[2,1]}`},
		{`{"a":true}`, `{"a":false}`},
		{`{"a":null}`, `{}`},
	} {
		if mustCanon(t, pair[0]) == mustCanon(t, pair[1]) {
			t.Errorf("%s and %s canonicalize the same", pair[0], pair[1])
		}
	}
}

func TestEscapesAreCanonical(t *testing.T) {
	got := mustCanon(t, `["\"\\\/\b\f\n\r\t\u0001\ud83d\ude00"]`)
	if want := "[\"\\\"\\\\/\\b\\f\\n\\r\\t\\u0001😀\"]"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if got := mustCanon(t, `[-0, 0, 9007199254740991, -9007199254740991]`); got != `[0,0,9007199254740991,-9007199254740991]` {
		t.Fatalf("numbers: %s", got)
	}
}

func TestUnsafeInputIsRejected(t *testing.T) {
	cases := map[string]string{
		"non-UTF-8":        "{\"a\":\"\xff\"}",
		"lone high":        `{"a":"\ud800"}`,
		"lone low":         `{"a":"\udc00x"}`,
		"duplicate key":    `{"a":1,"a":1}`,
		"float":            `{"a":1.5}`,
		"exponent":         `{"a":1e3}`,
		"beyond 2^53-1":    `{"a":9007199254740992}`,
		"leading zero":     `{"a":01}`,
		"raw control char": "{\"a\":\"\x01\"}",
		"trailing data":    `{"a":1} {}`,
		"unclosed":         `{"a":1`,
		"bad literal":      `{"a":tru}`,
		"bad escape":       `{"a":"\x"}`,
		"empty":            ``,
		"too deep":         strings.Repeat("[", MaxDepth+1) + strings.Repeat("]", MaxDepth+1),
		"NaN":              `{"a":NaN}`,
		"NUL escape":       `{"a":"\u0000"}`,
		"single quotes":    `{'a':1}`,
		"trailing comma":   `{"a":1,}`,
	}
	for name, in := range cases {
		if out, err := Canonical([]byte(in)); err == nil {
			t.Errorf("%s: accepted %q as %q", name, in, out)
		}
	}
	if _, err := Canonical([]byte(strings.Repeat("[", MaxDepth) + strings.Repeat("]", MaxDepth))); err != nil {
		t.Errorf("depth %d should be accepted: %v", MaxDepth, err)
	}
}
