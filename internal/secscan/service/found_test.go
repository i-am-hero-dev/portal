package service

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/pkg/logmask"
)

const call = "exec.Command(name)"

// file is what a merge changed in a file: the call is added at these lines.
func file(path, was string, at ...int) secscan.File {
	f := secscan.File{Path: path, Was: was, Added: len(at)}
	var hunks []string
	for _, no := range at {
		hunks = append(hunks, "@@ -1 +"+strconv.Itoa(no)+" @@\n+"+call)
	}
	f.Patch = strings.Join(hunks, "\n")
	return f
}

// merged is a repo with one merge: what it changed against its other parents and its files.
type merged struct {
	secscan.Repo
	others []*secscan.Commit
	text   string
	err    error
	asked  int
}

func (m *merged) Against(_ context.Context, parent, _ string) (*secscan.Commit, error) {
	at, err := strconv.Atoi(parent)
	if err != nil || m.others[at] == nil {
		return nil, secscan.ErrUnreadable
	}
	return m.others[at], nil
}

func (m *merged) Text(context.Context, string) (string, error) {
	m.asked++
	return m.text, m.err
}

type limit struct{}

func (limit) Error() string             { return "limit" }
func (limit) RetryAfter() time.Duration { return time.Minute }

// linesOf checks a merge against its first and its other parents and returns the lines found.
func linesOf(first secscan.File, others ...*secscan.Commit) []int {
	lines, _ := linesIn(&merged{others: others}, first)
	return lines
}

func linesIn(m *merged, first secscan.File) (lines []int, problem string) {
	return linesOnTry(context.Background(), m, first, false)
}

func linesOnTry(ctx context.Context, m *merged, first secscan.File, last bool) (lines []int, problem string) {
	c := &secscan.Commit{All: true, Files: []secscan.File{first}, Parents: []string{"first"}}
	for i := range m.others {
		c.Parents = append(c.Parents, strconv.Itoa(i))
	}
	s := &Scanner{Logger: zap.NewNop()}
	found, problem, err := s.check(ctx, m, []byte("a key"), bson.NilObjectID, c, strings.Repeat("c", 40), last)
	if err != nil {
		return nil, err.Error()
	}
	for i := range found {
		lines = append(lines, found[i].Line)
	}
	return lines, problem
}

func parent(files ...secscan.File) *secscan.Commit { return &secscan.Commit{All: true, Files: files} }

// A rule may not have looked at a line under the name that its file had in the parent.
func TestCheck_AMergeThatRenames(t *testing.T) {
	added := file("a.go", "", 1)
	assert.Equal(t, []int{1}, linesOf(added, parent(file("a.go", "a.txt"))), "no Go code before")
	assert.Empty(t, linesOf(added, parent(file("a.go", "b.go"))), "found when it came")
	assert.Equal(t, []int{1}, linesOf(added, parent(file("a.go", "a_test.go"))), "a test may start what it likes")
	assert.Equal(t, []int{1}, linesOf(added, parent(file("a.go", "a.txt", 7))), "renamed and changed elsewhere")
	assert.Equal(t, []int{1}, linesOf(added, parent(file("a.go", "b.go", 1))), "renamed, and the merge brought the line")
	assert.Empty(t, linesOf(added, parent(file("a.go", "a.txt")), parent()), "but another parent had it as Go code")
}

func TestCheck_CopiesInAMerge(t *testing.T) {
	assert.Empty(t, linesOf(file("a.go", "", 5), parent(file("a.go", "", 30))), "each parent has brought one")
	assert.Equal(t, []int{50}, linesOf(file("a.go", "", 5, 50), parent(file("a.go", "", 30, 50))), "and the merge a third")
	assert.Equal(t, []int{5}, linesOf(file("a.go", "", 5, 30), parent(file("a.go", "", 5))), "a copy of what a parent has")
	assert.Equal(t, []int{5}, linesOf(file("a.go", "", 5), parent(file("a.go", "", 5))), "no parent has it")
	assert.Equal(t, []int{5}, linesOf(file("a.go", "", 5), parent(file("a.go", "", 5)), parent(file("a.go", "", 5, 9))), "nor any of three")
	assert.Empty(t, linesOf(file("a.go", "", 5), parent(file("a.go", "", 5)), parent()), "one of three has it")
}

// A file that gets a name which a rule looks at brings lines that nobody added.
func TestCheck_ARenameInTheFirstParent(t *testing.T) {
	text := "x\n" + call + "\r\ny\n" + call + "\n"
	fromText, fromTest := file("a.go", "a.txt"), file("a.go", "a_test.go", 1)
	fromTest.Patch = "@@ -1 +1 @@\n-w\n+x"
	whole := file("a.go", "", 1, 2, 3, 4)
	for name, c := range map[string]struct {
		first  secscan.File
		others []*secscan.Commit
		want   []int
	}{
		"an ordinary commit":                {fromText, nil, []int{2, 4}},
		"a test, another line edited":       {fromTest, nil, []int{2, 4}},
		"the other has no such file":        {fromText, []*secscan.Commit{parent(whole)}, []int{2, 4}},
		"the other has it as a test":        {fromText, []*secscan.Commit{parent(fromTest)}, []int{2, 4}},
		"the test comes first":              {fromTest, []*secscan.Commit{parent(fromText)}, []int{2, 4}},
		"the other has the first call":      {fromText, []*secscan.Commit{parent(file("a.go", "", 4))}, []int{4}},
		"the other has it under this name":  {fromText, []*secscan.Commit{parent()}, nil},
		"the other has it as other Go code": {fromText, []*secscan.Commit{parent(file("a.go", "b.go"))}, nil},
		"one of three has it as Go code":    {fromText, []*secscan.Commit{parent(whole), parent(file("a.go", "b.go"))}, nil},
		"the other cannot be compared":      {fromText, []*secscan.Commit{nil}, []int{2, 4}},
		"the other may have more files":     {fromText, []*secscan.Commit{{}}, []int{2, 4}},
		"an added call is found once":       {file("a.go", "a.txt", 2), nil, []int{2, 4}},
		"Go code before":                    {file("a.go", "b.go"), nil, nil},
		"no Go code after":                  {file("a.txt", "a.go"), nil, nil},
	} {
		lines, problem := linesIn(&merged{others: c.others, text: text}, c.first)
		slices.Sort(lines)
		assert.Equal(t, c.want, lines, name)
		assert.Empty(t, problem, name)
	}
	m := &merged{others: []*secscan.Commit{parent()}, err: secscan.ErrUnreadable}
	_, problem := linesIn(m, fromText)
	assert.Empty(t, problem)
	assert.Zero(t, m.asked, "the other parent settles it")

	lines, problem := linesIn(&merged{err: secscan.ErrUnreadable}, file("a.go", "a.txt", 3))
	assert.Equal(t, []int{3}, lines, "what was added is known")
	assert.Equal(t, "commit cccccccc renames a file that GitHub does not give", problem)
	_, problem = linesIn(&merged{err: errors.New("bad gateway")}, fromText)
	assert.Equal(t, "bad gateway", problem, "tried again")
	_, problem = linesOnTry(context.Background(), &merged{err: errors.New("bad gateway")}, fromText, true)
	assert.Contains(t, problem, "renames a file that GitHub does not give", "the last try")
	_, problem = linesOnTry(context.Background(), &merged{err: limit{}}, fromText, true)
	assert.Equal(t, "limit", problem, "says nothing about the file")
	stopped, stop := context.WithCancel(context.Background())
	stop()
	_, problem = linesOnTry(stopped, &merged{err: stopped.Err()}, fromText, true)
	assert.Equal(t, "context canceled", problem)
}

// A secret counts in every file, so another name makes none new.
func TestCheck_ARenameRepeatsNoSecret(t *testing.T) {
	lines, _ := linesIn(&merged{text: logmask.ShapeSamples()[3]}, file("a.go", "a.txt"))
	assert.Empty(t, lines)
}
