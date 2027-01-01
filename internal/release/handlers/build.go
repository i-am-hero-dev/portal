package handlers

import (
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// build asks for one more build of a pull request of the task, only of a head with an ok.
func (h *Task) build(c fiber.Ctx, t *taskmodel.Task) (*release.State, string, error) {
	number, err := strconv.Atoi(c.FormValue("number"))
	if err != nil {
		return nil, "", errx.Validation("name a pull request")
	}
	repo, sha := c.FormValue("repo"), c.FormValue("sha")
	_, err = release.AskBuild(c.Context(), h.releases, h.records, t.ID, t.ProjectID, sha, "the pull request is not open any more",
		func(p release.Pull) bool { return p.Number == number && strings.EqualFold(p.Repo, repo) })
	if err != nil {
		return nil, "", err
	}
	return nil, "The build is asked for.", nil
}
