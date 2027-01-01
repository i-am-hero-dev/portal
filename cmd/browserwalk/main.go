// Package main is browserwalk, the second program of the verify-browser image: it signs
// each role of a running app in and then does what a walker asks for, see
// internal/browserwalk. It ends when it is stopped. Exit 2: it could not run.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/browsercheck"
	"iamhero.dev/internal/browserwalk"
)

func main() {
	var cfg browserwalk.Config
	var ready, roles string
	var wait time.Duration
	flag.StringVar(&cfg.Base, "base", "", "address of the running app, e.g. http://app:3000")
	flag.StringVar(&cfg.Chrome, "chrome", "/usr/bin/chromium", "Chromium binary")
	flag.StringVar(&cfg.OutDir, "out", "/out", "folder for identities.json")
	flag.StringVar(&cfg.Desk, "desk", "/desk", "folder shared with the walker")
	flag.StringVar(&roles, "roles", "[]", `JSON: [{"name":"owner","login":"/demo"}]`)
	flag.StringVar(&ready, "ready", "/", "path polled until the app answers below 500")
	flag.DurationVar(&wait, "wait", 5*time.Minute, "how long to wait for -ready")
	flag.Parse()
	log := zap.Must(zap.NewProduction())
	if err := run(&cfg, roles, ready, wait); err != nil {
		log.Error("the walk cannot go on", zap.Error(err))
		os.Exit(2)
	}
}

func run(cfg *browserwalk.Config, roles, ready string, wait time.Duration) error {
	if err := json.Unmarshal([]byte(roles), &cfg.Roles); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := browsercheck.WaitReady(ctx, cfg.Base, ready, wait); err != nil {
		return err
	}
	return browserwalk.Run(ctx, cfg)
}
