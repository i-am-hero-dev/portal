package views

import (
	"errors"
	"strings"
	"time"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
)

// buildOffer is what the page says of one more build of the head, and whether it offers it.
// It says only what a look wrote: not that the label is on before GitHub took it.
func buildOffer(p *release.Pull, now time.Time) (note string, button bool) {
	if !canHold(p) || p.Reviewed != release.ReviewOK && len(p.Builds) == 0 {
		return "", false
	}
	check, red := p.BuildCheck()
	err := deliverymodel.CanBuild(p.Builds, now)
	if errors.Is(err, deliverymodel.ErrBuildAsked) {
		return "Build asked for: iamhero has not started it yet.", false
	}
	if b := deliverymodel.BuildInFlight(p.Builds, now); b != nil {
		if b.State == deliverymodel.BuildRunning {
			return "The build asked for by hand is running.", false
		}
		return "Build asked for: no run on GitHub yet.", false
	}
	note = lastNote(p.Builds, check, red)
	switch {
	case !red || p.Reviewed != release.ReviewOK || deliverymodel.BuiltGreen(p.Builds, check):
		return note, false
	case err != nil:
		return strings.TrimSpace(note + " Both extra builds of this commit are used. Push a new commit to build again."), false
	}
	return note, true
}

// lastNote says what came of the last one that nothing waits for any more.
func lastNote(builds []deliverymodel.HandBuild, check deliverymodel.PRCheck, red bool) string {
	if len(builds) == 0 {
		return ""
	}
	switch last := builds[len(builds)-1]; {
	case last.State == deliverymodel.BuildRefused:
		return "Not started: " + last.Why + "."
	case last.State == deliverymodel.BuildAsked:
		return "The request was dropped: no build started within 10 minutes."
	case last.State != deliverymodel.BuildEnded:
		return "No result of the build asked for by hand after 2 hours. Look at its run on GitHub."
	case last.Result == "success" && red && !check.At.Before(last.EndedAt):
		return "The build asked for by hand ended green, but a later one ended red."
	case !red && last.Result != "success" && check.At.After(last.EndedAt):
		return "" // a later run turned the head green
	default:
		return "The build asked for by hand " + ending(last.Result) + "."
	}
}

// ending is GitHub's conclusion in the words of the page.
func ending(result string) string {
	switch result {
	case "success":
		return "ended green"
	case "failure", "timed_out":
		return "ended red"
	case "cancelled":
		return "was cancelled"
	}
	return "ended without a green or red result"
}
