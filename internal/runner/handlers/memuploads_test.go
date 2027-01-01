package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	transportmocks "iamhero.dev/internal/embedding/transport/mocks"
	"iamhero.dev/internal/runner/handlers"
	handlermocks "iamhero.dev/internal/runner/handlers/mocks"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

const (
	bucketURL = "https://bucket.example"
	hubURL    = "https://hub.example"
)

// objectStore holds what the runner PUT to the bucket.
type objectStore struct {
	mu   sync.Mutex
	objs map[string][]byte
}

// put answers as the bucket does: only a PUT without the token of the runner is taken.
func (o *objectStore) put(r *http.Request) (*http.Response, error) {
	data, err := io.ReadAll(r.Body)
	if err != nil || r.Method != http.MethodPut || r.Header.Get("Authorization") != "" {
		return answer(r, http.StatusBadRequest, nil), nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.objs[strings.TrimPrefix(r.URL.Path, "/")] = data
	return answer(r, http.StatusOK, nil), nil
}

func answer(r *http.Request, code int, body []byte) *http.Response {
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: r}
}

type upload struct {
	tenantID string
	taskID   bson.ObjectID
	grant    attachment.RunUpload
	name     string
	size     int
}

// uploadDesk stands for the attachment service and its check in the waiter: it
// grants an upload and, once the bytes are in the store, hands them to the
// publisher of the run. What attachment does with a file is tested there.
type uploadDesk struct {
	*handlermocks.DirectFiles
	store   *objectStore
	uploads []upload
	// refuse is what storing a file of that name fails with.
	refuse map[string]error
	pushes int
}

// directEnv is runEnv with direct uploads. The client of the runner uses the default
// transport: its requests reach the routes of the hub, the bucket and the end of an upload.
func directEnv(t *testing.T) (e *env, tasks *taskBook, desk *uploadDesk) {
	t.Helper()
	desk = &uploadDesk{DirectFiles: handlermocks.NewDirectFiles(t), store: &objectStore{objs: map[string][]byte{}}, refuse: map[string]error{}}
	desk.EXPECT().SupportsDirectUploads().Return(true)
	desk.EXPECT().PrepareRunUpload(forAlice(), anything, anything, anything, anything).RunAndReturn(desk.prepare).Maybe()
	runSetup = []func(*handlers.Handler){func(h *handlers.Handler) { h.WithDirectFiles(lastRuns, desk) }}
	t.Cleanup(func() { runSetup = nil })
	e, tasks = runEnv(t)
	wire := transportmocks.NewRoundTripper(t)
	to := func(base string, complete bool) any {
		return mock.MatchedBy(func(r *http.Request) bool {
			done := r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/uploads/") && strings.HasSuffix(r.URL.Path, "/complete")
			return r.URL.Scheme+"://"+r.URL.Host == base && done == complete
		})
	}
	wire.EXPECT().RoundTrip(to(bucketURL, false)).RunAndReturn(desk.store.put).Maybe()
	wire.EXPECT().RoundTrip(to(hubURL, true)).RunAndReturn(func(r *http.Request) (*http.Response, error) { return desk.complete(t, r) }).Maybe()
	wire.EXPECT().RoundTrip(to(hubURL, false)).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		return e.app.Test(r, dockertool.RequestLimit)
	}).Maybe()
	before := http.DefaultTransport
	http.DefaultTransport = wire
	t.Cleanup(func() { http.DefaultTransport = before })
	return e, tasks, desk
}

// complete is asked by the runner when the bytes are in the bucket.
func (d *uploadDesk) complete(t *testing.T, r *http.Request) (*http.Response, error) {
	t.Helper()
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/uploads/"), "/complete"))
	if !assert.NoError(t, err) {
		return answer(r, http.StatusBadRequest, nil), nil
	}
	state := map[string]string{"state": "ready"}
	if err = d.verify(n); err != nil {
		if code := errx.HTTPStatus(err); code >= 500 {
			return answer(r, code, nil), nil
		}
		state = map[string]string{"state": "failed", "error": err.Error()}
	}
	body, err := json.Marshal(state)
	return answer(r, http.StatusOK, body), err
}

// prepare refuses the sizes the attachment service refuses.
func (d *uploadDesk) prepare(ctx context.Context, taskID bson.ObjectID, grant attachment.RunUpload, name string, size int) (attachment.RunPreparation, error) {
	switch {
	case size <= 0:
		return attachment.RunPreparation{}, attachment.ErrType
	case size > attachment.MaxSize:
		return attachment.RunPreparation{}, attachment.ErrTooBig
	}
	d.uploads = append(d.uploads, upload{tenantID: tenant.MustGet(ctx), taskID: taskID, grant: grant, name: name, size: size})
	n := strconv.Itoa(len(d.uploads) - 1)
	return attachment.RunPreparation{PutURL: bucketURL + "/" + n, CompleteURL: "/uploads/" + n + "/complete", StatusURL: "/uploads/" + n + "/status"}, nil
}

// verify is the waiter's part: a fresh context, without the lease header of a request.
func (d *uploadDesk) verify(n int) error {
	u := d.uploads[n]
	d.store.mu.Lock()
	data := d.store.objs[strconv.Itoa(n)]
	d.store.mu.Unlock()
	publish := service.RunUploadPublisher(lastRuns, func(tenantID, taskID string) {
		if tenantID == "alice" && taskID == u.taskID.Hex() {
			d.pushes++
		}
	})
	return publish(tenant.Set(context.Background(), u.tenantID), u.grant, u.taskID, u.name, data, func(name string) (string, error) {
		return name, d.refuse[u.name]
	})
}
