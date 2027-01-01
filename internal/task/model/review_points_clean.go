package model

import (
	"fmt"
	"strings"
)

// cleanPoints trims the findings and checks them; name is what the error calls one.
func cleanPoints(points []ReviewPoint, name string, limit int) error {
	if len(points) > limit {
		return fmt.Errorf("at most %d %ss", limit, name)
	}
	for i := range points {
		p := &points[i]
		p.Severity, p.Where, p.What, p.Fix = strings.TrimSpace(p.Severity), strings.TrimSpace(p.Where), strings.TrimSpace(p.What), strings.TrimSpace(p.Fix)
		p.Path = pathOf(p.Where)
		p.Reached = strings.TrimSpace(p.Reached)
		switch p.Severity {
		case SeverityBlocker, SeverityShould, SeverityNit:
		default:
			return fmt.Errorf("%s %d: severity must be blocker, should or nit", name, i+1)
		}
		if p.What == "" {
			return fmt.Errorf("%s %d: what is required", name, i+1)
		}
		if err := p.checkLikelihood(); err != nil {
			return fmt.Errorf("%s %d: %w", name, i+1, err)
		}
		for _, s := range []string{p.Where, p.What, p.Fix, p.Reached} {
			if len([]rune(s)) > maxReportItemLen {
				return fmt.Errorf("%s %d is longer than %d characters", name, i+1, maxReportItemLen)
			}
		}
	}
	return nil
}
