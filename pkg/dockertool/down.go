package dockertool

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ory/dockertest/v3"
	"github.com/ory/dockertest/v3/docker"
)

// ErrDockerDown says that a container did not start because Docker itself
// does not answer.
var ErrDockerDown = errors.New("DOCKER IS DOWN, the code under test is not the cause; start Docker (on a Mac: docker desktop restart)")

// Docker has pingTries times pingWait to answer: a busy one may be slow, a
// hung one takes the connection and never says a word.
const pingTries = 2

var pingWait = 10 * time.Second

// Answers returns ErrDockerDown when Docker does not answer. Ask before a
// call that has no time limit of its own.
func Answers(pool *dockertest.Pool) error {
	var err error
	for range pingTries {
		ctx, cancel := context.WithTimeout(context.Background(), pingWait)
		err = pool.Client.PingWithContext(ctx)
		cancel()
		if err == nil {
			return nil
		}
	}
	return fmt.Errorf("%w: %w", ErrDockerDown, err)
}

// Explain is for an error from starting or reaching a container. When Docker
// dies during a run, hundreds of tests fail with an error like "EOF" that
// reads as their own; Explain asks Docker and, when it does not answer, puts
// ErrDockerDown first. Any other error is returned as it is.
func Explain(pool *dockertest.Pool, err error) error {
	var answered *docker.Error
	if err == nil || errors.Is(err, ErrDockerDown) || errors.As(err, &answered) {
		return err
	}
	if down := Answers(pool); down != nil {
		return fmt.Errorf("%w: %w", down, err)
	}
	return err
}
