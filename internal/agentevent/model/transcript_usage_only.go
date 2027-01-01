package model

import (
	"time"

	"iamhero.dev/pkg/errx"
)

// usageOnlyTranscript is the record of a session whose conversation is not
// sent: its tokens, and the times they span. Readers of turns treat it as a
// session without a transcript (see HasTurns).
func usageOnlyTranscript(in *TranscriptInput, machine string, now time.Time) (*Transcript, error) {
	if in.Usage == nil {
		return nil, errx.Validation("a usage-only upload has no usage")
	}
	usage, cut := CleanUsage(*in.Usage)
	if len(usage) == 0 {
		return nil, errx.Validation("a usage-only upload has no usable usage entry")
	}
	first, last := usage[0].At, usage[len(usage)-1].At
	t := &Transcript{
		SessionID: in.SessionID, Machine: Truncate(machine, MaxMachineLen),
		Cwd: Truncate(in.Cwd, maxFieldLen), GitRemote: Truncate(Redact(in.GitRemote), maxFieldLen),
		GitBranch: Truncate(in.GitBranch, maxFieldLen),
		StartedAt: first, LastAt: last, UpdatedAt: now,
		Usage: usage, UsageKnown: true, UsageThrough: &last,
	}
	if usageCut(in.UsageDropped, len(*in.Usage), cut) {
		t.UsageFrom = &first
	}
	return t, nil
}

// HasTurns is false for a record that holds only token usage: there is no
// conversation to list or read.
func (t *Transcript) HasTurns() bool { return len(t.TurnTimes) > 0 }
