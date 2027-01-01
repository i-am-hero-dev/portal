package taskkey

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestOfWork(t *testing.T) {
	for message, want := range map[string][]string{
		"fix: x (DEMO-1)":                      {"DEMO-1"},
		"fix: x (demo-1)":                      {"DEMO-1"},
		"fix: x (DEMO-1) (#46)":                {"DEMO-1"},
		"fix: x (DEMO-1, DEMO-2)":              {"DEMO-1", "DEMO-2"},
		"fix: x (DEMO-1) (DEMO-2)\n\n(DEMO-3)": {"DEMO-2", "DEMO-1"},
		"fix: x (OTHER-1) (DEMO-2)":            {"DEMO-2"},
		"fix: x (OTHER-1)":                     nil,
		"fix: x (XDEMO-1)":                     nil,
		"DEMO-1: x":                            nil,
		"DEMO-2: x (DEMO-1 at 15:35)":          nil,
		"DEMO-2: x (DEMO-1 at 15:35) (DEMO-2)": {"DEMO-2"},
		"fix: what (DEMO-1) broke":             nil,
		"fix: x\n\nas in (DEMO-1)":             nil,
		"fix: x (DEMO-)":                       nil,
		"fix: x ()":                            nil,
		"fix: x (#)":                           nil,
		"DEMO-1)":                              nil,
		"(DEMO-1)":                             {"DEMO-1"},
		"":                                     nil,
	} {
		assert.Equal(t, want, OfWork(message, "DEMO"), message)
	}
}

func TestOfCommit(t *testing.T) {
	for message, want := range map[string][]string{
		"fix: go on after DEMO-1 (DEMO-2)": {"DEMO-2"},
		"DEMO-2: go on (DEMO-1 at 15:35)":  {"DEMO-2"},
		"fix(DEMO-2): as DEMO-1":           {"DEMO-2"},
		"fix(DEMO-2)!: as DEMO-1":          {"DEMO-2"},
		"DEMO-2, DEMO-3: as DEMO-1":        {"DEMO-2", "DEMO-3"},
		"[DEMO-2] as DEMO-1":               {"DEMO-2"},
		"DEMO-2 as DEMO-1":                 {"DEMO-2"},
		"DEMO-12: x":                       {"DEMO-12"},
		"Do DEMO-1":                        {"DEMO-1"},
		"Do it\n\nDEMO-1":                  {"DEMO-1"},
		"Do it (#x)\n\nDEMO-1":             {"DEMO-1"},
		"DEMO-1 follow-up (#48)":           nil,
		"fix: go on (DEMO-1) (#48)":        nil,
		"fix(DEMO-1): go on (#48)":         nil,
		"Go on (#48)\n\n* one (DEMO-1)":    nil,
		"Merge pull request #48 from acme/hero/DEMO-2\n\nDEMO-1 follow-up": nil,
		"": nil,
	} {
		assert.Equal(t, want, OfCommit(message, "DEMO"), message)
	}
}

func TestOfTitle(t *testing.T) {
	for message, want := range map[string][]string{
		"fix(DEMO-2): x (DEMO-1)":      {"DEMO-1"}, // the end counts first
		"fix(DEMO-2): as DEMO-1":       {"DEMO-2"},
		"fix(DEMO-2)!: x":              {"DEMO-2"},
		"fix(DEMO-2): x (#48)":         {"DEMO-2"},
		"fix(shop): x":                 nil,
		"DEMO-2: x":                    {"DEMO-2"},
		"demo-2: x":                    {"DEMO-2"},
		"DEMO-2, DEMO-3: x":            {"DEMO-2", "DEMO-3"},
		"[DEMO-2] x":                   {"DEMO-2"},
		"DEMO-12 x":                    {"DEMO-12"},
		"OTHER-2: x":                   nil,
		"Do DEMO-1":                    nil,
		"fix: what DEMO-2 broke":       nil,
		"fix: x\n\nDEMO-1: y (DEMO-1)": nil,
		"Merge pull request #48 from a/hero/DEMO-2": nil,
		"": nil,
	} {
		assert.Equal(t, want, OfTitle(message, "DEMO"), message)
	}
}
