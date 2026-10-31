package safejson

import (
	"strings"
	"testing"
)

type body struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
	Tags  []struct {
		K string `json:"k"`
	} `json:"tags"`
}

func TestDecodeAcceptsPlainJSON(t *testing.T) {
	var b body
	if err := Decode([]byte(`{"name":"éé 😀","count":3,"tags":[{"k":"a"}]}`), &b); err != nil {
		t.Fatal(err)
	}
	if b.Count != 3 || len(b.Tags) != 1 || !strings.HasPrefix(b.Name, "éé") {
		t.Fatalf("%+v", b)
	}
}

func TestDecodeRefusesUnsafeInput(t *testing.T) {
	cases := map[string]string{
		"duplicate key":       `{"name":"a","name":"b"}`,
		"nested duplicate":    `{"tags":[{"k":"a","k":"b"}]}`,
		"lone high surrogate": `{"name":"\ud800"}`,
		"lone low surrogate":  `{"name":"\udc00x"}`,
		"float":               `{"count":1.5}`,
		"exponent":            `{"count":1e3}`,
		"trailing data":       `{"name":"a"} {}`,
		"unknown field":       `{"name":"a","extra":1}`,
		"invalid UTF-8":       "{\"name\":\"\xff\"}",
		"too deep":            strings.Repeat(`{"tags":[`, 40) + strings.Repeat(`]}`, 40),
		"not JSON":            `{name:1}`,
	}
	for name, in := range cases {
		var b body
		if err := Decode([]byte(in), &b); err == nil {
			t.Errorf("%s: accepted %q", name, in)
		}
	}
}

// Loose decoding takes the fields it knows and ignores others, with the
// same safety checks.
func TestDecodeLoose(t *testing.T) {
	var b body
	if err := DecodeLoose([]byte(`{"name":"a","extra":{"x":1}}`), &b); err != nil || b.Name != "a" {
		t.Fatalf("%+v %v", b, err)
	}
	if err := DecodeLoose([]byte(`{"name":"a","name":"b"}`), &b); err == nil {
		t.Fatal("loose decoding accepted a duplicate key")
	}
}
