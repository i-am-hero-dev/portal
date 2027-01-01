package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Outcomes of a reading.
const (
	ReadingReady = "ready" // the task may be handed out
	ReadingBack  = "back"  // its author has something to settle first
)

// Reading is the review of a task's text before the task is first handed out.
// A task has at most one, the newest.
type Reading struct {
	// ID names the reading. The comment with its answer has the same id, so an
	// answer that is sent twice is written once.
	ID bson.ObjectID `bson:"id" json:"id"`
	// Hash is TextHash of what is read: the outcome holds for that text only.
	Hash string `bson:"hash" json:"-"`
	// SessionID is the reader. It never gets the task it passed.
	SessionID string    `bson:"sessionID" json:"sessionID"`
	StartedAt time.Time `bson:"startedAt" json:"startedAt"`
	ExpiresAt time.Time `bson:"expiresAt" json:"expiresAt"`
	// Text is what the reader judges, TextToRead of the task at the start. It goes
	// with the outcome.
	Text string `bson:"text,omitempty" json:"-"`
	// Answer is saved whole before its comment and its tier are written, so whoever
	// goes on after a crash writes the same. It goes with the outcome.
	Answer *ReadingAnswer `bson:"answer,omitempty" json:"-"`
	// Outcome is "" until the answer is complete, its comment included.
	Outcome    string     `bson:"outcome,omitempty"    json:"outcome,omitempty"`
	AnsweredAt *time.Time `bson:"answeredAt,omitempty" json:"answeredAt,omitempty"`
	// Ended says why nobody reads it any more: it could not start, or somebody ended
	// it. Such a reading takes no answer. It stays, so that the task is known to need one.
	Ended string `bson:"ended,omitempty" json:"ended,omitempty"`
	// NoReader: it could not start, and somebody has to start it when a reader is there.
	NoReader bool `bson:"noReader,omitempty" json:"noReader,omitempty"`
	// SentBack: a reader sent a text of this task back, and none was found ready since.
	// A later reading takes it over, so one that could not start does not hide it.
	SentBack bool `bson:"sentBack,omitempty" json:"-"`
	// Readers are the kinds of readers that were there at the last look, ReadableAt is
	// when a kind was there that had not been: that wakes the orchestrator, once.
	Readers    []string   `bson:"readers,omitempty"    json:"-"`
	ReadableAt *time.Time `bson:"readableAt,omitempty" json:"-"`
}

// ReadingAnswer is what a reader said.
type ReadingAnswer struct {
	Outcome string `bson:"outcome"`
	Notes   string `bson:"notes"` // the text of the comment
	// Tier corrects the predicted tier, "" does not. Gen is the prediction it counts as.
	Tier string `bson:"tier,omitempty"`
	Gen  string `bson:"gen"`
}

// ActiveAt reports whether the reader still works on it at now.
func (r *Reading) ActiveAt(now time.Time) bool {
	return r != nil && r.Outcome == "" && r.ExpiresAt.After(now)
}

// Holds reports whether it keeps the task from going out by the guess of a tier: it is
// being read, or a back is not settled. One that gave no answer says nothing about the text.
func (r *Reading) Holds(now time.Time) bool {
	return r.ActiveAt(now) || r.backOpen()
}

// Next is what a new reading of the task takes over from r.
func (r *Reading) Next(n *Reading) {
	if r == nil {
		return
	}
	n.SentBack = r.backOpen()
	if r.Hash == n.Hash {
		n.Readers = r.Readers // the orchestrator was told of them
	}
}

func (r *Reading) backOpen() bool {
	return r != nil && r.Outcome != ReadingReady && (r.SentBack || r.Outcome == ReadingBack)
}

// SentBackText is the reading that sent the text back that the task has now, nil when that
// text was not read, was found ready, or was changed since.
func (t *Task) SentBackText() *Reading {
	if r := t.Reading; r != nil && r.Outcome == ReadingBack && r.Hash == t.TextHash() {
		return r
	}
	return nil
}

// Settling reports whether the session that was handed the text still has that step at now:
// it did not end, and the text and its reading are those it was handed for.
func (t *Task) Settling(now time.Time) bool {
	if !t.Assignment.Settles(now) || t.Claim.ActiveAt(now) || t.DeletedAt != nil || IsClosed(t.Status) {
		return false
	}
	r := t.SentBackText()
	return r != nil && r.ID == *t.Assignment.Settle
}

// TextAskedAt is when the last thing came that may let a session settle the text that did
// not before: the answer of the reader, or one of the owner. Zero for neither.
func (t *Task) TextAskedAt() time.Time {
	var last time.Time
	if r := t.Reading; r != nil && r.AnsweredAt != nil {
		last = *r.AnsweredAt
	}
	for i := range t.Questions {
		if at := t.Questions[i].AnsweredAt; at != nil && at.After(last) {
			last = *at
		}
	}
	return last
}

// RefusedText reports whether the session gave the task back since TextAskedAt.
func (t *Task) RefusedText(sessionID string) bool {
	since := t.TextAskedAt()
	return slices.ContainsFunc(t.Refusals, func(r Refusal) bool { return r.SessionID == sessionID && !r.At.Before(since) })
}

// ReadingSkip says why a task was handed out without a reading.
type ReadingSkip struct {
	Tier string `bson:"tier" json:"tier"`
	// From is whose tier it was, as in tasktier: owner or predicted.
	From string `bson:"from" json:"from"`
	// Version is the tier set that allowed it.
	Version string `bson:"version" json:"version"`
}

// HandedOut is the first hand-out of a task by a dispatcher. It is written once.
type HandedOut struct {
	At      time.Time    `bson:"at"                json:"at"`
	Skipped *ReadingSkip `bson:"skipped,omitempty" json:"skipped,omitempty"`
}

// WorkedOnBefore reports whether somebody had the task already: then the review of
// its text comes too late. A status alone does not say so: anybody can set it. Tasks
// from before the hand-out was stored got one by a migration.
func (t *Task) WorkedOnBefore() bool {
	return t.FirstHandOut != nil || len(t.ClaimStarts) > 0 || len(t.ClaimLog) > 0
}

// TextHash identifies what the task says: title, description and the scenarios that were written for it. Any
// change of a character gives another one, only the kind of line ending does not.
func (t *Task) TextHash() string {
	lines := func(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }
	text := make([]string, 0, 2+3*len(t.Scenarios))
	text = append(text, lines(t.Title), lines(t.Description))
	for i := range t.Scenarios {
		if t.Scenarios[i].Decided() {
			continue // an answer of the owner needs no new reading
		}
		text = append(text, t.Scenarios[i].ID, lines(t.Scenarios[i].Text), t.Scenarios[i].Tag)
	}
	raw, err := json.Marshal(text) // a list of strings: cannot fail
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// TextToRead is what TextHash covers, as a reader gets it.
func (t *Task) TextToRead() string {
	var b strings.Builder
	b.WriteString("Title: " + t.Title + "\n\n" + t.Description + "\n\nAcceptance scenarios")
	if !slices.ContainsFunc(t.Scenarios, func(s Scenario) bool { return !s.Decided() }) { //nolint:gocritic // a few scenarios
		b.WriteString(": none")
	}
	for i := range t.Scenarios {
		sc := &t.Scenarios[i]
		if sc.Decided() {
			continue
		}
		b.WriteString("\n" + sc.ID)
		if sc.Tag != "" {
			b.WriteString(" (" + sc.Tag + ")")
		}
		b.WriteString(": " + sc.Text)
	}
	return b.String()
}
