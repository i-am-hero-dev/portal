package mcpserver

import (
	"testing"

	"github.com/stretchr/testify/assert"

	eventmodel "iamhero.dev/internal/agentevent/model"
)

func TestSameSession(t *testing.T) {
	rows := []eventmodel.SessionRow{{Session: eventmodel.Session{SessionID: "s-1", MCPCallers: []string{"tok#7-100-5", "tok#7-200-6"}}}}
	for _, c := range []struct {
		a, b string
		same bool
		why  string
	}{
		{"tok#7-100-5", "tok#7-100-5", true, "one process"},
		{"tok#7-100-5", "tok#7-200-6", true, "resumed in another process, as its hook said"},
		{"tok#7-300-7", "new#7-300-7", true, "one process after a new login"},
		{"tok#7-100-5", "tok#7-100", true, "a claim from before the start mark"},
		{"tok#s-1", "tok#7-100-5", true, "a client that names itself by the session id"},
		{"tok#7-100-5", "tok#7-300-7", false, "two sessions of one computer"},
		{"tok#7-100-5", "tok#7-100-9", false, "the process id was used again"},
		{"tok", "tok#7-100-5", false, "a client that names nothing"},
	} {
		assert.Equal(t, c.same, sameSession(rows, c.a, c.b), c.why)
		assert.Equal(t, c.same, sameSession(rows, c.b, c.a), c.why)
	}
}
