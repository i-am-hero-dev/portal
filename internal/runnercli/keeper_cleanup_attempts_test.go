package runnercli

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/keeper"
)

// A retry's keeper holds the committed mark; what the first one wrote was sent before it.
func TestKeeperCleanup_TheAttemptsBeforeTheCommittedOneAreDone(t *testing.T) {
	d := newLeftDesk(t)
	later := keeperStarted.Add(time.Minute)
	d.write("2/keeper.json", fmt.Sprintf(`{"version":%d,"keeper_pid":%d,"started":%q}`, keeper.Version, deadPID, later.Format(time.RFC3339Nano)))
	d.write("2/journal.jsonl", `{"seq":1,"kind":"out","line":"y"}`+"\n")
	d.row.Spec.Committed.Keeper = fmt.Sprintf("%d-%d", deadPID, later.UnixNano())
	d.save()
	d.clean(http.StatusOK, d.run)
	d.gone()
}
