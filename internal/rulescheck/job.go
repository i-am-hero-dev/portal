// Package rulescheck keeps the code-rules check jobs: one per pull request head and base.
// A machine of the owner that holds the repo takes one, checks the merged tree and
// answers. The hub only stores the answer: it writes nothing on a task.
package rulescheck

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
)

const (
	// Silence is how long a machine may say nothing before its try counts as failed.
	Silence = proto.TestSilence
	// MaxTries is how many failed tries end a job with an error.
	MaxTries = 3
	// Kept is how long an ended job is stored.
	Kept = 30 * 24 * time.Hour

	maxReason = 300
)

// Errors of the domain.
var (
	ErrNoJob = errx.NotFound("no code-rules check job")
	// ErrNotYours: the job ended, or it was given to a machine again since.
	ErrNotYours = errx.NotFound("this code-rules check job is not yours any more")
)

// Job is one check. TenantID, OwnerID, Repo, Number, Head and Base tell it apart.
type Job struct {
	ID       bson.ObjectID `bson:"_id,omitempty"`
	TenantID string        `bson:"tenantID"`
	OwnerID  string        `bson:"ownerID"` // whose machines may do it
	Repo     string        `bson:"repo"`    // owner/name, lower case
	Number   int           `bson:"number"`  // of the pull request
	Head     string        `bson:"head"`
	Base     string        `bson:"base"`

	State    string         `bson:"state"` // see proto.RulesWaiting and the ones after it
	RunnerID *bson.ObjectID `bson:"runnerID,omitempty"`
	// Lease is the number of the grant: a late report of an earlier one is refused, also from the
	// same machine. Only a grant that no machine was told of gives its number back.
	Lease int64 `bson:"lease"`
	// Tries counts the grants that started or may have; one given back unstarted is not one.
	Tries    int    `bson:"tries"`
	Findings string `bson:"findings,omitempty"`
	Reason   string `bson:"reason,omitempty"`
	// Answered is the newest outcome a machine reported, so that the same one sent again
	// is taken without changing anything.
	Answered *Answer `bson:"answered,omitempty"`

	CreatedAt time.Time  `bson:"createdAt"`
	BeatAt    *time.Time `bson:"beatAt,omitempty"`
	EndedAt   *time.Time `bson:"endedAt,omitempty"`
}

// Answer is one outcome as it was reported.
type Answer struct {
	RunnerID bson.ObjectID `bson:"runnerID"`
	Lease    int64         `bson:"lease"`
	State    string        `bson:"state"`
	Findings string        `bson:"findings"`
	Reason   string        `bson:"reason"`
}

var repoRe = regexp.MustCompile(`^[a-z0-9_.-]+/[a-z0-9_.-]+$`)

func (j *Job) validate() error {
	switch {
	case !repoRe.MatchString(j.Repo):
		return errx.Validation("a code-rules check needs a repo as owner/name")
	case j.Number < 1:
		return errx.Validation("a code-rules check needs the number of a pull request")
	case !gitsha.Full(j.Head) || !gitsha.Full(j.Base):
		return errx.Validation("a code-rules check needs the full commit hashes of the head and the base")
	case j.OwnerID == "":
		return errx.Validation("a code-rules check needs an owner")
	}
	return nil
}

// checked is the report as it is stored: an error keeps the start of its reason.
func checked(r *proto.RulesReport) (*proto.RulesReport, error) {
	out := *r
	switch r.State {
	case proto.RulesRunning, proto.RulesWaiting, proto.RulesClean, proto.RulesSkipped, proto.RulesError:
		if r.Findings != "" {
			return nil, errx.Validation("only the outcome findings has findings")
		}
	case proto.RulesFindings:
		lines := strings.Count(strings.TrimSuffix(r.Findings, "\n"), "\n") + 1
		if strings.TrimSpace(r.Findings) == "" || lines > proto.MaxRulesLines || utf8.RuneCountInString(r.Findings) > proto.MaxRulesRunes {
			return nil, errx.Validation("findings are 1 to 20 lines of at most 4000 characters")
		}
	default:
		return nil, errx.Validation("unknown state of a code-rules check")
	}
	switch {
	case r.State != proto.RulesError:
		out.Reason = ""
	case strings.TrimSpace(r.Reason) == "":
		return nil, errx.Validation("an error needs a reason")
	default:
		if runes := []rune(strings.ToValidUTF8(r.Reason, "?")); len(runes) > maxReason {
			out.Reason = string(runes[:maxReason])
		}
	}
	return &out, nil
}
