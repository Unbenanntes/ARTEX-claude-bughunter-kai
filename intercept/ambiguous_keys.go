package intercept

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"unicode"
)

// AmbiguousInputKeys reports a tool input whose top-level object names one key
// twice: as an exact duplicate, or as two spellings that differ only in case.
// The Go tools decode their input into structs, where a key matches a field
// whatever its case (Unicode simple folding) and the last duplicate wins, while
// a decoder in another language may keep the first value or match the case
// exactly. Two readers of one call can then see two different commands, so
// such an input is refused rather than interpreted. For ExecuteExtraTool the
// params of the inner call are checked as well. keys names the colliding pair
// for the error message. Input that is not a JSON object is not ambiguous here:
// the schema check rejects it.
func AmbiguousInputKeys(toolName string, input []byte) (keys string, ambiguous bool) {
	if keys, ambiguous = ambiguousObjectKeys(input); ambiguous {
		return keys, true
	}
	if _, inner, ok := UnwrapExtraTool(toolName, input); ok {
		return ambiguousObjectKeys(inner)
	}
	return "", false
}

// ambiguousObjectKeys checks the keys of one JSON object, without descending
// into its values: nested objects such as HTTP header maps may carry
// case-variant keys on purpose.
func ambiguousObjectKeys(input []byte) (string, bool) {
	dec := json.NewDecoder(bytes.NewReader(input))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return "", false
	}
	seen := map[string]string{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return "", false
		}
		key, ok := tok.(string)
		if !ok {
			return "", false
		}
		folded := foldKey(key)
		if prev, dup := seen[folded]; dup {
			return strconv.Quote(prev) + " and " + strconv.Quote(key), true
		}
		seen[folded] = key
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return "", false
		}
	}
	return "", false
}

// foldKey maps every rune of s to the smallest rune of its simple case-folding
// orbit, so two keys fold to the same string exactly when bytes.EqualFold, the
// comparison encoding/json uses for field names, reports them equal ("K", "k"
// and the Kelvin sign all fold to "K").
func foldKey(s string) string {
	var b strings.Builder
	for _, r := range s {
		m := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			m = min(m, f)
		}
		b.WriteRune(m)
	}
	return b.String()
}
