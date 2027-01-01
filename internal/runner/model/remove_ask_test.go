package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRemoveAsk_Answered(t *testing.T) {
	old := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	st := &Status{Folders: []FolderStatus{{Path: "/p"}}, Removals: []RemoveResult{{Path: "/p", At: old}}}
	require.False(t, (&RemoveAsk{Path: "/p", Last: old}).Answered(st), "the result from before the request")
	// Another result settles it, whatever the runner's clock says.
	require.True(t, (&RemoveAsk{Path: "/p", Last: old.Add(time.Hour)}).Answered(st))
	require.True(t, (&RemoveAsk{Path: "/p"}).Answered(st))
	require.False(t, (&RemoveAsk{Path: "/p"}).Answered(&Status{Folders: st.Folders}), "no answer yet")
	require.True(t, (&RemoveAsk{Path: "/gone"}).Answered(st), "the folder is not there any more")
}
