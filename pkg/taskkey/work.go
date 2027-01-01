package taskkey

import (
	"strings"
)

// OfWork returns the tasks of the project that a commit is the work of: the keys in
// brackets at the end of its title, as in "fix: x (<KEY>)" or "(<KEY>, <KEY>)". The
// number of the pull request that GitHub puts after them is passed over. Brackets with
// anything else in them, such as "(<KEY> at 15:35)", only mention a task.
func OfWork(message, projectKey string) []string {
	title, _, _ := strings.Cut(message, "\n")
	var out []string
	for title = strings.TrimSpace(title); strings.HasSuffix(title, ")"); title = strings.TrimSpace(title) {
		open := strings.LastIndex(title, "(")
		if open < 0 {
			break
		}
		inside := title[open+1 : len(title)-1]
		title = title[:open]
		if isPRNumber(inside) {
			continue
		}
		keys := strings.FieldsFunc(inside, func(r rune) bool { return r == ',' || r == ' ' })
		for i := range keys {
			key, ok := Normalize(keys[i])
			if !ok {
				return out
			}
			keys[i] = key
		}
		if len(keys) == 0 {
			break
		}
		for _, key := range keys {
			if strings.HasPrefix(key, strings.ToUpper(projectKey)+"-") {
				out = append(out, key)
			}
		}
	}
	return out
}

// OfTitle returns the tasks that the title of a commit gives it to: those of OfWork,
// else those of the scope, as in "fix(<KEY>): x", else the key at the start. A key
// anywhere else in the title only mentions a task.
func OfTitle(message, projectKey string) []string {
	title, _, _ := strings.Cut(message, "\n")
	title = strings.TrimSpace(title)
	if keys := OfWork(title, projectKey); len(keys) > 0 {
		return keys
	}
	if scope, _, ok := strings.Cut(title, ": "); ok {
		if keys := OfWork(strings.TrimSuffix(scope, "!"), projectKey); len(keys) > 0 {
			return keys
		}
		if keys := OfWork("("+scope+")", projectKey); len(keys) > 0 { // "<KEY>, <KEY>: x"
			return keys
		}
	}
	if first := First(title, projectKey); first != "" && strings.HasPrefix(strings.ToUpper(strings.TrimLeft(title, "[( ")), first) {
		return []string{first}
	}
	return nil
}

// OfCommit returns the tasks whose work a commit most likely is, for a commit that no
// branch or pull request ties to a task: those of OfTitle, else every key that OfMessage
// finds. None for the merge of a pull request: its title only repeats what people wrote,
// and whose work it is the branch and the commits of the pull request tell.
func OfCommit(message, projectKey string) []string {
	title, _, _ := strings.Cut(message, "\n")
	if IsPRMerge(strings.TrimSpace(title)) {
		return nil
	}
	if keys := OfTitle(message, projectKey); len(keys) > 0 {
		return keys
	}
	return OfMessage(message, projectKey)
}

// IsPRMerge: title is the one that GitHub gives to the merge or the squash of a pull
// request. Whose work such a commit is, that pull request tells, not its title.
func IsPRMerge(title string) bool {
	if strings.HasPrefix(title, "Merge pull request #") {
		return true
	}
	open := strings.LastIndex(title, "(#")
	return open >= 0 && strings.HasSuffix(title, ")") && isPRNumber(title[open+1:len(title)-1])
}

func isPRNumber(s string) bool {
	number, ok := strings.CutPrefix(s, "#")
	return ok && number != "" && strings.Trim(number, "0123456789") == ""
}
