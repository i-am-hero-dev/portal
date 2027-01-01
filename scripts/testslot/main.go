// Command testslot runs a command when it is its turn: at most a quarter of the
// cores as many at once, in all checkouts that share one GOCACHE. The Makefile puts it
// in front of `go test`, which by itself uses every core: a machine where many sessions
// test at once becomes unusable.
//
//	go build -o bin/testslot ./scripts/testslot && bin/testslot go test ./...
//
// The command also gets GOMAXPROCS, a quarter of the cores, so that one package does not
// run as many tests at once as there are cores. Without make, for one integration test:
//
//	bin/testslot go test -tags=integration -run TestName ./internal/task/storage
//
// TEST_SLOTS=n sets another number. In CI (CI is set) the command runs at once: the
// runners have limits of their own. Not with `go run`: a waiting one asks whether its
// parent is still there, and that would be `go run`.
//
// A turn is a file lock that the command and all it starts have too. So it ends with this
// process when the command ended by itself, also when a test left something running. When
// a signal ended this process or the command, it lasts until the last of them is gone.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// held is set for the command: one that calls make again has its turn already, and
// would else wait for itself.
const held = "TEST_SLOT_HELD"

// poll is how often a waiting one looks for a free turn, sayAgain how often it says
// that it still waits.
const (
	poll     = time.Second
	sayAgain = time.Minute
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: testslot <command...>")
		os.Exit(2)
	}
	err := run(os.Args[1:])
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() > 0:
		os.Exit(exit.ExitCode())
	case err != nil:
		fmt.Fprintln(os.Stderr, "testslot:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if os.Getenv("CI") != "" || os.Getenv(held) != "" {
		_, err := start(args, os.Environ(), nil)
		return err
	}
	slots, err := number(os.Getenv("TEST_SLOTS"), runtime.NumCPU())
	if err != nil {
		return err
	}
	settings, err := exec.CommandContext(context.Background(), "go", "env", "GOCACHE", "GOFLAGS").Output()
	if err != nil {
		return fmt.Errorf("find the build cache: %w", err)
	}
	cache, flags, _ := strings.Cut(string(settings), "\n")
	parent := os.Getppid()
	lock, err := take(filepath.Join(strings.TrimSpace(cache), "test-slots"), slots, os.Stderr, poll, func() bool { return os.Getppid() == parent })
	if err != nil {
		return err
	}
	byItself, err := start(args, environment(os.Environ(), strings.TrimSpace(flags), runtime.NumCPU()), lock)
	if byItself {
		if unlockErr := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); unlockErr != nil { //nolint:gosec // a file descriptor fits an int
			// Said here: of a failed run only its exit code is passed on.
			say(os.Stderr, "testslot: the turn did not end: %v\n", unlockErr)
		}
	}
	return err
}

// number is how many may run at once: what is set, else a quarter of the cores.
func number(set string, cores int) (int, error) {
	if set == "" {
		return max(cores/4, 1), nil
	}
	n, err := strconv.Atoi(set)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("TEST_SLOTS is %q, it must be a number from 1", set)
	}
	return n, nil
}

// environment is env for a command that has its turn: it builds and tests a quarter
// as many packages at once as there are cores. All that have a turn together then stay
// below the cores, for one package can use several. A -p of the
// command or of GOFLAGS stays. flags is what go env says: also what go env -w stored.
//
// -p counts packages only. Inside one, Go runs GOMAXPROCS parallel tests at once, all
// cores without it. A package can still set a number of its own. It is not
// -parallel in GOFLAGS: that is part of the key of the test cache, and would not hold for
// compile, link and the Go programs that tests start. A GOMAXPROCS of the caller stays.
func environment(env []string, flags string, cores int) []string {
	quarter := strconv.Itoa(max(cores/4, 1))
	if !setsP(flags) {
		flags = strings.TrimSpace(flags + " -p=" + quarter)
	}
	env = append(slices.Clone(env), held+"=1", "GOFLAGS="+flags)
	if !setsThreads(env) {
		env = append(env, threads+"="+quarter)
	}
	return env
}

// threads is the limit of what one Go program does at once.
const threads = "GOMAXPROCS"

// setsThreads reports whether the environment has the limit. The last one counts, and an
// empty one is none, as for Go.
func setsThreads(env []string) bool {
	set := false
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, threads+"="); ok {
			set = v != ""
		}
	}
	return set
}

// setsP reports whether GOFLAGS has a -p. It is read as Go reads it: words with white
// space between them, a word may be in quotes, and a flag may have two dashes.
func setsP(flags string) bool {
	const space = " \t\r\n"
	for flags = strings.TrimLeft(flags, space); flags != ""; flags = strings.TrimLeft(flags, space) {
		end, word := space, flags
		if flags[0] == '"' || flags[0] == '\'' {
			end, word = flags[:1], flags[1:]
		}
		flags = "" // when nothing ends the word, it is the last one
		if i := strings.IndexAny(word, end); i >= 0 {
			word, flags = word[:i], word[i+1:]
		}
		if strings.HasPrefix(word, "-p=") || strings.HasPrefix(word, "--p=") {
			return true
		}
	}
	return false
}

// errGone: nobody waits for the result any more.
var errGone = errors.New("the caller is gone, nothing was started")

// take waits for one of n turns and returns its lock. A waiting one says so on out.
// It gives up when wanted says no.
func take(dir string, n int, out io.Writer, every time.Duration, wanted func() bool) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("the turns of the tests: %w", err)
	}
	for waited := time.Duration(0); ; waited += every {
		if !wanted() {
			return nil, errGone
		}
		for i := range n {
			f, err := os.OpenFile(filepath.Join(dir, strconv.Itoa(i)), os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // our own folder
			if err != nil {
				return nil, fmt.Errorf("the turns of the tests: %w", err)
			}
			err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) //nolint:gosec // a file descriptor fits an int
			if err == nil {
				if waited > 0 {
					say(out, "testslot: my turn after about %v\n", waited)
				}
				return f, nil
			}
			if errors.Is(err, syscall.EWOULDBLOCK) {
				err = nil
			}
			if err = errors.Join(err, f.Close()); err != nil {
				return nil, fmt.Errorf("the turns of the tests: %w", err)
			}
		}
		if waited%sayAgain == 0 {
			say(out, "testslot: %d test runs are on this machine already, waiting for a turn (%v so far)\n", n, waited)
		}
		time.Sleep(every)
	}
}

// say writes a line for the person who waits. When that cannot be written the tests run
// all the same, and there is no other place to report it.
func say(out io.Writer, format string, args ...any) {
	fmt.Fprintf(out, format, args...) //nolint:errcheck // see above
}

// start runs the command, with the lock as one more open file, and hands a request to end
// on to it. An interrupt of the terminal reaches it without that. byItself says that it
// ended without such a request and that no signal killed it.
func start(args, env []string, lock *os.File) (byItself bool, err error) {
	cmd := exec.CommandContext(context.Background(), args[0], args[1:]...) //nolint:gosec // what the Makefile says
	cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.Env = os.Stdin, os.Stdout, os.Stderr, env
	if lock != nil {
		cmd.ExtraFiles = []*os.File{lock}
	}
	ends := make(chan os.Signal, 1)
	signal.Notify(ends, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	defer signal.Stop(ends)
	if err := cmd.Start(); err != nil {
		return true, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	asked := false
	for {
		select {
		case err := <-done:
			// Killed: ExitCode is -1. A request may have come at the same moment.
			return !asked && len(ends) == 0 && cmd.ProcessState.ExitCode() >= 0, err
		case s := <-ends:
			asked = true
			if s == syscall.SIGINT {
				continue
			}
			if err := cmd.Process.Signal(s); err != nil && !errors.Is(err, os.ErrProcessDone) {
				say(os.Stderr, "testslot: %v did not reach the command, it goes on: %v\n", s, err)
			}
		}
	}
}
