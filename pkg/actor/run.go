package actor

import "strings"

// IsRunName tells the name of an agent run's token, or of the runner that hands
// its work over, from that of a person or of an agent a person works with.
func IsRunName(name string) bool {
	for _, prefix := range []string{"Run ", "review of ", "orchestrator of ", "runner "} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}
