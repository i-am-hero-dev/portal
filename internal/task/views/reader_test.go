package views

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/model"
)

func TestReader_Author(t *testing.T) {
	r := Reader{ID: "alice", Names: map[string]string{"bob": "Bob", "dave": "You", "erin": "system"}}
	for name, c := range map[string]struct {
		c    model.Comment
		want string
	}{
		"their own":                        {model.Comment{AuthorID: "alice", AuthorType: "user"}, "you"},
		"their own, no type":               {model.Comment{AuthorID: "alice"}, "you"},
		"another person":                   {model.Comment{AuthorID: "bob", AuthorType: "user"}, "Bob"},
		"another person, no type":          {model.Comment{AuthorID: "bob"}, "Bob"},
		"another person without a name":    {model.Comment{AuthorID: "carol", AuthorType: "user"}, "another member"},
		"another person who is \"You\"":    {model.Comment{AuthorID: "dave", AuthorType: "user"}, "another member"},
		"another person who is \"system\"": {model.Comment{AuthorID: "erin", AuthorType: "user"}, "another member"},
		"an id that begins like theirs":    {model.Comment{AuthorID: "alice2", AuthorType: "user"}, "another member"},
		"no id":                            {model.Comment{AuthorType: "user"}, "another member"},
		"a person's key":                   {model.Comment{AuthorID: "key1", AuthorType: "user", AuthorName: "laptop"}, "laptop"},
		"an agent":                         {model.Comment{AuthorID: "key1", AuthorType: "agent", AuthorName: "planner"}, "planner"},
		"an agent without a name":          {model.Comment{AuthorID: "alice", AuthorType: "agent"}, "agent"},
		"the system":                       {model.Comment{AuthorType: "system"}, "system"},
	} {
		assert.Equal(t, c.want, r.author(&c.c), name)
	}
}

func TestCommentPeople_Others(t *testing.T) {
	got := Others("alice", CommentPeople([]*model.Comment{
		{AuthorID: "alice"}, {AuthorID: "bob", AuthorType: "user"}, {AuthorID: "bob"}, {AuthorID: "key1", AuthorType: "agent"},
		{AuthorID: "key2", AuthorType: "user", AuthorName: "laptop"}, {AuthorID: "carol", AuthorType: "user"},
	}))
	assert.Equal(t, []string{"bob", "carol"}, got)
}
