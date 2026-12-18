package runnercli

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// The repo's compose file runs the agent's code with Docker on the runner's
// host. checkCompose refuses everything that would reach past the run
// folder or out of the isolated network; composeOverride then pins every
// service to that network with no published ports. The file itself is read
// from the default branch (the agent cannot loosen it), but the folder it
// binds from is the agent's, so the bind sources are checked again in the
// run folder at start (checkBindSources).

// refusedServiceKeys reach the host or its kernel, or pull files from
// outside the compose file.
var refusedServiceKeys = []string{
	"privileged", "network_mode", "pid", "ipc", "uts", "userns_mode", "cap_add", "devices",
	"device_cgroup_rules", "security_opt", "sysctls", "cgroup_parent", "secrets", "configs",
	"extends", "volumes_from", "runtime", "gpus", "isolation", "external_links", "storage_opt",
	"cgroup", "provider", "post_start", "pre_stop",
}

// refusedTopKeys: secrets and configs (no secrets in a check), include (other
// files, maybe outside the repo).
var refusedTopKeys = []string{"secrets", "configs", "include"}

// composeInfo is what the runner needs from a checked compose file.
type composeInfo struct {
	Services []string
	// Built are the services with a build: their RUN steps run the agent's
	// code too, so the override builds them with no network.
	Built map[string]bool
	// Paths are the repo-relative paths the file binds or reads (bind
	// sources, env files, build contexts), for checkBindSources.
	Paths []string
}

// checkCompose parses a compose file and refuses what the isolation cannot
// allow; the error names the service and the key.
func checkCompose(data []byte) (composeInfo, error) {
	var f map[string]any
	if err := yaml.Unmarshal(data, &f); err != nil {
		return composeInfo{}, fmt.Errorf("compose: %w", err)
	}
	for _, k := range refusedTopKeys {
		if _, ok := f[k]; ok {
			return composeInfo{}, fmt.Errorf("compose: top-level %s is not allowed in the browser check", k)
		}
	}
	if err := checkTopResources(f); err != nil {
		return composeInfo{}, err
	}
	services, _ := f["services"].(map[string]any)
	if len(services) == 0 {
		return composeInfo{}, fmt.Errorf("compose: no services")
	}
	info := composeInfo{Built: map[string]bool{}}
	for name, raw := range services {
		if !serviceNameRe.MatchString(name) {
			return composeInfo{}, fmt.Errorf("compose: service name %q: lower-case letters, digits, - and _", name)
		}
		svc, _ := raw.(map[string]any)
		paths, err := checkService(name, svc)
		if err != nil {
			return composeInfo{}, err
		}
		info.Services = append(info.Services, name)
		if _, ok := svc["build"]; ok {
			info.Built[name] = true
		}
		info.Paths = append(info.Paths, paths...)
	}
	sort.Strings(info.Services)
	return info, nil
}

// checkTopResources refuses external networks and volumes, and volumes with
// driver options (driver_opts type=none o=bind is a host bind in disguise).
func checkTopResources(f map[string]any) error {
	for _, kind := range []string{"networks", "volumes"} {
		m, _ := f[kind].(map[string]any)
		for name, raw := range m {
			def, _ := raw.(map[string]any)
			for _, k := range []string{"external", "driver_opts", "driver"} {
				if _, ok := def[k]; ok {
					return fmt.Errorf("compose: %s %q: %s is not allowed in the browser check", kind, name, k)
				}
			}
		}
	}
	return nil
}

func checkService(name string, svc map[string]any) ([]string, error) {
	for _, k := range refusedServiceKeys {
		if _, ok := svc[k]; ok {
			return nil, fmt.Errorf("compose: service %s: %s is not allowed in the browser check", name, k)
		}
	}
	// Interpolation (${VAR}) in a place that reaches the host is refused: the
	// value would come from the host environment or a .env the agent wrote
	// (HERO-329). `$` anywhere in these values is enough to refuse.
	if v, ok := svc["image"].(string); ok && strings.Contains(v, "$") {
		return nil, fmt.Errorf("compose: service %s: image %q uses interpolation, not allowed in the browser check", name, v)
	}
	var paths []string
	add := func(what, p string) error {
		if strings.Contains(p, "$") {
			return fmt.Errorf("compose: service %s: %s %q uses interpolation, not allowed in the browser check", name, what, p)
		}
		p = strings.TrimPrefix(p, "./")
		if p == "" || p == "." {
			paths = append(paths, ".")
			return nil
		}
		if !validProtectPath(p) {
			return fmt.Errorf("compose: service %s: %s %q must be a path inside the repo", name, what, p)
		}
		paths = append(paths, p)
		return nil
	}
	vols, _ := svc["volumes"].([]any)
	for _, v := range vols {
		if raw, ok := v.(string); ok && strings.Contains(raw, "$") {
			return nil, fmt.Errorf("compose: service %s: volume %q uses interpolation, not allowed in the browser check", name, raw)
		}
		src, bind, err := volumeSource(v)
		if err != nil {
			return nil, fmt.Errorf("compose: service %s: %w", name, err)
		}
		if bind {
			if err := add("volume", src); err != nil {
				return nil, err
			}
		}
	}
	for _, e := range stringsOf(svc["env_file"]) {
		if err := add("env_file", e); err != nil {
			return nil, err
		}
	}
	switch b := svc["build"].(type) {
	case string:
		if err := add("build", b); err != nil {
			return nil, err
		}
		if err := add("build Dockerfile", path.Join(b, "Dockerfile")); err != nil {
			return nil, err
		}
	case map[string]any:
		ctx, _ := b["context"].(string)
		if err := add("build context", ctx); err != nil {
			return nil, err
		}
		// The Dockerfile is read by the host's builder: a link there would
		// show a host file in the build's error text (HERO-329).
		df, _ := b["dockerfile"].(string)
		if df == "" {
			df = "Dockerfile"
		}
		if path.IsAbs(df) {
			return nil, fmt.Errorf("compose: service %s: build dockerfile %q must be a path inside the repo", name, df)
		}
		if err := add("build Dockerfile", path.Join(ctx, df)); err != nil {
			return nil, err
		}
		for _, k := range []string{"additional_contexts", "secrets", "ssh", "network", "privileged", "entitlements", "dockerfile_inline"} {
			if _, ok := b[k]; ok {
				return nil, fmt.Errorf("compose: service %s: build %s is not allowed in the browser check", name, k)
			}
		}
	}
	return paths, nil
}

// volumeSource reads a volume entry: a host path ("./data:/data", long form
// type: bind) or a named volume ("db:/var/lib/x", tmpfs). bind reports a
// host path.
func volumeSource(v any) (src string, bind bool, err error) {
	switch v := v.(type) {
	case string:
		src = strings.SplitN(v, ":", 2)[0]
		if !strings.Contains(v, ":") {
			return "", false, nil // an anonymous volume
		}
		// A named volume has no slash and does not start with a dot or ~.
		named := !strings.ContainsAny(src, "/~") && !strings.HasPrefix(src, ".")
		return src, !named, nil
	case map[string]any:
		typ, _ := v["type"].(string)
		src, _ = v["source"].(string)
		switch typ {
		case "volume", "tmpfs":
			return src, false, nil
		case "bind":
			return src, true, nil
		}
		return "", false, fmt.Errorf("volume type %q is not allowed in the browser check", typ)
	}
	return "", false, fmt.Errorf("volume entry %v is not readable", v)
}

func stringsOf(v any) []string {
	switch v := v.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, x := range v {
			switch x := x.(type) {
			case string:
				out = append(out, x)
			case map[string]any:
				if p, ok := x["path"].(string); ok {
					out = append(out, p)
				}
			}
		}
		return out
	}
	return nil
}
