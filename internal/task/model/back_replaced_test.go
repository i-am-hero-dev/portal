package model

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestBackReplaced(t *testing.T) {
	t.Parallel()
	at := func(minute int) time.Time { return time.Date(2026, 12, 28, 18, minute, 0, 0, time.UTC) }
	x, y := strings.Repeat("a", 40), strings.Repeat("b", 40)
	z, other := strings.Repeat("c", 40), strings.Repeat("d", 40)
	const codex, bob = "t#codex-1", "bob"
	move := func(minute int, from, to, by string) StatusChange {
		return StatusChange{From: from, To: to, ChangedBy: by, ChangedAt: at(minute)}
	}
	said := func(minute int, verdict, sha string) *Comment {
		return &Comment{AuthorID: codex, CreatedAt: at(minute), Review: &Review{Verdict: verdict, SHA: sha}}
	}
	reported := func(minute int, shas ...string) *Comment {
		r := &Report{}
		for _, sha := range shas {
			r.Commits = append(r.Commits, CommitRef{SHA: sha})
		}
		return &Comment{AuthorID: bob, CreatedAt: at(minute), Report: r}
	}
	handOver := move(10, StatusInProgress, StatusReview, bob)
	byHand := move(20, StatusReview, StatusInProgress, codex)
	sent, reopened := byHand, move(20, StatusDone, StatusInProgress, codex)
	sent.SentBackAt, reopened.SentBackAt = x, x
	alone := said(30, ReviewOK, x)
	alone.Review.NoSecondOpinion = true
	aloneOnY := said(31, ReviewOK, y)
	aloneOnY.Review.NoSecondOpinion = true
	withdrawn := &Comment{AuthorID: codex, CreatedAt: at(19), Review: &Review{Verdict: ReviewBack, Late: true, TakesBack: x}}
	unknown := said(30, ReviewOK, x)
	unknown.Review.ReviewerUnknown = true
	takenBack := said(25, ReviewBack, "")
	takenBack.Review.TakesBack = y
	tookBack := func(minute int) *Comment {
		return &Comment{AuthorID: codex, CreatedAt: at(minute), Review: &Review{Verdict: ReviewBack, Late: true, TakesBack: y}}
	}
	merged := func(c *Comment) *Comment { c.MergedFrom = "DEMO-9"; return c }
	back, ok := said(19, ReviewBack, x), said(30, ReviewOK, x)
	for name, tc := range map[string]struct {
		status   string // in progress when empty
		history  []StatusChange
		comments []*Comment
		heads    []string
		replaced map[string][]string
		sameTime bool // two are of one millisecond: both read orders are tried
		want     bool
	}{
		"an ok on the same commit":    {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, ok}, want: true},
		"it was closed when it came":  {history: []StatusChange{move(10, StatusReview, StatusDone, bob), reopened}, comments: []*Comment{back, ok}, want: true},
		"no ok yet":                   {history: []StatusChange{handOver, sent}, comments: []*Comment{back}},
		"the ok does not count":       {history: []StatusChange{handOver, sent}, comments: []*Comment{back, unknown}},
		"the ok names no commit":      {history: []StatusChange{handOver, sent}, comments: []*Comment{back, said(30, ReviewOK, "")}},
		"an ok on another commit":     {history: []StatusChange{handOver, sent}, comments: []*Comment{back, said(30, ReviewOK, y)}},
		"a newer commit was reported": {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y), ok}},
		"another back came after":     {history: []StatusChange{handOver, sent}, comments: []*Comment{back, ok, said(31, ReviewBack, x)}},
		"no other model gave the ok":  {history: []StatusChange{handOver, sent}, comments: []*Comment{back, alone}},
		"the commit was in no report, and then others were reported": {history: []StatusChange{handOver, sent}, comments: []*Comment{back, reported(25, y), ok}},
		"the first report names the commit and a newer one":          {history: []StatusChange{handOver, sent}, comments: []*Comment{back, reported(25, x, y), ok}},
		"the same, the newer one first":                              {history: []StatusChange{handOver, sent}, comments: []*Comment{back, reported(25, y, x), ok}},
		"a newer one was reported, then the commit itself":           {history: []StatusChange{handOver, sent}, comments: []*Comment{back, reported(25, y), reported(26, x), ok}},
		"a newer one was reported between two backs on the commit":   {history: []StatusChange{handOver, sent}, comments: []*Comment{said(12, ReviewBack, x), reported(15, x, y), back, ok}},
		"the first report names both, before the back":               {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, y, x), back, ok}, want: true},
		"only others were reported, before the back":                 {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, y), back, ok}},
		"the commit was reported after its back":                     {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, y), back, reported(25, x), ok}, want: true},
		"an old commit is named once more":                           {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(8, y), reported(9, x), back, reported(25, y), ok}, want: true},
		"the ok was before the move":                                 {history: []StatusChange{handOver, sent}, comments: []*Comment{said(18, ReviewBack, x), said(19, ReviewOK, x)}},
		"somebody moved it by hand":                                  {history: []StatusChange{handOver, move(20, StatusReview, StatusInProgress, bob)}, comments: []*Comment{back, ok}},
		"the reviewer took an ok back, and then moved it by hand":    {history: []StatusChange{handOver, byHand}, comments: []*Comment{said(15, ReviewOK, x), withdrawn, ok}},
		"put away and taken up since":                                {history: []StatusChange{handOver, sent, move(22, StatusInProgress, StatusTodo, bob), move(23, StatusTodo, StatusInProgress, bob)}, comments: []*Comment{back, ok}},
		"in review again":                                            {status: StatusReview, history: []StatusChange{handOver, sent, move(25, StatusInProgress, StatusReview, bob)}, comments: []*Comment{back, ok}},
		"put away":                                                   {status: StatusTodo, history: []StatusChange{handOver, sent, move(22, StatusInProgress, StatusTodo, bob)}, comments: []*Comment{back, ok}},
		"the head of a pull request":                                 {history: []StatusChange{handOver, sent}, comments: []*Comment{back, ok}, heads: []string{x}, want: true},
		"a push that nobody reported":                                {history: []StatusChange{handOver, sent}, comments: []*Comment{back, ok}, heads: []string{y}},
		"the ok is on the pushed commit":                             {history: []StatusChange{handOver, sent}, comments: []*Comment{back, said(30, ReviewOK, y)}, heads: []string{y}},
		"two pull requests, each reported, the other one waits for its review": {
			history: []StatusChange{handOver, sent}, comments: []*Comment{reported(8, x), reported(9, y), back, ok}, heads: []string{x, y}, want: true,
		},
		"two pull requests, a back on the other one":                           {history: []StatusChange{handOver, sent}, comments: []*Comment{back, said(25, ReviewBack, y), ok}, heads: []string{x, y}},
		"two pull requests, the back on the other one ended":                   {history: []StatusChange{handOver, sent}, comments: []*Comment{back, said(25, ReviewBack, y), ok, said(31, ReviewOK, y)}, heads: []string{x, y}, want: true},
		"two pull requests, the ok on the other one is of no other model":      {history: []StatusChange{handOver, sent}, comments: []*Comment{back, said(25, ReviewBack, y), ok, aloneOnY}, heads: []string{x, y}},
		"the ok on a head was taken back":                                      {history: []StatusChange{handOver, sent}, comments: []*Comment{back, ok, said(31, ReviewBack, x)}, heads: []string{x}},
		"a back on a commit that no report names":                              {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, said(25, ReviewBack, y), ok}},
		"the same, and that commit was accepted":                               {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, said(25, ReviewBack, y), said(26, ReviewOK, y), ok}, want: true},
		"a back that names no commit":                                          {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, said(25, ReviewBack, ""), ok}},
		"the same with a pull request":                                         {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, said(25, ReviewBack, ""), ok}, heads: []string{x}},
		"the same right before the move":                                       {history: []StatusChange{handOver, sent}, comments: []*Comment{back, said(20, ReviewBack, ""), ok}, heads: []string{x}},
		"an older back on another commit":                                      {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(7, y), said(8, ReviewBack, y), reported(9, x), back, ok}, want: true},
		"the same with a pull request, an old one":                             {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(7, y), said(8, ReviewBack, ""), reported(9, x), back, ok}, heads: []string{x}, want: true},
		"another pull request reported after the back":                         {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y), ok}, heads: []string{x, y}},
		"the same, and it was accepted":                                        {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y), said(26, ReviewOK, y), ok}, heads: []string{x, y}, want: true},
		"a commit in no pull request reported after the back":                  {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y), ok}, heads: []string{x}},
		"another pull request that nobody reported":                            {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, ok}, heads: []string{x, y}},
		"the commit is reported once more with a pull request":                 {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, x), ok}, heads: []string{x}, want: true},
		"an ok on an older commit was taken back":                              {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(7, y), said(8, ReviewOK, y), reported(9, x), back, takenBack, ok}, want: true},
		"a merge brought backs of another task":                                {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, merged(said(25, ReviewBack, y)), merged(said(26, ReviewBack, "")), ok}, want: true},
		"a merge brought a report as well":                                     {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, merged(reported(25, y)), ok}, heads: []string{x}, want: true},
		"another one was pushed before the back, and no report names the push": {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(8, y[:39]+"c"), reported(9, x), back, ok}, heads: []string{x, y}},
		"a merged ok on the new pull request":                                  {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y), merged(said(26, ReviewOK, y)), ok}, heads: []string{x, y}},
		"a merged review named the new one before":                             {history: []StatusChange{handOver, sent}, comments: []*Comment{merged(said(8, ReviewOK, y)), reported(9, x), back, reported(25, y), ok}, heads: []string{x, y}},
		"a merged report without a pull request":                               {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, merged(reported(25, y)), ok}, want: true},
		"a merged back on a head that waits":                                   {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(8, y), reported(9, x), back, merged(said(25, ReviewBack, y)), ok}, heads: []string{x, y}, want: true},
		"only a merged ok":                                                     {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, merged(said(30, ReviewOK, x))}, heads: []string{x}},
		"another back in the same millisecond":                                 {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, said(19, ReviewBack, y), ok}, sameTime: true},
		"one without a commit in the same millisecond":                         {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, said(19, ReviewBack, ""), ok}, sameTime: true},
		"a report in the same millisecond":                                     {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(19, y), ok}, heads: []string{x, y}, sameTime: true},
		"the same without a pull request":                                      {history: []StatusChange{handOver, sent}, comments: []*Comment{back, reported(19, y, x), ok}, sameTime: true},
		"a back and an ok on the other one, the same time":                     {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(8, y), reported(9, x), back, said(25, ReviewBack, y), said(25, ReviewOK, y), ok}, heads: []string{x, y}, sameTime: true},
		"a push replaced the reported commit": {
			history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y), said(27, ReviewOK, z), ok},
			heads: []string{x, z}, replaced: map[string][]string{y: {z}}, want: true,
		},
		"a push replaced the one that was sent back": {
			history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y), said(26, ReviewBack, y), said(27, ReviewOK, z), ok},
			heads: []string{x, z}, replaced: map[string][]string{y: {z}}, want: true,
		},
		"the replacement waits for its review": {
			history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y), ok},
			heads: []string{x, z}, replaced: map[string][]string{y: {z}},
		},
		"another commit beside the replaced one": {
			history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y), reported(26, other), said(27, ReviewOK, z), ok},
			heads: []string{x, z}, replaced: map[string][]string{y: {z}},
		},
		"the replacement was accepted and merged": {
			history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y), said(26, ReviewBack, y), said(27, ReviewOK, z), ok},
			heads: []string{x}, replaced: map[string][]string{y: {z}}, want: true,
		},
		"two reports of one millisecond":                      {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), reported(9, y), back, ok}, sameTime: true},
		"the same, one names both":                            {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), reported(9, x, y), back, ok}, sameTime: true},
		"the same, both name only this one":                   {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), reported(9, x), back, ok}, sameTime: true, want: true},
		"two older ones of one millisecond":                   {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(8, y), reported(8, z), reported(9, x), back, ok}, sameTime: true, want: true},
		"a short ok on a head that was known":                 {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(8, y), said(9, ReviewBack, y), back, said(25, ReviewOK, y[:7]), ok}, heads: []string{x, y}},
		"a short ok on a new head that was sent back":         {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y), said(26, ReviewBack, y), said(27, ReviewOK, y[:7]), ok}, heads: []string{x, y}},
		"a short ok on a new head":                            {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y), said(27, ReviewOK, y[:39]), ok}, heads: []string{x, y}},
		"a short ok on another commit, no pull request":       {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, said(25, ReviewBack, y), said(26, ReviewOK, y[:7]), ok}},
		"a short ok on the commit itself":                     {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, said(30, ReviewOK, x[:7])}},
		"the report is short, the ok names it in full":        {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y[:9]), said(26, ReviewOK, y), ok}, heads: []string{x}, want: true},
		"a short back, and an ok on the same few digits":      {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, said(25, ReviewBack, y[:7]), said(26, ReviewOK, y[:7]), ok}},
		"the same beside a pull request, the same few digits": {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y[:7]), said(25, ReviewBack, y[:7]), said(26, ReviewOK, y[:7]), ok}, heads: []string{x}},
		"a short back, and an ok on a few digits more":        {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, said(25, ReviewBack, y[:7]), said(26, ReviewOK, y[:12]), ok}},
		"the same beside a pull request, a few digits more":   {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y[:7]), said(25, ReviewBack, y[:7]), said(26, ReviewOK, y[:12]), ok}, heads: []string{x}},
		"a short back, and an ok on all digits but one":       {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, said(25, ReviewBack, y[:7]), said(26, ReviewOK, y[:39]), ok}},
		"the same beside a pull request, all digits but one":  {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y[:7]), said(25, ReviewBack, y[:7]), said(26, ReviewOK, y[:39]), ok}, heads: []string{x}},
		"a short back, and an ok on all digits":               {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, said(25, ReviewBack, y[:7]), said(26, ReviewOK, y), ok}, want: true},
		"the same beside a pull request, all digits":          {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y[:7]), said(25, ReviewBack, y[:7]), said(26, ReviewOK, y), ok}, heads: []string{x}, want: true},
		"one of two replacements was accepted":                {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y), said(26, ReviewBack, y), said(27, ReviewOK, z), ok}, heads: []string{x, z, other}, replaced: map[string][]string{y: {z, other}}},
		"both replacements were accepted":                     {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, reported(25, y), said(26, ReviewBack, y), said(27, ReviewOK, z), said(28, ReviewOK, other), ok}, heads: []string{x, z, other}, replaced: map[string][]string{y: {z, other}}, want: true},
		"the ok that answered the other back was taken back":  {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, said(25, ReviewBack, y), said(26, ReviewOK, y), ok, tookBack(31)}},
		"the same before the ok on the commit":                {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, said(25, ReviewBack, y), said(26, ReviewOK, y), tookBack(27), ok}},
		"the same, and a new ok came":                         {history: []StatusChange{handOver, sent}, comments: []*Comment{reported(9, x), back, said(25, ReviewBack, y), said(26, ReviewOK, y), tookBack(27), said(28, ReviewOK, y), ok}, want: true},
		"never moved":                                         {comments: []*Comment{back, ok}},
	} {
		status := tc.status
		if status == "" {
			status = StatusInProgress
		}
		assert.Equal(t, tc.want, (&Task{Status: status, StatusHistory: tc.history}).BackReplaced(tc.comments, PullHeads{Last: tc.heads, Replaced: tc.replaced}), name)
		if !tc.sameTime {
			continue
		}
		other := slices.Clone(tc.comments) // as the same comments may be read
		slices.Reverse(other)
		slices.SortStableFunc(other, func(a, b *Comment) int { return a.CreatedAt.Compare(b.CreatedAt) })
		assert.Equal(t, tc.want, (&Task{Status: status, StatusHistory: tc.history}).BackReplaced(other, PullHeads{Last: tc.heads, Replaced: tc.replaced}), name+", read the other way round")
	}
}
