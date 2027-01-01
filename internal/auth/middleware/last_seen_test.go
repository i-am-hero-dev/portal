package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

var _ auth.UserStorage = (*mockUserStorage)(nil)

// mockUserStorage tracks UpdateLastSeen calls. Thread-safe because the
// production LastSeen middleware fires updateLastSeen in a goroutine.
type mockUserStorage struct {
	mu              sync.Mutex
	updateCalled    bool
	updateUserID    string
	updateTimestamp time.Time
	updateErr       error
}

func (m *mockUserStorage) FindByEmail(context.Context, string) (*model.User, error) { return nil, nil }
func (m *mockUserStorage) FindByProvider(context.Context, string, string) (*model.User, error) {
	return nil, nil
}
func (m *mockUserStorage) FindByID(context.Context, string) (*model.User, error) { return nil, nil }
func (m *mockUserStorage) FindByIDWithTenant(context.Context, string) (*model.User, error) {
	return nil, nil
}
func (m *mockUserStorage) DisplayNames(context.Context, []string) (map[string]string, error) {
	return nil, nil
}
func (m *mockUserStorage) Create(context.Context, *model.User) error                     { return nil }
func (m *mockUserStorage) AddProvider(context.Context, string, model.AuthProvider) error { return nil }
func (m *mockUserStorage) SetTenantID(context.Context, bson.ObjectID, string) error      { return nil }
func (m *mockUserStorage) Update(context.Context, *model.User) error                     { return nil }
func (m *mockUserStorage) UpdateProfile(context.Context, string, model.ProfileUpdate) error {
	return nil
}

func (m *mockUserStorage) UpdateLastSeen(_ context.Context, userID string, ts time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.updateCalled = true
	m.updateUserID = userID
	m.updateTimestamp = ts
	return m.updateErr
}

func (m *mockUserStorage) wasUpdateCalled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.updateCalled
}

func newTestRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	return mr, redis.NewClient(&redis.Options{Addr: mr.Addr()})
}

// lastSeenTestApp creates a Fiber app wired with the PRODUCTION LastSeen
// middleware. Uses session.NewWithStore for an in-memory session store.
func lastSeenTestApp(t *testing.T, rdb *redis.Client, storage auth.UserStorage, userID string) *fiber.App {
	t.Helper()
	app := fiber.New()
	handler, _ := session.NewWithStore()
	app.Use(handler)
	app.Get("/seed-session", func(c fiber.Ctx) error {
		if userID == "" {
			return c.SendString("ok")
		}
		sess := session.FromContext(c)
		if sess == nil {
			return fiber.ErrInternalServerError
		}
		sess.Set(SessionKeyUserID, userID)
		return c.SendString("ok")
	})
	app.Use(LastSeen(rdb, storage, zap.NewNop()))
	app.Get("/test", func(c fiber.Ctx) error { return c.SendString("ok") })
	return app
}

// seedSession sends a /seed-session request and returns the session cookie.
func seedSession(t *testing.T, app *fiber.App) string {
	t.Helper()
	seedReq := httptest.NewRequest(http.MethodGet, "/seed-session", nil)
	seedResp, err := app.Test(seedReq, dockertool.RequestLimit)
	require.NoError(t, err)
	defer seedResp.Body.Close()
	for _, c := range seedResp.Cookies() {
		if c.Name == "session_id" {
			return c.Name + "=" + c.Value
		}
	}
	t.Fatal("session cookie not found")
	return ""
}

// seedAndRequest seeds a session then sends /test with the session cookie.
func seedAndRequest(t *testing.T, app *fiber.App) *http.Response {
	t.Helper()
	cookie := seedSession(t, app)
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("Cookie", cookie)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	return resp
}

func TestLastSeen_FirstRequest_WritesToMongo(t *testing.T) {
	_, rdb := newTestRedis(t)
	storage := &mockUserStorage{}
	app := lastSeenTestApp(t, rdb, storage, "user123")
	resp := seedAndRequest(t, app)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	require.Eventually(t, storage.wasUpdateCalled, 15*time.Second, 10*time.Millisecond,
		"UpdateLastSeen should be called on first request")
}

func TestLastSeen_WithinTTL_SkipsMongo(t *testing.T) {
	mr, rdb := newTestRedis(t)
	storage := &mockUserStorage{}
	require.NoError(t, mr.Set(lastSeenKeyPrefix+"user123", utc.Now().Format(time.RFC3339)))
	mr.SetTTL(lastSeenKeyPrefix+"user123", lastSeenTTL)
	app := lastSeenTestApp(t, rdb, storage, "user123")
	resp := seedAndRequest(t, app)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	time.Sleep(50 * time.Millisecond)
	assert.False(t, storage.wasUpdateCalled(),
		"UpdateLastSeen should NOT be called within debounce window")
}

func TestLastSeen_AfterTTL_WritesToMongo(t *testing.T) {
	mr, rdb := newTestRedis(t)
	storage := &mockUserStorage{}
	require.NoError(t, mr.Set(lastSeenKeyPrefix+"user123", utc.Now().Add(-10*time.Minute).Format(time.RFC3339)))
	mr.SetTTL(lastSeenKeyPrefix+"user123", 0)
	mr.FastForward(time.Second)
	app := lastSeenTestApp(t, rdb, storage, "user123")
	resp := seedAndRequest(t, app)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	require.Eventually(t, storage.wasUpdateCalled, 15*time.Second, 10*time.Millisecond,
		"UpdateLastSeen should be called after TTL expiry")
}

func TestLastSeen_NoSession_SkipsTracking(t *testing.T) {
	_, rdb := newTestRedis(t)
	storage := &mockUserStorage{}
	app := lastSeenTestApp(t, rdb, storage, "")
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	time.Sleep(50 * time.Millisecond)
	assert.False(t, storage.wasUpdateCalled(),
		"UpdateLastSeen should NOT be called without session")
}

func TestLastSeen_RedisDown_StillReturnsOK(t *testing.T) {
	mr := miniredis.RunT(t)
	// Short dial/read timeout so app.Test doesn't block on dead Redis.
	rdb := redis.NewClient(&redis.Options{
		Addr:        mr.Addr(),
		DialTimeout: 50 * time.Millisecond,
		ReadTimeout: 50 * time.Millisecond,
	})
	storage := &mockUserStorage{}
	app := lastSeenTestApp(t, rdb, storage, "user123")
	cookie := seedSession(t, app) // seed while Redis is up
	mr.Close()                    // kill Redis so SetNX errors
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("Cookie", cookie)
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 15 * time.Second})
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	time.Sleep(50 * time.Millisecond)
	assert.False(t, storage.wasUpdateCalled(),
		"UpdateLastSeen should NOT be called when Redis is down")
}

func TestUpdateLastSeen_StorageError_DoesNotPanic(t *testing.T) {
	storage := &mockUserStorage{updateErr: errors.New("db write failed")}
	updateLastSeen(context.Background(), storage, "user123", utc.Now(), zap.NewNop())
	assert.True(t, storage.wasUpdateCalled(),
		"UpdateLastSeen should still be called even if it returns an error")
}

func TestFlushLastSeenKeys_PersistsAllKeys(t *testing.T) {
	mr, rdb := newTestRedis(t)
	storage := &mockUserStorage{}
	ts := utc.Now().Format(time.RFC3339)
	require.NoError(t, mr.Set(lastSeenKeyPrefix+"userA", ts))
	require.NoError(t, mr.Set(lastSeenKeyPrefix+"userB", ts))
	FlushLastSeenKeys(context.Background(), rdb, storage, zap.NewNop())
	assert.True(t, storage.wasUpdateCalled(), "FlushLastSeenKeys should call UpdateLastSeen")
}

func TestFlushLastSeenKeys_SkipsInvalidTimestamp(t *testing.T) {
	mr, rdb := newTestRedis(t)
	storage := &mockUserStorage{}
	require.NoError(t, mr.Set(lastSeenKeyPrefix+"badUser", "not-a-timestamp"))
	FlushLastSeenKeys(context.Background(), rdb, storage, zap.NewNop())
	assert.False(t, storage.wasUpdateCalled(),
		"FlushLastSeenKeys should skip keys with invalid timestamps")
}

func TestFlushLastSeenKeys_EmptyRedis_NoOp(t *testing.T) {
	_, rdb := newTestRedis(t)
	storage := &mockUserStorage{}
	FlushLastSeenKeys(context.Background(), rdb, storage, zap.NewNop())
	assert.False(t, storage.wasUpdateCalled(),
		"FlushLastSeenKeys should not call UpdateLastSeen when no keys exist")
}

func TestFlushLastSeenKeys_StorageError_Continues(t *testing.T) {
	mr, rdb := newTestRedis(t)
	storage := &mockUserStorage{updateErr: errors.New("db write failed")}
	require.NoError(t, mr.Set(lastSeenKeyPrefix+"userX", utc.Now().Format(time.RFC3339)))
	FlushLastSeenKeys(context.Background(), rdb, storage, zap.NewNop())
	assert.True(t, storage.wasUpdateCalled(),
		"FlushLastSeenKeys should attempt UpdateLastSeen even if it fails")
}
