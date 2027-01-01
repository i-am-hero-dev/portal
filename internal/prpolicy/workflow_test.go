package prpolicy

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseWorkflow_Labeled(t *testing.T) {
	const jobs = "\njobs:\n  build:\n    runs-on: x\n"
	for on, want := range map[string]bool{
		"on:\n  pull_request:\n    types: [labeled]\n    branches: [main]": true,
		"on:\n  pull_request:\n    types: [opened, labeled]":               true,
		"on:\n  pull_request:\n    types:\n      - labeled":                true,
		"on:\n  pull_request:\n    types: labeled":                         true,
		"\"on\":\n  pull_request:\n    types: [labeled]":                   true,
		"on:\n  pull_request:\n    types: [unlabeled]":                     false,
		"on:\n  pull_request:":                                             false,
		"on: pull_request":                                                 false,
		"on: [push, pull_request]":                                         false,
		"on:\n  pull_request_target:\n    types: [labeled]":                false,
		"on:\n  push:\n    branches: [labeled]":                            false,
	} {
		w, err := ParseWorkflow([]byte(on + jobs))
		require.NoError(t, err, on)
		assert.Equal(t, want, w.Labeled, on)
	}
	for _, bad := range []string{"", "on: push", "jobs: {build: {}}", "a: [", "jobs: 3\non: push", "[]"} {
		_, err := ParseWorkflow([]byte(bad))
		assert.Error(t, err, bad)
	}
}

func TestWorkflow_Gives(t *testing.T) {
	w, err := ParseWorkflow([]byte("on: push\njobs:\n  build:\n    runs-on: x\n  e2e:\n    name: End to end\n"))
	require.NoError(t, err)
	for check, want := range map[string]bool{
		"build": true, "build (linux)": true, "build / unit": true, "End to end": true,
		"e2e": false, "buil": false, "builds": false, "build2 (linux)": false, "Build": false, "": false,
	} {
		assert.Equal(t, want, w.Gives(check), check)
	}
}

func TestWorkflow_MayGive(t *testing.T) {
	for name, want := range map[string]bool{"build": true, "${{ matrix.name }}": true, "bu${{ matrix.x }}": true, "Deploy ${{ matrix.x }}": false, "${{ matrix.os }} tests": false, "${{ matrix.a }}il${{ matrix.b }}": true, "e2e": false,
		`"${{ contains('}}', '}') && 'build' || 'test' }}"`: true,
		`"Deploy ${{ contains('}}', '}') && 'x' || 'y' }}"`:  false,
		`"${{ 'it''s }}' }}"`:                                 true,
		`"${{ 'never ends }}"`:                                true,
		`"${{ matrix.x "`:                                     true,
		"|-\n      ${{\n        'build' }}":                 true,
		"|-\n      Deploy ${{\n        'x' }}":              false,
	} {
		w, err := ParseWorkflow([]byte("on: push\njobs:\n  one:\n    name: " + name + "\n"))
		require.NoError(t, err, name)
		assert.Equal(t, want, w.MayGive("build"), name)
	}
}
