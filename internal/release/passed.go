package release

import (
	"strings"

	"iamhero.dev/internal/release/model"
)

// PassedOver says why a commit with green checks is not the candidate although
// it is older than the first commit that holds the rest: it has a commit whose
// ok was given at a later one.
type PassedOver struct {
	Commit *model.Commit
	// By is the oldest commit in it that keeps it back; its Tasks are only those
	// whose ok came later.
	By *Block
	// AcceptedAt is the later commit where the last ok that By.Commit needed was
	// given. It may be on a side branch, so it need not be one that can ship.
	AcceptedAt *model.Commit
	// Detail says it in one sentence.
	Detail string
}

// passedOver explains the commit at j that by keeps back, nil when no later
// commit accepts by.Commit.
func (r *reviews) passedOver(j int, by *Block) *PassedOver {
	i := r.find(by.Commit.SHA)
	for k := j + 1; k < len(r.line.Commits); k++ {
		if r.block(i, k) != nil {
			continue
		}
		c, at := &r.line.Commits[j], &r.line.Commits[k]
		has := "it has " + by.Commit.ShortSHA()
		if i == j {
			has = "it is a commit"
		}
		var late []string
		for _, key := range by.Tasks {
			if r.blockOf([]string{key}, i, j) != nil {
				late = append(late, key)
			}
		}
		by.Tasks = late
		ok := "the ok"
		if len(late) > 1 {
			ok = "the last ok it needed"
		}
		return &PassedOver{Commit: c, By: by, AcceptedAt: at, Detail: "the checks are green, but " + has + " of " + strings.Join(late, ", ") + ", and " + ok + " was given at the later " + at.ShortSHA() + ". It needs no approval of its own"}
	}
	return nil
}
