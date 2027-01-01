package tasktier_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/tasktier"
)

func TestClassify(t *testing.T) {
	set := tasktier.Builtin()
	cases := []struct {
		name  string
		files []string
		names []string
		hits  map[string][]string
	}{
		{name: "no files", files: nil, names: nil},
		{name: "templ and go only: no path tier", files: []string{"internal/x/a.templ", "cmd/hub/main.go"}, names: nil},
		{name: "a migration is contract", files: []string{"internal/seed/migrations/0042.sql", "a.go"}, names: []string{"contract"}, hits: map[string][]string{"contract": {"internal/seed/migrations/0042.sql"}}},
		{name: "a workflow is infra", files: []string{".github/workflows/ci.yml"}, names: []string{"infra"}},
		{name: "two tiers keep the order of the set", files: []string{"api/x.proto", "deploy/prod.yml"}, names: []string{"infra", "contract"}},
		{name: "a rename counts by both names", files: []string{"docs/a.md", ".github/old.yml", "tools/new.yml"}, names: []string{"infra"}, hits: map[string][]string{"infra": {".github/old.yml"}}},
		{name: "a repeated file is counted once", files: []string{"db/migrations/1.sql", "db/migrations/1.sql"}, names: []string{"contract"}, hits: map[string][]string{"contract": {"db/migrations/1.sql"}}},
		{name: "case matters", files: []string{"db/Migrations/1.sql"}, names: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tasktier.Classify(tc.files, set)
			assert.Equal(t, tc.names, got.Names)
			for name, fs := range tc.hits {
				assert.Equal(t, fs, got.Files[name])
			}
		})
	}
}
