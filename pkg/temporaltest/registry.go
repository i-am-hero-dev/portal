package temporaltest

import (
	"runtime"
	"strconv"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// Registry stands in for a worker in the Register functions of the domains.
// It takes their workflows under the names they have in production. Of their
// activities it keeps only the names: a replay runs none, and a recording
// answers them itself.
type Registry struct {
	worker.Worker // nil: Register functions use nothing else of a worker

	// Names are the registered workflows, Sites the "file:line" of each
	// registration, Activities the names of the activities.
	Names, Sites, Activities []string

	to interface {
		RegisterWorkflowWithOptions(w any, options workflow.RegisterOptions)
	}
}

// RegisterWorkflowWithOptions takes one workflow.
func (r *Registry) RegisterWorkflowWithOptions(w any, options workflow.RegisterOptions) {
	if _, file, line, ok := runtime.Caller(1); ok {
		r.Sites = append(r.Sites, file+":"+strconv.Itoa(line))
	}
	r.Names = append(r.Names, options.Name)
	r.to.RegisterWorkflowWithOptions(w, options)
}

// RegisterActivityWithOptions keeps the name of the activity.
func (r *Registry) RegisterActivityWithOptions(_ any, options activity.RegisterOptions) {
	r.Activities = append(r.Activities, options.Name)
}

// Registered tells what register registers, nothing runs.
func Registered(register func(worker.Worker)) *Registry {
	r := &Registry{to: worker.NewWorkflowReplayer()}
	register(r)
	return r
}
