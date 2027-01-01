package live

import (
	"encoding/json"
	"regexp"

	eventmodel "iamhero.dev/internal/event/model"
)

// SearchReadyTopic is published by the background meaning ranking of a
// search query (the waiter) once it stored its result; the payload names
// the query's key as "key" (embedding.SemanticKey, 24 hex).
const SearchReadyTopic = "search.semantic.ready"

// EventSearchReady tells an open search that the meaning ranking of its
// query is stored; Data is the key. app.js re-fires it as body event
// "search-ready-<key>", which the results list of that query listens to.
const EventSearchReady = "search-ready"

var searchKeyRe = regexp.MustCompile(`^[0-9a-f]{24}$`)

// searchMessages maps a search-ready event to its one message; a key of any
// other shape is dropped before it can reach an event name.
func searchMessages(evt *eventmodel.Event) []Message {
	var p struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(evt.Data, &p); err != nil || !searchKeyRe.MatchString(p.Key) {
		return nil
	}
	return []Message{{Event: EventSearchReady, Data: p.Key}}
}

// SettingsTestReadyTopic wakes the page that requested a settings test.
const SettingsTestReadyTopic = "settings.test.ready"
const EventSettingsTestReady = "settings-test-ready"

func settingsTestMessages(evt *eventmodel.Event) []Message {
	var p struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(evt.Data, &p); err != nil || !searchKeyRe.MatchString(p.Key) {
		return nil
	}
	return []Message{{Event: EventSettingsTestReady, Data: p.Key}}
}
