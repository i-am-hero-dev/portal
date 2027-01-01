package followup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"

	"iamhero.dev/internal/task/model"
)

// unfiled returns the points of the verdict that no task holds yet, and the key of the
// newest task that holds one of the others, "" when there is none.
func (s *Service) unfiled(ctx context.Context, verdict string, points []model.ReviewPoint) (left []model.ReviewPoint, holder string, err error) {
	keys := filedKeys(verdict, points)
	if len(keys) == 0 {
		return points, "", nil
	}
	found, err := s.links.ListByFiledPoints(ctx, keys)
	if err != nil {
		return nil, "", fmt.Errorf("find what was filed of the verdict: %w", err)
	}
	if len(found) == 0 {
		return points, "", nil
	}
	for i := range points {
		key := filedKey(verdict, &points[i])
		if !slices.ContainsFunc(found, func(t *model.Task) bool { return slices.Contains(t.FiledPoints, key) }) {
			left = append(left, points[i])
		}
	}
	return left, found[0].Key, nil
}

// filedKeys are the names of the points of a verdict, each once; none without a verdict.
func filedKeys(verdict string, points []model.ReviewPoint) []string {
	if verdict == "" {
		return nil
	}
	var out []string
	for i := range points {
		if key := filedKey(verdict, &points[i]); !slices.Contains(out, key) {
			out = append(out, key)
		}
	}
	return out
}

// filedKey names a finding of a verdict by the line that File writes for it.
func filedKey(verdict string, p *model.ReviewPoint) string {
	sum := sha256.Sum256([]byte(line(p)))
	return verdict + "/" + hex.EncodeToString(sum[:16])
}
