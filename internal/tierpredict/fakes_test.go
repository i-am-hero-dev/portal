package tierpredict

import (
	"context"
	"fmt"
	"sync"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/llm"
	llmmodel "iamhero.dev/internal/llm/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// memStore is Store in memory with the same compare-and-set rules.
type memStore struct {
	mu   sync.Mutex
	runs []*Run
}

var _ Store = (*memStore)(nil)

func (m *memStore) Start(_ context.Context, r *Run) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r.State, r.StartedAt = StateRunning, utc.Now()
	for _, o := range m.runs {
		if o.TaskID == r.TaskID && o.Gen < r.Gen && (o.State == StateRunning || o.State == StateProposed) {
			o.State = StateSuperseded
		}
	}
	m.runs = append(m.runs, r)
	return nil
}

func (m *memStore) find(taskID, gen string) *Run {
	for _, r := range m.runs {
		if r.TaskID == taskID && r.Gen == gen {
			return r
		}
	}
	return nil
}

func (m *memStore) Get(_ context.Context, taskID, gen string) (*Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(taskID, gen)
	if r == nil {
		return nil, ErrNoRun
	}
	c := *r
	c.Children = map[string]string{}
	for k, v := range r.Children {
		c.Children[k] = v
	}
	return &c, nil
}

func (m *memStore) Latest(_ context.Context, taskID string) (*Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var newest *Run
	for _, r := range m.runs {
		if r.TaskID == taskID && (newest == nil || r.Gen > newest.Gen) {
			newest = r
		}
	}
	if newest == nil {
		return nil, ErrNoRun
	}
	return newest, nil
}

func (m *memStore) Move(_ context.Context, taskID, gen string, from []string, to string, set bson.D) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(taskID, gen)
	if r == nil {
		return false, ErrNoRun
	}
	for _, f := range from {
		if r.State != f {
			continue
		}
		r.State = to
		for _, e := range set {
			switch e.Key {
			case "note":
				r.Note = e.Value.(string)
			case "parts":
				r.Parts = e.Value.([]Part)
			case "tier":
				r.Tier = e.Value.(string)
			case "reason":
				r.Reason = e.Value.(string)
			case "model":
				r.Model = e.Value.(string)
			case "inTokens":
				r.InTokens = e.Value.(int64)
			case "outTokens":
				r.OutTokens = e.Value.(int64)
			}
		}
		return true, nil
	}
	return false, nil
}

func (m *memStore) ReserveChild(_ context.Context, taskID, gen, partID, candidate string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(taskID, gen)
	if r.Children == nil {
		r.Children = map[string]string{}
	}
	if r.Children[partID] == "" && r.State == StateAccepting {
		r.Children[partID] = candidate
	}
	if r.Children[partID] == "" {
		return "", fmt.Errorf("the run is %s, not accepting", r.State)
	}
	return r.Children[partID], nil
}

func (m *memStore) SetQuestion(_ context.Context, taskID, gen, qid string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.find(taskID, gen).QuestionID = qid
	return nil
}

func (m *memStore) ListSplitRuns(context.Context) ([]*Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*Run
	for _, r := range m.runs {
		if len(r.Parts) > 0 {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *memStore) EnsureIndexes(context.Context) error { return nil }

// memTasks is Tasks in memory; it counts what it created.
type memTasks struct {
	mu      sync.Mutex
	byID    map[string]*taskmodel.Task
	created int
	// beforeReload runs when a task is read, to model a change that happens
	// while the model is thinking.
	onGet func(id string)
}

var _ Tasks = (*memTasks)(nil)

func newMemTasks(ts ...*taskmodel.Task) *memTasks {
	m := &memTasks{byID: map[string]*taskmodel.Task{}}
	for _, t := range ts {
		m.byID[t.ID.Hex()] = t
	}
	return m
}

func (m *memTasks) GetByID(_ context.Context, id string) (*taskmodel.Task, error) {
	if m.onGet != nil {
		m.onGet(id)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.byID[id]
	if !ok {
		return nil, task.ErrTaskNotFound
	}
	c := *t
	return &c, nil
}

func (m *memTasks) Create(_ context.Context, in *task.CreateInput) (*taskmodel.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.created++
	t := &taskmodel.Task{ID: bson.NewObjectID(), Key: fmt.Sprintf("T-%d", m.created), Title: in.Title}
	if in.ID != "" {
		t.ID, _ = bson.ObjectIDFromHex(in.ID)
		if _, taken := m.byID[in.ID]; taken {
			m.created--
			return nil, errx.Conflict("task with this key already exists")
		}
	}
	m.byID[t.ID.Hex()] = t
	return t, nil
}

func (m *memTasks) Update(_ context.Context, id string, in *task.UpdateInput) (*taskmodel.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.byID[id]
	for _, d := range in.DependsOn {
		oid, _ := bson.ObjectIDFromHex(d)
		t.DependsOn = append(t.DependsOn, oid)
	}
	return t, nil
}

func (m *memTasks) AskQuestions(_ context.Context, id string, items []task.QuestionInput) (*taskmodel.Task, []taskmodel.Question, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.byID[id]
	out := make([]taskmodel.Question, 0, len(items))
	for _, it := range items {
		q := taskmodel.Question{ID: fmt.Sprintf("Q%d", len(t.Questions)+1), Text: it.Text, Recommended: it.Recommended, Ref: it.Ref}
		t.Questions = append(t.Questions, q)
		out = append(out, q)
	}
	return t, out, nil
}

// memTiers is Tiers over a fixed set; it writes predicted values on m.
type memTiers struct {
	set   tasktier.Set
	tasks *memTasks
}

var _ Tiers = (*memTiers)(nil)

func (m *memTiers) Applies(context.Context, *taskmodel.Task) (bool, error) { return true, nil }

func (m *memTiers) Active(context.Context, bson.ObjectID) (tasktier.Active, error) {
	return tasktier.Active{Set: m.set}, nil
}

func (m *memTiers) RecordPredicted(_ context.Context, t *taskmodel.Task, name, reason string) error {
	m.tasks.mu.Lock()
	defer m.tasks.mu.Unlock()
	st := m.tasks.byID[t.ID.Hex()]
	if st.Tier == nil {
		st.Tier = &tasktier.Values{}
	}
	st.Tier.Predicted = name
	st.Tier.History = append(st.Tier.History, tasktier.Change{Kind: tasktier.KindPredicted, Names: []string{name}, Reason: reason})
	return nil
}

// MarkPredictionStarted makes gen the newest started run, unless a newer one is.
func (m *memTiers) MarkPredictionStarted(_ context.Context, t *taskmodel.Task, gen string) (bool, error) {
	m.tasks.mu.Lock()
	defer m.tasks.mu.Unlock()
	st := m.tasks.byID[t.ID.Hex()]
	if st.Tier == nil {
		st.Tier = &tasktier.Values{}
	}
	if st.Tier.StartedGen > gen {
		return false, nil
	}
	st.Tier.StartedGen = gen
	return true, nil
}

// RecordPredictedGen is the guarded write: it refuses while the owner has set
// a tier or a newer run wrote, and is a no-op for the run that wrote already.
func (m *memTiers) RecordPredictedGen(_ context.Context, t *taskmodel.Task, gen, name, reason string) (bool, error) {
	m.tasks.mu.Lock()
	defer m.tasks.mu.Unlock()
	st := m.tasks.byID[t.ID.Hex()]
	if st.Tier == nil {
		st.Tier = &tasktier.Values{}
	}
	switch {
	case st.Tier.PredictedGen == gen:
		return true, nil
	case st.Tier.Owner != "", st.Tier.PredictedGen > gen, st.Tier.StartedGen != "" && st.Tier.StartedGen != gen:
		return false, nil
	}
	st.Tier.Predicted, st.Tier.PredictedGen = name, gen
	st.Tier.History = append(st.Tier.History, tasktier.Change{Kind: tasktier.KindPredicted, Names: []string{name}, Reason: reason})
	return true, nil
}

// scriptLLM answers with the next scripted reply and keeps what it was asked.
type scriptLLM struct {
	replies []string
	asked   []*llmmodel.CompletionRequest
}

var _ llm.Client = (*scriptLLM)(nil)

func (s *scriptLLM) Complete(_ context.Context, r *llmmodel.CompletionRequest) (*llmmodel.CompletionResponse, error) {
	s.asked = append(s.asked, r)
	i := len(s.asked) - 1
	if i >= len(s.replies) {
		i = len(s.replies) - 1
	}
	return &llmmodel.CompletionResponse{Content: s.replies[i], Model: "test-model", Usage: llmmodel.Usage{InputTokens: 10, OutputTokens: 5}}, nil
}

func (s *scriptLLM) StreamComplete(context.Context, *llmmodel.CompletionRequest, llmmodel.StreamCallback) (*llmmodel.StreamResult, error) {
	return nil, nil
}
func (s *scriptLLM) Close() error { return nil }
