package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/readfirst"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/pkg/errx"
)

// maxAssignText leaves room in a message for what iamhero adds to it.
const maxAssignText = agentmsg.MaxDirectText - readfirst.MaxChars - 10

// handOverText is what the session gets: the text of the caller, and at its end
// what to read first, whatever the caller wrote. toAuthor: the session wrote the commit
// that a review sent back. settle: the session gets only the text to settle.
func (s *Server) handOverText(ctx context.Context, t *taskmodel.Task, text string, toAuthor bool, settle *bson.ObjectID) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", errx.Validation("text is required: the message that hands the task over")
	}
	if n := utf8.RuneCountInString(text); n > maxAssignText {
		return "", errx.Validation(fmt.Sprintf("text has %d characters, the limit is %d: iamhero adds what to read first. Put details on the task", n, maxAssignText))
	}
	if settle != nil {
		return text + "\n\n" + taskread.SettleText(t, *settle), nil
	}
	read, err := readfirst.Builder{Tasks: s.cfg.Tasks, Comments: s.cfg.Comments, ToAuthor: toAuthor}.For(ctx, t)
	if err != nil {
		return "", err
	}
	return text + "\n\n" + read, nil
}
