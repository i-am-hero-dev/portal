package codelimits

import (
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// Each source holds KEY-1 where no comment is, and the lines of its real comments are given.
func TestCommentLines(t *testing.T) {
	for name, c := range map[string]struct {
		file, src string
		want      []int
	}{
		"css quotes":           {"a.css", "a::after{content:'/* KEY-1 */'}\nb{content:\"/* KEY-1 */\"} /* yes */", []int{2}},
		"css address":          {"a.css", "a{background:url(//acme.test/*KEY-1)}\n/* yes\nyes */", []int{2, 3}},
		"css media":            {"a.css", "@media print {\n a { /* yes */ }\n}\n/* yes */", []int{2, 4}},
		"js quotes":            {"a.js", "a = '// KEY-1' + \"/* KEY-1\" + `// KEY-1`\n// yes", []int{2}},
		"js escapes":           {"a.js", "a = 'it\\'s // KEY-1'\nb = `\\`// KEY-1`", nil},
		"js substitution":      {"a.js", "const s = `${1 /* yes */} // KEY-1`", []int{1}},
		"js in one more":       {"a.js", "s = `a${ {b: `// KEY-1${2 // yes\n}`} }// KEY-1` // yes", []int{1, 2}},
		"js pattern":           {"a.js", "s.replace(/[/]\\/\\/\"/g, '') // yes\nreturn /'/ // yes", []int{1, 2}},
		"js division":          {"a.js", "x = a / b; y = (c) / d // yes\n", []int{1}},
		"js after a count":     {"a.js", "a = i++ / 2; // yes\nb = i-- / 2 // yes\n", []int{1, 2}},
		"js after a head":      {"a.js", "if (f(x)) /'/.test(s); // yes\nif (x) /[/*]/.test(s);\nb = \"KEY-1\";\n", []int{1}},
		"js of":                {"a.js", "const of = 4; const x = of / 2; // yes\nfor (const a of /'/.exec(s)) {} // yes\n", []int{1, 2}},
		"js numbers":           {"a.js", "x = 1. / 2; // yes\nx = .5 / 2; // yes\nx = 1.5e3 / 2 // yes\nx = 0x1f / 2 // yes\n", []int{1, 2, 3, 4}},
		"js names":             {"a.js", "x = yield / 2; // yes\nx = yield/2; // yes\nx = await/2; // yes\nx = a instanceof /'/ // yes\n", []int{1, 2, 3, 4}},
		"js async":             {"a.js", "async function f() { await / '/.test(s); // yes\n}\nx = await/2 // yes\ng = async x => await / '/.test(x), y = await/2 // yes\nh = async () => { await / '/ } // yes\nc = { async f() { await / '/; function g() { await/2 } } } // yes\n", []int{1, 3, 4, 5, 6}},
		"js generators":        {"a.js", "function* f() { yield / '/.test(s); // yes\n const g = () => { yield/2 } // yes\n}\nclass A { *[a]() { yield / '/ } b() { yield/2 } } // yes\n", []int{1, 2, 4}},
		"js module":            {"a.js", "import a from 'a'\nawait / '/.test(a) // yes\n", []int{2}},
		"js of in heads":       {"a.js", "if (of / 2) {} // yes\nfor (let i = of / 2; i < of / 2; ) {} // yes\nfor (of of / '/.exec(s)) {} // yes\nfor (const [a] of f(of / 2)) {} // yes\n", []int{1, 2, 3, 4}},
		"js new lines":         {"a.js", "var x\n/'/.test(s) // yes\ny\n/2 // yes\nreturn\n{}\n/'/.test(s) // yes\n", []int{2, 4, 7}},
		"js member names":      {"a.js", "x = {class: 'a', f() { if (x) /'/.test(s) } } // yes\nx = {function: 1, async g() { await / '/.test(s) } } // yes\nclass A { class() { if (x) /'/.test(s) } async function() { await / '/ } } // yes\nx = {a: async function () { await / '/ }, b: class { c() { if (x) /'/ } }} // yes\nx = {async() { await/2 }} // yes\n", []int{1, 2, 3, 4, 5}},
		"js export default":    {"a.js", "export default function () {}\n/'/.test(s) // yes\nexport default async function () {}\n/'/.test(s) // yes\nexport default class {}\n/'/.test(s) // yes\n", []int{2, 4, 6}},
		"js choice of a half":  {"a.js", "x = a?.5:{}/2; // yes\n", []int{1}},
		"js no module":         {"a.js", "important(); var await = 4; await / 2; // yes\n\"import.meta\"; await / 2; // yes\nx = {import: 1, export() {}}.export; await / 2; // yes\nimport /*yes*/ ('a'); await / 2; // yes\n", []int{1, 2, 3, 4}},
		"js export at the end": {"a.js", "await / '/.test(s); // yes\nexport/*yes*/{};\n", []int{1, 2}},
		"js import on a line":  {"a.js", "import/*yes*/a from 'a';\nawait / '/.test(s); // yes\n", []int{1, 2}},
		"js module in a text":  {"a.js", "var await = 4; await / 2; s = '/'; t = 'export'; // yes\nawait / 2; s = '/'; t = ' import '; // yes\nawait / 2; s = '/'; t = 'import.meta'; // yes\n", []int{1, 2, 3}},
		"js declared or not":   {"a.js", "x = a.let, total\n/ 2 // yes\nx = {var: 1}; a.const = 1, total\n/ 2 // yes\nvar a\n++b, c\n/ 2 // yes\n", []int{2, 4, 7}},
		"js own names":         {"a.js", "function* async() { yield / '/.test(s); // yes\n}\nx = {*async() { yield / '/.test(s) }, async async() { await / '/ }, async *async() { yield / '/ }} // yes\nclass async { m() { await/2 } } // yes\n", []int{1, 3, 4}},
		"js import meta":       {"a.js", "a = import.meta\nawait / '/.test(a) // yes\n", []int{2}},
		"templ module":         {"a.templ", "templ A() {\n\t<script type=\"module\">\n\t\tawait / '/.test(s) // yes\n\t</script>\n}\n", []int{3}},
		"js ends of a line":    {"a.js", "import 'a'\n/'/.test(s) // yes\nvar a = 1, b\n/'/.test(s) // yes\nlet\nc\n/'/.test(s) // yes\ndebugger\n{}\n/'/.test(s) // yes\n", []int{2, 4, 7, 10}},
		"js after three dots":  {"a.js", "x = {...typeof / '/, a: {} in /'/} // yes\nfor (; {} / 2; ) {} // yes\n", []int{1, 2}},
		"js written names":     {"a.js", "x = \\u0061b / 2 // yes\nx = \\u{61}b / 2 // yes\n", []int{1, 2}},
		"js functions":         {"a.js", "x = function () {} / 2 // yes\nfunction f() {}\n/'/.test(s) // yes\nx = class {} / 2 // yes\n", []int{1, 3, 4}},
		"css escaped address":  {"a.css", "a{background:u\\72l(/img/*KEY-1*/a)}\nb{c:\\55 \\52\\4c(/*KEY-1*/)} /* yes */\nc{d:\\75x\\72l(/* yes */)}\n#url(/* yes */)\n", []int{2, 3, 4}},
		"css other names":      {"a.css", "<!--url(/*KEY-1*/)\n'\\6c\n/*KEY-1*/' /* yes */\n1url(/* yes */)\n", []int{3, 4}},
		"js object":            {"a.js", "x = {a: 1} / 2; // yes\nif (x) {}\n/'/.test(s) // yes\n", []int{1, 3}},
		"css address again":    {"a.css", "a{b:URL(/img/*KEY-1*/a)}\nb{c:Url( \"a)/*KEY-1*/\" ) /* yes */}\nc{d:url(a\\)/*KEY-1*/)} /* yes */\nd{e:my-url(/* yes */ a)}\n", []int{2, 3, 4}},
		"templ big script":     {"a.templ", "templ A() {\n\t<SCRIPT>\n\t\ta = '</b>// KEY-1' // yes\n\t</Script>\n}\n// yes\n", []int{3, 6}},
		"js statements":        {"a.js", "switch (x) { case 1: {} /'/.test(s) // yes\n default: {} /[/*]/.test(s) }\nb = 'KEY-1'\na: {}\n/'/.test(s) // yes\nx = {a: {} / 2} // yes\nx = y ? {} / 2 : {} / 2 // yes\n", []int{1, 5, 6, 7}},
		"js for await":         {"a.js", "for await (const a of /'/.exec(s)) {} // yes\n", []int{1}},
		"js private":           {"a.js", "x = this.#in / 2 // yes\n", []int{1}},
		"css escapes":          {"a.css", ".don\\'t{} /* yes */\n.a\\/*KEY-1{} /* yes */\na{content:\"x\\\r\n/* KEY-1 */\"}\n", []int{1, 2}},
		"js field":             {"a.js", "a = o.in / 2; // yes\n", []int{1}},
		"go line directive":    {"a.go", "package a\n\n//line x.go:100 yes\n// yes\n", []int{3, 4}},
		"templ call and prose": {"a.templ", "templ A() {\n\t<p>\n\t\t@icon(\"x\") see // KEY-1\n\t\t@icon(\"x\")</p>// yes\n\t@T{A: \"// KEY-1\"}.B() {\n\t\t// yes\n\t}\n}\n// yes\n", []int{4, 6, 9}},
		"templ go text":        {"a.templ", "package a\n\nvar s = `// KEY-1\n// KEY-1`\nvar q = \"// KEY-1\" // yes\n", []int{5}},
		"templ prose":          {"a.templ", "templ A() {\n\t<p>See // KEY-1</p>\n\t<p>it's /* KEY-1 */ here</p>\n\t// yes\n}\n", []int{4}},
		"templ html":           {"a.templ", "templ A() {\n\t<!-- yes\n\tyes -->\n\t<b>x</b>\n}\n// yes\n", []int{2, 3, 6}},
		"templ expression":     {"a.templ", "templ A() {\n\t<p>{ f(\"// KEY-1\", `}`) /* yes */ } a // KEY-1</p>\n}\n", []int{2}},
		"templ attributes":     {"a.templ", "templ A() {\n\t<a\n\t\t// yes\n\t\thref=\"//acme.test/KEY-1\"\n\t\ttitle='// KEY-1'\n\t\tid={ g(\"// KEY-1\") }\n\t>x</a>\n}\n", []int{3}},
		"templ statements":     {"a.templ", "templ A(x T) {\n\tif x == (T{\"// KEY-1\"}) { // yes\n\t\t<b>a // KEY-1</b>\n\t} else if y {\n\t\t// yes\n\t} else {\n\t\tb // KEY-1\n\t}\n\t@C(\"// KEY-1\") {\n\t\t// yes\n\t}\n}\n// yes\n", []int{2, 5, 10, 13}},
		"templ switch":         {"a.templ", "templ A(x T) {\n\tswitch x {\n\t\tcase \"// KEY-1\":\n\t\t\ta // KEY-1\n\t\tdefault:\n\t\t\t// yes\n\t}\n}\n// yes\n", []int{6, 9}},
		"templ script":         {"a.templ", "templ A() {\n\t<script>\n\t\ta = '</b>// KEY-1' // yes\n\t</script>\n\t<style>\n\t\ta{} /* yes */ b{content:'// KEY-1'}\n\t</style>\n}\nscript s(a string) {\n\tx = `// KEY-1` // yes\n}\ncss c() {\n\t/* yes */\n}\n// yes\n", []int{3, 6, 10, 13, 15}},
		"cut off":              {"a.templ", "templ A() {\n\t<a href=\"", nil},
		"cut off js":           {"a.js", "a = `${", nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := commentLines(c.file, []byte(c.src))
			require.Equal(t, c.want, slices.Sorted(maps.Keys(got)))
			for no, text := range got {
				require.NotContains(t, text, "KEY-1", no)
				require.Contains(t, text, "yes", no)
			}
		})
	}
}
