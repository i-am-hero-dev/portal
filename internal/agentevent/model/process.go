package model

import (
	"regexp"
	"slices"
	"strings"
)

// Process is where the claude process of a session runs, as its hook last said.
type Process struct {
	PID int `bson:"pid"`
	// TTY is its terminal device, "" when it has none.
	TTY string `bson:"tty,omitempty"`
	// App is the terminal program it was started in, e.g. "ghostty".
	App string `bson:"app,omitempty"`
	// Parent is the program that started it, "" when it is gone or not known.
	Parent string `bson:"parent,omitempty"`
	// Herdr is the number of its Herdr terminal ("t7"), "" outside Herdr.
	Herdr string `bson:"herdr,omitempty"`
}

var shells = []string{"sh", "bash", "zsh", "fish", "dash", "ksh", "tcsh", "csh", "nu", "pwsh", "login"}

// StartedBy is the program that started the session when it is not a shell: a
// person's tab has one, so such a session probably has no tab. "" otherwise.
func (p *Process) StartedBy() string {
	if p == nil || slices.Contains(shells, p.Parent) {
		return ""
	}
	return p.Parent
}

// herdrID: the pages put it into a command that a person copies.
var herdrID = regexp.MustCompile(`^[A-Za-z0-9]{1,16}$`)

const (
	maxProcessField = 64
	maxPID          = 1 << 31
)

// parseProcess reads "_iamhero.process". Nil without a usable pid.
func parseProcess(v any) *Process {
	m, _ := v.(map[string]any)
	pid, _ := m["pid"].(float64)
	if pid < 1 || pid >= maxPID {
		return nil
	}
	field := func(k string) string { return strings.TrimSpace(CleanSessionName(str(m[k], maxProcessField))) }
	p := &Process{PID: int(pid), TTY: field("tty"), App: field("app"), Parent: field("parent"), Herdr: field("herdr")}
	if !herdrID.MatchString(p.Herdr) {
		p.Herdr = ""
	}
	return p
}
