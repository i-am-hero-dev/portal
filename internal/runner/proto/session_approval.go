package proto

import "iamhero.dev/internal/runner/model"

// The paired machine may relay a decision only for its own live run.
const PathSessionApprovalFmt = "/api/runner/v1/runs/%s/approval"

const (
	ApprovalSync   = "sync"
	ApprovalList   = "list"
	ApprovalAnswer = "answer"
	// ApprovalRules reads the project's rules; ApprovalSettle records a
	// decision one of them made, before the runner applies it.
	ApprovalRules  = "rules"
	ApprovalSettle = "settle"
	// ApprovalJudge records what the judge decided, before the runner applies
	// it. Its Decision may also be Ask.
	ApprovalJudge = "judge"
	Ask           = model.AskOwner
	Allow         = model.Allow
	Deny          = model.Deny
)

// SessionApproval is stored on the run as it is sent.
type SessionApproval = model.SessionApproval

// ApprovalExchange synchronizes the pending set or settles one entry.
type ApprovalExchange struct {
	Op       string            `json:"op"`
	Session  string            `json:"session"`
	Pending  []SessionApproval `json:"pending,omitempty"`
	Handle   string            `json:"handle,omitempty"`
	Decision string            `json:"decision,omitempty"`
	// Tool and Rule describe a decision made by a project rule.
	Tool string `json:"tool,omitempty"`
	Rule string `json:"rule,omitempty"`
	// Model and Reason describe a decision of the judge; Model is empty when
	// one of its fixed rules decided.
	Model  string `json:"model,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type ApprovalReply struct {
	Pending []SessionApproval `json:"pending" bson:"pending"`
	Rules   []string          `json:"rules,omitempty" bson:"-"`
	// Judge is set with the rules when a judge decides what no rule matches.
	Judge *JudgeTask `json:"judge,omitempty" bson:"-"`
}

// JudgeTask is what the judge is told about the work of the session.
type JudgeTask struct {
	Title  string `json:"title"`
	Text   string `json:"text"`
	Folder string `json:"folder,omitempty"`
	// Branch is the task's own branch and Repos (owner/name) are the repos of
	// the run or its project: the session may push the one to the other.
	Branch string   `json:"branch,omitempty"`
	Repos  []string `json:"repos,omitempty"`
}
