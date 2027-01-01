package handlers_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	"iamhero.dev/pkg/actor"
)

func TestCard_SaysThatAnApprovalOutlivesABack(t *testing.T) {
	r, path := newRig("x")
	m := &r.st.Marks[1]
	m.ByType, m.At = actor.TypeUser, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	_, html := r.do(t, http.MethodGet, path, nil)
	assert.NotContains(t, html, "later review sent")
	assert.NotContains(t, html, "LAPSED")

	back := &release.Verdict{TaskKey: "DEMO-1", SHA: "<b>", At: m.At.Add(time.Hour)}
	r.st.Standings = []release.Standing{{Commit: &r.st.Line.Commits[0], Approval: m, Approvals: []release.Approval{{Mark: m, Back: back}}}}
	_, html = r.do(t, http.MethodGet, path, nil)
	assert.Contains(t, html, "Still counts, although a later review sent DEMO-1 back (&lt;b&gt;, 2026-01-02 04:04 UTC). The approval of a person stays until it is withdrawn.")
	m.ByType = actor.TypeAgent
	_, html = r.do(t, http.MethodGet, path, nil)
	assert.Contains(t, html, "Does not count any more: a later review sent DEMO-1 back")
	assert.Equal(t, 2, strings.Count(html, "APPROVAL LAPSED<"), "the mark and the commit")
	assert.NotContains(t, html, "APPROVED<")
	assert.Contains(t, html, "A later review cancelled it for this commit.")
	assert.NotContains(t, html, "nothing changes")
	assert.NotContains(t, html, "lose it too")
	m.TaskKey, r.st.Standings[0].Approvals[0].Earlier = "DEMO-2", true
	_, html = r.do(t, http.MethodGet, path, nil)
	assert.Contains(t, html, "cancelled it for this commit. The earlier commits of DEMO-2 that it is built on lose it too.")

	r.st.Standings[0].Approvals[0].Answered = true
	_, html = r.do(t, http.MethodGet, path, nil)
	assert.Contains(t, html, "A release that also has the later ok may still need it.")

	r.st.Standings[0].Approvals[0].Answered, r.st.Standings[0].Approvals[0].Accepted = false, true
	_, html = r.do(t, http.MethodGet, path, nil)
	assert.Contains(t, html, "the commit may ship on that ok, not on this approval.")
	assert.Contains(t, html, "It may ship on the later ok.")
	assert.Equal(t, 2, strings.Count(html, "APPROVAL LAPSED<"))
	assert.NotContains(t, html, "APPROVED<")

	// A person approved the commit too: each has its own answer, and the commit is approved.
	other := *m
	other.ID, other.ByType, other.TaskKey = bson.NewObjectID(), actor.TypeUser, ""
	r.st.Marks = append(r.st.Marks, other)
	r.st.Standings[0].Approvals = []release.Approval{{Mark: &r.st.Marks[1], Back: back}, {Mark: &r.st.Marks[len(r.st.Marks)-1], Back: back}}
	_, html = r.do(t, http.MethodGet, path, nil)
	assert.Contains(t, html, "Does not count any more: ")
	assert.Contains(t, html, "Still counts, although ")
	assert.Contains(t, html, "Another approval of this commit stays.")
	assert.Contains(t, html, `aria-label="Clear: APPROVAL LAPSED `)
	assert.Equal(t, 1, strings.Count(html, "APPROVAL LAPSED<"), "only the mark of the agent")
	assert.Equal(t, 2, strings.Count(html, "APPROVED<"), "the mark of the person and the commit")

	r.st.Standings[0].Approvals = []release.Approval{{Mark: m}}
	_, html = r.do(t, http.MethodGet, path, nil)
	assert.NotContains(t, html, "Counts", "nothing happened to it: the label says enough")
}
