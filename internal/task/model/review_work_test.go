package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNotShownAsOthers(t *testing.T) {
	const a, b = "a1b2c3d400112233445566778899aabbccddeeff", "bbbbbbbb00112233445566778899aabbccddeeff"
	report := func(by, state string, shas ...string) *Comment {
		r := &Report{State: state}
		for _, s := range shas {
			r.Commits = append(r.Commits, CommitRef{SHA: s})
		}
		return &Comment{AuthorID: by, Report: r}
	}
	handed := func(by string, shas ...string) *Comment { return report(by, ReportReadyForReview, shas...) }
	held := handed("key", a, b)
	held.Report.HolderID = "key#codex-1"

	for name, c := range map[string]struct {
		comments []*Comment
		want     string
	}{
		"another session handed over both":          {[]*Comment{handed("tok#1", a, b)}, ""},
		"in two hand-overs, by short sha":           {[]*Comment{handed("tok#1", a[:8]), handed("tok#2", "BBBBBBB")}, ""},
		"another session of the key, which held it": {[]*Comment{held}, ""},
		"nobody reported anything":                  {nil, a},
		"one commit is in no report":                {[]*Comment{handed("tok#1", a)}, b},
		"too few digits":                            {[]*Comment{handed("tok#1", a, b[:6])}, b},
		"a note is no hand-over":                    {[]*Comment{report("tok#1", ReportWorking, a, b)}, a},
		"the nameless session handed it over too":   {[]*Comment{handed("tok#1", a, b), handed("key", b)}, b},
		"the nameless session noted it as its work": {[]*Comment{handed("tok#1", a, b), report("key", ReportWorking, a)}, a},
		"the reviewer noted it as its work":         {[]*Comment{report("key#codex-2", ReportWorking, b), handed("tok#1", a, b)}, b},
		"a comment without a report says nothing":   {[]*Comment{{AuthorID: "key"}, handed("tok#1", a, b)}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, c.want, NotShownAsOthers(c.comments, []string{a, b}, "key", "key#codex-2", func(x, y string) bool { return x == y }))
		})
	}
}
