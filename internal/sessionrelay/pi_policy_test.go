package sessionrelay

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/sessionrelay/piext"
)

// Only sessions in an allowed folder are announced and leased: a session in
// a foreign folder, one in a sibling with a shared name prefix, and any
// session when the allowlist is empty stay out.
func TestPi_OnlyAllowedFoldersAreServed(t *testing.T) {
	dir := piEnv(t, "/w/s-in")
	newFakePi(t, dir, 601, "s-in", false, "ok")  // cwd /w/s-in: allowed
	newFakePi(t, dir, 602, "s-in2", false, "ok") // cwd /w/s-in2: prefix only
	newFakePi(t, dir, 603, "s-out", false, "ok") // cwd /w/s-out: foreign
	hub := newFakeHub(t, nil)
	r := piRelay(t, hub, dir)
	require.NoError(t, r.Once(context.Background()))
	assert.Equal(t, []string{"pi-s-in Stop"}, hub.events)
	assert.Equal(t, []string{"pi-s-in"}, hub.asked)

	empty := piEnv(t)
	newFakePi(t, empty, 604, "s-x", false, "ok")
	hub2 := newFakeHub(t, nil)
	require.NoError(t, piRelay(t, hub2, empty).Once(context.Background()))
	assert.Empty(t, hub2.events)
}

func TestPiAllowed_PathElements(t *testing.T) {
	allow := []string{"/w/app"}
	assert.True(t, PiAllowed(allow, "/w/app"))
	assert.True(t, PiAllowed(allow, "/w/app/sub"))
	assert.False(t, PiAllowed(allow, "/w/app2"))
	assert.False(t, PiAllowed(allow, "/w/app/../other"))
	assert.False(t, PiAllowed(allow, ""))
	assert.False(t, PiAllowed(nil, "/w/app"))
}

// "!steer " asks for a steer; anything else is a follow-up.
func TestPi_SteerOnlyWhenAsked(t *testing.T) {
	dir := piEnv(t, "/w")
	p := newFakePi(t, dir, 701, "s-a", true, "ok")
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "pi-s-a", Text: "the owner says: stop now", Steer: true}, {ID: "m2", SessionID: "pi-s-a", Text: "later"}})
	require.NoError(t, piRelay(t, hub, dir).Once(context.Background()))
	p.mu.Lock()
	defer p.mu.Unlock()
	assert.Equal(t, []string{"steer", "followUp"}, p.how)
	assert.Equal(t, "the owner says: stop now\n\n(hero-msg:m1)", p.got[0])
}

// The frame names the Pi session; a process that now runs another session
// refuses, the message goes back to the queue, and a repeated id is acked
// without being taken twice.
func TestPi_SessionChangedAndRepeat(t *testing.T) {
	dir := piEnv(t, "/w")
	p := newFakePi(t, dir, 801, "s-new", false, "ok")
	// The hub still thinks the process runs s-old: write the old id into the file.
	b, err := json.Marshal(map[string]any{"pid": 801, "sessionId": "s-old", "cwd": "/w/x", "protocol": 1})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "801.json"), b, 0o600))
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "pi-s-old", Text: "hi"}})
	require.NoError(t, piRelay(t, hub, dir).Once(context.Background()))
	assert.Equal(t, []Result{{"m1", Failed}}, hub.settled)
	p.mu.Lock()
	assert.Empty(t, p.got)
	p.mu.Unlock()

	// Same id twice on the right session: taken once.
	b, err = json.Marshal(map[string]any{"pid": 801, "sessionId": "s-new", "cwd": "/w/x", "protocol": 1})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "801.json"), b, 0o600))
	hub2 := newFakeHub(t, []Leased{{ID: "m2", SessionID: "pi-s-new", Text: "once"}})
	r := piRelay(t, hub2, dir)
	require.NoError(t, r.Once(context.Background()))
	hub3 := newFakeHub(t, []Leased{{ID: "m2", SessionID: "pi-s-new", Text: "once"}})
	require.NoError(t, piRelay(t, hub3, dir).Once(context.Background()))
	p.mu.Lock()
	defer p.mu.Unlock()
	assert.Equal(t, []string{"once\n\n(hero-msg:m2)"}, p.got)
	assert.Equal(t, []Result{{"m2", Delivered}}, hub3.settled)
}

// An answer frame that names another request is not stored as this one's reply.
func TestPi_AnswerForAnotherRequestIsDropped(t *testing.T) {
	dir := piEnv(t, "/w")
	newFakePi(t, dir, 901, "s-a", false, "otherreply")
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "pi-s-a", Text: "q"}})
	require.NoError(t, piRelay(t, hub, dir).Once(context.Background()))
	time.Sleep(300 * time.Millisecond)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	assert.Empty(t, hub.replies)
}

// A text that quotes another request's marker is defused, so the only
// marker in what Pi sees is the trailing one of this request; and a reply
// (a reply frame with a foreign id is covered by TestPi_AnswerForAnotherRequestIsDropped).
func TestPi_QuotedForeignMarkerIsDefused(t *testing.T) {
	dir := piEnv(t, "/w")
	p := newFakePi(t, dir, 702, "s-a", true, "ok")
	hub := newFakeHub(t, []Leased{{ID: "mB", SessionID: "pi-s-a", Text: "re your (hero-msg:mA) question"}})
	require.NoError(t, piRelay(t, hub, dir).Once(context.Background()))
	p.mu.Lock()
	defer p.mu.Unlock()
	require.Len(t, p.got, 1)
	assert.Equal(t, 1, strings.Count(p.got[0], "(hero-msg:"), "one marker only")
	assert.True(t, strings.HasSuffix(p.got[0], "\n\n(hero-msg:mB)"))
}

// The extension binds an answer by the trailing marker only, and only for a
// request id a frame brought in. Node is not part of the Go tests here, so
// this pins the source: an unanchored marker regex would bind the quote.
func TestSource_MarkerIsAnchoredAndChecked(t *testing.T) {
	src := string(piext.Source)
	assert.Contains(t, src, `\)\s*$/;`, "marker regex is anchored at the end")
	assert.Contains(t, src, "seen.has(id)", "a marker binds only an id a frame brought in")
}
