package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// Cleaner turns an uploaded transcript into the stored one: it validates and
// redacts every field, then writes it. The request path runs it only on a hub
// without Temporal; otherwise the waiter runs Process in a workflow.
type Cleaner struct {
	transcripts agentevent.TranscriptStorage
	intervals   agentevent.IntervalStorage
	uploads     agentevent.UploadStorage
	log         *zap.Logger
	nowFn       func() time.Time
}

// NewCleaner builds a Cleaner for the waiter, which has no task resolver and
// so no TranscriptService.
func NewCleaner(t agentevent.TranscriptStorage, iv agentevent.IntervalStorage, up agentevent.UploadStorage, log *zap.Logger, clock func() time.Time) *Cleaner {
	return &Cleaner{transcripts: t, intervals: iv, uploads: up, log: log, nowFn: clock}
}

// Clean validates, redacts and stores one transcript.
//
// Retention: a transcript of a session that never worked on a task expires
// RawRetention after its last turn; once the session has any interval the
// transcript is kept. BindInterval handles a claim that comes later.
func (c *Cleaner) Clean(ctx context.Context, in *model.TranscriptInput, machine string) (*agentevent.TranscriptResult, error) {
	t, err := model.NewTranscript(in, machine, c.nowFn())
	if err != nil {
		return nil, err
	}
	if t.HasTurns() && in.Dropped == 0 && len(in.Turns) <= model.MaxTurns {
		source, hashErr := (model.TranscriptCursor{}).Extend(in.Turns)
		if hashErr != nil {
			return nil, fmt.Errorf("fingerprint transcript: %w", hashErr)
		}
		if source.Bytes <= model.MaxTranscriptBytes {
			t.Source = &source
		}
	}
	linked, err := c.retention(ctx, t)
	if err != nil {
		return nil, err
	}
	if err := c.transcripts.UpsertTranscript(ctx, t); err != nil {
		return nil, err
	}
	logctx.L(ctx, c.log).Debug("session transcript stored", zap.String("session", t.SessionID),
		zap.Int("turns", len(t.Turns)), zap.Bool("linked", linked))
	return &agentevent.TranscriptResult{Turns: len(t.Turns), Linked: linked}, nil
}

func (c *Cleaner) retention(ctx context.Context, t *model.Transcript) (bool, error) {
	ivs, err := c.intervals.IntervalsForSession(ctx, t.SessionID)
	if err != nil {
		return false, fmt.Errorf("load session intervals: %w", err)
	}
	if len(ivs) > 0 {
		return true, nil
	}
	// A review keeps the usage, which the task's spend is made of. It does not
	// link the session to the task.
	reviewed, err := c.intervals.Reviewed(ctx, t.SessionID)
	if err != nil {
		return false, fmt.Errorf("load session reviews: %w", err)
	}
	if reviewed && len(t.Turns) == 0 {
		return false, nil
	}
	exp := t.LastAt.Add(model.RawRetention)
	t.ExpireAt = &exp
	return false, nil
}

// Process cleans the upload of the session with that version and removes it.
// Every upload has its own job, so a broken one drops only itself. Running it
// again changes nothing: a missing upload ends it at once, and the stored
// transcript is written by an upsert that ignores an older payload. An upload that can never be cleaned
// (not JSON, no usable turn) is dropped and logged, because retrying it would
// fail the same way.
func (c *Cleaner) Process(ctx context.Context, sessionID string, version bson.ObjectID) error {
	up, err := c.uploads.FindUpload(ctx, sessionID, version)
	if errors.Is(err, agentevent.ErrUploadNotFound) {
		return nil // cleaned already
	}
	if err != nil {
		return err
	}
	if err := c.cleanUpload(ctx, up); err != nil {
		if !errx.IsDomainError(err) && !errors.Is(err, model.ErrBodyTooLarge) {
			return err // a database or similar failure: the job retries
		}
		if up.Base != nil {
			if store, ok := c.transcripts.(agentevent.TranscriptAppender); ok {
				if resetErr := store.ClearTranscriptCursor(ctx, sessionID, *up.Base); resetErr != nil {
					return resetErr // keep the rejected upload until its reset is durable
				}
			}
		}
		logctx.L(ctx, c.log).Warn("transcript upload dropped", zap.String("session", sessionID), zap.Error(err))
	}
	return c.uploads.DeleteUpload(ctx, sessionID, version)
}

func (c *Cleaner) cleanUpload(ctx context.Context, up *model.TranscriptUpload) error {
	body, err := model.Inflate(up.Body, up.Gzip)
	if err != nil {
		return err
	}
	var in model.TranscriptInput
	if json.Unmarshal(body, &in) != nil {
		return errx.Validation("body must be the transcript JSON object")
	}
	// The head check read the first session_id of the body; the whole body
	// may say another one later. The upload is keyed by what the request
	// checked, so a body that disagrees with it is dropped.
	if in.SessionID != up.SessionID {
		return errx.Validation("session_id differs within the body")
	}
	if up.Base != nil {
		return c.appendUpload(ctx, &in, up.Machine, *up.Base)
	}
	_, err = c.Clean(ctx, &in, up.Machine)
	return err
}
