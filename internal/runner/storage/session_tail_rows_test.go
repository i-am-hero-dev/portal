package storage

import (
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

func TestTailRows_CountsLinesNotPieces(t *testing.T) {
	kinds := []string{"started", "text", "text", "other", "text", "text", "text", "tool_use"}
	run := &model.Run{Mode: model.ModeAuto, Pipeline: model.CodexPipeline}
	read := func(run *model.Run, order ...int64) *tailRows {
		r := &tailRows{run: run, n: 2}
		for _, seq := range order {
			r.add(&model.SessionEvent{Seq: seq, Kind: kinds[seq-1]})
		}
		return r
	}
	r := read(run, 8, 7, 6, 5, 4, 3)
	require.True(t, r.full)
	require.EqualValues(t, 4, r.oldest(), "a tool call and the whole answer before it")
	require.Equal(t, r.list, read(run, 8, 7, 5, 4, 3, 6).list, "a piece that a replay brings late")
	r = read(&model.Run{Mode: model.ModeAuto, Pipeline: model.SessionPipeline}, 8, 7, 6)
	require.True(t, r.full)
	require.EqualValues(t, 7, r.oldest())
}
