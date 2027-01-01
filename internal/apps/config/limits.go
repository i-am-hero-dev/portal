package config

import "fmt"

// LimitsConfig are the hub's requests a minute of one runner token. The beats (hello and
// run reports) are counted apart, so a runner over its budget is not taken as gone.
type LimitsConfig struct {
	RunnerAPIToken  int `env:"RUNNER_API_TOKEN_LIMIT" default:"3600"`
	RunnerBeatToken int `env:"RUNNER_BEAT_TOKEN_LIMIT" default:"1200"`
}

func (c LimitsConfig) validate() error {
	if c.RunnerAPIToken < 1 || c.RunnerBeatToken < 1 {
		return fmt.Errorf("RUNNER_API_TOKEN_LIMIT and RUNNER_BEAT_TOKEN_LIMIT must be above 0, got %d and %d", c.RunnerAPIToken, c.RunnerBeatToken)
	}
	return nil
}
