package github

import (
	"context"
	"strings"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/pkg/errx"
)

// QuestionRulesPath is where a repo keeps its rules on which questions go to
// the owner.
const QuestionRulesPath = ".iamhero/questions.md"

// QuestionRules reads .iamhero/questions.md with a read-only token of the
// tenant's own installation.
type QuestionRules struct{ App *AppClient }

// Read returns the file at the head of repo's default branch, "" when there is
// none. Never another branch: an agent must not settle its own question by
// writing a rule on a feature branch.
func (r QuestionRules) Read(ctx context.Context, tenantID, repo string) (string, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return "", errx.Validation("bad repo " + repo)
	}
	token, _, err := r.App.ReadToken(ctx, ghinstall.PolicyRead(tenantID), owner, name)
	if err != nil {
		return "", err
	}
	sha, err := r.App.DefaultBranchHead(ctx, token, owner, name)
	if err != nil {
		return "", err
	}
	body, _, err := r.App.ReadFile(ctx, token, owner, name, QuestionRulesPath, sha)
	return string(body), err
}
