package model

import (
	"slices"
	"strings"

	"iamhero.dev/pkg/errx"
)

// What a question with OwnerHands asks for (Question.Kind). The asker names it: nothing
// is guessed from the words of the question.
const (
	KindSecret   = "secret"    // a key, a password
	KindAccount  = "account"   // an account or a sign-in
	KindMoney    = "money"     // a payment, a running cost, a limit of either
	KindDataLoss = "data_loss" // real data is deleted or overwritten
	KindPublic   = "public"    // people outside the project see it
	KindAccess   = "access"    // what a person or an agent may do

	KindPermission = "permission" // a step within the project
	KindException  = "exception"  // to a scenario of the task
	KindInstall    = "install"    // on the CI machine of the project
)

var (
	// OwnerKinds are given by the owner alone, also when two models agree.
	OwnerKinds = []string{KindSecret, KindAccount, KindMoney, KindDataLoss, KindPublic, KindAccess}
	// AgreedKinds are settled by two models that agree. The owner is asked only when they do not.
	AgreedKinds = []string{KindPermission, KindException, KindInstall}
)

// KindChoice names every kind and who settles it.
var KindChoice = "only the owner gives " + strings.Join(OwnerKinds, ", ") + "; two models that agree settle " + strings.Join(AgreedKinds, ", ")

// SettledAnswer is an answer to an open question that an agent records: what two models
// agreed on (Positions), or what the owner said in a chat.
type SettledAnswer struct {
	Answer    string
	Kind      string // needed for a question from before there were kinds
	Positions []Position
	By        string // who records it
}

// With is how the question is answered by it.
func (a *SettledAnswer) With() string {
	if len(a.Positions) > 0 {
		return AnswerAgreed
	}
	return AnswerChat
}

// MaySettle returns the kind of an open question that somebody else than the owner wants
// to answer, or why only the owner can. named is the kind the caller gave.
func (q *Question) MaySettle(named string) (string, error) {
	kind := q.Kind
	switch {
	case len(q.Commits) > 0 || q.Publish != nil:
		return "", errx.Forbidden("question " + q.ID + " approves commits or publishes: only the owner answers it, on the task page")
	case q.OwnerHands == "" && named != "":
		return "", errx.Validation("question " + q.ID + " has no owner_hands, so it has no kind: leave kind out")
	case q.OwnerHands == "":
		return "", nil
	case kind == "" && named == "":
		return "", errx.Validation("question " + q.ID + " does not say what kind of thing it asks for: give kind (" + KindChoice + ")")
	case kind == "":
		kind = named
	case named != "" && named != kind:
		return "", errx.Validation("question " + q.ID + " is of kind " + kind + ", not " + named)
	}
	switch {
	case slices.Contains(OwnerKinds, kind):
		return "", errx.Forbidden("question " + q.ID + " asks for something of kind " + kind + ": only the owner gives that, on the task page")
	case !slices.Contains(AgreedKinds, kind):
		return "", errx.Validation("there is no kind " + kind + ": " + KindChoice)
	}
	return kind, nil
}

// WithPositions are the positions of q that more does not have, and then more: the pair
// that agrees comes last (Models). The first ones stay, their comments are part of what
// the question settles.
func (q *Question) WithPositions(more []Position) []Position {
	out := slices.DeleteFunc(slices.Clone(q.Positions), func(o Position) bool {
		return slices.ContainsFunc(more, func(p Position) bool { return o.CommentID == p.CommentID })
	})
	return append(out, more...)
}

// Disputed reports whether q asks for something two models settle: the owner has it only
// because they did not agree.
func (q *Question) Disputed() bool { return slices.Contains(AgreedKinds, q.Kind) }
