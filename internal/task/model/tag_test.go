package model_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

func TestNewTagPair(t *testing.T) {
	tests := []struct {
		name, key, value string
		want             model.TagPair
		wantErr          bool
	}{
		{name: "context with at sign", key: " @Home ", want: model.TagPair{Key: "home"}},
		{name: "key and value", key: "client", value: " acme ", want: model.TagPair{Key: "client", Value: "acme"}},
		{name: "dots dashes underscores", key: "energy.low_v-2", want: model.TagPair{Key: "energy.low_v-2"}},
		{name: "empty key", key: "  ", wantErr: true},
		{name: "space in key", key: "two words", wantErr: true},
		{name: "key too long", key: strings.Repeat("a", 33), wantErr: true},
		{name: "nested", key: "Errands/Hardware", want: model.TagPair{Key: "errands/hardware"}},
		{name: "four levels", key: "a/b/c/d", want: model.TagPair{Key: "a/b/c/d"}},
		{name: "five levels", key: "a/b/c/d/e", wantErr: true},
		{name: "empty level", key: "a//b", wantErr: true},
		{name: "trailing slash", key: "errands/", wantErr: true},
		{name: "value at limit", key: "k", value: strings.Repeat("ї", 100), want: model.TagPair{Key: "k", Value: strings.Repeat("ї", 100)}},
		{name: "value too long", key: "k", value: strings.Repeat("v", 101), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := model.NewTagPair(tt.key, tt.value)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestTagWithin(t *testing.T) {
	assert.True(t, model.TagWithin("errands", "errands"))
	assert.True(t, model.TagWithin("errands/hardware", "errands"))
	assert.False(t, model.TagWithin("errandsx", "errands"), "prefix without separator is a different tag")
	assert.False(t, model.TagWithin("errands", "errands/hardware"), "a parent is not within its child")
}

func TestTagLineage(t *testing.T) {
	assert.Equal(t, []string{"home"}, model.TagLineage("home"))
	assert.Equal(t, []string{"a", "a/b", "a/b/c"}, model.TagLineage("a/b/c"))
}

func TestHasTag_KeyOrKeyValue(t *testing.T) {
	tags := []model.TagPair{{Key: "person", Value: "anna"}, {Key: "errands/hardware"}}
	ref := func(s string) model.TagPair {
		r, err := model.ParseTagRef(s)
		require.NoError(t, err)
		return r
	}
	assert.True(t, model.HasTag(tags, ref("person")))
	assert.True(t, model.HasTag(tags, ref("person:Anna")), "value is case-insensitive")
	assert.False(t, model.HasTag(tags, ref("person:ivan")))
	assert.True(t, model.HasTag(tags, ref("errands")), "parent key matches nested")
	assert.False(t, model.HasTag(tags, ref("errands:x")))
}
