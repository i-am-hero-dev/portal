package service

import (
	"context"
	"encoding/json"
	"fmt"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Accept takes an uploaded transcript. With a job runner configured it only
// checks the head of the body (ReadTranscriptHead), stores the body as the
// session's upload and starts the cleaning job, so the request costs a small
// write however long the session is; the transcript readers see the new turns
// once the job has run. Without a job runner it cleans in the request.
//
// body is the request body as it was sent (gzip when isGzip). A job that
// cannot be started fails the request: the upload stays stored, and the hook,
// which only records a transcript as sent after a 2xx answer, sends it again
// at its next Stop.
func (s *TranscriptService) Accept(ctx context.Context, body []byte, isGzip bool, machine string) (*agentevent.TranscriptResult, error) {
	if s.cfg.Jobs == nil {
		return s.saveBody(ctx, body, isGzip, machine)
	}
	sessionID, err := model.ReadTranscriptHead(body, isGzip)
	if err != nil {
		return nil, err
	}
	return s.queueUpload(ctx, body, isGzip, machine, sessionID, nil)
}

func (s *TranscriptService) queueUpload(ctx context.Context, body []byte, isGzip bool, machine, sessionID string, base *model.TranscriptCursor) (*agentevent.TranscriptResult, error) {
	up := &model.TranscriptUpload{
		SessionID: sessionID, Machine: model.Truncate(machine, model.MaxMachineLen),
		Body: body, Gzip: isGzip, UploadedAt: s.nowFn(), Base: base,
	}
	if err := s.cfg.Uploads.PutUpload(ctx, up); err != nil {
		return nil, err
	}
	job := agentevent.TranscriptJob{TenantID: tenant.Get(ctx), OwnerID: actor.Owner(ctx), SessionID: sessionID, Version: up.Version}
	if err := s.cfg.Jobs.Start(ctx, job); err != nil {
		return nil, fmt.Errorf("start transcript job: %w", err)
	}
	ivs, err := s.cfg.Intervals.IntervalsForSession(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("load session intervals: %w", err)
	}
	return &agentevent.TranscriptResult{Linked: len(ivs) > 0}, nil
}

// saveBody decodes the whole body and cleans it in the calling goroutine.
func (s *TranscriptService) saveBody(ctx context.Context, body []byte, isGzip bool, machine string) (*agentevent.TranscriptResult, error) {
	raw, err := model.Inflate(body, isGzip)
	if err != nil {
		return nil, err
	}
	var in model.TranscriptInput
	if json.Unmarshal(raw, &in) != nil {
		return nil, errx.Validation("body must be the transcript JSON object")
	}
	return s.Save(ctx, &in, machine)
}
