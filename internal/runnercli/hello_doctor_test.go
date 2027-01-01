package runnercli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestHello_FoldsAfterTheLastDoctorLine(t *testing.T) {
	var got proto.Hello
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&got))
		_, _ = w.Write([]byte(`{}`))
	}))
	defer hub.Close()
	st := &proto.Hello{Doctor: []model.Check{{Name: "herdr", Level: model.CheckOK}}}
	for i := range 50 {
		st.Doctor = append(st.Doctor, model.Check{Name: fmt.Sprintf("%s%d", model.KeeperLine, i), Level: model.CheckOK})
	}
	st.Doctor = append(st.Doctor, model.Check{Name: "run secrets", Level: model.CheckWarn}, *(&selfUpdate{staged: "v2"}).check())

	_, err := NewClient(hub.URL, "token").Hello(t.Context(), st)

	require.NoError(t, err)
	require.Len(t, got.Doctor, model.MaxDoctorLines)
	names := map[string]bool{}
	for _, c := range got.Doctor {
		names[c.Name] = true
	}
	assert.True(t, names["herdr"] && names["run secrets"] && names["self-update"], "only keeper lines give way")
	assert.Equal(t, "and 14 more, mostly keepers: 14 ok", got.Doctor[model.MaxDoctorLines-1].Detail)
	assert.Len(t, st.Doctor, 53, "the caller keeps every line")
}
