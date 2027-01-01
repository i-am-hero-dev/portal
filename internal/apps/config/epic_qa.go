package config

// EpicQAConfig switches the automatic start of QA rounds: a finished epic is walked by a
// model that built none of it. Hub and waiter read it.
type EpicQAConfig struct {
	// On is false until the findings of a round are filed as tasks and hold the epic open.
	On bool `env:"EPIC_QA_ENABLED" default:"false"`
}
