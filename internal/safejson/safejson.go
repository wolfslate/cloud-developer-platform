// Package safejson decodes untrusted JSON strictly (CLAUDE.md: untrusted
// JSON goes through a safe parser). It refuses input that encoding/json would
// read silently in a way another tool might not: duplicate object keys (one
// value wins without notice), unpaired UTF-16 surrogate escapes (replaced by
// U+FFFD), invalid UTF-8, fractional or exponent numbers, nesting deeper than
// MaxDepth and data after the value.
package safejson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxDepth is the deepest nesting accepted.
const MaxDepth = 32

// Decode checks data and decodes it into v, refusing fields v does not have.
func Decode(data []byte, v any) error { return decode(data, v, true) }

// DecodeLoose checks data and decodes it into v, ignoring fields v does not
// have (for reading answers that carry more than the reader needs).
func DecodeLoose(data []byte, v any) error { return decode(data, v, false) }

func decode(data []byte, v any, strict bool) error {
	if err := Check(data); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if strict {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(v); err != nil {
		return err
	}
	return nil
}

// Check validates data without decoding it.
func Check(data []byte) error {
	if !utf8.Valid(data) {
		return errors.New("json: not valid UTF-8")
	}
	if err := checkSurrogates(data); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	type frame struct {
		object bool
		keys   map[string]bool
		key    bool // the next string in this object is a key
	}
	var stack []*frame
	values := 0
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("json: %w", err)
		}
		var top *frame
		if len(stack) > 0 {
			top = stack[len(stack)-1]
		}
		if len(stack) == 0 {
			values++
			if values > 1 {
				return errors.New("json: data after the value")
			}
		}
		switch t := tok.(type) {
		case json.Delim:
			switch t {
			case '{', '[':
				if top != nil && top.object {
					top.key = true
				}
				if len(stack) >= MaxDepth {
					return fmt.Errorf("json: nesting deeper than %d", MaxDepth)
				}
				stack = append(stack, &frame{object: t == '{', keys: map[string]bool{}, key: t == '{'})
			case '}', ']':
				stack = stack[:len(stack)-1]
				if len(stack) == 0 {
					continue
				}
			}
			continue
		case string:
			if top != nil && top.object && top.key {
				if top.keys[t] {
					return errors.New("json: duplicate object key")
				}
				top.keys[t] = true
				top.key = false
				continue
			}
		case json.Number:
			if strings.ContainsAny(string(t), ".eE") {
				return errors.New("json: only integers are accepted")
			}
			if _, err := strconv.ParseInt(string(t), 10, 64); err != nil {
				return errors.New("json: integer out of range")
			}
		}
		if top != nil && top.object {
			top.key = true
		}
	}
	return nil
}

// checkSurrogates refuses \u escapes that encode half of a UTF-16 pair.
func checkSurrogates(data []byte) error {
	in := false
	for i := 0; i < len(data); i++ {
		c := data[i]
		switch {
		case !in:
			in = c == '"'
		case c == '"':
			in = false
		case c == '\\' && i+1 < len(data):
			i++
			if data[i] != 'u' || i+4 >= len(data) {
				continue
			}
			r, err := strconv.ParseUint(string(data[i+1:i+5]), 16, 32)
			if err != nil {
				return errors.New("json: bad \\u escape")
			}
			i += 4
			switch {
			case r >= 0xDC00 && r <= 0xDFFF:
				return errors.New("json: unpaired surrogate escape")
			case r >= 0xD800 && r <= 0xDBFF:
				if i+6 >= len(data) || data[i+1] != '\\' || data[i+2] != 'u' {
					return errors.New("json: unpaired surrogate escape")
				}
				low, err := strconv.ParseUint(string(data[i+3:i+7]), 16, 32)
				if err != nil || low < 0xDC00 || low > 0xDFFF {
					return errors.New("json: unpaired surrogate escape")
				}
				i += 6
			}
		}
	}
	return nil
}
