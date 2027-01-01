package views

import (
	"slices"
	"strings"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// anotherMember is a person of the space whose name is not known, as the rooms say it.
const anotherMember = "another member"

// Reader is who looks at the page: only what they did themselves says "you".
type Reader struct {
	// ID is the reader's user id.
	ID string
	// Names are the names of the other people, by user id. Who has none here is
	// "another member".
	Names map[string]string
}

// person names the person with this id: "you" for the reader, else their name.
func (r Reader) person(id string) string {
	if id == r.ID {
		return actor.DisplayOwner
	}
	// Whoever calls themselves "you" would sign as the reader.
	switch name := r.Names[id]; strings.ToLower(name) {
	case "", actor.DisplayOwner, actor.DisplaySystem, actor.DisplayAgent:
		return anotherMember
	default:
		return name
	}
}

// label is the stored label of an entry, or the name of the person it says it is of.
func (r Reader) label(personID, stored string) string {
	if personID == "" {
		return stored
	}
	return r.person(personID)
}

// author names who wrote a comment: the stored name, else "you" for the reader's own,
// the name of another person, or "agent" / "system". A comment with no type is a
// person's (the web form wrote none), which history entries cannot say.
func (r Reader) author(c *model.Comment) string {
	if c.AuthorName != "" || !c.ByPerson() {
		return actor.DisplayName(actor.Type(c.AuthorType), c.AuthorName, c.AuthorID)
	}
	return r.person(c.AuthorID)
}

// Others are the ids of the people besides the reader, each once.
func Others(reader string, people []string) []string {
	var ids []string
	for _, id := range people {
		if id != "" && id != reader && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// CommentPeople are the people whom the comments name by their id.
func CommentPeople(comments []*model.Comment) []string {
	var ids []string
	for _, c := range comments {
		if c.ByPerson() && c.AuthorName == "" {
			ids = append(ids, c.AuthorID)
		}
	}
	return ids
}
