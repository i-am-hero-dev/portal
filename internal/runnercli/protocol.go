package runnercli

import (
	"fmt"

	"iamhero.dev/internal/runner/model"
)

// ProtocolCheck compares the protocol version of this runner with the one
// the hub reported in its hello reply (0 = an older hub that does not say).
// A runner older than the hub warns; a newer one or an older hub is only
// noted. Never a failure: the two sides stay compatible across versions
// (HERO-222).
func ProtocolCheck(runner, hub int) model.Check {
	switch {
	case hub == 0:
		return model.Check{Name: "protocol", Level: model.CheckOK, Detail: fmt.Sprintf("runner speaks protocol %d (the hub does not report its own)", runner)}
	case runner < hub:
		return model.Check{
			Name: "protocol", Level: model.CheckWarn,
			Detail: fmt.Sprintf("this runner speaks protocol %d, the hub expects %d", runner, hub),
			Fix:    "update the runner: build it, then iamhero runner install",
		}
	case runner > hub:
		return model.Check{Name: "protocol", Level: model.CheckOK, Detail: fmt.Sprintf("runner protocol %d is newer than the hub's %d", runner, hub)}
	}
	return model.Check{Name: "protocol", Level: model.CheckOK, Detail: fmt.Sprintf("runner and hub speak protocol %d", runner)}
}
