package model

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"

	"iamhero.dev/pkg/errx"
)

// ReadTranscriptHead checks an upload body the way the upload request needs
// and no further: it reads the session id and stops at the first turn the
// transcript would keep, so the cost does not grow with the length of the
// session (decoding all of an 8 MB body costs about 100 ms on the server's
// CPU). The rest of the body is read by the cleaning job, which drops a body
// that turns out to be broken. At most MaxTranscriptBytes of the inflated body
// are read, so a small body that expands to gigabytes costs 8 MB, not memory.
//
// An upload marked usage_only has no turns and needs none.
//
// The hook writes session_id before turns, so the usual body ends the read
// after a few turns; a body with turns first is read on to find the session id.
func ReadTranscriptHead(raw []byte, isGzip bool) (sessionID string, err error) {
	var src io.Reader = bytes.NewReader(raw)
	if isGzip {
		gz, gerr := gzip.NewReader(src)
		if gerr != nil {
			return "", errx.Validation("body is not valid gzip")
		}
		defer func() { _ = gz.Close() }() // reading from memory: Close cannot fail in a way that matters
		src = gz
	}
	dec := json.NewDecoder(io.LimitReader(src, MaxTranscriptBytes+1))
	if tok, terr := dec.Token(); terr != nil || tok != json.Delim('{') {
		return "", errx.Validation("body must be the transcript JSON object")
	}
	var usable bool
	for dec.More() {
		keyTok, kerr := dec.Token()
		key, ok := keyTok.(string)
		if kerr != nil || !ok {
			return "", errx.Validation("body must be the transcript JSON object")
		}
		switch key {
		case "session_id":
			var id string
			if dec.Decode(&id) != nil {
				return "", errx.Validation("session_id must be a string")
			}
			sessionID = id
		case "turns":
			found, serr := scanTurns(dec, sessionID != "")
			if serr != nil {
				return "", errx.Validation("body must be the transcript JSON object")
			}
			usable = usable || found
		case "usage_only":
			var only bool
			if dec.Decode(&only) != nil {
				return "", errx.Validation("usage_only must be true or false")
			}
			usable = usable || only
		default:
			var skip json.RawMessage
			if dec.Decode(&skip) != nil {
				return "", errx.Validation("body must be the transcript JSON object")
			}
		}
		// Enough for the request: a session id and a turn worth keeping.
		if sessionID != "" && usable {
			break
		}
	}
	if err := checkSessionID(sessionID); err != nil {
		return "", err
	}
	if !usable {
		return "", errx.Validation("transcript has no turns")
	}
	return sessionID, nil
}

// scanTurns reads the turns array up to its first usable turn. When the
// session id is known it stops right there, leaving the decoder inside the
// array (the caller stops reading too); otherwise it reads on to the end of the
// array, so the keys after it can still be scanned for the session id.
func scanTurns(dec *json.Decoder, haveSession bool) (bool, error) {
	tok, terr := dec.Token()
	if terr != nil {
		return false, terr
	}
	if _, isDelim := tok.(json.Delim); !isDelim {
		return false, nil // "turns": null or a scalar: no turns, and nothing left to read
	}
	if tok != json.Delim('[') {
		return false, errx.Validation("turns must be an array")
	}
	found := false
	for dec.More() {
		var t TurnInput
		if err := dec.Decode(&t); err != nil {
			return found, err
		}
		if !found && usableTurn(&t) {
			found = true
			if haveSession {
				return true, nil
			}
		}
	}
	_, err := dec.Token() // the closing ]
	return found, err
}
