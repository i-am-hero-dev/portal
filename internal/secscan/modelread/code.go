package modelread

import "regexp"

// What stands behind the name of a secret is its value, except for what is in this file:
// each of it is code that no password can be taken for.
var (
	// codeExtRe is the end of the name of a file with code. In all others there are no types.
	codeExtRe = regexp.MustCompile(`^\.(go|templ|tsx?|jsx?|mjs|cjs|py|java|kt|swift|rs|c|h|cc|cpp|hpp|cs|php|rb|scala|dart|vue|svelte)$`)
	// noCodeRe is a line in a comment of several lines.
	noCodeRe = regexp.MustCompile(`^\s*(/\*|\*(\s|$))`)
	// endRe is the end of a statement or an argument that follows without a space, blockRe
	// with one: "Token {", and closedRe the end of "{ token }", for a bracket of the same line.
	endRe   = regexp.MustCompile(`^[)\]}]*[,;]?\s*$`)
	startRe = regexp.MustCompile(`^[)\]}]*\s*\{\s*$`)
	// assignRe makes "x = Credentials {" a value.
	assignRe = regexp.MustCompile(`=|\breturn\b`)
	closedRe = regexp.MustCompile(`^\s*[)\]}]+[,;]?\s*$`)
	// wordRe is one word behind the bracket, up to the end of the line: "admin (password) x".
	wordRe    = regexp.MustCompile(`^[)\]}]+\s+[^\s(){};]+\s*$`)
	typeWords = `^\s+(\*?string|\[\]byte|struct|interface|any|int|bool|error)(\{\})?`
	// typeRe is a type that ends the line or stands before a value, which is hidden then;
	// paramRe one in the brackets of a function, where all others have a type too.
	typeRe  = regexp.MustCompile(typeWords + "\\s*([,;{]?\\s*$|[=`])")
	paramRe = regexp.MustCompile(typeWords + `(,\s\w+(,\s\w+)*\s+[\w.*\[\]]+(\{\})?)*,?\)`)
)

// ends says that no value stands between before, where the name is, and rest. src: it stands in code, not in a text or a
// comment. opened: in brackets that the same line opened.
func ends(before, rest string, src, opened bool) bool {
	switch {
	case endRe.MatchString(rest):
		return true
	case !src:
		return false
	case opened && (closedRe.MatchString(rest) || paramRe.MatchString(rest)):
		return true
	}
	return startRe.MatchString(rest) && !assignRe.MatchString(before) || typeRe.MatchString(rest)
}
