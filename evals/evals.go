// Package evals embeds the data sets that measure the product's own judgements
// against the owner's (see README.md). The sets hold no task text.
package evals

import _ "embed"

// TierLabels is evals/tier-labels.json: the owner's tier labels for done tasks
// of one project (by task key), used by the calibration page and the
// predictor's eval run.
//
//go:embed tier-labels.json
var TierLabels []byte
