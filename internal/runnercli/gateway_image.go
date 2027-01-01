package runnercli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/i-am-hero-dev/agents/transport"
	"go.uber.org/zap"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// The build receives only these files. No checkout, task input, tokens or
// host Go installation are needed. Keep the module checksums in sync.
const gatewayModule = "github.com/i-am-hero-dev/agents"
const gatewayVersion = "v0.0.15"

// GatewayImage is the versioned tag shared by both sandbox runtimes.
const GatewayImage = "agents/gateway:" + gatewayVersion
const gatewaySums = `github.com/i-am-hero-dev/agents v0.0.15 h1:mvpK05W05+bN4ZvKTVwleM2M/tfk3elLRfEz4TSZe0I=
github.com/i-am-hero-dev/agents v0.0.15/go.mod h1:vCQb3QBASTjkyG8RoGFkvyUG18zGOBGefD1wR5ho9gA=
`
const gatewayRecipe = `FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags="-s -w" -o /cag-gateway github.com/i-am-hero-dev/agents/cmd/cag-gateway
FROM gcr.io/distroless/static:nonroot
COPY --from=build /cag-gateway /cag-gateway
USER 65532:65532
EXPOSE 3128
ENTRYPOINT ["/cag-gateway"]
`

var gatewayBuild = make(chan struct{}, 1)

func gatewayTool(runtime string) string {
	if runtime == SandboxApple {
		return "container"
	}
	return "docker"
}

func gatewayPresent(ctx context.Context, tool, image string) bool {
	if tool == "docker" {
		ok, err := (transport.Engine{}).ImageExists(ctx, image)
		return err == nil && ok
	}
	_, err := runProbe(ctx, tool, "image", "inspect", image)
	return err == nil
}

func gatewayFailureFile(data, tool string) string {
	return filepath.Join(data, "gateway-"+tool+"-"+gatewayVersion+".failed")
}

// ensureGateway serializes cold starts. Waiting runs recheck the image
// after the builder finishes, including after a runtime cache prune.
func ensureGateway(ctx context.Context, runtime, data, image string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	select {
	case gatewayBuild <- struct{}{}:
		defer func() { <-gatewayBuild }()
	case <-ctx.Done():
		return ctx.Err()
	}
	tool := gatewayTool(runtime)
	marker := gatewayFailureFile(data, tool)
	if !gatewayPresent(ctx, tool, image) {
		err := buildGateway(ctx, tool, image)
		if err == nil && !gatewayPresent(ctx, tool, image) {
			err = errors.New("image missing after build")
		}
		if err != nil {
			if data != "" && !errors.Is(ctx.Err(), context.Canceled) {
				if e := os.WriteFile(marker, []byte("failed\n"), 0600); e != nil {
					zap.L().Warn("record gateway failure", zap.Error(e))
				}
			}
			return fmt.Errorf("build %s with %s: %w", image, tool, err)
		}
	}
	if data != "" {
		if err := os.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
			zap.L().Warn("clear gateway failure", zap.Error(err))
		}
	}
	return nil
}

func buildGateway(ctx context.Context, tool, image string) error {
	dir, err := os.MkdirTemp("", "runner-gateway-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	mod := "module gateway-build\n\ngo 1.27\n\nrequire " + gatewayModule + " " + gatewayVersion + "\n"
	for name, content := range map[string]string{"Dockerfile": gatewayRecipe, "go.mod": mod, "go.sum": gatewaySums} {
		if err = os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			return err
		}
	}
	cmd := exec.CommandContext(ctx, tool, "build", "-t", image, ".") //nolint:gosec // fixed runtime and image
	cmd.Dir = dir
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		zap.L().Warn("gateway build failed", zap.String("tool", tool), zap.ByteString("output", out[max(0, len(out)-1500):]))
		return err
	}
	return nil
}

func (d *Doctor) gatewayCheck(ctx context.Context, cfg *Config) model.Check {
	tool := gatewayTool(cfg.SandboxRuntime())
	check := model.Check{Name: "sandbox gateway", Level: model.CheckOK, Detail: GatewayImage}
	if _, err := d.Run(ctx, tool, "image", "inspect", GatewayImage); err == nil {
		return check
	}
	check.Level = model.CheckWarn
	check.Detail = GatewayImage + " missing; first sandbox run will build it"
	if _, err := os.Stat(gatewayFailureFile(cfg.DataDir, tool)); err == nil {
		check.Level = model.CheckFail
		check.Detail = tool + " failed to build " + GatewayImage
		check.Fix = "Check the runner log, container builder and access to the base images and Go module proxy. Retry the run."
	}
	return check
}

// A cold build can outlast the initial lease. The host checks the lease
// again before creating the session.
func (l *Loop) prepareKeeperGateway(ctx context.Context, r *proto.Run) error {
	build, cancel := context.WithCancel(ctx)
	defer cancel()
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	done := make(chan error, 1)
	go func() { done <- ensureGateway(build, SandboxDocker, l.Cfg.DataDir, GatewayImage) }()
	for {
		select {
		case err := <-done:
			return err
		case <-tick.C:
			beat, end := context.WithTimeout(build, 5*time.Second)
			reply, err := l.keepers.hub.Readopt(beat, r.ID, r.LeaseEpoch)
			end()
			if err != nil || reply.Cancel {
				cancel()
				<-done
				if err != nil {
					return err
				}
				return ErrRunGone
			}
		}
	}
}

// startSandbox ensures the gateway before Up can pull a missing tag.
func (a *AgentRun) startSandbox(ctx context.Context, box agentBox, image string) error {
	if err := ensureGateway(ctx, a.Runtime, a.DataDir, image); err != nil {
		return err
	}
	var err error
	if d, ok := box.(transport.DockerSandbox); ok {
		err = readyBox(ctx, dockerCLI, &d, cmp.Or(a.Log, zap.NewNop()))
	}
	if err == nil {
		err = box.Up(ctx)
	}
	if err != nil {
		// Up may have made the network and gateway before it failed: remove
		// them, or every failed start leaves a VM running.
		dctx, dcancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer dcancel()
		if derr := box.Down(dctx); derr != nil && a.Log != nil {
			a.Log.Warn("sandbox down after a failed up", zap.Error(derr))
		}
		return fmt.Errorf("sandbox up: %w", err)
	}
	return nil
}
