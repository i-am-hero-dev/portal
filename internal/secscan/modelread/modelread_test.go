package modelread

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/pkg/logmask"
	"iamhero.dev/pkg/promptfence/fencetest"
)

func one(t *testing.T, name, patch string) *Part {
	t.Helper()
	parts, err := Parts([]secscan.File{{Path: name, Patch: patch}})
	require.NoError(t, err)
	require.Len(t, parts, 1)
	return &parts[0]
}

func TestParts_LinesKeepTheirNumbers(t *testing.T) {
	p := one(t, "secret-customer/pay.go", "@@ -4,3 +7,3 @@ func hidden(name string) {\n a\n-b\n+c\n+d\r\n\\ No newline at end of file\n@@ -9 +20 @@\n+e")
	assert.Equal(t, "=== F1.go\n@@\n7  a\n-b\n8 +c\n9 +d\n@@\n20 +e", p.Text)
}

func TestPart_ADiffStaysInItsFence(t *testing.T) {
	for _, evil := range fencetest.Hostile(fence) {
		p := one(t, "a.go", "@@ -1 +1 @@\n+"+evil)
		fencetest.Sealed(t, fence, p.Prompt(), evil)
	}
}

func TestParts_Sizes(t *testing.T) {
	big := func(n int) string { return "@@ -0,0 +1 @@\n" + strings.Repeat("+"+strings.Repeat("a b ", 25)+"\n", n) }
	parts, err := Parts([]secscan.File{{Path: "a.go", Patch: big(1500)}, {Path: "b", Patch: big(1)}, {Path: "c.png"}})
	require.NoError(t, err)
	require.Len(t, parts, 2)
	total := 0
	for i := range parts {
		assert.LessOrEqual(t, len(parts[i].Text), maxPart)
		assert.True(t, strings.HasPrefix(parts[i].Text, "=== F1.go\n"))
		total += len(parts[i].lines["F1.go"])
	}
	assert.Equal(t, 1500, total, "no line is lost")
	assert.Contains(t, parts[1].Text, "=== F2\n")
	again, err := Parts([]secscan.File{{Path: "a.go", Patch: big(1500)}, {Path: "b", Patch: big(1)}})
	require.NoError(t, err)
	assert.Equal(t, parts[0].ID, again[0].ID)
	assert.NotEqual(t, parts[0].ID, parts[1].ID)
	_, err = Parts([]secscan.File{{Path: "a.go", Patch: big(7000)}})
	require.ErrorIs(t, err, ErrTooLarge)
	_, err = Parts([]secscan.File{{Path: "a.js", Patch: "@@ -0,0 +1 @@\n+" + strings.Repeat("a ", maxPart/2)}})
	require.ErrorIs(t, err, ErrTooLarge, "one line")
	parts, err = Parts([]secscan.File{{Path: "c.png"}})
	require.NoError(t, err)
	assert.Empty(t, parts)
}

func TestParse(t *testing.T) {
	p := one(t, "a.go", "@@ -1 +5,2 @@\n+x\n-y\n z")
	say := func(file, line, kind, note string) string {
		return `{"points":[{"file":"` + file + `","line":` + line + `,"kind":"` + kind + `","note":"` + note + `"}]}`
	}
	good, dropped, err := Parse("Here it is:\n```json\n"+say("F1.go", "6", "access", "a  check\\nis gone")+"\n```", p)
	require.NoError(t, err)
	assert.Zero(t, dropped)
	assert.Equal(t, []Point{{Path: "a.go", Line: 6, Rule: "model-access", Note: "a check is gone"}}, good)
	assert.NotEmpty(t, Says(good[0].Rule))
	assert.Empty(t, Says("exec"))
	for name, reply := range map[string]string{
		"another file": say("a.go", "5", "access", "n"), "another line": say("F1.go", "7", "access", "n"), "line 0": say("F1.go", "0", "access", "n"),
		"another kind": say("F1.go", "5", "model-access", "n"), "no note": say("F1.go", "5", "access", " "),
	} {
		got, dropped, err := Parse(reply, p)
		require.NoError(t, err, name)
		assert.Empty(t, got, name)
		assert.Equal(t, 1, dropped, name)
	}
	for _, bad := range []string{"", "none", "{}", `{"points":null}`, `{"points":"none"}`, `{"points":[`, "}{", say("F1.go", `"5"`, "access", "n")} {
		_, _, err = Parse(bad, p)
		assert.Error(t, err, bad)
	}
	secret := logmask.ShapeSamples()[3]
	long, _, err := Parse(say("F1.go", "5", "other", secret+" "+strings.Repeat("ї", 400)), p)
	require.NoError(t, err)
	assert.NotContains(t, long[0].Note, secret)
	assert.Len(t, []rune(long[0].Note), maxNote)
	item := `{"file":"F1.go","line":5,"kind":"other","note":"n"}`
	many, dropped, err := Parse(`{"points":[`+strings.Repeat(item+",", 24)+item+`]}`, p)
	require.NoError(t, err)
	assert.Len(t, many, maxPoints)
	assert.Equal(t, 5, dropped)
}
