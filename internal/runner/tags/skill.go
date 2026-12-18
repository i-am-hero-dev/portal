package tags

import (
	"regexp"
	"strings"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Skill is the skill:<name> tag (HERO-314): the run also gets the skill repo
// i-am-hero-dev/skill-<name> (its SKILL.md, rules and its own check of the
// agent's result), whatever project the task is in.
const Skill = "skill"

// SkillOrg owns the skill repos; a skill name maps to SkillOrg/skill-<name>.
const SkillOrg = "i-am-hero-dev"

var skillNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// SkillRepo is the repo of a skill name.
func SkillRepo(name string) string { return SkillOrg + "/skill-" + name }

// Skills returns the task's skill: names in order, lowercased, without
// repeats. A name that is not a plain lowercase word is refused: it goes
// into a repo name and a folder name on the runner.
func Skills(t *taskmodel.Task) ([]string, error) {
	var out []string
	for _, tg := range t.Tags {
		if tg.Key != Skill {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(tg.Value))
		if !skillNameRe.MatchString(name) {
			return nil, errx.Validation("skill:" + tg.Value + " is not a skill name: lowercase letters, digits and -, e.g. skill:humanizer")
		}
		if !containsName(out, name) {
			// A skill adds instructions to the agent and a check of its
			// result, so like template: it must be the owner's tag
			// (HERO-362). The skill repo's org is fixed, which bounds the
			// harm, but an agent still must not pick which skill runs.
			if err := ownerTagged(t, Skill, name); err != nil {
				return nil, err
			}
			out = append(out, name)
		}
	}
	return out, nil
}

// ownerTagged: the latest log entry of key:value on the task is by the
// owner (a repeat occurrence's copy counts when the log says "repeat" and
// the task carries a run approval, as for templates).
func ownerTagged(t *taskmodel.Task, key, value string) error {
	by := ""
	for _, c := range t.TagHistory {
		if c.Key == key && !c.Removed && strings.EqualFold(c.Value, value) {
			by = c.By
		}
	}
	if by == repeatName && t.RunApproval != nil {
		by = ownerName
	}
	if by != ownerName {
		who := by
		if who == "" {
			who = "someone else"
		}
		return errx.Forbidden(key + ":" + value + " was tagged by " + who + "; tag it yourself to run with it")
	}
	return nil
}

func containsName(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
