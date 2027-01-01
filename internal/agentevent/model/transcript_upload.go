package model

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

// TranscriptUpload is a transcript body the hub has accepted and not yet
// cleaned. Cleaning (redaction of every field, building the stored turns)
// costs seconds for a long session, so the upload request only keeps the body
// as it came and a background job cleans it. It lives in its own collection,
// which no reader touches: a turn is shown only after it went through
// NewTranscript.
//
// Every upload is a document of its own with a new Version, and its job
// cleans and removes that document only. A body that turns out to be broken
// therefore costs nothing but itself; the stored transcript is written by an
// upsert that keeps the newest result.
type TranscriptUpload struct {
	ID        bson.ObjectID `bson:"_id,omitempty"`
	TenantID  string        `bson:"tenantID"`
	OwnerID   string        `bson:"ownerID,omitempty"` // as Session.OwnerID
	SessionID string        `bson:"sessionID"`
	Machine   string        `bson:"machine,omitempty"`
	// Body is the request body as sent: gzip when Gzip is set, else JSON.
	Body []byte            `bson:"body"`
	Gzip bool              `bson:"gzip"`
	Base *TranscriptCursor `bson:"base,omitempty"`
	// Version is new with every upload; the job is started for one version.
	Version    bson.ObjectID `bson:"version"`
	UploadedAt time.Time     `bson:"uploadedAt"`
}

// UploadRetention is how long an upload nobody cleaned stays. A job removes
// its upload when it is done, so this only bounds the leftovers of a job that
// could never run; the next Stop of the session sends the transcript again.
const UploadRetention = 48 * time.Hour

// ErrBodyTooLarge is returned by Inflate when the body is larger than
// MaxTranscriptBytes after decompression.
var ErrBodyTooLarge = errors.New("transcript body is larger than the limit after decompression")

// Inflate returns the JSON of an upload body. The DECOMPRESSED size is capped
// by reading at most MaxTranscriptBytes+1 bytes, so a small body that expands
// to gigabytes costs 8 MB, not memory.
func Inflate(raw []byte, isGzip bool) ([]byte, error) {
	var r io.Reader = bytes.NewReader(raw)
	if isGzip {
		gz, err := gzip.NewReader(r)
		if err != nil {
			return nil, errx.Validation("body is not valid gzip")
		}
		defer func() { _ = gz.Close() }() // reading from memory: Close cannot fail in a way that matters
		r = gz
	}
	out, err := io.ReadAll(io.LimitReader(r, MaxTranscriptBytes+1))
	if err != nil {
		return nil, errx.Validation("body is not valid gzip")
	}
	if len(out) > MaxTranscriptBytes {
		return nil, ErrBodyTooLarge
	}
	return out, nil
}

// CheckTranscriptInput is the part of NewTranscript's validation that needs no
// redaction: the session id and at least one turn the transcript would keep.
// The upload request runs it so an empty or malformed body is still refused
// at once, with a 422, and not silently dropped by the background job.
func CheckTranscriptInput(in *TranscriptInput) error {
	if err := checkSessionID(in.SessionID); err != nil {
		return err
	}
	for i := range in.Turns {
		if usableTurn(&in.Turns[i]) {
			return nil
		}
	}
	return errx.Validation("transcript has no turns")
}

func checkSessionID(id string) error {
	if id == "" {
		return errx.Validation("session_id is required")
	}
	if len(id) > maxSessionIDLen {
		return errx.Validation("session_id is too long")
	}
	return nil
}

// usableTurn says whether cleanTurn would keep the turn (it has a role the
// transcript knows and some content), without cleaning it.
func usableTurn(t *TurnInput) bool {
	switch t.Role {
	case RoleUser, RoleAssistant:
		return strings.TrimSpace(t.Text) != ""
	case RoleTool:
		return t.Tool != ""
	}
	return false
}
