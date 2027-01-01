package attachment

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

// RunUpload preserves the run ownership and attachment kind for the waiter.
type RunUpload struct {
	LeaseEpoch int64         `bson:"leaseEpoch,omitempty"`
	RunID      bson.ObjectID `bson:"runID"`
	RunnerID   bson.ObjectID `bson:"runnerID"`
	Shot       bool          `bson:"shot"`
}

type RunPublisher func(context.Context, RunUpload, bson.ObjectID, string, []byte, func(string) (string, error)) error

func (s *Service) WithRunPublisher(f RunPublisher) { s.publishRun = f }

type RunPreparation struct {
	PutURL      string `json:"put_url"`
	CompleteURL string `json:"complete_url"`
	StatusURL   string `json:"status_url"`
}

func (s *Service) PrepareRunUpload(ctx context.Context, taskID bson.ObjectID, in RunUpload, name string, size int) (RunPreparation, error) {
	if !s.SupportsDirectUploads() {
		return RunPreparation{}, errx.NotFound("direct run uploads are unavailable")
	}
	if size <= 0 {
		return RunPreparation{}, ErrType // as for an empty file sent to the hub
	}
	if size > MaxSize {
		return RunPreparation{}, ErrTooBig
	}
	token, _, err := s.newLink(ctx, &uploadLink{TaskID: taskID, Run: &in})
	if err != nil {
		return RunPreparation{}, err
	}
	stage, err := s.PrepareDirect(ctx, token, name, size)
	if err != nil {
		return RunPreparation{}, err
	}
	path := "/uploads/" + token
	return RunPreparation{PutURL: stage.URL, CompleteURL: path + "/complete", StatusURL: path + "/status"}, nil
}
