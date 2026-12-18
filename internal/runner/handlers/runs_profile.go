package handlers

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner/model"
)

// splitLogin parses the login picker's value "<runner id>:<profile name>"
// ("" = no pick). The profile name is plain text, never trusted: the service
// checks its shape and the runner checks it against its own profiles.
func splitLogin(v string) (runnerID, name string, err error) {
	if v == "" {
		return "", "", nil
	}
	runnerID, name, ok := strings.Cut(v, ":")
	if !ok || runnerID == "" || name == "" {
		return "", "", errors.New("not started: that login is not one of the picker's")
	}
	return runnerID, name, nil
}

// pickedMachineAndLogin reads the machine and the login of a start. A login
// belongs to a machine: with no machine chosen the login's machine is the
// one; a different machine chosen is refused with the reason.
func pickedMachineAndLogin(c fiber.Ctx) (runner, profile string, err error) {
	runner = c.FormValue("runner")
	loginRunner, profile, err := splitLogin(c.FormValue("profile"))
	if err != nil {
		return "", "", err
	}
	switch {
	case profile == "":
	case runner == "":
		runner = loginRunner
	case runner != loginRunner:
		return "", "", errors.New("not started: that login belongs to another machine than the one chosen")
	}
	return runner, profile, nil
}

// takeOverLogin is the login picked for a take-over: the machine it belongs
// to and its name. The service refuses a login of a machine other than the
// agent run's.
func takeOverLogin(c fiber.Ctx) (runner, name string, err error) {
	return splitLogin(c.FormValue("profile"))
}

// checkLogin checks the Claude login chosen on the run line ("" = the
// machine's default) against what the machine last reported, so a login it
// does not have, or whose folder is gone, is refused with the reason before
// anything is queued. The runner checks again when the run starts (the
// folder may have gone since its last hello).
func checkLogin(rn *model.Runner, profile string) error {
	if err := rn.CheckProfile(profile); err != nil {
		return errors.New("not started: " + err.Error())
	}
	return nil
}
