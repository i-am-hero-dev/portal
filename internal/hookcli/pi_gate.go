package hookcli

import (
	"os"
	"strings"

	"iamhero.dev/internal/sessionrelay"
)

// piSessionPrefix marks events the Pi extension forwards (session id
// "pi-<id>"); Claude Code's own hook never produces it.
const piSessionPrefix = sessionrelay.PiPrefix

// piDenied says whether an event comes from a Pi session whose folder is not
// on the Pi allowlist (`iamhero pi allow`). The extension spawns this hook
// for every Pi folder, so this is the real guard that keeps cwd, prompts and
// tool arguments of unallowed folders from leaving the machine. The list is
// read on every call, so `disallow` works while Pi runs; an empty or missing
// list denies everything. Events of other sessions are never denied here.
func piDenied(payload []byte, allowFile string) bool {
	m, ok := decodeObject(payload)
	if !ok {
		return false
	}
	sid, _ := m["session_id"].(string)
	if !strings.HasPrefix(sid, piSessionPrefix) {
		return false
	}
	cwd, _ := m["cwd"].(string)
	return !sessionrelay.PiAllowed(sessionrelay.LoadPiAllow(allowFile), cwd)
}

// piDeniedForHome is piDenied with the allowlist of the current user.
func piDeniedForHome(payload []byte) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return piDenied(payload, "") // no home: no list, so Pi events stay local
	}
	return piDenied(payload, sessionrelay.PiAllowFile(home))
}
