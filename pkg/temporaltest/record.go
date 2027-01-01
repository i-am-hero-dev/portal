package temporaltest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	historypb "go.temporal.io/api/history/v1"
	"go.temporal.io/api/temporalproto"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/interceptor"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
)

// recorder is the identity in the histories in place of a process and its host.
const recorder = "history-recorder"

const recordQueue = "iamhero"

// Case is one recorded run of a workflow. All its data is invented.
type Case struct {
	Workflow string // the registered name
	Name     string // what happens in the run, the name of the file
	Input    string // the argument as JSON, "" when it takes none

	// Answers are the results of the activities by name, one per call; an
	// activity that has none left returns nothing.
	Answers map[string][]Answer
	// Steps happen one after another, each when the workflow waits.
	Steps []Step
	// Before names the changes of workflow.GetVersion that the run is older
	// than: it takes the old branches, as before those changes.
	Before []string
}

// Answer is what one call of an activity gives.
type Answer struct {
	JSON   string
	Fails  string // the message of a final error
	Type   string // of that error, when the workflow asks for it
	Signal *Step  // comes while the activity runs
}

// Step is a signal, or time that passes.
type Step struct {
	Signal string
	Value  string // of the signal, as JSON
	Wait   time.Duration
}

// File is where the history of the case is kept in dir. No folder per workflow:
// git ignores one that is named like a test binary, "push.test".
func (c *Case) File(dir string) string {
	return filepath.Join(dir, c.Workflow+"--"+c.Name+".json")
}

type recording struct {
	client client.Client
	mu     sync.Mutex
	cases  map[string]*Case // by workflow id
	calls  map[string]int   // by workflow id and activity
}

// Record runs the cases that have no file in dir yet on the Temporal server
// at host and stores their histories. A stored history is never written again:
// it shows what an older version did. queues are the task queues besides the
// main one that the workflows send activities to.
func Record(ctx context.Context, host, dir string, register func(worker.Worker), cases []Case, queues ...string) error {
	// Without the cache the server never sees the queue named after this host.
	worker.SetStickyWorkflowCacheSize(0)
	c, err := client.Dial(client.Options{HostPort: host, Identity: recorder, Logger: quiet{}})
	if err != nil {
		return fmt.Errorf("connect to Temporal at %s: %w", host, err)
	}
	defer c.Close()
	r := &recording{client: c, cases: map[string]*Case{}, calls: map[string]int{}}
	for _, queue := range append([]string{recordQueue}, queues...) {
		w := worker.New(c, queue, worker.Options{Identity: recorder, Interceptors: []interceptor.WorkerInterceptor{&older{r: r}}})
		if queue == recordQueue {
			register(&Registry{to: w})
		}
		w.RegisterDynamicActivity(r.answer, activity.DynamicRegisterOptions{})
		if err = w.Start(); err != nil {
			return fmt.Errorf("start a worker for %s: %w", queue, err)
		}
		defer w.Stop()
	}
	errs := make([]error, len(cases))
	var wg sync.WaitGroup
	for i := range cases {
		if _, err = os.Stat(cases[i].File(dir)); err == nil {
			continue
		}
		wg.Go(func() {
			if rerr := r.record(ctx, dir, &cases[i]); rerr != nil {
				errs[i] = fmt.Errorf("record %s/%s: %w", cases[i].Workflow, cases[i].Name, rerr)
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

func (r *recording) record(ctx context.Context, dir string, c *Case) error {
	id := c.Workflow + "-" + c.Name
	r.mu.Lock()
	r.cases[id] = c
	r.mu.Unlock()
	var args []any
	if c.Input != "" {
		args = append(args, json.RawMessage(c.Input))
	}
	if _, err := r.client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: recordQueue}, c.Workflow, args...); err != nil {
		return fmt.Errorf("start: %w", err)
	}
	for _, s := range c.Steps {
		if err := r.untilItWaits(ctx, id); err != nil {
			return err
		}
		if err := r.step(ctx, id, &s); err != nil {
			return err
		}
	}
	if err := r.untilItWaits(ctx, id); err != nil {
		return err
	}
	// An answer nobody asked for: the run went another way than its case says,
	// for example because a deadline passed on a slow machine.
	r.mu.Lock()
	defer r.mu.Unlock()
	for name, answers := range c.Answers {
		if asked := r.calls[id+"/"+name]; asked < len(answers) {
			return fmt.Errorf("%s was asked %d times and has %d answers", name, asked, len(answers))
		}
	}
	history := &historypb.History{}
	for events := r.client.GetWorkflowHistory(ctx, id, "", false, 0); events.HasNext(); {
		e, err := events.Next()
		if err != nil {
			return fmt.Errorf("read the history: %w", err)
		}
		history.Events = append(history.Events, e)
	}
	data, err := temporalproto.CustomJSONMarshalOptions{Indent: " "}.Marshal(history)
	if err != nil {
		return fmt.Errorf("write the history as JSON: %w", err)
	}
	file := c.File(dir)
	if err = os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return fmt.Errorf("make the folder: %w", err)
	}
	return os.WriteFile(file, append(data, '\n'), 0o644) //nolint:gosec // a file of the repo
}

func (r *recording) step(ctx context.Context, id string, s *Step) error {
	if s.Signal == "" {
		select {
		case <-time.After(s.Wait):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	var value any
	if s.Value != "" {
		value = json.RawMessage(s.Value)
	}
	if err := r.client.SignalWorkflow(ctx, id, "", s.Signal, value); err != nil {
		return fmt.Errorf("signal %s: %w", s.Signal, err)
	}
	return nil
}

// untilItWaits returns when the workflow and its children have nothing to do:
// they ended, or it waits for a signal or a timer.
func (r *recording) untilItWaits(ctx context.Context, id string) error {
	for {
		look, err := r.client.DescribeWorkflow(ctx, id, "")
		if err != nil {
			return fmt.Errorf("look at the workflow: %w", err)
		}
		d := look.RawResponse
		if d.GetWorkflowExecutionInfo().GetStatus() != enumspb.WORKFLOW_EXECUTION_STATUS_RUNNING ||
			d.GetPendingWorkflowTask() == nil && len(d.GetPendingActivities()) == 0 && len(d.GetPendingChildren()) == 0 {
			return nil
		}
		if a := d.GetPendingWorkflowTask().GetAttempt(); a > 3 {
			return fmt.Errorf("the workflow does not get through a turn, %d tries", a)
		}
		if err = r.step(ctx, id, &Step{Wait: 100 * time.Millisecond}); err != nil {
			return err
		}
	}
}

// answer stands for every activity.
func (r *recording) answer(ctx context.Context, _ converter.EncodedValues) (any, error) {
	info := activity.GetInfo(ctx)
	id := info.WorkflowExecution.ID
	r.mu.Lock()
	c, n := r.cases[id], r.calls[id+"/"+info.ActivityType.Name]
	r.calls[id+"/"+info.ActivityType.Name]++
	r.mu.Unlock()
	if c == nil || n >= len(c.Answers[info.ActivityType.Name]) {
		return nil, nil //nolint:nilnil // an activity without a result
	}
	a := c.Answers[info.ActivityType.Name][n]
	if a.Signal != nil {
		if err := r.step(ctx, id, a.Signal); err != nil {
			return nil, err
		}
	}
	if a.Fails != "" {
		return nil, temporal.NewNonRetryableApplicationError(a.Fails, cmp.Or(a.Type, "Invented"), nil)
	}
	if a.JSON == "" {
		return nil, nil //nolint:nilnil // as above
	}
	return json.RawMessage(a.JSON), nil
}
