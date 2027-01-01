package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/automerge/mocks/stores"
)

// askedKeys are the comment keys that the code asked for. They answer nothing, they are compared.
type askedKeys struct {
	t      *testing.T
	named  map[byte]string // by their letter in the script of the case
	others map[string]bool // those that no script names
}

// is checks that a letter stands for one key and that no two letters have the same one.
func (k *askedKeys) is(letter byte, key string) {
	k.t.Helper()
	if known, ok := k.named[letter]; ok {
		assert.Equal(k.t, known, key, "the comment %q has one key", letter)
		return
	}
	for other, known := range k.named {
		assert.NotEqual(k.t, known, key, "the comments %q and %q have a key each", other, letter)
	}
	k.named[letter] = key
}

// isNew checks a key that the script of the case does not name: a repeat has to be scripted.
func (k *askedKeys) isNew(key string) {
	k.t.Helper()
	assert.False(k.t, k.others[key], "the case does not say what a repeated key answers")
	for letter, known := range k.named {
		assert.NotEqual(k.t, known, key, "the case does not say what a repeat of %q answers", letter)
	}
	k.others[key] = true
}

// newKeys are the keys of comments. A new key is reserved unless the case says otherwise with
// reserves; no key is given back unless the case says so.
func newKeys(t *testing.T) (*stores.Said, *askedKeys) {
	t.Helper()
	keys, asked := stores.NewSaid(t), &askedKeys{t: t, named: map[byte]string{}, others: map[string]bool{}}
	keys.EXPECT().Reserve(mock.Anything, mock.Anything, mock.Anything).
		Run(func(_ context.Context, task bson.ObjectID, key string) { asked.isNew(task.Hex() + key) }).Return(true, nil).Maybe()
	return keys, asked
}

// reserves expects these first calls on the keys of the task, in this order: '+' a key is reserved,
// '-' it is taken already, 'r' it is given back. The letter behind it names the key: "+a", "ra",
// "+a", "+b" gives a back, reserves it again and then another one. Call it once.
func (w *world) reserves(steps ...string) {
	task, calls := w.tasks.task.ID, make([]*mock.Call, 0, len(steps))
	fallback := w.keys.ExpectedCalls[0]
	w.keys.ExpectedCalls = w.keys.ExpectedCalls[:0]
	for _, step := range steps {
		does, letter := step[0], step[1]
		if does == 'r' {
			calls = append(calls, w.keys.EXPECT().Release(mock.Anything, task, mock.Anything).
				Run(func(ctx context.Context, id bson.ObjectID, key string) {
					assert.NoError(w.askedKeys.t, ctx.Err(), "a key is given back also when the look is over")
					w.askedKeys.is(letter, id.Hex()+key)
				}).Return(nil).Once())
			continue
		}
		calls = append(calls, w.keys.EXPECT().Reserve(mock.Anything, task, mock.Anything).
			Run(func(_ context.Context, id bson.ObjectID, key string) { w.askedKeys.is(letter, id.Hex()+key) }).
			Return(does == '+', nil).Once())
	}
	w.keys.ExpectedCalls = append(w.keys.ExpectedCalls, fallback)
	mock.InOrder(calls...)
}
