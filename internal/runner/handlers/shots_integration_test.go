//go:build integration

package handlers_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/proto"
)

// pngAttach takes anything and records the names.
type pngAttach struct {
	mu  sync.Mutex
	got []string
}

func (f *pngAttach) Add(_ context.Context, _ bson.ObjectID, name string, _ []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, name)
	return name, nil
}

// HERO-303: screenshots of the browser check attach to a run with repos,
// only as PNGs with browsercheck's names, at most 12, only by its runner.
func TestShots_AutoRunAttachesScreenshots(t *testing.T) {
	e, tasks := runEnv(t)
	att := &pngAttach{}
	lastService.SetAttacher(att)
	tok, other := e.pairAs(t, "alice"), e.pairAs(t, "alice")
	tk := tasks.add("HERO-1")
	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/auto", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	_, run := e.lease(t, tok)

	png := "\x89PNG\r\n\x1a\nrest"
	post := func(token, name, data string) int {
		r := httptest.NewRequest(http.MethodPost, fmt.Sprintf(proto.PathShotFmt, run.ID)+"?name="+name, strings.NewReader(data))
		r.Header.Set("Authorization", "Bearer "+token)
		c, _ := e.do(t, r)
		return c
	}
	require.Equal(t, http.StatusCreated, post(tok, "today-390-dark.png", png))
	require.Equal(t, http.StatusUnprocessableEntity, post(tok, "today-390-dark.png", "not a png"))
	require.Equal(t, http.StatusUnprocessableEntity, post(tok, "evil.exe", png))
	require.Equal(t, http.StatusUnprocessableEntity, post(tok, "..%2Fx-390-dark.png", png))
	require.Equal(t, http.StatusNotFound, post(other, "x-390-dark.png", png), "another runner cannot attach")
	for i := range 15 {
		post(tok, fmt.Sprintf("p%d-1300-light.png", i), png)
	}
	require.Len(t, att.got, proto.MaxRunShots)
	require.Equal(t, "browser-today-390-dark.png", att.got[0])
}
