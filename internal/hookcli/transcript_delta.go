package hookcli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"iamhero.dev/internal/agentevent/model"
)

type transcriptState struct {
	Signature string                 `json:"signature"`
	Cursor    model.TranscriptCursor `json:"cursor"`
	// PendingBase lets an identical Stop check a 202 that the cleaner may
	// have rejected after the request completed.
	PendingBase *model.TranscriptCursor `json:"pending_base,omitempty"`
}

func sendTranscriptBody(ctx context.Context, cfg Config, body []byte, base model.TranscriptCursor) (transcriptState, error) {
	var in model.TranscriptInput
	var state transcriptState
	if json.Unmarshal(body, &in) == nil && in.Dropped == 0 {
		var err error
		state.Cursor, err = state.Cursor.Extend(in.Turns)
		if err != nil {
			return state, err
		}
		if matchesTranscriptPrefix(in.Turns, base) {
			conflict, err := sendTranscriptDelta(ctx, cfg, &in, base)
			if conflict != nil && err == nil && state.Cursor.Matches(*conflict) {
				return state, nil // the same suffix was already cleaned
			}
			if conflict != nil && err == nil && matchesTranscriptPrefix(in.Turns, *conflict) {
				base = *conflict
				conflict, err = sendTranscriptDelta(ctx, cfg, &in, base)
			}
			if err == nil && conflict == nil {
				state.PendingBase = &base
				return state, nil
			}
			var response *statusError
			if err != nil && (!errors.As(err, &response) || response.code != http.StatusNotFound) {
				return state, err
			}
		}
	}
	gz, err := gzipBytes(body)
	if err != nil {
		return state, err
	}
	return state, post(ctx, cfg, transcriptURLPath, gz, true, transcriptTimeout)
}

func matchesTranscriptPrefix(turns []model.TurnInput, base model.TranscriptCursor) bool {
	if base.Count <= 0 || base.Count >= len(turns) {
		return false
	}
	cursor, err := (model.TranscriptCursor{}).Extend(turns[:base.Count])
	return err == nil && cursor.Matches(base)
}

func sendTranscriptDelta(ctx context.Context, cfg Config, in *model.TranscriptInput, base model.TranscriptCursor) (*model.TranscriptCursor, error) {
	payload := *in
	payload.Turns = in.Turns[base.Count:]
	body, err := marshalNoEscape(payload)
	if err != nil {
		return nil, err
	}
	gz, err := gzipBytes(body)
	if err != nil {
		return nil, err
	}
	headers := http.Header{}
	headers.Set(model.TranscriptIndexHeader, strconv.Itoa(base.Count))
	headers.Set(model.TranscriptDigestHeader, base.Digest)
	ctx, cancel := context.WithTimeout(ctx, transcriptTimeout)
	defer cancel()
	resp, err := postResponse(ctx, cfg, model.TranscriptDeltaPath, gz, true, headers)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }() // no persistent response body
	if resp.StatusCode == http.StatusConflict {
		var cursor model.TranscriptCursor
		err = json.NewDecoder(io.LimitReader(resp.Body, 256)).Decode(&cursor)
		return &cursor, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &statusError{code: resp.StatusCode}
	}
	return nil, nil
}
