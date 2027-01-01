package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/pkg/utc"
)

// ReleaseStatusIn names a commit of a project.
type ReleaseStatusIn struct {
	ProjectKey string `json:"project_key" jsonschema:"project key such as HERO"`
	SHA        string `json:"sha,omitempty" jsonschema:"a commit of the default branch, 7 digits or more; omit for the one on production"`
}

// ReleaseStep is how a check, a tag, a build or a deploy of the commit ended.
type ReleaseStep struct {
	Name       string `json:"name"`
	OK         bool   `json:"ok"`
	Conclusion string `json:"conclusion"`
	LogURL     string `json:"log_url,omitempty"`
	At         string `json:"at"`
	// Log is reading, read or unread (iamhero could not read it), absent when there is
	// none that iamhero reads.
	Log          string        `json:"log,omitempty"`
	FailingTests []FailingTest `json:"failing_tests,omitempty"`
	// MoreFailures counts those beyond failing_tests.
	MoreFailures int `json:"more_failures,omitempty"`
}

// FailingTest is what failed in a job, with its first error, as its log has it.
type FailingTest struct {
	Test  string `json:"test"`
	Error string `json:"error,omitempty"`
}

// ReleaseStatusOut is the release_status answer.
type ReleaseStatusOut struct {
	SHA string `json:"sha"`
	// Where is production, released, waiting or unknown.
	Where      string        `json:"where"`
	Production string        `json:"production,omitempty"`
	Steps      []ReleaseStep `json:"steps"`
	// Tasks have the commit; ReleasedTasks went live with it, also with earlier
	// commits that were released together with it.
	Tasks         []string `json:"tasks"`
	ReleasedTasks []string `json:"released_tasks,omitempty"`
}

func (s *Server) registerReleaseStatus() {
	addTool(s.mcp, &mcp.Tool{
		Name: "release_status", Annotations: readOnly,
		Description: "Where one commit of the default branch is on its way to production: where (production, released, waiting, unknown), its checks, tag, build and deploy with a link to the log of each and, for a failed job, the failing tests with their first error, the tasks that have it and the tasks that went live with it. Without sha: the commit on production. " +
			"Example: {\"project_key\":\"HERO\",\"sha\":\"a1b2c3d4\"}. See guide topic release.",
	}, s.releaseStatus)
}

func (s *Server) releaseStatus(ctx context.Context, _ *mcp.CallToolRequest, in ReleaseStatusIn) (*mcp.CallToolResult, ReleaseStatusOut, error) {
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return nil, ReleaseStatusOut{}, err
	}
	id, err := s.releaseProject(ctx, in.ProjectKey)
	if err != nil {
		return nil, ReleaseStatusOut{}, err
	}
	st, err := s.releases.Status(ctx, id, in.SHA)
	if err != nil {
		return nil, ReleaseStatusOut{}, err
	}
	return nil, releaseStatusOut(st), nil
}

func releaseStatusOut(st *release.CommitStatus) ReleaseStatusOut {
	out := ReleaseStatusOut{SHA: st.SHA, Where: st.Where, Production: st.Production, Steps: []ReleaseStep{}, Tasks: append([]string{}, st.Tasks...), ReleasedTasks: st.Released}
	for i := range st.Steps {
		x := &st.Steps[i]
		step := ReleaseStep{Name: x.Name, OK: !x.Failed, Conclusion: x.Conclusion, LogURL: x.URL, At: x.At.UTC().Format(time.RFC3339), Log: string(x.LogAt(utc.Now())), MoreFailures: x.More}
		for _, f := range x.Failures {
			step.FailingTests = append(step.FailingTests, FailingTest(f))
		}
		out.Steps = append(out.Steps, step)
	}
	return out
}
