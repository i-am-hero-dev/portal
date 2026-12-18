package inboxtriage

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/utc"
)

// Store reads and writes what the triage needs, across tenants: it runs in
// the waiter, outside any request, so every query names its tenant itself.
type Store struct {
	thoughts, projects, tasks *mongo.Collection
	// contexts is the context registry; nil = no plain tags are suggested.
	contexts *mongo.Collection
	now      func() time.Time
}

// NewStore takes the thoughts, projects, tasks and contexts collections.
func NewStore(thoughts, projects, tasks, contexts *mongo.Collection) *Store {
	return &Store{thoughts: thoughts, projects: projects, tasks: tasks, contexts: contexts, now: utc.Now}
}

// Item is one inbox item waiting for a suggestion.
type Item struct {
	TenantID string `json:"tenantID"`
	ID       string `json:"id"`
	Content  string `json:"content"`
}

const (
	// recentItems: older items were seen by the owner already; triage is for
	// what comes in now (and the first sweep must not process years of inbox).
	recentItems = 30 * 24 * time.Hour
	// retryAfter: a failed triage (model down, bad answer) is tried again.
	retryAfter = time.Hour
	// dailyCap bounds the model calls per tenant per day.
	dailyCap = 100
	// perSweep bounds one sweep; the next minute takes the rest.
	perSweep = 20
)

// Pending returns inbox items with no suggestion yet, or whose last try
// failed an hour ago, newest first, skipping tenants over the daily cap.
func (s *Store) Pending(ctx context.Context) ([]Item, error) {
	now := s.now()
	filter := bson.D{
		{Key: "status", Value: bson.D{{Key: "$ne", Value: thoughtmodel.StatusCrystallized}}},
		// A notice for the owner (the review digest) is not an idea to triage.
		{Key: "tags", Value: bson.D{{Key: "$ne", Value: thoughtmodel.TagNotice}}},
		{Key: "deletedAt", Value: bson.D{{Key: "$exists", Value: false}}},
		{Key: "createdAt", Value: bson.D{{Key: "$gte", Value: now.Add(-recentItems)}}},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: "triage", Value: nil}},
			bson.D{{Key: "triage.error", Value: bson.D{{Key: "$gt", Value: ""}}}, {Key: "triage.at", Value: bson.D{{Key: "$lt", Value: now.Add(-retryAfter)}}}},
		}},
	}
	opts := options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(perSweep).
		SetProjection(bson.D{{Key: "tenantID", Value: 1}, {Key: "content", Value: 1}})
	cur, err := s.thoughts.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find untriaged inbox items: %w", err)
	}
	var docs []struct {
		ID       bson.ObjectID `bson:"_id"`
		TenantID string        `bson:"tenantID"`
		Content  string        `bson:"content"`
	}
	if err = cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("decode inbox items: %w", err)
	}
	used := map[string]int64{}
	out := make([]Item, 0, len(docs))
	for _, d := range docs {
		if _, ok := used[d.TenantID]; !ok {
			if used[d.TenantID], err = s.thoughts.CountDocuments(ctx, bson.D{
				{Key: "tenantID", Value: d.TenantID},
				{Key: "triage.at", Value: bson.D{{Key: "$gte", Value: now.Add(-24 * time.Hour)}}},
			}); err != nil {
				return nil, fmt.Errorf("count today's triage: %w", err)
			}
		}
		if used[d.TenantID] >= dailyCap {
			continue
		}
		used[d.TenantID]++
		out = append(out, Item{TenantID: d.TenantID, ID: d.ID.Hex(), Content: d.Content})
	}
	return out, nil
}

// Context gathers the tenant's projects, its context registry, the topics in
// use and the open tasks
// nearest to the item text (shared words in the title; no model call).
func (s *Store) Context(ctx context.Context, tenantID, text string) (*Context, error) {
	c := &Context{}
	// Filing targets are every project that is not finished: active AND on
	// hold. This differs from the GTD views (next actions, review) on purpose.
	// Those count only active projects because they answer "what can I do
	// now". Triage answers "where does this belong", and putting a thought into
	// a someday/maybe project is the normal GTD way to park it without
	// committing to it. Only dropped and done projects are no place to file
	// into. The suggestion is only a proposal; the owner confirms it.
	pcur, err := s.projects.Find(ctx, bson.D{
		{Key: "tenantID", Value: tenantID},
		{Key: "deletedAt", Value: bson.D{{Key: "$exists", Value: false}}},
		{Key: "status", Value: bson.D{{Key: "$nin", Value: bson.A{projectmodel.StatusDropped, projectmodel.StatusDone}}}},
	}, options.Find().SetSort(bson.D{{Key: "key", Value: 1}}).SetLimit(100))
	if err != nil {
		return nil, fmt.Errorf("find projects: %w", err)
	}
	if err = pcur.All(ctx, &c.Projects); err != nil {
		return nil, fmt.Errorf("decode projects: %w", err)
	}
	tcur, err := s.tasks.Find(ctx, bson.D{
		{Key: "tenantID", Value: tenantID},
		{Key: "deletedAt", Value: bson.D{{Key: "$exists", Value: false}}},
		{Key: "status", Value: bson.D{{Key: "$nin", Value: taskmodel.ClosedStatuses()}}},
	}, options.Find().SetSort(bson.D{{Key: "updatedAt", Value: -1}}).SetLimit(500).
		SetProjection(bson.D{{Key: "key", Value: 1}, {Key: "title", Value: 1}, {Key: "tags", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find open tasks: %w", err)
	}
	var tasks []struct {
		Key   string `bson:"key"`
		Title string `bson:"title"`
		Tags  []struct {
			Key   string `bson:"key"`
			Value string `bson:"value"`
		} `bson:"tags"`
	}
	if err = tcur.All(ctx, &tasks); err != nil {
		return nil, fmt.Errorf("decode open tasks: %w", err)
	}
	tagCount := map[string]int{}
	want := words(text)
	type scored struct {
		t     Task
		score int
	}
	var near []scored
	for _, t := range tasks {
		for _, tg := range t.Tags {
			// Plain tags come from the registry (c.Contexts); of the
			// key:value ones only topics are suggested.
			if tg.Key == topicKey && tg.Value != "" {
				tagCount[topicKey+":"+tg.Value]++
			}
		}
		if n := overlap(want, words(t.Title)); n > 0 {
			near = append(near, scored{Task{Key: t.Key, Title: t.Title}, n})
		}
	}
	sort.SliceStable(near, func(i, j int) bool { return near[i].score > near[j].score })
	for i := 0; i < len(near) && i < 5; i++ {
		c.Nearby = append(c.Nearby, near[i].t)
	}
	c.Tags = topTags(tagCount, 30)
	if c.Contexts, err = s.registry(ctx, tenantID, text); err != nil {
		return nil, err
	}
	return c, nil
}

// Save stores the triage on the item (replacing an earlier one).
func (s *Store) Save(ctx context.Context, tenantID, id string, t *thoughtmodel.Triage) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return fmt.Errorf("inbox item id: %w", err)
	}
	t.At = s.now()
	_, err = s.thoughts.UpdateOne(ctx, bson.D{{Key: "_id", Value: oid}, {Key: "tenantID", Value: tenantID}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "triage", Value: t}}}})
	if err != nil {
		return fmt.Errorf("save triage: %w", err)
	}
	return nil
}

// words are the lowercase words of at least 4 letters (short ones match
// everything), so "підписників" and "підписники" still share a prefix below.
func words(s string) []string {
	f := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	out := f[:0]
	for _, w := range f {
		if len([]rune(w)) >= 4 && !strings.HasPrefix(w, "http") {
			out = append(out, w)
		}
	}
	return out
}

// overlap counts words of a that share their first 5 letters (a rough stem
// for Ukrainian endings) with a word of b.
func overlap(a, b []string) int {
	n := 0
	for _, x := range a {
		for _, y := range b {
			if stem(x) == stem(y) {
				n++
				break
			}
		}
	}
	return n
}

func stem(w string) string {
	r := []rune(w)
	if len(r) > 5 {
		r = r[:5]
	}
	return string(r)
}

func topTags(count map[string]int, n int) []string {
	out := make([]string, 0, len(count))
	for k := range count {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		if count[out[i]] != count[out[j]] {
			return count[out[i]] > count[out[j]]
		}
		return out[i] < out[j]
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}
