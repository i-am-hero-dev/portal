package model

import "errors"

// Why a transition is refused. A transition that returns one of them has changed nothing.
// A transition that can only have nothing new to write returns false instead.
var (
	ErrMerged       = errors.New("it is merged already")
	ErrToFinish     = errors.New("it is merged, and a look has to finish that")
	ErrBusy         = errors.New("a look is merging it or tells the task about it")
	ErrNoRoom       = errors.New("too many merges are going on")
	ErrStarted      = errors.New("this attempt is recorded already")
	ErrOnHold       = errors.New("it is on hold")
	ErrMerging      = errors.New("a merge of it may be going on")
	ErrNotOpen      = errors.New("it is no open pull request of the record")
	ErrNotOurs      = errors.New("iamhero does not merge it as the work of this task")
	ErrCleared      = errors.New("the hold was cleared already")
	ErrHeldByPerson = errors.New("a person set the hold")
	ErrLeased       = errors.New("another one has the lease")
	ErrLeaseLost    = errors.New("the writer does not have the lease any more")
	ErrAskedJustNow = errors.New("it was asked for just now")
	ErrNoRun        = errors.New("it was asked for, and no run came")
	ErrOvertaken    = errors.New("the record has changed since it was looked at")
	ErrUnsettled    = errors.New("the last event is too new to trust a read that says something else")
	ErrUnchanged    = errors.New("the record says so already")
	ErrGone         = errors.New("what it is about is not in the record any more")
)
