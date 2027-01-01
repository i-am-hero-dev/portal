package logmask

import "regexp"

// pemPartRe is a mark of a private key that is not complete at the end of the text.
var pemPartRe = regexp.MustCompile(`-----(?:BEGIN|END) ([A-Z0-9 ]*-{0,4})$`)

const (
	longestStart = len("-----BEGIN ")      // of a mark, before its label
	longestEnd   = len("PRIVATE KEY-----") // all that matters of a label, however long it is
)

// Skip reads text that is not shown, such as a part of a line that is too long, for a
// private key that begins or ends in it. A mark may be cut anywhere: put rest, which is
// short, before the next part of the same line.
func (m *Masker) Skip(s string) (rest string) {
	last := func(re *regexp.Regexp) int {
		if all := re.FindAllStringIndex(s, -1); len(all) > 0 {
			return all[len(all)-1][0]
		}
		return -1
	}
	if begin, end := last(pemBeginRe), last(pemEndRe); begin != end { // both -1: no mark
		m.inKey = begin > end
	}
	if part := pemPartRe.FindStringSubmatchIndex(s); part != nil {
		label := s[part[2]:]
		return s[part[0]:part[2]] + label[max(0, len(label)-longestEnd):]
	}
	return s[max(0, len(s)-longestStart):]
}
