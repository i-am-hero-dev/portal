package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"iamhero.dev/internal/assistant/protocol"
)

// unsafeName matches characters that do not belong in a file name here;
// the hub already checked the files, this only keeps paths plain.
var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// writeFiles saves the turn's attachments under dir/attachments and
// returns the prompt with a note naming them. The model opens them with
// the CLI's Read tool, which shows images and PDFs as content; the folder
// is the turn's temp dir and is removed when the turn ends.
func writeFiles(dir, prompt string, files []protocol.File) (string, error) {
	if len(files) == 0 {
		return prompt, nil
	}
	att := filepath.Join(dir, "attachments")
	if err := os.Mkdir(att, 0o700); err != nil {
		return "", fmt.Errorf("attachments dir: %w", err)
	}
	var b strings.Builder
	if strings.TrimSpace(prompt) == "" {
		prompt = "Look at the attached files."
	}
	b.WriteString(prompt)
	b.WriteString("\n\nThe user attached these files; open each one with the Read tool before answering:\n")
	for i, f := range files {
		name := strings.Trim(unsafeName.ReplaceAllString(filepath.Base(f.Name), "_"), "._")
		if name == "" {
			name = "file"
		}
		name = strconv.Itoa(i+1) + "-" + name // unique even when names repeat
		p := filepath.Join(att, name)
		if err := os.WriteFile(p, f.Data, 0o600); err != nil {
			return "", fmt.Errorf("write %s: %w", name, err)
		}
		b.WriteString("- " + p + "\n")
	}
	return b.String(), nil
}
