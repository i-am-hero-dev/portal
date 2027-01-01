package page

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// Old versions of a task page stay readable at its address with ?v=<n>, for
// reading only. A public page keeps none: it is often replaced to take
// something out that strangers must not read, so its old bytes are deleted.

// MaxVersions is how many versions one task page may hold, the newest included.
const MaxVersions = 20

// ErrTooManyVersions refuses a replace of a page that holds MaxVersions.
var ErrTooManyVersions = errx.Validation("a page can hold at most 20 versions and this one has them all; publish the new content as a new page (without page_id)")

// Version is one version of a page: what the record said while it was the newest.
type Version struct {
	Number     int         `bson:"number"`
	Title      string      `bson:"title"`
	Size       int         `bson:"size"`
	SHA256     string      `bson:"sha256"`
	StorageKey string      `bson:"storageKey"`
	By         actor.Actor `bson:"by"`
	At         time.Time   `bson:"at"`
}

// newest is the current content of p as a Version.
func (p *Page) newest() Version {
	v := Version{Number: p.Version, Title: p.Title, Size: p.Size, SHA256: p.SHA256, StorageKey: p.StorageKey, By: p.CreatedBy, At: p.CreatedAt}
	if p.UpdatedAt != nil {
		v.At = *p.UpdatedAt
	}
	if p.UpdatedBy != nil {
		v.By = *p.UpdatedBy
	}
	return v
}

// AllVersions lists the readable versions, oldest first, the newest last. A
// version replaced before old ones were kept is not in it.
func (p *Page) AllVersions() []Version {
	return append(append(make([]Version, 0, len(p.Versions)+1), p.Versions...), p.newest())
}

// keepsVersions says whether a replaced version of p stays readable.
func (p *Page) keepsVersions() bool { return p.Kind == KindQuestions }

// roomForVersion refuses a replace that would pass MaxVersions.
func (p *Page) roomForVersion() error {
	if p.keepsVersions() && len(p.Versions)+1 >= MaxVersions {
		return ErrTooManyVersions
	}
	return nil
}

// At returns p as it was in version n; 0 and the newest number mean p itself.
// The copy is marked Old and is only for reading.
func (p *Page) At(n int) (*Page, error) {
	if n == 0 || n == p.Version {
		return p, nil
	}
	have := make([]string, 0, len(p.Versions)+1)
	for i := range p.Versions {
		v := &p.Versions[i]
		if v.Number == n {
			old := *p
			old.Old, old.Newest = true, p.Version
			old.Version, old.Title, old.Size, old.SHA256, old.StorageKey = v.Number, v.Title, v.Size, v.SHA256, v.StorageKey
			return &old, nil
		}
		have = append(have, strconv.Itoa(v.Number))
	}
	have = append(have, strconv.Itoa(p.Version))
	return nil, errx.NotFound(fmt.Sprintf("this page has no version %d to read; it has %s", n, strings.Join(have, ", ")))
}

// pinned returns p to be shown read-only as the version it is, also when that
// is the newest one: a replace that happens meanwhile does not change what is seen.
func (p *Page) pinned() *Page {
	if p.Old {
		return p
	}
	c := *p
	c.Old, c.Newest = true, p.Version
	return &c
}

// atQuery is At for the value of ?v=; an empty one means the newest.
func (p *Page) atQuery(raw string) (*Page, error) {
	if raw == "" {
		return p, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return nil, errx.NotFound("the version must be a number, such as ?v=1")
	}
	return p.At(n)
}

// dropAllBytes removes the objects of every version of a deleted page. At the
// same time, because with R2 each removal queues a workflow of its own.
func (s *Service) dropAllBytes(ctx context.Context, p *Page) {
	var wg sync.WaitGroup
	all := p.AllVersions()
	for i := range all {
		wg.Go(func() { s.dropBytes(ctx, all[i].StorageKey) })
	}
	wg.Wait()
}
