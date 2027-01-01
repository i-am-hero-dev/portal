package service

import (
	"context"
	"errors"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/errx"
)

// AcceptDelta queues a suffix of a known, cleaned prefix. Legacy hubs and
// hubs without a cleaner do not support deltas.
func (s *TranscriptService) AcceptDelta(ctx context.Context, body []byte, gzip bool, machine string, base model.TranscriptCursor) (*agentevent.TranscriptResult, *model.TranscriptCursor, error) {
	if _, ok := s.cfg.Transcripts.(agentevent.TranscriptAppender); !ok || s.cfg.Jobs == nil {
		return nil, nil, errx.NotFound("transcript deltas are not available")
	}
	session, err := model.ReadTranscriptHead(body, gzip)
	if err != nil {
		return nil, nil, err
	}
	t, err := s.cfg.Transcripts.FindTranscript(ctx, session)
	if err != nil && !errors.Is(err, agentevent.ErrTranscriptNotFound) {
		return nil, nil, err
	}
	current := model.TranscriptCursor{}
	if t != nil && t.Source != nil {
		current = *t.Source
	}
	if !current.Matches(base) {
		return nil, &current, nil
	}
	res, err := s.queueUpload(ctx, body, gzip, machine, session, &current)
	return res, nil, err
}

func (c *Cleaner) appendUpload(ctx context.Context, in *model.TranscriptInput, machine string, base model.TranscriptCursor) error {
	store, ok := c.transcripts.(agentevent.TranscriptAppender)
	if !ok {
		return errors.New("transcript storage cannot append")
	}
	if in.Dropped != 0 || len(in.Turns) > model.MaxTurns-base.Count {
		return errx.Validation("transcript suffix exceeds the retained turn limit")
	}
	for range 4 {
		current, err := c.transcripts.FindTranscript(ctx, in.SessionID)
		if errors.Is(err, agentevent.ErrTranscriptNotFound) {
			return errx.Validation("transcript prefix no longer exists")
		}
		if err != nil {
			return err
		}
		if current.Source == nil || current.Source.Count < base.Count {
			return rejectSuffix(ctx, store, current, errx.Validation("transcript prefix no longer matches"))
		}
		overlap := current.Source.Count - base.Count
		if overlap > len(in.Turns) {
			// A newer upload already advanced beyond this suffix.
			return nil
		}
		atCurrent, err := base.Extend(in.Turns[:overlap])
		if err != nil || !atCurrent.Matches(*current.Source) {
			return rejectSuffix(ctx, store, current, errx.Validation("transcript prefix changed before cleaning"))
		}
		if overlap == len(in.Turns) {
			return nil
		}
		applied, err := c.appendTail(ctx, store, current, in, machine, atCurrent, overlap)
		if errx.IsDomainError(err) || errors.Is(err, model.ErrBodyTooLarge) {
			return rejectSuffix(ctx, store, current, err)
		}
		if err != nil || applied {
			return err
		}
	}
	return errors.New("append transcript: prefix kept advancing")
}

func (c *Cleaner) appendTail(ctx context.Context, store agentevent.TranscriptAppender, current *model.Transcript, in *model.TranscriptInput, machine string, base model.TranscriptCursor, skip int) (bool, error) {
	suffix := *in
	suffix.Turns = in.Turns[skip:]
	next, err := base.Extend(suffix.Turns)
	if err != nil {
		return false, err
	}
	if next.Bytes > model.MaxTranscriptBytes {
		return false, model.ErrBodyTooLarge
	}
	tail, err := model.NewTranscript(&suffix, machine, c.nowFn())
	if err != nil {
		return false, err
	}
	if tail.StartedAt.Before(current.LastAt) {
		return false, errx.Validation("out-of-order transcript suffix must be uploaded whole")
	}
	tail.StartedAt = current.StartedAt
	tail.Source = &next
	if _, err := c.retention(ctx, tail); err != nil {
		return false, err
	}
	return store.AppendTranscript(ctx, base, tail)
}

// A domain failure after reconciling an overlapping suffix invalidates the
// cursor we actually inspected, which can be newer than the queued base.
func rejectSuffix(ctx context.Context, store agentevent.TranscriptAppender, current *model.Transcript, cause error) error {
	if current.Source != nil {
		if err := store.ClearTranscriptCursor(ctx, current.SessionID, *current.Source); err != nil {
			return err
		}
	}
	return cause
}
