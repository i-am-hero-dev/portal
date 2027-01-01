package service

import (
	"context"
	"strings"
	"unicode/utf8"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// scopedArea picks the area of a new project for an area-limited token: the
// token's only area when none is given, and a 403 when the area is outside
// the token's areas. Otherwise the project would be created and then be
// invisible to the token that made it. Unlimited requests keep the area.
func scopedArea(ctx context.Context, area string) (string, error) {
	if utf8.RuneCountInString(area) > 60 {
		return "", errx.Validation("area must be 60 characters or less")
	}
	s := areascope.From(ctx)
	if s == nil {
		return area, nil
	}
	if area == "" && len(s.Areas) == 1 {
		return s.Areas[0], nil
	}
	if !areascope.AllowsArea(ctx, area) {
		return "", errx.Forbidden("this token may only create projects in areas: " + strings.Join(s.Areas, ", "))
	}
	return area, nil
}
