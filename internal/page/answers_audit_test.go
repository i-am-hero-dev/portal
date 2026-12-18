package page

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	auditmodel "iamhero.dev/internal/audit/model"
)

// memAudit keeps entries in memory, newest first on List, like the real log.
type memAudit struct {
	mu   sync.Mutex
	rows []*auditmodel.AuditEntry
}

func (m *memAudit) Insert(_ context.Context, a *auditmodel.Audit) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows = append([]*auditmodel.AuditEntry{{From: a.From, To: a.To, ObjectResource: a.ObjectResource, ObjectAction: a.ObjectAction,
		UserID: a.UserID, ObjectID: a.ObjectID, CreatedAt: time.Now()}}, m.rows...)
}

func (m *memAudit) List(_ context.Context, f *auditmodel.Filter) ([]*auditmodel.AuditEntry, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*auditmodel.AuditEntry
	for _, r := range m.rows {
		if r.ObjectResource == f.ObjectResource && r.ObjectID == f.ObjectID {
			out = append(out, r)
		}
	}
	return out, int64(len(out)), nil
}

func TestSaveAnswer_WritesAnAuditLine(t *testing.T) {
	s := newSvc(t)
	log := &memAudit{}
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
	s := newSvc(t)
	log := &memAudit{}
	s.WithAudit(log)
	p := publish(t, s, bson.NewObjectID())
	require.Error(t, s.SaveAnswer(ctxFor("A"), p, "$bad", "x"))
	assert.Empty(t, log.rows)
}

func TestAnswerLog_EscapesAgentText(t *testing.T) {
	var buf bytes.Buffer
	hostile := `<img src=x onerror=alert(1)>`
	items := []AnswerLogItem{{Page: hostile, Change: `<script>alert(1)</script> [x](javascript:alert(1))`, At: time.Now()}}
	require.NoError(t, AnswerLog(items).Render(context.Background(), &buf))
	assert.NotContains(t, buf.String(), "<img src=x")
	assert.NotContains(t, buf.String(), "<script>")

	buf.Reset()
	require.NoError(t, AnswerLog(nil).Render(context.Background(), &buf))
	assert.Empty(t, strings.TrimSpace(buf.String()), "no saved answers: nothing is shown")
}

// The route behind the History tab: a saved answer shows up, and a task with
// no saved answers gets an empty fragment.
func TestAnswerLogRoute(t *testing.T) {
	s := newSvc(t)
	s.WithAudit(&memAudit{})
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
