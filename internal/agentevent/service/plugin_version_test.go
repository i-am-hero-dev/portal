package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/agentevent/service"
	"iamhero.dev/pkg/tenant"
)

func withPlugin(p map[string]any, v string) map[string]any {
	p["_iamhero"] = map[string]any{"plugin_version": v}
	return p
}

func sessionHook(sid, event string) map[string]any {
	p := hook(event, "", "")
	p["session_id"] = sid
	return p
}

// The session keeps the plugin build its hook reports. The log compares per
// machine: one line the first time the machine runs a build ("from" = the
// build its latest session ran), none for another session on the same build.
func TestService_PluginVersionStoredAndChangesLogged(t *testing.T) {
	store := newMemStore()
	core, logs := observer.New(zapcore.InfoLevel)
	svc, err := service.New(service.Config{Storage: store, Tasks: areaTasks{nil}, Logger: zap.New(core)})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")

	ingest(ctx, t, svc, withPlugin(sessionHook("s1", "SessionStart"), "0.1.0-aaa1111"))
	ingest(ctx, t, svc, withPlugin(sessionHook("s1", "UserPromptSubmit"), "0.1.0-aaa1111"))
	ingest(ctx, t, svc, withPlugin(sessionHook("s2", "SessionStart"), "0.1.0-aaa1111"))     // same build, new session
	ingest(ctx, t, svc, withPlugin(sessionHook("s3", "SessionStart"), "0.1.0-bbb2222"))     // the update
	ingest(ctx, t, svc, withPlugin(sessionHook("s1", "UserPromptSubmit"), "0.1.0-aaa1111")) // old session still on old
	ingest(ctx, t, svc, sessionHook("s3", "Stop"))                                          // an older hook sends none: kept

	assert.Equal(t, "0.1.0-bbb2222", store.sessions["s3"].PluginVersion)
	got := logs.FilterMessage("plugin version changed").All()
	require.Len(t, got, 2)
	assert.Equal(t, "", got[0].ContextMap()["from"])
	assert.Equal(t, "0.1.0-aaa1111", got[1].ContextMap()["from"])
	assert.Equal(t, "0.1.0-bbb2222", got[1].ContextMap()["to"])
	assert.Equal(t, "mac", got[1].ContextMap()["machine"])
}

// A value with characters a version never has is dropped, not stored.
func TestService_PluginVersionRejectsOddText(t *testing.T) {
	store := newMemStore()
	svc := newSvc(t, store)
	ctx := tenant.Set(context.Background(), "u1")
	ingest(ctx, t, svc, withPlugin(hook("SessionStart", "", ""), "<b>x</b>"))
	assert.Empty(t, store.sessions["s1"].PluginVersion)
}
