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
	"iamhero.dev/pkg/errx"
)

// fakeAttach accepts .md/.txt, refuses the rest like the attachment service.
type fakeAttach struct {
	mu  sync.Mutex
	got []string
}

// Add stores the name cleaned like the attachment service does: quotes are
// dropped, so the stored name can differ from the one sent.
func (f *fakeAttach) Add(_ context.Context, taskID bson.ObjectID, name string, _ []byte) (string, error) {
	if !strings.HasSuffix(name, ".md") && !strings.HasSuffix(name, ".txt") {
		return "", errx.Validation("this file type is not allowed")
	}
	stored := strings.ReplaceAll(name, `"`, "")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, taskID.Hex()+"/"+stored)
	return stored, nil
}

func TestFiles_ScratchAutoRunAttachesAndRecordsSkips(t *testing.T) {
	e, tasks := runEnv(t)
	att := &fakeAttach{}
	lastService.SetAttacher(att)
	tok, other := e.pairAs(t, "alice"), e.pairAs(t, "alice")
	tk := tasks.add("HERO-1")
	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/auto", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	_, run := e.lease(t, tok)

	post := func(token, name, data string) int {
		r := httptest.NewRequest(http.MethodPost, fmt.Sprintf(proto.PathFileFmt, run.ID)+"?name="+name, strings.NewReader(data))
		r.Header.Set("Authorization", "Bearer "+token)
		c, _ := e.do(t, r)
		return c
	}
	require.Equal(t, http.StatusCreated, post(tok, "logo.md", "# logo"))
	require.Equal(t, http.StatusUnprocessableEntity, post(tok, "tool.exe", "MZ"))
	require.Equal(t, http.StatusNotFound, post(other, "x.md", "x"), "another runner cannot attach to this run")
	for i := range 10 {
		post(tok, fmt.Sprintf("n%d.txt", i), "x")
	}
	require.Len(t, att.got, 10, "at most 10 files per run")
	require.Equal(t, tk.ID.Hex()+"/logo.md", att.got[0])

	_, body = e.do(t, formReq(http.MethodGet, "/tasks/"+tk.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, body, "10 files attached: logo.md")
	require.Contains(t, body, "tool.exe: this file type is not allowed")
	require.Contains(t, body, "n9.txt: more than 10 files")
}

// Many refusals at once: the 10-file limit holds under parallel uploads and
// the run keeps at most 20 refusals (HERO-189 review).
func TestFiles_LimitsHoldUnderParallelUploads(t *testing.T) {
	e, tasks := runEnv(t)
	att := &fakeAttach{}
	lastService.SetAttacher(att)
	tok := e.pairAs(t, "alice")
	tk := tasks.add("HERO-1")
	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/auto", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	_, run := e.lease(t, tok)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest(http.MethodPost, fmt.Sprintf(proto.PathFileFmt, run.ID)+fmt.Sprintf("?name=f%02d.txt", i), strings.NewReader("x"))
			r.Header.Set("Authorization", "Bearer "+tok)
			e.do(t, r)
		}()
	}
	wg.Wait()
	id, err := bson.ObjectIDFromHex(run.ID)
	require.NoError(t, err)
	got, err := lastRuns.Get(context.Background(), "alice", id)
	require.NoError(t, err)
	require.Len(t, got.Files, 10, "never more than 10, even at once")
	require.Len(t, got.FilesSkipped, 20, "refusals capped")
}

// The run lists the name the task really has (HERO-223), and a run that
// exited with an error attaches nothing.
func TestFiles_RunRecordsTheStoredNameAndRefusesAfterAFailedExit(t *testing.T) {
	e, tasks := runEnv(t)
	att := &fakeAttach{}
	lastService.SetAttacher(att)
	tok := e.pairAs(t, "alice")
	tk := tasks.add("HERO-1")
	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/auto", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	_, run := e.lease(t, tok)
	post := func(name string) int {
		r := httptest.NewRequest(http.MethodPost, fmt.Sprintf(proto.PathFileFmt, run.ID)+"?name="+name, strings.NewReader("x"))
		r.Header.Set("Authorization", "Bearer "+tok)
		c, _ := e.do(t, r)
		return c
	}
	require.Equal(t, http.StatusCreated, post("re%22port%22.md"))

	_, page := e.do(t, formReq(http.MethodGet, "/tasks/"+tk.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, page, "1 file attached: report.md", "the cleaned name, not re\"port\".md")

	failed := `{"state":"exited","exitCode":1}`
	c, _ := e.do(t, jsonReq(fmt.Sprintf(proto.PathReportFmt, run.ID), failed, tok))
	require.Equal(t, http.StatusOK, c)
	require.Equal(t, http.StatusConflict, post("late.md"), "a failed run attaches nothing more")
	require.Len(t, att.got, 1)
}
