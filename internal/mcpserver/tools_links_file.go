package mcpserver

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// Values of LinkIO.State.
const (
	fileReading = "reading" // the background read has not answered yet
	fileReady   = "ready"
	fileFailed  = "failed"
)

// addLinkFiles says of each linked repo file which file it is and, where the
// files are read, whether there is a copy and where to get it. out are the
// links of t in the same order. A storage error leaves the state out: get_task
// must not fail for it.
func (s *Server) addLinkFiles(ctx context.Context, t *model.Task, out []LinkIO) {
	if len(model.FileKeys(t.Links)) == 0 {
		return
	}
	for i := range out {
		if f, ok := t.Links[i].RepoFile(); ok {
			out[i].Repo, out[i].SHA, out[i].Path = f.Repo, f.SHA, f.Path
		}
	}
	if s.cfg.RepoFiles == nil {
		return
	}
	stored, err := s.cfg.RepoFiles.OfTask(ctx, t)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("linked repo files", zap.String("task", t.Key), zap.Error(err))
		return
	}
	for i := range out {
		f, ok := t.Links[i].RepoFile()
		if !ok {
			continue
		}
		file := stored[f.Key()]
		switch {
		case file == nil:
			out[i].State = fileReading
		case !file.Ready():
			out[i].State, out[i].Problem = fileFailed, file.Problem
		default:
			out[i].State, out[i].SHA = fileReady, file.SHA
			if out[i].DownloadURL, err = s.cfg.RepoFiles.DownloadURL(file); err != nil {
				logctx.L(ctx, s.cfg.Logger).Warn("download link of a repo file", zap.String("task", t.Key), zap.Error(err))
			}
		}
	}
}
