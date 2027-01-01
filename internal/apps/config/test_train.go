package config

// TestTrainConfig switches the test train: a hand-over queues the test jobs its change needs,
// and the review waits for them. Hub and waiter read it.
type TestTrainConfig struct {
	// On is false until two known races are closed: a task may go back for the tests of a
	// commit that was just replaced, and a machine may get the job of a replaced plan.
	On bool `env:"TEST_TRAIN_ENABLED" default:"false"`
}
