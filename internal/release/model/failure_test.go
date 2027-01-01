package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestJobOf(t *testing.T) {
	for url, want := range map[string]int64{
		"https://github.com/Acme/App/actions/runs/1/job/23":                      23,
		"https://github.com/acme/other/actions/runs/1/job/23":                    0,
		"https://github.com/acme/app/runs/23":                                    0,
		"https://github.example/acme/app/actions/runs/1/job/23":                  0,
		"https://github.com/acme/app/actions/runs/1/job/23/x":                    0,
		"https://github.com/acme/app/actions/runs/1/job/99999999999999999999999": 0,
		"": 0,
	} {
		assert.Equal(t, want, JobOf("acme/app", url), url)
	}
}

func TestStep_LogAt(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	reading := &Step{At: at, Log: LogReading}
	assert.Equal(t, LogReading, reading.LogAt(at.Add(time.Minute)))
	assert.Equal(t, LogUnread, reading.LogAt(at.Add(time.Hour)), "nobody reads it any more")
	assert.Equal(t, LogRead, (&Step{At: at, Log: LogRead}).LogAt(at.Add(time.Hour)))
}
