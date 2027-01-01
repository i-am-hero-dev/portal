package handlers_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// A hosted run that left no commits: its task goes to review with what the
// agent reported, and stays when it reported nothing.
func TestHandover_WithoutCommits(t *testing.T) {
	for name, reported := range map[string]bool{"reported": true, "said nothing": false} {
		t.Run(name, func(t *testing.T) {
			e, tasks := runEnv(t)
			tok, _, r, report := handoffOn(t, e, tasks, "ok")
			taskOpen(r.ID)
			var comments []*taskmodel.Comment
			lastService.SetReports(reportsOf(t, &comments))
			if reported {
				comments = append(comments, &taskmodel.Comment{AuthorID: "token-of-" + r.ID.Hex(), CreatedAt: utc.Now(), Report: &taskmodel.Report{State: taskmodel.ReportWorking, Summary: "Prices compared"}})
			}
			report("4", model.RunExited, "")
			req := jsonReq("/api/runner/v1/runs/"+r.ID.Hex()+"/handover", `{"noCommits":true}`, tok)
			req.Header.Set(proto.LeaseHeader, "4")
			code, body := e.do(t, req)
			require.Equal(t, http.StatusNoContent, code, body)
			report("4", model.RunCleaned, "")
			got := stored(t, r)
			require.Equal(t, reported, got.HandedOver)
			if !reported {
				require.Contains(t, got.Reason, "reported nothing")
			}
		})
	}
}
