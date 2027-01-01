// Package main — transcriptjob.go registers the cleaning of uploaded session
// transcripts: the hub stores the body at once, this workflow redacts it and
// writes the transcript readers see.
package main

import (
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/service"
	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/agentevent/transcriptjob"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// wireTranscriptJob registers the workflow. It needs only the agent event
// storage: cleaning reads the stored upload and writes the transcript.
func wireTranscriptJob(w worker.Worker, ses *mg.Session, log *zap.Logger) {
	store := eventstore.NewMongoStorage(ses)
	transcriptjob.Register(w, service.NewCleaner(store, store, store, log.Named("agenttranscript"), utc.Now))
}
