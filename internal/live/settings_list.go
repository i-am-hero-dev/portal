package live

import (
	"encoding/json"

	eventmodel "iamhero.dev/internal/event/model"
)

// The lists of the settings pages that follow what changes.
const (
	ListRunners  = "runners"
	ListBrowsers = "browsers"
	ListTokens   = "tokens" // computers too: they hold tokens
	ListWebhooks = "webhooks"
	ListVaults   = "vaults"
	ListPages    = "pages"
	ListTenants  = "tenants" // shared tenants of a person: members, invite links
)

// EventSettingsList: a list of the settings changed; Data is one of the names
// above. app.js re-fires it as body event "settings-list-<name>".
const EventSettingsList = "settings-list"

// EventTenant is the first event of every stream; Data is the id of the tenant
// the stream belongs to. app.js compares it with the tenant of the page.
const EventTenant = "tenant"

// SettingsListTopic is the same news from the waiter, which has no open
// streams (the payload names the list as "list").
const SettingsListTopic = "settings.list.changed"

func validList(name string) bool {
	switch name {
	case ListRunners, ListBrowsers, ListTokens, ListWebhooks, ListVaults, ListPages, ListTenants:
		return true
	}
	return false
}

// SettingsList tells the open pages of owner that a settings list changed.
// owner is a tenant or a person: browsers, vaults and the tenants page belong to a
// person, who may have a shared tenant open.
func (h *Hub) SettingsList(owner, list string) {
	if h == nil || owner == "" || !validList(list) {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	msg := Message{Event: EventSettingsList, Data: list}
	for tid, subs := range h.subs {
		for s := range subs {
			if tid == owner || s.person == owner {
				h.send(s, msg)
			}
		}
	}
}

// settingsMessages maps the waiter's news for the settings pages; a list nobody
// knows maps to nothing.
func settingsMessages(evt *eventmodel.Event) []Message {
	if evt.EventType == SettingsTestReadyTopic {
		return settingsTestMessages(evt)
	}
	var p struct {
		List string `json:"list"`
	}
	if err := json.Unmarshal(evt.Data, &p); err != nil || !validList(p.List) {
		return nil
	}
	return []Message{{Event: EventSettingsList, Data: p.List}}
}

// EndStreams ends the open streams of a person in a tenant they left. Their
// browser connects again, and then hears only what is still theirs.
func (h *Hub) EndStreams(tenantID, person string) {
	if h == nil || person == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs[tenantID] {
		if s.person == person {
			s.drop()
		}
	}
}
