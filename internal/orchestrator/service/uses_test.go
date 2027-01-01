package service

import (
	"fmt"
	"strings"
	"testing"

	runnermodel "iamhero.dev/internal/runner/model"
)

// A page of calls that each write a whole page of text.
func BenchmarkUsesOf(b *testing.B) {
	events := make([]runnermodel.SessionEvent, 0, 600)
	for i := range 300 {
		events = append(events,
			runnermodel.SessionEvent{Kind: "tool_use", Payload: fmt.Sprintf(`{"tool":{"id":"%d","name":"mcp__iamhero__wal_append","input":{"body":%q}}}`, i, strings.Repeat("a token of text ", 256))},
			runnermodel.SessionEvent{Kind: "tool_result", Payload: fmt.Sprintf(`{"tool":{"id":"%d","output":"{}"}}`, i)})
	}
	for b.Loop() {
		usesOf(events, 0, 150)
	}
}
