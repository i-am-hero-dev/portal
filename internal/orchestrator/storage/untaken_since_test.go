package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
)

// Only the hold in which the assignment ran out moves its time.
func TestUntakenSince(t *testing.T) {
	ranOut := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	at := func(h int) time.Time { return ranOut.Add(time.Duration(h) * time.Hour) }
	begun := func(h int) taskmodel.HeldChange { return taskmodel.HeldChange{At: at(h)} }
	ended := func(h int) taskmodel.HeldChange { return taskmodel.HeldChange{At: at(h), Ended: true} }
	lifted := func(h int) taskmodel.HeldChange { return taskmodel.HeldChange{At: at(h), Lifted: true} }
	for name, tc := range map[string]struct {
		log  []taskmodel.HeldChange
		want time.Time
	}{
		"never on hold":                  {want: ranOut},
		"during the hold":                {log: []taskmodel.HeldChange{begun(-1), ended(2)}, want: at(2)},
		"lifted by hand":                 {log: []taskmodel.HeldChange{begun(-1), lifted(2)}, want: at(2)},
		"another reason during the hold": {log: []taskmodel.HeldChange{begun(-2), begun(1), ended(2)}, want: at(2)},
		"after the hold":                 {log: []taskmodel.HeldChange{begun(-2), ended(-1)}, want: ranOut},
		"before the hold":                {log: []taskmodel.HeldChange{begun(1), ended(2)}, want: ranOut},
		"a later hold too":               {log: []taskmodel.HeldChange{begun(-1), ended(2), begun(3), ended(4)}, want: at(2)},
		"the hold goes on":               {log: []taskmodel.HeldChange{begun(-1)}, want: ranOut},
	} {
		task := &taskmodel.Task{Assignment: &taskmodel.Assignment{ExpiresAt: ranOut}, HeldLog: tc.log}
		assert.Equal(t, tc.want, untakenSince(task), name)
	}
}
