package handlers_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A machine with many keepers stays online: its hello is shortened, not refused.
func TestHello_TooManyDoctorLinesAreCut(t *testing.T) {
	for name, protocol := range map[string]int{"current runner": model.ProtocolVersion, "older runner": 0} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			token := e.pairAs(t, "alice")
			st := model.Status{Version: "1", Protocol: protocol}
			for i := range 58 {
				st.Doctor = append(st.Doctor, model.Check{Name: fmt.Sprintf("%s%d", model.KeeperLine, i), Level: model.CheckOK})
			}
			st.Doctor = append(st.Doctor, model.Check{Name: "keeper lost", Level: model.CheckWarn}, model.Check{Name: "herdr", Level: model.CheckOK})
			raw, err := json.Marshal(st)
			require.NoError(t, err)
			code, body := e.do(t, jsonReq(proto.PathHello, string(raw), token))
			require.Equal(t, http.StatusOK, code, body)

			rs, err := e.store.FindActive(ctxFor("alice"))
			require.NoError(t, err)
			stored := rs[0].Status
			require.Len(t, stored.Doctor, model.MaxDoctorLines)
			require.Equal(t, 60-model.MaxDoctorLines+map[int]int{0: 1}[protocol], stored.DoctorCut)
			names := map[string]bool{}
			for _, c := range stored.Doctor {
				names[c.Name] = true
			}
			require.True(t, names["herdr"], "a line that is no keeper stays")
			require.True(t, names["keeper lost"], "a warning stays before a keeper that is well")
		})
	}
}
