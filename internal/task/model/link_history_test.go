package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestDiffLinks(t *testing.T) {
	at := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	a := Link{Title: "Standup", URL: "https://a.example/x"}
	b := Link{URL: "https://github.com/o/r/pull/1"}
	aRetitled := Link{Title: "Standup (renamed)", URL: "https://a.example/x"}

	tests := []struct {
		name      string
		old, next []Link
		want      []LinkChange
	}{
		{"add titled", nil, []Link{a}, []LinkChange{{Label: "Standup", By: "you", At: at}}},
		{"add untitled uses host", []Link{a}, []Link{a, b}, []LinkChange{{Label: "github.com", By: "you", At: at}}},
		{"remove", []Link{a, b}, []Link{b}, []LinkChange{{Label: "Standup", Removed: true, By: "you", At: at}}},
		{"clear", []Link{a}, nil, []LinkChange{{Label: "Standup", Removed: true, By: "you", At: at}}},
		{"replace logs removal then addition", []Link{a}, []Link{b}, []LinkChange{
			{Label: "Standup", Removed: true, By: "you", At: at},
			{Label: "github.com", By: "you", At: at},
		}},
		{"retitle same url logs nothing", []Link{a}, []Link{aRetitled}, nil},
		{"unchanged logs nothing", []Link{a, b}, []Link{b, a}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, DiffLinks(tt.old, tt.next, "you", at))
		})
	}
}
