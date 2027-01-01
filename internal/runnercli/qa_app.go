package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"iamhero.dev/internal/browserwalk"
	"iamhero.dev/internal/runner/proto"
)

// WalkImage is the browser image with the program browserwalk in it.
const WalkImage = "iamhero/verify-browser:3"

// canWalk tells whether this machine can take a QA run. A round that is queued for a
// runner without Docker or one of the two images would end as one that could not be done,
// so such a runner does not list the pipeline.
func (d *Doctor) canWalk(ctx context.Context, cfg *Config) bool {
	if cfg.SandboxRuntime() != SandboxDocker {
		return false
	}
	for _, image := range []string{WalkImage, AgentImage} {
		if _, err := d.Run(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", image); err != nil {
			return false
		}
	}
	return true
}

// qaApp is a throwaway app of one QA run with a browser signed in as each role. It has two closed
// networks: app with databases, app with browser. So the browser reaches no database, and the
// walker, who is in neither, reaches the browser through files only.
type qaApp struct {
	v    *verifier
	run  *proto.Run
	repo string // the clone at the commit
	desk string // shared by the browser and the walker
	out  string // the browser writes it, the walker does not see it

	undo []func() // the last one first
}

// name begins all containers and networks of the run; a crash is swept by it.
func (q *qaApp) name() string { return checkPrefix + strings.ToLower(q.run.ID) + "-qa" }

// down removes what this run made, and nothing of another. Each step has a time of its
// own: the context of the run may be over.
func (q *qaApp) down() {
	for i := len(q.undo) - 1; i >= 0; i-- {
		q.undo[i]()
	}
	q.undo = nil
}

func (q *qaApp) docker(args ...string) func() {
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if out, code, err := q.v.dockerRun(ctx, args...); err != nil || code != 0 {
			q.v.say("-- docker %s: %v %s\n", strings.Join(args, " "), err, tail(out, 300))
		}
	}
}

// plan reads how the app of the commit is built and started, from that commit.
func (q *qaApp) plan() (*VerifyPlan, error) {
	rc, err := readRecipe(filepath.Join(q.repo, RecipeDir))
	if err != nil {
		return nil, err
	}
	if rc.Verify == nil || rc.Verify.Browser == nil || len(rc.Verify.Browser.Build) == 0 {
		return nil, fmt.Errorf("%s/run.yaml has no verify.browser with a build: nobody knows how to start the app", RecipeDir)
	}
	b := *rc.Verify.Browser
	p := &VerifyPlan{
		Folder: q.repo, Checkout: q.repo, Ref: q.run.QA.SHA, Source: "run.yaml", Where: WhereContainer, Image: rc.Verify.Image,
		Generate: rc.Verify.Generate, Commands: b.Build, Timeout: rc.Verify.Timeout, Browser: &b,
	}
	return p, p.fill()
}

// up builds the app, starts it and signs every role in. It returns what the app said
// about each role; nobody has looked at that yet. gone is closed when the browser ends.
func (q *qaApp) up(ctx context.Context) (said []browserwalk.SignedIn, gone <-chan struct{}, err error) {
	p, err := q.plan()
	if err != nil {
		return nil, nil, err
	}
	if err = q.build(ctx, p); err != nil {
		return nil, nil, err
	}
	app, err := q.v.bringUp(ctx, p, q.name(), nil)
	net := q.name() + "-walk"
	q.undo = append(q.undo, q.docker("network", "rm", net), app.cleanup)
	if err != nil {
		return nil, nil, fmt.Errorf("start the app: %w", err)
	}
	if err = createNetwork(ctx, q.v.dockerRun, net, addressesToAvoid(ctx, q.v.Avoid...)); err != nil {
		return nil, nil, err
	}
	id, err := q.appContainer(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	if err = q.must(ctx, "network", "connect", "--alias", app.host, net, id); err != nil {
		return nil, nil, err
	}
	gone, err = q.browser(ctx, p, "http://"+app.host+":"+strconv.Itoa(p.Browser.Port), net)
	if err != nil {
		return nil, nil, err
	}
	said, err = q.identities(ctx, gone)
	if err != nil {
		err = fmt.Errorf("%w\napp output (last lines):\n%s", err, tail(app.logs(), 1500))
	}
	return said, gone, err
}

func (q *qaApp) build(ctx context.Context, p *VerifyPlan) error {
	if err := q.v.preflight(ctx, p); err != nil {
		return err
	}
	q.v.fillModCache(ctx, p)
	res, rep := VerifyResult{Pass: true}, strings.Builder{}
	for _, cmds := range [][]string{p.Generate, p.Commands} {
		if err := q.v.commands(ctx, p, cmds, &res, &rep); err != nil {
			return err
		}
		if !res.Pass {
			return errors.New("the app of the commit does not build:\n" + tail(rep.String(), 2000))
		}
	}
	return nil
}

func (q *qaApp) must(ctx context.Context, args ...string) error {
	out, code, err := q.v.dockerRun(ctx, args...)
	if err == nil && code != 0 {
		err = errors.New(strings.TrimSpace(tail(out, 300)))
	}
	if err != nil {
		return fmt.Errorf("docker %s: %w", args[0], err)
	}
	return nil
}

// appContainer is the container that serves the app.
func (q *qaApp) appContainer(ctx context.Context, p *VerifyPlan) (string, error) {
	if p.Browser.Compose == "" {
		return q.name(), nil // see bringUp
	}
	out, code, err := q.v.dockerRun(ctx, "ps", "-q", "--filter", "label=com.docker.compose.project="+q.name(), "--filter", "label=com.docker.compose.service="+p.Browser.Service)
	if err != nil {
		return "", fmt.Errorf("find the app: %w", err)
	}
	ids := strings.Fields(out)
	if code != 0 || len(ids) != 1 {
		return "", fmt.Errorf("the service %s has %d running containers, not one", p.Browser.Service, len(ids))
	}
	return ids[0], nil
}

// browser starts the browser next to the app.
func (q *qaApp) browser(ctx context.Context, p *VerifyPlan, base, net string) (<-chan struct{}, error) {
	roles := make([]browserwalk.Role, 0, len(q.run.QA.Roles))
	for _, r := range q.run.QA.Roles {
		roles = append(roles, browserwalk.Role(r))
	}
	list, err := json.Marshal(roles)
	if err != nil {
		return nil, fmt.Errorf("encode the roles: %w", err)
	}
	name := q.name() + "-browser"
	q.undo = append(q.undo, q.docker("rm", "-f", "-v", name))
	err = q.must(ctx, "run", "-d", "--name", name, "--network", net, "--init", "--memory", "2g", "--pids-limit", "1024",
		"--oom-score-adj", checkOOMScore, "--cap-drop", "ALL", "--security-opt", "no-new-privileges:true",
		"-u", strconv.Itoa(os.Getuid())+":"+strconv.Itoa(os.Getgid()), "-e", "HOME=/tmp",
		"-v", q.out+":/out", "-v", q.desk+":/desk", "--entrypoint", "browserwalk", WalkImage,
		"-base", base, "-ready", p.Browser.Ready, "-wait", (p.Browser.Timeout / 2).String(), "-roles", string(list))
	if err != nil {
		return nil, err
	}
	gone := make(chan struct{})
	go func() {
		if _, _, werr := q.v.dockerRun(ctx, "wait", name); werr == nil {
			close(gone)
		}
	}()
	return gone, nil
}

// used is nil when the browser did a step for every role. The walker can write that it
// walked; it cannot write here.
func (q *qaApp) used() error {
	steps := map[string]int{}
	raw, err := os.ReadFile(filepath.Join(q.out, browserwalk.StepsFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read what the browser did: %w", err)
	}
	if err == nil {
		if err = json.Unmarshal(raw, &steps); err != nil {
			return fmt.Errorf("read what the browser did: %w", err)
		}
	}
	for _, r := range q.run.QA.Roles {
		if steps[r.Name] == 0 {
			return &badResult{why: "the browser did not one step as the role " + r.Name + ": walk the app as this role"}
		}
	}
	return nil
}

// identities waits for what the browser writes when it has tried every sign-in.
func (q *qaApp) identities(ctx context.Context, gone <-chan struct{}) ([]browserwalk.SignedIn, error) {
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		raw, err := os.ReadFile(filepath.Join(q.out, browserwalk.IdentitiesFile))
		if err == nil {
			var said []browserwalk.SignedIn
			if err = json.Unmarshal(raw, &said); err != nil {
				return nil, fmt.Errorf("read who is signed in: %w", err)
			}
			return said, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read who is signed in: %w", err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-gone:
			return nil, errors.New("the browser ended before anybody was signed in: " + strings.TrimSpace(tail(q.v.logsOf("logs", "--tail", "20", q.name()+"-browser")(), 600)))
		case <-tick.C:
		}
	}
}
