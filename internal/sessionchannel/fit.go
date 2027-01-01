package sessionchannel

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// maxReply is how long an answer the hub stores may be, in characters
// (agentmsg.MaxDirectText). A longer one is refused for good.
const maxReply = 4000

// FitReply cuts an answer the hub would refuse for its length and says so at
// its end: the reader can ask the session for the rest. A shorter one is
// returned as it is.
func FitReply(text string) string {
	text = strings.TrimSpace(text)
	n := utf8.RuneCountInString(text)
	if n <= maxReply {
		return text
	}
	note := fmt.Sprintf("\n\n[iamhero cut this answer: it has %d characters, a message holds %d. Ask the session for the rest.]", n, maxReply)
	return string([]rune(text)[:maxReply-utf8.RuneCountInString(note)]) + note
}
