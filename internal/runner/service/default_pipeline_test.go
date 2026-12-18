package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

type fixedPipeline struct {
	name string
	err  error
}

func (f fixedPipeline) DefaultPipeline(context.Context, bson.ObjectID) (string, error) {
	return f.name, f.err
}

// The pipeline of a run: the owner's pipeline: tag, else the project's
// default, else the built-in auto@v1.
func TestRuns_Queue_PipelineOrder(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	owner := func(v string) ([]taskmodel.TagPair, []taskmodel.TagChange) {
		return []taskmodel.TagPair{{Key: "pipeline", Value: v}}, []taskmodel.TagChange{{Key: "pipeline", Value: v, By: "you", At: utc.Now()}}
	}
	tests := []struct {
		name    string
		tag     string // owner's pipeline: tag, "" = none
		status  string
		def     fixedPipeline
		want    string
		wantErr string
	}{
		{name: "no tag, no project default: built in", want: "auto@v1"},
		{name: "no tag, project default review@v1", def: fixedPipeline{name: "review@v1"}, want: "review@v1"},
		{name: "the owner's tag wins over the project default", tag: "auto@v1", def: fixedPipeline{name: "review@v1"}, want: "auto@v1"},
		{name: "the owner's tag wins when no default", tag: "review@v1", want: "review@v1"},
		{name: "a task in review is still checked, not given the project default", status: taskmodel.StatusReview, def: fixedPipeline{name: "review@v1"}, want: "check@v1"},
		{name: "a database error is an error, not the built-in pipeline", def: fixedPipeline{err: errors.New("mongo is down")}, wantErr: "mongo is down"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, store, task := queueEnv(t, []taskmodel.TagPair{agentTag}, fixedDefault{})
			if tt.tag != "" {
				tags, hist := owner(tt.tag)
				task.Tags = append(task.Tags, tags...)
				task.TagHistory = hist
			}
			task.Status = tt.status
			s.SetPipelineDefaults(tt.def)
			r, err := s.queue(ctx, task.ID.Hex(), model.ModeAuto, func(*model.Run) {})
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.Empty(t, store.created)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, r.Pipeline)
			require.Equal(t, tt.want, store.created[0].Pipeline, "what was stored")
		})
	}
}

// Hands-on and test runs have no pipeline, so the project default does not touch them.
func TestRuns_Queue_PipelineDefaultIgnoredByOtherModes(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	s, _, task := queueEnv(t, []taskmodel.TagPair{agentTag}, fixedDefault{})
	s.SetPipelineDefaults(fixedPipeline{name: "review@v1"})
	r, err := s.queue(ctx, task.ID.Hex(), model.ModeHandsOn, func(*model.Run) {})
	require.NoError(t, err)
	require.Empty(t, r.Pipeline)
}
