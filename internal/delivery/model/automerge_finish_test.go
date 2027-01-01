package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Only a merge of this very pull request counts, at whatever head.
func TestFinishOf(t *testing.T) {
	d := &Delivery{Finishes: []MergeFinish{
		{Repo: "acme/shop", Number: 7, SHA: "a"}, {Repo: "acme/portal", Number: 71, SHA: "b"}, {Repo: "acme/portal", Number: 8, SHA: "c"},
	}}
	assert.Nil(t, d.FinishOf("acme/portal", 7))
	assert.False(t, d.ToFinish("acme/portal", 7))
	f := d.FinishOf("acme/portal", 8)
	require.NotNil(t, f)
	assert.Equal(t, "c", f.SHA)
	assert.Nil(t, (&Delivery{}).FinishOf("acme/portal", 7))
}
