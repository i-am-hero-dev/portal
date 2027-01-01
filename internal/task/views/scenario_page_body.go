package views

import (
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"

	"iamhero.dev/internal/task/model"
)

func itoa(n int) string { return strconv.Itoa(n) }

// parseBody lays the stored excerpt out for the sheet: numbered key/value
// lines when it is a flat JSON object, else the plain text. The excerpt is
// cut at model.ExcerptChars, so a long JSON body usually ends mid-way and
// stays plain text. Everything is rendered by templ, which escapes it.
func parseBody(excerpt string) BodyView {
	b := BodyView{Chars: len([]rune(excerpt)), Text: excerpt}
	b.Truncated = b.Chars >= model.ExcerptChars
	if pairs, ok := flatJSON(excerpt); ok {
		b.Pairs = pairs
	}
	return b
}

// flatJSON reads {"k": scalar, …} in document order; anything else (nested
// values, arrays, trailing text, a cut-off body) is not flat JSON.
func flatJSON(s string) ([]BodyPair, bool) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, false
	}
	var pairs []BodyPair
	for dec.More() {
		k, err := dec.Token()
		key, isStr := k.(string)
		if err != nil || !isStr {
			return nil, false
		}
		v, err := dec.Token()
		if err != nil {
			return nil, false
		}
		switch x := v.(type) {
		case string:
			pairs = append(pairs, BodyPair{key, strconv.Quote(x)})
		case json.Number:
			pairs = append(pairs, BodyPair{key, x.String()})
		case bool:
			pairs = append(pairs, BodyPair{key, strconv.FormatBool(x)})
		case nil:
			pairs = append(pairs, BodyPair{key, "null"})
		default: // a nested object or array
			return nil, false
		}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) { // anything after the object
		return nil, false
	}
	return pairs, len(pairs) > 0
}

// removeText is the question before a scenario goes: for a decided one with what is lost.
func (c *ScenarioCard) removeText() string {
	if c.Decided {
		return "Remove " + c.ID + ", your answer to " + c.Question + "? Reports and reviews will no longer check it. The answer stays in Decisions."
	}
	return "Remove scenario " + c.ID + "?"
}

// from is who wrote it, in the line above its spec.
func (c *ScenarioCard) from() string {
	if c.Decided {
		return "your answer to " + c.Question + ", no edit"
	}
	return c.Author
}
