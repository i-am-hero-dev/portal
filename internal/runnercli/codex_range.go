package runnercli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// maxFileNames is how many bytes of file names are read for the range of a review.
const maxFileNames = 1 << 20

// maxListedFiles is how many files of the change the prompt names.
const maxListedFiles = 200

// rangeRule keeps a review to the change of its task. A branch that took the default
// branch in was judged for the code of others too, against the decisions of the wrong task.
const rangeRule = `What belongs to this task:
- The change under review is git diff %[1]s...%[2]s, and the way a merge commit of the branch resolved a conflict. Below, "Files of the change" names all of its files, and "Resolved conflicts" shows what was resolved by hand when there is any.
- What a merge brought in from the default branch is the work of other tasks. It was reviewed there, and what was decided there holds. This goes before every rule about blockers and earlier points: a fault in that code is no point here, whatever its severity, also when an earlier "back" named it. When it needs a fix, put it into "follow_ups" as a should or a nit, without "unfixed" and without "harm", and begin its text with "On the default branch:"; when it is lost data, a security hole or a broken main, say so right after that.
- A fault that this change causes, or the way it resolved a conflict, stays a point also when it shows in another file, and so does something the change leaves out, such as a test or a document. "where" then names the file of the change that causes it or needs it, and "what" the other one. Lost data, a security hole or a broken main that comes from a resolved conflict is such a fault.
- Name files in "where" by their path in the repo. iamhero refuses a "back" when all its points above a nit, and nits with a "harm" or a "Regression:", name only files outside that list.

`

// readRange puts the files that the task's own change touches into r.ReviewFiles. They
// stay unknown for a commit on the default branch, and when git cannot tell them: the
// review then judges as if there were no such rule.
func readRange(ctx context.Context, dir string, r *proto.Run) error {
	r.ReviewFiles, r.ReviewResolved, r.ReviewOwnResolved, r.ReviewScope = nil, "", "", proto.ReviewScope{}
	if r.ReviewBase == "" {
		return nil
	}
	// Without renames, so that both names of a moved file are there.
	files, err := fileNames(ctx, dir, "diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", r.ReviewBase+"..."+r.ReviewCommit)
	if err != nil {
		return ctx.Err()
	}
	merges, err := Git(ctx, dir, "rev-list", "--merges", r.ReviewBase+".."+r.ReviewCommit)
	if err != nil {
		return ctx.Err()
	}
	if shas := strings.Fields(merges); len(shas) > 0 {
		// A conflict that was resolved by taking the other side is not in the diff above.
		resolved, rerr := fileNames(ctx, dir, slices.Concat([]string{"show", "--remerge-diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--format="}, shas)...)
		if rerr != nil {
			return ctx.Err() // git before 2.36 has no --remerge-diff
		}
		files = append(files, resolved...)
		slices.Sort(resolved)
		r.ReviewScope.Conflicts, r.ReviewScope.Merges = slices.Compact(resolved), shas
		if len(resolved) > 0 {
			// Quoted, because the sandbox of a reviewer cannot make this diff: git writes for it.
			if r.ReviewResolved, err = resolvedDiff(ctx, dir, shas); err != nil {
				return ctx.Err()
			}
		}
		// Its own resolution apart: a review of a merge may be told to start there.
		if len(shas) > 1 && slices.Contains(shas, r.ReviewCommit) {
			if r.ReviewOwnResolved, err = resolvedDiff(ctx, dir, []string{r.ReviewCommit}); err != nil {
				return ctx.Err()
			}
		}
	}
	slices.Sort(files)
	files = slices.Compact(files)
	r.ReviewScope.Files = files
	if model.ValidReviewFiles(files) { // the hub holds the verdict to them
		r.ReviewFiles = files
	}
	return nil
}

// resolvedDiff is what the merges resolved by hand, or where to read it when it is long.
func resolvedDiff(ctx context.Context, dir string, merges []string) (string, error) {
	diff, err := gitBytes(ctx, dir, maxFixDiff, slices.Concat([]string{"show", "--remerge-diff", "--no-color", "--no-ext-diff", "--no-textconv", "--format=commit %H%n    %s"}, merges)...)
	if errors.Is(err, errOutputTooLarge) {
		return "Too long to quote here. Read them with git show --remerge-diff, one by one. Git writes for it: when the sandbox stops it, ask for approval.\n" + strings.Join(merges, "\n"), nil
	}
	return strings.ToValidUTF8(string(diff), "\uFFFD"), err
}

// fileNames runs a git command that prints names with a zero byte after each.
func fileNames(ctx context.Context, dir string, args ...string) ([]string, error) {
	out, err := gitBytes(ctx, dir, maxFileNames, args...)
	if err != nil {
		return nil, err
	}
	var names []string
	for name := range strings.SplitSeq(string(out), "\x00") {
		if name = strings.Trim(name, "\n"); name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// rangeText is the rule about what belongs to the task, "" when that is not known. It
// does not depend on whether the hub could keep the list.
func rangeText(r *proto.Run) string {
	if len(r.ReviewScope.Files) == 0 {
		return ""
	}
	return fmt.Sprintf(rangeRule, r.ReviewBase, r.ReviewCommit)
}

// rangeFiles goes with the task data: people and agents chose the names.
func rangeFiles(r *proto.Run) string {
	if len(r.ReviewScope.Files) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Files of the change:\n")
	rest := "git diff --name-only --no-renames " + r.ReviewBase + "..." + r.ReviewCommit + " shows"
	if len(r.ReviewScope.Conflicts) > 0 {
		rest = "git diff --name-only --no-renames " + r.ReviewBase + "..." + r.ReviewCommit + " and the command under \"Files resolved in a merge\" show"
	}
	listFiles(&b, r.ReviewScope.Files, rest)
	if len(r.ReviewScope.Conflicts) > 0 {
		// Apart, and in every round: a conflict resolved by taking the default branch's
		// side is in no git diff of the range, and may be among the names cut above.
		names := "git show --remerge-diff --name-only --no-renames --format= " + strings.Join(r.ReviewScope.Merges, " ")
		b.WriteString("Files resolved in a merge (part of the change above; all of them: " + names + "; how: the same without --name-only. Git writes for it: when the sandbox stops it, ask for approval):\n")
		listFiles(&b, r.ReviewScope.Conflicts, names+" shows")
	}
	if r.ReviewResolved != "" && (r.ReviewFix == "" || r.ReviewFixOmitted) { // a quoted fix has them
		b.WriteString("Resolved conflicts:\n" + r.ReviewResolved + "\n\n")
	}
	if r.ReviewOwnResolved != "" {
		b.WriteString("Resolved by the commit under review itself:\n" + r.ReviewOwnResolved + "\n\n")
	}
	return b.String()
}

// tellRange reports the files to the hub, which holds the verdict to them. Without them
// it takes every verdict, so a report that failed does not stop the review. An empty list
// is told too: it takes back what an earlier try of the run said.
func (l *Loop) tellRange(ctx context.Context, r *proto.Run) {
	files := append([]string{}, r.ReviewFiles...)
	if _, err := l.Hub.Report(ctx, r.ID, &proto.Report{State: model.RunPreparing, KeeperSession: true, ReviewFiles: files}); err != nil {
		l.Log.Warn("the hub does not know which files the review is about", zap.String("run", r.ID), zap.Error(err))
	}
}

// listFiles names up to maxListedFiles of files, and how to read the rest.
func listFiles(b *strings.Builder, files []string, rest string) {
	for _, f := range files[:min(maxListedFiles, len(files))] {
		b.WriteString("- " + oneLine(f, model.MaxReviewFileName) + "\n")
	}
	if more := len(files) - maxListedFiles; more > 0 {
		fmt.Fprintf(b, "and %d more, which %s\n", more, rest)
	}
	b.WriteString("\n")
}
