// Package temporal provides Temporal-specific constants for the agent domain.
package temporal

// TaskQueueAgent is the Temporal task queue for all agent workflows.
// Uses the same "iamhero" queue as KG workflows — a single worker binary
// (cmd/waiter) processes all Go workflows to simplify deployment.
const TaskQueueAgent = "iamhero"
