package contexts

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.uber.org/zap"

	"iamhero.dev/internal/search"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// embedTimeout bounds the one synchronous embed of create_context and of a
// ranking query. Past it the call goes on without vectors.
const embedTimeout = 3 * time.Second

// Embedder is the part of embedding.Client the registry needs.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
	Model() string
}

// Service is the context registry.
type Service struct {
	store *Store
	embed Embedder // nil: no vectors, ranking by words only
	tasks *mongo.Collection // for Merge; nil: merges refused
	log   *zap.Logger
	// onCreated runs after a context got its description (HERO-319 step 4:
	// the LLM merge review). nil: nothing runs.
	onCreated func(ctx context.Context, tenantID, name string)
	// notify pushes gtd-changed to open pages of the tenant; nil: no push.
	notify Notifier
}

// NewService wires the store and an optional embedder.
func NewService(store *Store, embed Embedder, log *zap.Logger) (*Service, error) {
	if store == nil || log == nil {
		return nil, fmt.Errorf("contexts: store and logger are required")
	}
	return &Service{store: store, embed: embed, log: log}, nil
}

// Rank returns all contexts, most similar to query first. An empty query
// keeps name order.
func (s *Service) Rank(ctx context.Context, query string) ([]Ranked, error) {
	all, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}
	var qv []float32
	if strings.TrimSpace(query) != "" {
		qv = s.vector(ctx, query)
	}
	return rank(all, query, qv, ""), nil
}

// Exists reports whether name is a registered context.
func (s *Service) Exists(ctx context.Context, name string) (bool, error) {
	_, err := s.store.Find(ctx, name)
	if isKind(err, errx.KindNotFound) {
		return false, nil
	}
	return err == nil, err
}

// Create registers a context. A name that exists without a description gets
// this description. The description is refused (errx.Validation listing the
// close contexts) when it overlaps an existing one at Threshold or above.
// When the embedder is down the context is stored unchecked.
func (s *Service) Create(ctx context.Context, name, description string) (*Context, error) {
	tag, err := taskmodel.NewTagPair(name, "")
	if err != nil {
		return nil, err
	}
	description = strings.TrimSpace(description)
	if n := len([]rune(description)); n < 10 || n > 500 {
		return nil, errx.Validation("description must be 10 to 500 characters: say where or with what tasks with this context can be done")
	}
	existing, ferr := s.store.Find(ctx, tag.Key)
	if ferr != nil && !isKind(ferr, errx.KindNotFound) {
		return nil, ferr
	}
	if existing != nil && !existing.NeedsDescription {
		return nil, errx.Conflict("context " + tag.Key + " already exists: use it")
	}
	c := &Context{Name: tag.Key}
	if err = s.check(ctx, c, description); err != nil {
		return nil, err
	}
	if c.Unchecked {
		s.log.Warn("context created without duplicate check: embedder unavailable", zap.String("context", c.Name))
	}
	if existing != nil {
		existing.Description, existing.Vector, existing.Model, existing.Unchecked = c.Description, c.Vector, c.Model, c.Unchecked
		c, err = existing, s.store.Describe(ctx, existing)
	} else {
		err = s.insert(ctx, c)
	}
	if err == nil {
		s.changed(ctx)
	}
	if err == nil && s.onCreated != nil {
		s.onCreated(ctx, tenant.MustGet(ctx), c.Name)
	}
	return c, err
}

// OnCreated installs the hook run after Create succeeded.
func (s *Service) OnCreated(f func(ctx context.Context, tenantID, name string)) { s.onCreated = f }

// Ensure registers name without a description if it is not there yet. Used
// for tags the owner sets in the web UI: a person is not gated, but the
// context is flagged so an agent writes its description later.
func (s *Service) Ensure(ctx context.Context, name string) error {
	ok, err := s.Exists(ctx, name)
	if err != nil || ok {
		return err
	}
	err = s.insert(ctx, &Context{Name: name, NeedsDescription: true})
	if isKind(err, errx.KindConflict) { // set at the same moment by another request
		return nil
	}
	if err == nil {
		s.changed(ctx)
	}
	return err
}

func (s *Service) insert(ctx context.Context, c *Context) error {
	tid := tenant.MustGet(ctx)
	a := actor.FromContext(ctx, tid)
	c.ID, c.TenantID, c.UserID = bson.NewObjectID(), tid, tid
	c.CreatedBy, c.CreatedByType, c.CreatedAt = a.ID, string(a.Type), utc.Now()
	return s.store.Insert(ctx, c)
}

// vector embeds text, or nil when there is no embedder or it did not answer.
func (s *Service) vector(ctx context.Context, text string) []float32 {
	if s.embed == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, embedTimeout)
	defer cancel()
	v, err := s.embed.Embed(ctx, []string{text})
	if err != nil || len(v) == 0 {
		s.log.Warn("embed context text", zap.Error(err))
		return nil
	}
	return v[0]
}

// rank scores every context except skip: cosine to qv when both have a
// vector, otherwise a word match of query against name and description.
func rank(all []Context, query string, qv []float32, skip string) []Ranked {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]Ranked, 0, len(all))
	for i := range all {
		c := &all[i]
		if c.Name == skip {
			continue
		}
		r := Ranked{Context: *c, Score: search.Cosine(qv, c.Vector)}
		if r.Score == 0 && q != "" {
			r.Score = wordScore(q, c)
		}
		out = append(out, r)
	}
	if qv != nil || q != "" {
		sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	}
	return out
}

// wordScore is the fallback without vectors: a name inside the query (or
// the query inside the name) is close, a word of the description less so.
func wordScore(q string, c *Context) float64 {
	switch {
	case strings.Contains(q, c.Name) || strings.Contains(c.Name, q):
		return 0.5
	case c.Description != "" && strings.Contains(strings.ToLower(c.Description), q):
		return 0.3
	}
	return 0
}

// duplicates returns the contexts that make a new description a duplicate,
// best first, or nil. r is sorted by score. The top one counts when it is at
// SureThreshold, or at Threshold and clearly ahead of the runner-up (Margin):
// in a cluster of equally close contexts none of them is "the same thing".
func duplicates(r []Ranked) []Ranked {
	if len(r) == 0 {
		return nil
	}
	top, second := r[0].Score, 0.0
	if len(r) > 1 {
		second = r[1].Score
	}
	if top >= SureThreshold || (top >= Threshold && top-second >= Margin) {
		var out []Ranked
		for i := range r {
			if r[i].Score >= Threshold {
				out = append(out, r[i])
			}
		}
		return out
	}
	return nil
}

// Format lists up to n ranked contexts as "name (0.91: description)".
func Format(r []Ranked, n int) string {
	parts := make([]string, 0, n)
	for i := range r {
		if i == n {
			break
		}
		c := &r[i]
		d := c.Description
		if d == "" {
			d = "no description yet"
		}
		parts = append(parts, fmt.Sprintf("%s (%.2f: %s)", c.Name, c.Score, d))
	}
	return strings.Join(parts, "; ")
}
