package tags

import (
	"testing"

	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
)

func TestSkills(t *testing.T) {
	task := &taskmodel.Task{Tags: []taskmodel.TagPair{{Key: "agent"}, {Key: "skill", Value: "Humanizer"}, {Key: "skill", Value: "humanizer"}, {Key: "skill", Value: "deck-2"}}}
	for _, v := range []string{"Humanizer", "humanizer", "deck-2"} {
		task.TagHistory = append(task.TagHistory, taskmodel.TagChange{Key: "skill", Value: v, By: "you"})
	}
	got, err := Skills(task)
	require.NoError(t, err)
	require.Equal(t, []string{"humanizer", "deck-2"}, got)
	require.Equal(t, "i-am-hero-dev/skill-humanizer", SkillRepo("humanizer"))

	for _, bad := range []string{"", "../x", "a/b", "-x", "x y"} {
		_, err := Skills(&taskmodel.Task{Tags: []taskmodel.TagPair{{Key: "skill", Value: bad}}})
		require.Error(t, err, bad)
	}
}

// HERO-362: a skill tag an agent set is refused.
func TestSkills_OwnerOnly(t *testing.T) {
	task := &taskmodel.Task{
		Tags:       []taskmodel.TagPair{{Key: "skill", Value: "humanizer"}},
		TagHistory: []taskmodel.TagChange{{Key: "skill", Value: "humanizer", By: "claude-agent"}},
	}
	_, err := Skills(task)
	require.Error(t, err)
	task.TagHistory = nil
	_, err = Skills(task)
	require.Error(t, err, "no history = not known to be the owner's")
}
