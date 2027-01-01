package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// QuestionIn is one question of ask_owner.
type QuestionIn struct {
	ID          string       `json:"id,omitempty" jsonschema:"to answer a question that is open already: its id, such as Q2. Then only answer, positions and kind: with positions, written after the question, answer is what two models agreed on; without them it is what the owner said in the chat"`
	Text        string       `json:"text,omitempty" jsonschema:"required unless id is set: a decision about the task's business logic, one question, max 1000 characters; never process or housekeeping"`
	Why         string       `json:"why,omitempty" jsonschema:"required unless answer is set: why it matters / what depends on it, max 1000 characters"`
	Recommended string       `json:"recommended,omitempty" jsonschema:"required unless answer is set: your recommended answer, written so the owner can accept it as is; max 2000 characters"`
	Tried       string       `json:"tried,omitempty" jsonschema:"required unless answer is set: what you checked before asking and why it did not settle it (code, docs, CLAUDE.md, the task and its comments, earlier decisions), in one or two short sentences; the owner reads it on a phone; max 300 characters"`
	Answer      string       `json:"answer,omitempty" jsonschema:"only for a decision the owner already gave you in the chat (e.g. a grilling): their answer, in their words; or, with positions, what two models agreed on. The question is stored answered. Never your own guess. Max 4000 characters"`
	Unneeded    bool         `json:"no_longer_needed,omitempty" jsonschema:"with id, answer and positions: close an open question of kind access because what it asked for has happened or nobody needs it any more. answer says what happened and names it (pull request, commit, run, comment). The later comment starts with Agree and is newer than the question. It is no yes: what the question asked for stays forbidden"`
	Positions   []PositionIn `json:"positions,omitempty" jsonschema:"required unless answer or an owner_hands that only the owner gives is set: the two comments on this task where two models said what they think, yours and the other model's. Without answer: they disagree and the owner decides. With answer: they agree (the later comment, of type decision, starts with Agree), nobody is asked"`
	OwnerHands  string       `json:"owner_hands,omitempty" jsonschema:"only for something that is not a decision: name the secret, account, money, access or permission that the work needs, and its kind. Never text to copy, such as the log of a check: release_status has what failed. Never a shell command or a step on a machine: ask for the yes, then a session does the step; max 300 characters"`
	Kind        string       `json:"kind,omitempty" jsonschema:"required with owner_hands, but for commits and publish. Only the owner gives, without positions: secret, account, money, data_loss, public, access (what a person or an agent may do, also when a check refused you). Two models settle, with positions, and the owner is asked only when they do not agree: permission (a step within the project), exception (to a scenario), install (on the CI machine)"`
	Publish     *PublishIn   `json:"publish,omitempty" jsonschema:"only to publish a library, with owner_hands: when the owner accepts, iamhero checks the commit for leaks and puts the version tag on it. Nobody runs a command"`
	MergePR     string       `json:"merge_pr,omitempty" jsonschema:"required when you ask somebody to merge an open pull request of this task: owner/repo#12, refused until an ok stands on its head and the build of it is green. The merge then ends the question, whoever makes it. none when the question only mentions one and asks something else"`
	Replaces    string       `json:"replaces,omitempty" jsonschema:"the id of an answered question of this task, such as Q2, when the owner decides it anew: the answer to this one then stands in its place"`
	Commits     []string     `json:"commits,omitempty" jsonschema:"only when you ask to ship commits that a review sent back: the shas (7 characters or more, commits after production of the task's project, max 20) that your recommended answer approves; the owner sees each with its state and approves them in the question"`
}

// AskOwnerIn is the ask_owner input.
type AskOwnerIn struct {
	TaskKey   string       `json:"task_key" jsonschema:"task key such as HERO-12"`
	Questions []QuestionIn `json:"questions" jsonschema:"1 to 10 questions; a task holds at most 30"`
	SessionID string       `json:"session_id,omitempty" jsonschema:"your own Claude Code session id (as in the iamhero messages you get); with it the owner's answer is sent back to this session"`
}

// AskOwnerOut names the ids the questions got.
type AskOwnerOut struct {
	IDs  []string `json:"ids"`
	Note string   `json:"note"`
}

// QuestionView is a question in get_task.
type QuestionView struct {
	ID           string               `json:"id"`
	Text         string               `json:"text"`
	Why          string               `json:"why,omitempty"`
	Recommended  string               `json:"recommended,omitempty"`
	Tried        string               `json:"tried,omitempty"`
	Positions    []taskmodel.Position `json:"positions,omitempty"`
	OwnerHands   string               `json:"owner_hands,omitempty"`
	Kind         string               `json:"kind,omitempty"`        // of owner_hands
	Commits      []string             `json:"commits,omitempty"`     // the commits the recommendation approves
	Publish      *taskmodel.Publish   `json:"publish,omitempty"`     // the version a yes publishes
	MergePR      string               `json:"merge_pr,omitempty"`    // owner/repo#12: its merge ends the question
	Replaces     string               `json:"replaces,omitempty"`    // the older question that this one decides anew
	ReplacedBy   string               `json:"replaced_by,omitempty"` // the question whose answer stands instead
	AsksAgain    string               `json:"asks_again,omitempty"`  // the closed one that the owner asked for again
	AskedBy      string               `json:"asked_by"`
	Status       string               `json:"status"` // open, answered, in_triage or returned
	Answer       string               `json:"answer,omitempty"`
	AnsweredWith string               `json:"answered_with,omitempty"` // recommended, own, chat, agreed (by two models) or moot (nobody answered)
	Closed       string               `json:"closed,omitempty"`        // moot: the two models that closed it; absent: iamhero did
	// Returned says why the question went back to the agent (status returned);
	// Duplicate names the open question it repeats, as "HERO-12 Q1".
	Returned  string `json:"returned_reason,omitempty"`
	Duplicate string `json:"duplicate_of,omitempty"`
}

func questionsView(t *taskmodel.Task) []QuestionView {
	if len(t.Questions) == 0 {
		return nil
	}
	out := make([]QuestionView, 0, len(t.Questions))
	for i := range t.Questions {
		q := &t.Questions[i]
		v := QuestionView{ID: q.ID, Text: q.Text, Why: q.Why, Recommended: q.Recommended, Tried: q.Tried, Commits: q.Commits, Publish: q.Publish, Positions: q.Positions, OwnerHands: q.OwnerHands, Kind: q.Kind, Replaces: q.Replaces, ReplacedBy: t.ReplacedBy(q), AskedBy: q.AskedBy, Status: "open", Answer: q.Answer, AnsweredWith: q.AnsweredWith, Closed: q.ClosedBy(), AsksAgain: q.AsksAgain}
		if q.MergePR != nil {
			v.MergePR = fmt.Sprintf("%s#%d", q.MergePR.Repo, q.MergePR.Number)
		}
		switch {
		case q.InTriage():
			v.Status = "in_triage"
		case q.Returned():
			v.Status, v.Returned = "returned", q.Triage.Reason
			if q.Triage.DuplicateTask != "" {
				v.Duplicate = q.Triage.DuplicateTask + " " + q.Triage.DuplicateID
			}
		case !q.Open():
			v.Status = "answered"
		}
		out = append(out, v)
	}
	return out
}

// triageNote tells the asker that the question may come back.
const triageNote = "the questions are sorted first, within a few minutes: one you can settle yourself, or one already open on another task, comes back to your session with the reason (get_task: status returned, returned_reason) and you continue with your recommendation; the others reach the owner. Read the state and the answers with get_task"

func (s *Server) addQuestionTool() {
	addTool(s.mcp, &mcp.Tool{
		Name: "ask_owner",
		Description: "Ask the owner decisions you need, as questions on a task (not buried in a comment). Each question needs tried (what you checked before asking), recommended (your answer: the owner accepts it in one click or writes their own) and why (why it matters); without them the call is refused and nothing is stored. First look for the answer yourself: the code, the docs, CLAUDE.md, the task and its earlier decisions. " +
			"The owner is asked only when two models cannot agree. Write your options and recommendation as a comment on the task (comment_task, type decision) and let a session of another model answer there. " +
			"They agree (the later comment is of type decision and starts with \"Agree\"): that is the decision, record it with answer and both comments in positions, no question is made. " +
			"They disagree after one round each: ask, with both comments in positions. The one exception is what only the owner can give (a secret, an account, money, lost data, something public, access, also to a step that a permission check stopped): name it in owner_hands with its kind, never a shell command or a step on a machine. The owner says yes, then a session does the step. " +
			"A permission within the project, an exception to a scenario and an install on the CI machine (kind permission, exception, install) need positions too: when the two agree it is stored answered and the task does not wait. A question with neither is refused. " +
			"A question that is open already is answered by its id: {\"id\":\"Q2\",\"answer\":\"…\",\"positions\":[…]}. " +
			"One of kind access whose thing has happened, or that nobody needs any more, is closed the same way with no_longer_needed true: two models agree in writing, answer says what happened. That is no yes of the owner. " +
			"Ask about the business logic of the task: what to build, which behaviour, a trade-off between options. The question goes on the task it is about. " +
			"Process and housekeeping (task statuses, claims, hand-over, commits, moving a task nobody holds back to todo) are not questions: do them by the rules of the repository you work in (its CLAUDE.md, if it has one) or by the obvious choice, and say what you did in your reply. If iamhero lacks a tool or a rule for something you needed, report it with send_feedback instead of asking. " +
			"Answers come back in get_task (questions[].status answered, answer, answered_with) and as a comment. Pass your own session_id (from the iamhero messages you get): the owner's answer is then sent to your session as a message \"<KEY> <Qn> answered: …\", so you need not poll get_task; a question the triage returns comes the same way; without it the answer goes to the task's claim holder or last session. One decision per question. " +
			"text, why, tried, recommended and answer are markdown: web addresses, [links](https://example.com) and task keys work, also for pages of iamhero. When the owner has to open a page, link it. " +
			"Never ask the owner to approve a commit that a review can clear (not_reviewed, no_task): it is refused, get the review. For one that was sent back and that you want to ship all the same, give its sha in commits: the owner approves it with the button at the commit, then answers. When you ask for the merge of a pull request give it in merge_pr: the merge ends the question. To publish a version of a library give publish and owner_hands, after the ok review of its commit: the owner's yes is all it takes. " +
			"After a grilling or any decision the owner made in the chat, record each question with the owner's answer in answer (stored answered, shown as answered in chat; tried, recommended and why are optional then). " +
			"Example: {\"task_key\":\"HERO-12\",\"questions\":[{\"text\":\"Store eval cases in the repo or in the vault?\",\"why\":\"the repo is mirrored to open source\",\"tried\":\"CLAUDE.md and the evals docs name no place\",\"recommended\":\"In the private repo, under evals/\",\"positions\":[{\"comment_id\":\"<yours>\",\"model\":\"Claude Opus\"},{\"comment_id\":\"<the reviewer's>\",\"model\":\"GPT Codex\"}]}]}",
	}, s.askOwner)
}

// checkEvidence refuses questions the asker did not prepare: each needs tried,
// recommended and why. A question that carries the owner's answer records a
// decision and needs none of them. The error names every gap at once.
func checkEvidence(qs []QuestionIn) error {
	var gaps []string
	for i := range qs {
		q := &qs[i]
		if taskmodel.CleanQuestionText(q.Answer) != "" {
			continue
		}
		var missing []string
		for _, f := range []struct{ name, text string }{{"tried", q.Tried}, {"recommended", q.Recommended}, {"why", q.Why}} {
			if taskmodel.CleanQuestionText(f.text) == "" {
				missing = append(missing, f.name)
			}
		}
		if len(missing) > 0 {
			gaps = append(gaps, fmt.Sprintf("question %d has no %s", i+1, strings.Join(missing, ", ")))
		}
	}
	if len(gaps) == 0 {
		return nil
	}
	return errx.Validation(strings.Join(gaps, "; ") + ". Nothing was stored. Look for the answer first (code, docs, CLAUDE.md, the task and its decisions); if one answer is clearly right, do it instead of asking. " +
		"Else call again with tried (what you checked and why it did not settle it), recommended (the answer you would pick) and why (what depends on it). " +
		"If the owner already decided it in the chat, put their words in answer.")
}

func (s *Server) askOwner(ctx context.Context, _ *mcp.CallToolRequest, in AskOwnerIn) (*mcp.CallToolResult, AskOwnerOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, AskOwnerOut{}, err
	}
	desk, ok := s.cfg.Tasks.(task.QuestionDesk)
	if !ok {
		return nil, AskOwnerOut{}, errx.Validation("questions are not available on this server")
	}
	unneeded, err := endsUnneeded(in.Questions)
	if err != nil {
		return nil, AskOwnerOut{}, err
	}
	byID, err := answersOpen(in.Questions)
	if err != nil {
		return nil, AskOwnerOut{}, err
	}
	if !byID {
		if err = checkEvidence(in.Questions); err != nil {
			return nil, AskOwnerOut{}, err
		}
		if err = checkSettled(in.Questions); err != nil {
			return nil, AskOwnerOut{}, err
		}
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, AskOwnerOut{}, err
	}
	if unneeded {
		out, cerr := s.closeUnneeded(ctx, desk, t, in.Questions)
		return nil, out, cerr
	}
	if byID {
		out, aerr := s.answerOpen(ctx, desk, t, in.Questions)
		return nil, out, aerr
	}
	both, err := s.positions(ctx, t, in.Questions)
	if err != nil {
		return nil, AskOwnerOut{}, err
	}
	if slices.ContainsFunc(in.Questions, func(q QuestionIn) bool { return taskmodel.CleanQuestionText(q.Answer) == "" }) {
		// Only an open question is answered to the session.
		if err = s.refuseAsker(ctx, in.SessionID, t); err != nil {
			return nil, AskOwnerOut{}, err
		}
	}
	if err = refuseRunReplaces(ctx, in.Questions, both); err != nil {
		return nil, AskOwnerOut{}, err
	}
	merges, err := s.mergesAsked(ctx, t, in.Questions)
	if err != nil {
		return nil, AskOwnerOut{}, err
	}
	items := make([]task.QuestionInput, 0, len(in.Questions))
	for i := range in.Questions {
		q := &in.Questions[i]
		commits, cerr := s.commitsToApprove(ctx, t.ProjectID, q.Commits)
		if cerr != nil {
			return nil, AskOwnerOut{}, cerr
		}
		items = append(items, task.QuestionInput{Text: q.Text, Why: q.Why, Recommended: q.Recommended, Tried: q.Tried, Answer: q.Answer, Commits: commits, Publish: q.Publish.model(), MergePR: merges[i], Positions: both[i].said, RecordedBy: both[i].recordedBy, OwnerHands: q.OwnerHands, Kind: strings.TrimSpace(q.Kind), Replaces: q.Replaces, SessionID: in.SessionID})
	}
	_, added, err := desk.AskQuestions(ctx, t.ID.Hex(), items)
	if err != nil {
		return nil, AskOwnerOut{}, err
	}
	withdrawn, err := s.settleAsked(ctx, t, merges, added)
	if err != nil {
		return nil, AskOwnerOut{}, err
	}
	out := AskOwnerOut{Note: "stored as decisions: nobody is asked"}
	if slices.ContainsFunc(added, func(q taskmodel.Question) bool { return q.Open() }) {
		out.Note = "the owner sees them on the task page and on /questions; read the answers with get_task"
	}
	for i := range added {
		out.IDs = append(out.IDs, added[i].ID)
		if added[i].InTriage() {
			out.Note = triageNote
		}
	}
	out.Note = withdrawn + out.Note
	return nil, out, nil
}
