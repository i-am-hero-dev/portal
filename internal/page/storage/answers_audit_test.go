//go:build integration

package storage_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSaveAnswer_WritesAnAuditLine(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	log, _ := newAudit(t)
	s.WithAudit(log)
	task := bson.NewObjectID()
	p := publish(t, s, task)

	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "line-01", "first"))
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "line-01", strings.Repeat("я", 200)))

	items, err := s.AnswerLog(ctxFor("A"), task)
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.False(t, items[0].Created, "the second save changed an existing field")
	assert.True(t, items[1].Created)
	assert.Equal(t, "line-01 = first", items[1].Change)
	assert.Equal(t, "line-01 = "+strings.Repeat("я", auditValueRunes)+"…", items[0].Change, "a long value is cut")

	other, err := s.AnswerLog(ctxFor("A"), bson.NewObjectID())
	require.NoError(t, err)
	assert.Empty(t, other, "another task's log is not shown")
}

func TestSaveAnswer_RefusedAnswerLeavesNoAuditLine(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	log, kept := newAudit(t)
	s.WithAudit(log)
	p := publish(t, s, bson.NewObjectID())
	require.Error(t, s.SaveAnswer(ctxFor("A"), p, "$bad", "x"))
	assert.Empty(t, kept.rows)
}

// The route behind the History tab: a saved answer shows up, and a task with
// no saved answers gets an empty fragment.
func TestAnswerLogRoute(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	log, _ := newAudit(t)
	s.WithAudit(log)
	task := bson.NewObjectID()
	p := publish(t, s, task)
	app := answersApp(t, s, map[string]bson.ObjectID{"HERO-1": task})

	_, body := call(t, app, "GET", "/tasks/"+task.Hex()+"/pages/answers-log", "")
	assert.Empty(t, strings.TrimSpace(body))

	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "f1", "<b>x</b>"))
	st, body := call(t, app, "GET", "/tasks/"+task.Hex()+"/pages/answers-log", "")
	assert.Equal(t, 200, st)
	assert.Contains(t, body, "f1 = &lt;b&gt;x&lt;/b&gt;")
	assert.Contains(t, body, "NEW")
}
