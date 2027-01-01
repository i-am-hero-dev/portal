package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReview_OutsideChange(t *testing.T) {
	files := []string{"internal/pace/store.go", "docs/a note.md", "Makefile", "static/js/app.js", "go.mod", "web/app.js"}
	for where, want := range map[string]bool{
		"internal/page/answer_slot.go":                         true,
		"internal/page/answer_slot.go:12-40":                   true,
		"`./internal/page/answer_slot.go:12`, web/x.ts#L3":     true,
		"answer_slot.go:12":                                    true,
		"internal/pace/store.go.bak":                           true, // another file
		"tools/go.mod:7":                                       true, // not go.mod of the root
		"web/app.jsx:3":                                        true, // not web/app.js
		"internal/page/view.templ.html:4 GET":                  true, // a route elsewhere
		"assets/icon.svg:2":                                    true, // any ending
		"deploy/Dockerfile:4":                                  true, // no ending
		"Dockerfile:4":                                         true,
		"GET /api/x internal/page/slot.go:3":                   true, // the address is skipped
		"internal/page/slot.go:3-5":                            true,
		"a read/write race, and/or I/O 24/7":                   false, // words, not files
		"origin/main, text/html, application/json, n/a":        false,
		"internal/pace":                                        false, // a folder of the change
		"internal/pace/":                                       false,
		"a/internal/pace/store.go:3":                           false, // a side of a git diff
		"b/internal/pace/store.go":                             false,
		"./docs/a note.md:3":                                   false,
		"internal/page:12":                                     true,
		"CI/CD, the sign-in/sign-out flow":                     false, // words
		"net/http.URL":                                         false, // Go names, no files
		"internal/runner.ID":                                   false,
		"./pace/store.go:2":                                    true, // the root, not internal/pace
		"assets/README.MD:2":                                   true,
		"web.v2/app.js:3":                                      true,
		"./config.properties:4":                                true,
		"go.mod:3":                                             false,
		"static/js/app.js.":                                    false, // the end of a sentence
		"internal/page/store.go":                               true,
		"internal/pace/store.go":                               false,
		"internal/pace/store.go:12:3.":                         false,
		"internal/page/answer_slot.go internal/pace/store.go":  false,
		"/work/acme__shop/internal/pace/store.go:7":            false,
		"pace/store.go:7":                                      false,
		"store.go:7":                                           false,
		"docs/a note.md:3":                                     false,
		"app.js":                                               false,
		"other.js":                                             false, // may be a word of a sentence
		"":                                                     false,
		"./a/internal/pace/store.go:2":                         true, // the folder a of the root
		"./b/internal/pace/store.go:2":                         true,
		"b/pace/store.go:2":                                    true, // a side of a diff is before a whole path
		"a/store.go:2":                                         true,
		"b/internal/page/slot.go:2 in internal/pace":           true, // the file counts, not the folder beside it
		"internal/pace/, internal/page/slot.go:2":              true,
		"internal/pace, seen from internal/runner.ID":          false, // no other file is named
		"internal/pace, p95 1.5/2.0 s":                         false, // numbers
		"internal/pace, since release/v0.2.2":                  false,
		"release/v0.2.2:3":                                     true, // a line makes it a file
		"man/tool.1":                                           true, // an ending of digits
		"fixtures/output.42 in internal/pace":                  true,
		"fixtures/v2.42":                                       false,
		"b/internal/pace/ in the diff":                         false,
		"internal/page/slot.go:2 and b/internal/pace/store.go": false,
		"/today at 390 px":                                     false,
		"POST /api/tasks":                                      false,
		"https://example.com/a/b.html":                         false,
		"internal/runner.Report":                               false,
		"encoding/json.Marshal":                                false,
		"go.example.org/mongo-driver/v2/bson.ObjectID":         false,
		"example.com:443":                                      false,
		"example.com:8080/healthz":                             false,
		"example.com/static/app.css":                           false,
		"GET api/v1/feed.json":                                 false,
		".github/workflows/ci.yml:3":                           true,
		"make test, v1.2, example.com":                         false,
	} {
		r := &Review{Verdict: ReviewBack, Points: []ReviewPoint{{Severity: SeverityShould, Where: where}}}
		assert.Equal(t, want, r.OutsideChange(files), "%q", where)
	}

	// A repo with folders a and b: a path in them is one of the change only whole. Its end
	// is taken for a side of a diff, which starts at the root.
	for where, want := range map[string]bool{"b/x.go:2": false, "b/b/x.go:2": false, "./b/x.go:2": false, "a/lib/x.go:2": true, "b/lib/y.go:2": true, "./a/lib/x.go:2": true, "pkg/a/lib/x.go:2": false, "lib/x.go:2": false} {
		r := &Review{Verdict: ReviewBack, Points: []ReviewPoint{{Severity: SeverityShould, Where: where}}}
		assert.Equal(t, want, r.OutsideChange([]string{"b/x.go", "pkg/a/lib/x.go", "pkg/b/lib/y.go"}), "%q", where)
	}

	out, in := "internal/page/slot.go:1", "internal/pace/store.go:1"
	point := func(severity, where string) ReviewPoint { return ReviewPoint{Severity: severity, Where: where} }
	assert.False(t, (&Review{Verdict: ReviewBack, Points: []ReviewPoint{point(SeverityBlocker, out), point(SeverityShould, in)}}).OutsideChange(files))
	both := []ReviewPoint{point(SeverityBlocker, out), point(SeverityNit, in)}
	assert.True(t, (&Review{Verdict: ReviewBack, Points: both}).OutsideChange(files), "a nit sends nothing back")
	both[1].Harm = HarmDataLoss
	assert.False(t, (&Review{Verdict: ReviewBack, Points: both}).OutsideChange(files), "a nit with a harm sends it back")
	assert.True(t, (&Review{Verdict: ReviewBack, Points: []ReviewPoint{{Severity: SeverityNit, Where: out, Harm: HarmSecurity}}}).OutsideChange(files))
	assert.False(t, (&Review{Verdict: ReviewBack, Points: both}).OutsideChange(nil), "not known")
	assert.False(t, (&Review{Verdict: ReviewOK, Points: both}).OutsideChange(files))
}
