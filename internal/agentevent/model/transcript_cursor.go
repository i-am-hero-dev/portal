package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
)

const (
	TranscriptDeltaPath    = "/api/v1/agent-sessions/transcript/delta"
	TranscriptIndexHeader  = "X-Transcript-From"
	TranscriptDigestHeader = "X-Transcript-Prefix"
)

// TranscriptCursor identifies the ordered prefix of input turns from which
// the retained transcript was built. The count is independent of turns the
// server drops while cleaning. Digest contains no transcript text.
type TranscriptCursor struct {
	Count  int    `bson:"count" json:"count"`
	Digest string `bson:"digest" json:"digest"`
	Bytes  int    `bson:"bytes" json:"-"`
}

func (c TranscriptCursor) Matches(other TranscriptCursor) bool {
	return c.Count == other.Count && c.Digest == other.Digest
}

// Extend fingerprints further turns, starting with this prefix's digest.
func (c TranscriptCursor) Extend(turns []TurnInput) (TranscriptCursor, error) {
	var seed [sha256.Size]byte
	if c.Count != 0 {
		b, err := hex.DecodeString(c.Digest)
		if err != nil || len(b) != sha256.Size {
			return TranscriptCursor{}, errors.New("invalid transcript prefix digest")
		}
		copy(seed[:], b)
	}
	for _, turn := range turns {
		body, err := json.Marshal(turn)
		if err != nil {
			return TranscriptCursor{}, err
		}
		c.Bytes += len(body) + 1
		seed = sha256.Sum256(append(seed[:], body...))
	}
	if len(turns) > 0 {
		c.Count += len(turns)
		c.Digest = hex.EncodeToString(seed[:])
	}
	return c, nil
}
