// Package model — planning_context.go defines the PlanningContext model
// that aggregates knowledge graph data for the LLM planning analysis.
// Context is gathered in parallel from multiple KG layers and passed
// as input to the AnalyzeWithLLM activity.
package model

// PlanningContext aggregates all project knowledge needed for LLM-based
// subtask generation. Each field is populated by a separate parallel query;
// partial context is acceptable (KG queries may fail gracefully).
type PlanningContext struct {
	Task          TaskSummary        `json:"task"`
	CodeSymbols   []CodeSymbolRef    `json:"codeSymbols,omitempty"`
	ExistingTasks []TaskSummary      `json:"existingTasks,omitempty"`
	ProjectMeta   ProjectMetaSummary `json:"projectMeta"`
}

// TaskSummary is a lightweight projection of a task for planning context.
// Used for both the target task being planned and sibling tasks.
type TaskSummary struct {
	ID          string `json:"id"`
	Key         string `json:"key"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Status      string `json:"status"`
	Priority    string `json:"priority"`
}

// CodeSymbolRef represents a code symbol from the knowledge graph's code layer.
// File paths and symbol types are used by the LLM to assign file ownership
// to generated subtasks.
type CodeSymbolRef struct {
	FilePath       string   `json:"filePath"`
	SymbolName     string   `json:"symbolName"`
	SymbolType     string   `json:"symbolType"` // function, class, method, interface
	Language       string   `json:"language"`
	RelatedSymbols []string `json:"relatedSymbols,omitempty"`
}

// ProjectMetaSummary provides high-level project information for LLM context.
// Helps the LLM understand project structure and technology stack.
type ProjectMetaSummary struct {
	Languages     []string `json:"languages,omitempty"`
	Name          string   `json:"name"`
	Description   string   `json:"description,omitempty"`
	SymbolCount   int      `json:"symbolCount"`
	RecentChanges []string `json:"recentChanges,omitempty"`
}
