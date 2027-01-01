package mcpserver

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/feedback"
	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/highlight"
	"iamhero.dev/internal/inbox"
	"iamhero.dev/internal/page"
	"iamhero.dev/internal/repofile"
	taskmodel "iamhero.dev/internal/task/model"
	thoughtmodel "iamhero.dev/internal/thought/model"
)

// What the tools use of the services that have no interface of their own. Each is met by
// the Service of the package it is named after.

// Inbox captures and processes inbox items.
type Inbox interface {
	Capture(ctx context.Context, content string, source thoughtmodel.ThoughtSource) (*thoughtmodel.Thought, error)
	List(ctx context.Context) ([]*thoughtmodel.Thought, error)
	Process(ctx context.Context, itemID string, in *inbox.ProcessInput) (*taskmodel.Task, error)
}

// Views evaluates views such as next actions.
type Views interface {
	ListView(ctx context.Context, f gtd.Filter) (*gtd.Snapshot, []*taskmodel.Task, error)
}

// Feedback stores agent reports about iamhero.
type Feedback interface {
	Developer(ctx context.Context) string
	Send(ctx context.Context, in feedback.Input) (*feedback.Item, error)
	ListMine(ctx context.Context) ([]*feedback.Item, error)
	ListAll(ctx context.Context) ([]*feedback.Item, error)
	Reply(ctx context.Context, id, status, reply, by string) error
}

// Highlights lists passages the owner marked on a task.
type Highlights interface {
	List(ctx context.Context, taskID bson.ObjectID) ([]*highlight.Highlight, error)
}

// RepoFiles are the stored copies of linked repo files.
type RepoFiles interface {
	OfTask(ctx context.Context, t *taskmodel.Task) (map[string]*repofile.File, error)
	DownloadURL(f *repofile.File) (string, error)
}

// Attachments issues one-time upload and download links and reads the files.
type Attachments interface {
	List(ctx context.Context, taskID bson.ObjectID) ([]*attachment.Attachment, error)
	ListForProject(ctx context.Context, projectID bson.ObjectID) ([]*attachment.Attachment, error)
	Get(ctx context.Context, id string) (*attachment.Attachment, error)
	Delete(ctx context.Context, id string) (*attachment.Attachment, error)
	InlineText(ctx context.Context, a *attachment.Attachment) (string, error)
	SupportsDirectUploads() bool
	NewDownloadLink(ctx context.Context, a *attachment.Attachment) (token string, expires time.Time, err error)
	NewUploadLink(ctx context.Context, taskID bson.ObjectID) (token string, expires time.Time, err error)
	NewProjectUploadLink(ctx context.Context, projectID bson.ObjectID) (token string, expires time.Time, err error)
}

// Pages publishes agent-written HTML pages.
type Pages interface {
	List(ctx context.Context, taskID bson.ObjectID) ([]*page.Page, error)
	ListPublic(ctx context.Context) ([]*page.Page, error)
	Get(ctx context.Context, id string) (*page.Page, error)
	GetPublic(ctx context.Context, id string) (*page.Page, error)
	Delete(ctx context.Context, id string) (*page.Page, error)
	AnswerSet(ctx context.Context, p *page.Page) (*page.AnswerSet, error)
	CountPageAnswers(ctx context.Context, pages []*page.Page) (map[bson.ObjectID]int, error)
	SupportsDirectUploads() bool
	NewUploadLink(ctx context.Context, taskID bson.ObjectID, taskKey, title string) (token string, expires time.Time, err error)
	NewPublicUploadLink(ctx context.Context, title string) (token string, expires time.Time, err error)
	NewReplaceLink(ctx context.Context, p *page.Page, title string) (token string, expires time.Time, err error)
}
