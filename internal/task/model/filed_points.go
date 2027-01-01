package model

import "slices"

// AddFiledPoints adds the keys that t does not have yet.
func (t *Task) AddFiledPoints(keys []string) {
	kept := slices.Clone(t.FiledPoints) // the copy that was read stays as it was
	for _, key := range keys {
		if !slices.Contains(kept, key) {
			kept = append(kept, key)
		}
	}
	t.FiledPoints = kept
}
