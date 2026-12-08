// Package main is browsercheck, the program inside the verify-browser image
// (HERO-303): it checks the pages of a running app in headless Chromium
// over CDP and writes result.json plus one screenshot per page, width and
// theme into -out. Exit 0: no problems; 1: problems found (the agent gets
// them); 2: the check could not run (the runner's error, not the agent's).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/browsercheck"
)

func main() {
	var cfg browsercheck.Config
	var pages string
	flag.StringVar(&cfg.Base, "base", "", "address of the running app, e.g. http://app:3000")
	flag.StringVar(&pages, "pages", "/", "comma-separated paths to check")
	flag.StringVar(&cfg.OutDir, "out", "/out", "folder for result.json and screenshots")
	flag.StringVar(&cfg.Axe, "axe", "/opt/axe/axe.min.js", "axe-core script; empty = no axe rules")
	flag.StringVar(&cfg.Chrome, "chrome", "", "Chromium binary; empty = look it up")
	flag.DurationVar(&cfg.PageTimeout, "page-timeout", 45*time.Second, "limit for one page view")
	flag.StringVar(&cfg.LoginPost, "login-post", "", "path POSTed once to sign a test user in before the pages; empty = signed out")
	var ready string
	var wait time.Duration
	flag.StringVar(&ready, "ready", "", "path polled until the app answers below 500; empty = no wait")
	flag.DurationVar(&wait, "wait", 5*time.Minute, "how long to wait for -ready")
	flag.Parse()
	for _, p := range strings.Split(pages, ",") {
		if p = strings.TrimSpace(p); p != "" {
			cfg.Pages = append(cfg.Pages, p)
		}
	}
	log := zap.Must(zap.NewProduction())
	os.Exit(run(&cfg, ready, wait, log))
}

func run(cfg *browsercheck.Config, ready string, wait time.Duration, log *zap.Logger) int {
	defer func() { _ = log.Sync() }()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if ready != "" {
		if err := browsercheck.WaitReady(ctx, cfg.Base, ready, wait); err != nil {
			// The app never came up: that is the agent's to fix, so it is a
			// finding (exit 1), not the runner's error.
			log.Info("problem", zap.String("kind", "start"), zap.String("detail", err.Error()))
			return writeStartProblem(cfg.OutDir, err, log)
		}
	}
	res, err := browsercheck.Run(ctx, cfg)
	if err != nil {
		log.Error("browser check could not run", zap.Error(err))
		return 2
	}
	b, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		log.Error("encode result", zap.Error(err))
		return 2
	}
	if err := os.WriteFile(filepath.Join(cfg.OutDir, "result.json"), b, 0o600); err != nil {
		log.Error("write result", zap.Error(err))
		return 2
	}
	for _, v := range res.Views {
		for _, p := range v.Problems {
			log.Info("problem", zap.String("page", v.Path), zap.Int("width", v.Width), zap.String("theme", v.Theme),
				zap.String("kind", p.Kind), zap.String("detail", p.Detail))
		}
	}
	if !res.Pass {
		return 1
	}
	return 0
}

// writeStartProblem records an app that never answered as the only finding.
func writeStartProblem(outDir string, cause error, log *zap.Logger) int {
	res := browsercheck.Result{Views: []browsercheck.View{{Path: "(start)",
		Problems: []browsercheck.Problem{{Kind: "start", Detail: cause.Error()}}}}}
	b, err := json.MarshalIndent(res, "", "  ")
	if err == nil {
		err = os.MkdirAll(outDir, 0o750)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(outDir, "result.json"), b, 0o600)
	}
	if err != nil {
		log.Error("write result", zap.Error(err))
		return 2
	}
	return 1
}
