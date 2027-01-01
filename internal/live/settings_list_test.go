package live

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func got(s *Subscription) []Message {
	var out []Message
	for {
		select {
		case m := <-s.C:
			out = append(out, m)
		default:
			return out
		}
	}
}

func TestSettingsList_ReachesTheTenantAndThePersonOnly(t *testing.T) {
	h := NewHub(0, 0, nil)
	open := func(tenantID, person string) *Subscription {
		s, err := h.SubscribeAs(tenantID, person)
		require.NoError(t, err)
		t.Cleanup(s.Close)
		return s
	}
	home, team, other := open("alice", "alice"), open("team", "alice"), open("team", "bob")

	h.SettingsList("alice", ListBrowsers) // alice has a shared tenant open in another tab
	want := []Message{{Event: EventSettingsList, Data: ListBrowsers}}
	require.Equal(t, want, got(home))
	require.Equal(t, want, got(team))
	require.Empty(t, got(other))

	h.SettingsList("team", ListRunners)
	require.Empty(t, got(home))
	require.Len(t, got(team), 1)
	require.Len(t, got(other), 1)

	h.SettingsList("alice", ListTenants)
	require.Len(t, got(home), 1)
	require.Len(t, got(team), 1)

	h.SettingsList("team", "x\nevent: evil")
	h.SettingsList("", ListRunners)
	require.Empty(t, got(team))
	(*Hub)(nil).SettingsList("team", ListRunners) // no live hub: nothing to do
}

func TestMapEvent_SettingsListOfTheWaiter(t *testing.T) {
	e := evt(t, SettingsListTopic, map[string]string{"list": ListWebhooks})
	require.Equal(t, []Message{{Event: EventSettingsList, Data: ListWebhooks}}, MapEvent(e))
	require.Empty(t, MapEvent(evt(t, SettingsListTopic, map[string]string{"list": "x\nevent: evil"})))
}

func TestEndStreams_OfThePersonInTheTenantOnly(t *testing.T) {
	h := NewHub(0, 0, nil)
	open := func(tenantID, person string) *Subscription {
		s, err := h.SubscribeAs(tenantID, person)
		require.NoError(t, err)
		t.Cleanup(s.Close)
		return s
	}
	ended := func(s *Subscription) bool {
		select {
		case <-s.Done():
			return true
		default:
			return false
		}
	}
	home, left, other := open("bob", "bob"), open("team", "bob"), open("team", "alice")
	h.EndStreams("team", "bob")
	h.EndStreams("team", "bob")
	require.True(t, ended(left))
	require.False(t, ended(home))
	require.False(t, ended(other))
}
