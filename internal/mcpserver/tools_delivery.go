// Package mcpserver — tools_delivery.go: where a task's work is on its way
// to users (HERO-102): branch, PR, merged, deployed. Built from GitHub App
// events and deploy markers (HERO-99/100); the task status is not changed.
package mcpserver

import (
	"context"
	"errors"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/task"
)

// Deliveries is what the delivery tools read.
type Deliveries interface {
	task.OpenHeads
	Get(ctx context.Context, taskID bson.ObjectID) (*deliverymodel.Delivery, error)
	// CheckHead refuses while GitHub has another last commit, state or base of pr.
	CheckHead(ctx context.Context, taskID bson.ObjectID, pr *deliverymodel.PR) error
	// Whose tells what the commit is to the task taskID, whose reports name reported.
	Whose(ctx context.Context, taskID bson.ObjectID, reported []string, sha string) (delivery.Belongs, error)
	Undeployed(ctx context.Context, projectID bson.ObjectID, env string) ([]deliverymodel.Delivery, error)
	HoldPR(ctx context.Context, projectID bson.ObjectID, repo string, number int, reason string) (*deliverymodel.PR, error)
	ClearPRHold(ctx context.Context, projectID bson.ObjectID, holdID string, ofAgent bool) (*deliverymodel.PR, *deliverymodel.PRHold, error)
}

// UndeployedIn is the list_undeployed input.
type UndeployedIn struct {
	ProjectKey string `json:"project_key" jsonschema:"project key such as HERO"`
	Env        string `json:"env,omitempty" jsonschema:"environment, default production"`
}

// DeliveryView is a task's delivery record. Stage is "" (nothing seen on
// GitHub), branch, pr, merged or deployed.
type DeliveryView struct {
	TaskKey  string       `json:"task_key"`
	Stage    string       `json:"stage"`
	Live     bool         `json:"live"` // deployed to production
	Branches []string     `json:"branches,omitempty"`
	PRs      []PRView     `json:"prs,omitempty"`
	Commits  int          `json:"commits"`
	Deploys  []DeployView `json:"deploys,omitempty"`
	Updated  string       `json:"updated_at,omitempty"`
}

// PRView is one pull request of a task.
type PRView struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	State  string `json:"state"`
	URL    string `json:"url,omitempty"`
	Head   string `json:"head,omitempty"` // its last commit
	// The rest is of an open one only.
	*OpenPRView
}

// DeployView is the latest release of the task's work to an environment.
type DeployView struct {
	Env string `json:"env"`
	SHA string `json:"sha"`
	At  string `json:"at"`
}

// DeliveryOut wraps one record.
type DeliveryOut struct {
	Delivery DeliveryView `json:"delivery"`
}

// UndeployedOut lists merged work not live in Env.
type UndeployedOut struct {
	Env   string         `json:"env"`
	Tasks []DeliveryView `json:"tasks"`
}

func (s *Server) registerDeliveryTools() {
	if s.cfg.Deliveries == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{Name: "get_delivery", Description: "Where a task's work is: stage branch, pr, merged or deployed (per environment), from GitHub and deploy markers. An open pull request has its head, finished checks, review, hold and waits: why it is not merged. Empty stage means nothing was seen. Example: {\"task_key\":\"HERO-99\"}.", Annotations: readOnly}, s.getDelivery)
	addTool(s.mcp, &mcp.Tool{Name: "list_undeployed", Description: "Tasks of a project whose work is merged but not deployed to an environment (default production). Example: {\"project_key\":\"HERO\"}.", Annotations: readOnly}, s.listUndeployed)
}

func (s *Server) getDelivery(ctx context.Context, _ *mcp.CallToolRequest, in TaskKeyIn) (*mcp.CallToolResult, DeliveryOut, error) {
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return nil, DeliveryOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, DeliveryOut{}, err
	}
	d, err := s.cfg.Deliveries.Get(ctx, t.ID)
	if errors.Is(err, delivery.ErrNotFound) {
		return nil, DeliveryOut{Delivery: DeliveryView{TaskKey: t.Key}}, nil
	}
	if err != nil {
		return nil, DeliveryOut{}, err
	}
	out := DeliveryOut{Delivery: deliveryView(d)}
	if s.releases == nil {
		return nil, out, nil
	}
	open, err := s.releases.PullsOf(ctx, d)
	if err != nil {
		return nil, DeliveryOut{}, err
	}
	for i := range open {
		for j := range out.Delivery.PRs {
			if v := &out.Delivery.PRs[j]; v.Number == open[i].Number && v.Repo == open[i].Repo {
				v.OpenPRView = openPRView(&open[i])
			}
		}
	}
	return nil, out, nil
}

func (s *Server) listUndeployed(ctx context.Context, _ *mcp.CallToolRequest, in UndeployedIn) (*mcp.CallToolResult, UndeployedOut, error) {
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return nil, UndeployedOut{}, err
	}
	pid, _, err := s.projectIDByKey(ctx, in.ProjectKey)
	if err != nil {
		return nil, UndeployedOut{}, err
	}
	oid, err := bson.ObjectIDFromHex(pid)
	if err != nil {
		return nil, UndeployedOut{}, err
	}
	env := in.Env
	if env == "" {
		env = deliverymodel.EnvProduction
	}
	list, err := s.cfg.Deliveries.Undeployed(ctx, oid, env)
	if err != nil {
		return nil, UndeployedOut{}, err
	}
	out := UndeployedOut{Env: env, Tasks: make([]DeliveryView, 0, len(list))}
	for i := range list {
		out.Tasks = append(out.Tasks, deliveryView(&list[i]))
	}
	return nil, out, nil
}

func deliveryView(d *deliverymodel.Delivery) DeliveryView {
	v := DeliveryView{TaskKey: d.TaskKey, Stage: d.Stage(), Live: d.Live(), Commits: len(d.Commits), Updated: d.UpdatedAt.Format(time.RFC3339)}
	for i := range d.Branches {
		v.Branches = append(v.Branches, d.Branches[i].Repo+":"+d.Branches[i].Name)
	}
	for i := range d.PRs {
		p := &d.PRs[i]
		v.PRs = append(v.PRs, PRView{Repo: p.Repo, Number: p.Number, State: p.State, URL: p.URL, Head: p.HeadSHA})
	}
	for i := range d.Deploys {
		x := &d.Deploys[i]
		v.Deploys = append(v.Deploys, DeployView{Env: x.Env, SHA: x.SHA, At: x.At.Format(time.RFC3339)})
	}
	return v
}
