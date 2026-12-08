package views

import (
	"strconv"
	"strings"

	"iamhero.dev/internal/runner/model"
)

// templateLine names the run's template (HERO-286 S1): name, version and
// level, and whether the schedule started it. "" without a template.
func templateLine(r *model.Run) string {
	if r.Template == "" {
		return ""
	}
	line := "template " + r.Template
	if r.TemplateVersion > 0 {
		line += "@v" + strconv.Itoa(r.TemplateVersion)
	}
	if r.TemplateLevel != "" {
		line += " (" + r.TemplateLevel + ")"
	}
	if r.Scheduled {
		line += " · schedule"
	}
	return line
}

// templateAccess is what the template gives the agent: secret names and
// hosts ("" when nothing). A span of its own so long names wrap apart.
func templateAccess(r *model.Run) string {
	var parts []string
	if len(r.TemplateSecrets) > 0 {
		parts = append(parts, "secrets "+strings.Join(r.TemplateSecrets, ", "))
	}
	if len(r.TemplateHosts) > 0 {
		parts = append(parts, "hosts "+strings.Join(r.TemplateHosts, ", "))
	}
	return strings.Join(parts, " · ")
}
