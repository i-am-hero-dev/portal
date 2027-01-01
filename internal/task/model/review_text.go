package model

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// Text is the finding in one line: [severity] where: what → fix.
func (p *ReviewPoint) Text() string {
	var b strings.Builder
	again := ""
	if p.Unfixed { // true in any round, "still open" would not be
		again = ", repeated"
	}
	fmt.Fprintf(&b, "[%s%s] ", p.Severity, again)
	if p.Where != "" {
		fmt.Fprintf(&b, "%s: ", p.Where)
	}
	if p.AgainAfter != "" {
		fmt.Fprintf(&b, "again after %s: ", p.AgainAfter)
	}
	b.WriteString(p.What)
	if p.Reached != "" {
		fmt.Fprintf(&b, " (reached: %s)", p.Reached)
	}
	if p.CoveredBy != "" {
		fmt.Fprintf(&b, " (covered by %s)", p.CoveredBy)
	}
	if p.Fix != "" {
		fmt.Fprintf(&b, " → %s", p.Fix)
	}
	return b.String()
}

// Markdown keeps the interactive length check strict before work is filed.
func (r *Review) Markdown() string {
	return r.renderReview(r.FollowUpTask != "")
}

// CommentMarkdown also fits unattended checks that have no task key yet.
func (r *Review) CommentMarkdown() string {
	return r.renderReview(true)
}

func (r *Review) renderReview(fit bool) string {
	var lines strings.Builder
	var nits, work, filed, keys []string
	for _, p := range r.FollowUps {
		line := "- " + p.Text()
		if p.Destination != "" && p.Destination != r.FollowUpTask && p.CoveredBy == "" {
			line += " (in " + p.Destination + ")"
		}
		line += "\n"
		lines.WriteString(line)
		if p.Severity == SeverityNit {
			nits = append(nits, line)
		} else if p.Destination != "" {
			filed = append(filed, line)
			if p.Destination != r.FollowUpTask && !slices.Contains(keys, p.Destination) {
				keys = append(keys, p.Destination)
			}
		} else {
			work = append(work, line)
		}
	}
	full := r.markdown(lines.String())
	if !fit || len(r.FollowUps) == 0 || utf8.RuneCountInString(full) <= MaxCommentBodyLength {
		return full
	}

	// Reserve every section outside the follow-up list before choosing previews.
	room := MaxCommentBodyLength - utf8.RuneCountInString(r.markdown(""))
	lines.Reset()
	pending := len(work)
	work = append(work, filed...)
	if len(keys) > 0 {
		links := "Also in " + strings.Join(keys, ", ") + "\n"
		if size := utf8.RuneCountInString(links); size <= room {
			lines.WriteString(links)
			room -= size
		}
	}
	reserved := lines.Len()
	// The note is left out when even it does not fit: the card has every finding.
	limitNote := room
	note := func(left int) string {
		text := fmt.Sprintf("%d more findings are on the review card.\n", left)
		if left == 1 {
			text = "1 more finding is on the review card.\n"
		}
		if left == 0 || utf8.RuneCountInString(text) > limitNote {
			return ""
		}
		return text
	}
	if len(filed) > 0 {
		mandatory := strings.Join(nits, "") + strings.Join(work[:pending], "")
		if size := utf8.RuneCountInString(mandatory); size <= room && size+len(note(len(filed))) > room {
			return r.markdown(lines.String() + mandatory)
		}
	}
	available := room - len(note(len(work)))
	if len(nits) > 0 && utf8.RuneCountInString(strings.Join(nits, "")) > available {
		hint := fmt.Sprintf("See the review card for all %d nits in full.\n", len(nits))
		limit := (available-len(hint))/len(nits) - 2
		if limit < len("- [nit] ") {
			return r.markdown(lines.String() + note(len(r.FollowUps)))
		}
		lines.WriteString(hint)
		for i, line := range nits {
			if text := []rune(line); len(text) > limit+2 {
				nits[i] = string(text[:limit]) + "…\n"
			}
		}
	}
	for _, line := range nits {
		lines.WriteString(line)
	}
	room -= utf8.RuneCountInString(lines.String()[reserved:])
	left := len(work)
	limitNote = room
	for _, line := range work {
		size := utf8.RuneCountInString(line)
		if size+len(note(left-1)) > room {
			continue
		}
		lines.WriteString(line)
		room -= size
		limitNote = room
		left--
	}
	lines.WriteString(note(left))
	return r.markdown(lines.String())
}

// ToFile selects work after verdict reconciliation. The offset is in the original
// list, including nits, so that a later pass can file just the new findings.
func (r *Review) ToFile(offset int) []ReviewPoint {
	var work []ReviewPoint
	for _, p := range r.FollowUps[offset:] {
		if p.Severity != SeverityNit && p.Destination == "" {
			work = append(work, p)
		}
	}
	return work
}

func (r *Review) markdown(lines string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**review: %s**%s — %s\n", r.Verdict, r.void(), r.Summary)
	for i := range r.Points {
		fmt.Fprintf(&b, "\n%d. %s", i+1, r.Points[i].Text())
	}
	if len(r.Points) > 0 {
		b.WriteString("\n")
	}
	if r.WaitsFor != nil {
		fmt.Fprintf(&b, "\nAsks to wait for %s before more work\n", r.WaitsFor.Words())
	}
	if len(r.FollowUps) > 0 {
		in := ""
		if r.FollowUpTask != "" {
			in = " in " + r.FollowUpTask
			if slices.ContainsFunc(r.FollowUps, func(p ReviewPoint) bool { return p.Severity != SeverityNit }) && slices.ContainsFunc(r.FollowUps, func(p ReviewPoint) bool { return p.Severity == SeverityNit }) {
				in = " (work in " + r.FollowUpTask + ", nits stay here)"
			}
		}
		fmt.Fprintf(&b, "\nFollow-ups%s, no reason to send this task back:\n", in)
		b.WriteString(lines)
	}
	if len(r.Answers) > 0 {
		b.WriteString("\nScenarios:\n")
		for i := range r.Answers {
			fmt.Fprintf(&b, "- %s %s: %s\n", r.Answers[i].ID, r.Answers[i].Result, r.Answers[i].Evidence)
		}
	}
	for _, s := range []struct {
		title string
		items []string
	}{{"Checked", r.Checked}, {"Not checked", r.NotChecked}} {
		if len(s.items) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n%s:\n", s.title)
		for _, it := range s.items {
			fmt.Fprintf(&b, "- %s\n", it)
		}
	}
	return b.String()
}

// WhyVoid is why an ok does not count, "" when it does. An ok about a commit of main alone
// counts, for the release of that commit.
func (r *Review) WhyVoid() string {
	switch {
	case r.Verdict != ReviewOK || r.Accepts():
		return ""
	case r.ReviewerUnknown:
		return "reviewer not known"
	case r.Over:
		return "its review was over"
	case r.BackStays:
		return "another reviewer's back stands"
	case r.About != "":
		return ""
	case r.Foreign:
		return "its commit is not the work under review"
	}
	return "it stands beside another verdict"
}

// void is the note beside the verdict in the comment.
func (r *Review) void() string {
	if why := r.WhyVoid(); why != "" {
		return " (does not count: " + why + ")"
	}
	if r.Verdict == ReviewOK && r.About != "" {
		return " (counts only for the release of its commit)"
	}
	return ""
}

// MarkFiled leaves covered findings and earlier destinations intact.
func (r *Review) MarkFiled(key string) {
	if key == "" {
		return
	}
	if r.FollowUpTask == "" {
		r.FollowUpTask = key
	}
	r.FollowUps = slices.Clone(r.FollowUps)
	for i := range r.FollowUps {
		p := &r.FollowUps[i]
		if p.Severity != SeverityNit && p.Destination == "" {
			p.Destination = key
		}
	}
}
