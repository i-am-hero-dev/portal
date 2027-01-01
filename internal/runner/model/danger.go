package model

// The choice made for one start; "" = what the project's run defaults say.
const (
	DangerOn  = "on"
	DangerOff = "off"
	// DangerNever is off where nobody chose: Resume and Take over go on on
	// the bare machine, where the judge or a person answers.
	DangerNever = "never"
)

// ApprovedByDanger is the ApprovalRecord.Via of the one line that says no
// tool call of the run is asked about.
const ApprovedByDanger = "danger mode"

// DangerChoice is danger mode as picked for one start, and where from.
type DangerChoice struct {
	Value, IP, Device string
	// Overrides: the person picked off although the project has it on.
	Overrides bool
}

// SandboxAllowed reports whether a run of this kind has every tool call
// allowed because of its sandbox, not because of danger mode. The standard
// pipelines (auto@v1, review@v1, check@v1) are headless: nobody can answer a
// question, so a guarded agent could not even edit a file. Their guard is the
// sandbox behind the public-only gateway, and they never run without it.
// Danger mode is for hosted sessions, whose requests do reach a person.
func SandboxAllowed(mode, pipeline string) bool {
	return mode == ModeAuto && pipeline != SessionPipeline && pipeline != CodexPipeline
}

// DangerBlock says why a run of this kind cannot have danger mode; "" when it
// can. Only an agent run works inside the sandbox behind the public-only
// gateway; the hub and the runner both ask here.
func DangerBlock(mode, pipeline string) string {
	switch {
	case mode == ModeHandsOn:
		return "danger mode works only in a sandbox, and Open Claude runs directly on the machine"
	case mode != ModeAuto:
		return "danger mode is only for agent runs"
	case pipeline == CodexPipeline:
		return "danger mode is not supported for Codex sessions"
	}
	return ""
}
