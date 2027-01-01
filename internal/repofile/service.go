package repofile

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/bytecache"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Stored reads the copies that a sync stored.
type Stored interface {
	List(ctx context.Context, taskID bson.ObjectID) ([]*File, error)
	// Find returns one file of the task with its HTML, or ErrNotFound.
	Find(ctx context.Context, taskID, id bson.ObjectID) (*File, error)
	Bytes(ctx context.Context, blob string) ([]byte, error)
}

var _ Stored = (*Store)(nil)

// Service answers from the stored copies; it never asks GitHub.
type Service struct {
	store Stored
	tasks Tasks
	cache *bytecache.Cache
	keys  *crypto.Keyring
	base  string
}

// NewService builds the service. keys seal the download links; without them
// (a dev setup) there are none. tasks is asked when such a link is opened. baseURL is where the hub is reached.
func NewService(store Stored, tasks Tasks, keys *crypto.Keyring, baseURL string) *Service {
	return &Service{store: store, tasks: tasks, cache: bytecache.New(32 << 20), keys: keys, base: baseURL}
}

// OfTask returns the answers for the linked files of t by model.RepoFile.Key.
// A task without file links costs no query. The caller has checked that the
// requester may see t.
func (s *Service) OfTask(ctx context.Context, t *model.Task) (map[string]*File, error) {
	if len(model.FileKeys(t.Links)) == 0 {
		return nil, nil
	}
	list, err := s.store.List(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*File, len(list))
	for _, f := range list {
		out[f.Link] = f
	}
	return out, nil
}

// Get returns one readable file that t links to now. A stored copy can outlive
// its link for a moment, until the waiter drops it; it is not shown then.
func (s *Service) Get(ctx context.Context, t *model.Task, id string) (*File, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, ErrNotFound
	}
	f, err := s.store.Find(ctx, t.ID, oid)
	if err != nil {
		return nil, err
	}
	if !f.Ready() || !slices.Contains(model.FileKeys(t.Links), f.Link) {
		return nil, ErrNotFound
	}
	return f, nil
}

// Bytes returns the stored content of f.
func (s *Service) Bytes(ctx context.Context, f *File) ([]byte, error) {
	return s.cache.Read(ctx, f.TenantID+":"+f.Blob, func(ctx context.Context) ([]byte, error) {
		return s.store.Bytes(ctx, f.Blob)
	})
}

// DownloadTTL is how long a download link works.
const DownloadTTL = 10 * time.Minute

// sealPurpose keeps a value sealed for another use from opening as a link.
const sealPurpose = "repofile.download"

var errBadLink = errx.Forbidden("download link is invalid or expired; get the task again for a new one")

// grant is what a download link says. The seal makes it the credential, so
// making one writes nothing: get_task makes them on every read.
type grant struct {
	Tenant string `json:"t"`
	Task   string `json:"k"`
	File   string `json:"f"`
	Until  int64  `json:"u"`
}

// DownloadURL is an address that gives the bytes of f to whoever has it, for
// DownloadTTL. "" without keys.
func (s *Service) DownloadURL(f *File) (string, error) {
	if s.keys == nil {
		return "", nil
	}
	raw, err := json.Marshal(grant{Tenant: f.TenantID, Task: f.TaskID.Hex(), File: f.ID.Hex(), Until: utc.Now().Add(DownloadTTL).Unix()})
	if err != nil {
		return "", fmt.Errorf("encode download link: %w", err)
	}
	sealed, err := s.keys.Seal(string(raw), sealPurpose, "")
	if err != nil {
		return "", fmt.Errorf("seal download link: %w", err)
	}
	return s.base + "/downloads/repo-file/" + base64.RawURLEncoding.EncodeToString([]byte(sealed)), nil
}

// Open returns the file that a download link is for. The file must still be on
// the task: a link that was removed gives nothing.
func (s *Service) Open(ctx context.Context, token string) (context.Context, *File, error) {
	sealed, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return ctx, nil, errBadLink
	}
	raw, err := s.keys.Open(string(sealed), sealPurpose, "")
	if err != nil {
		return ctx, nil, errBadLink
	}
	var g grant
	if err = json.Unmarshal([]byte(raw), &g); err != nil || utc.Now().Unix() >= g.Until {
		return ctx, nil, errBadLink
	}
	id, err := bson.ObjectIDFromHex(g.Task)
	if err != nil {
		return ctx, nil, errBadLink
	}
	ctx = tenant.Set(ctx, g.Tenant)
	t, err := s.tasks.FindByID(ctx, id)
	if err != nil {
		return ctx, nil, err
	}
	f, err := s.Get(ctx, t, g.File)
	return ctx, f, err
}
