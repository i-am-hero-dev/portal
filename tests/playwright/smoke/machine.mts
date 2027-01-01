// The paired machine of one check: a second runner on this computer. It has
// its own home, config, token and Claude folder, so it can neither read nor
// change the person's runner, sessions, keychain or logins.
import { spawn } from "node:child_process";
import { chmodSync, openSync, readFileSync, writeFileSync } from "node:fs";
import { State, realHome, run, tryRun, until } from "./state.mts";
import { build, daemon, dockerHost } from "./stack.mts";

export type Endpoint = { base: string; key: string };

/**
 * The model the agent uses: SMOKE_MODEL_BASE and SMOKE_MODEL_KEY, else the
 * endpoint this computer's own runner has in the keychain.
 */
export function modelEndpoint(): Endpoint {
  const { SMOKE_MODEL_BASE: base, SMOKE_MODEL_KEY: key } = process.env;
  if (base && key) return { base, key };
  const [b, k] = tryRun("security", ["find-generic-password", "-s", "dev.iamhero.runner", "-a", "endpoint", "-w"]).trim().split(" ");
  if (b && k) return { base: b, key: k };
  throw new Error("no model for the agent: set SMOKE_MODEL_BASE and SMOKE_MODEL_KEY, or run `iamhero endpoint set` on this computer");
}

export class Machine {
  private readonly env: NodeJS.ProcessEnv;
  readonly data: string;
  private readonly s: State;

  constructor(s: State, ep: Endpoint) {
    this.s = s;
    build(s, ["iamhero"]);
    this.data = s.mkdir("data");
    const claude = s.mkdir("claude");
    const bin = s.mkdir("path");
    // herdr is the person's window: its tools find it in the real home.
    for (const tool of ["hc", "herdr-app"]) {
      const real = run("/usr/bin/which", [tool]).trim();
      writeFileSync(`${bin}/${tool}`, `#!/bin/sh\nHOME='${realHome}' exec '${real}' "$@"\n`);
      chmodSync(`${bin}/${tool}`, 0o755);
    }
    this.env = {
      PATH: `${bin}:${process.env.PATH}`,
      HOME: s.mkdir("home"),
      USER: process.env.USER,
      DOCKER_HOST: dockerHost(),
      CLAUDE_CONFIG_DIR: claude,
      IAMHERO_RUNNER_CONFIG: s.path("runner.json"),
      IAMHERO_RUNNER_TOKEN_FILE: s.path("runner.token"),
      IAMHERO_RUNNER_KEY_FILE: s.path("runner.key"),
    };
    // Pairing keeps what is already in the config.
    writeFileSync(s.path("runner.json"), JSON.stringify({ dataDir: this.data, maxRuns: 1, minFreeGB: 1, minFreeMemGB: 1, keeperSessions: true, noUpdate: true, noGH: true }), { mode: 0o600 });
    run(this.bin, ["endpoint", "set", "--base", ep.base], { env: this.env, input: ep.key + "\n" });
    // The taken-over Claude opens in this folder, not in the person's login.
    writeFileSync(`${claude}/settings.json`, JSON.stringify({ env: { ANTHROPIC_BASE_URL: ep.base, ANTHROPIC_AUTH_TOKEN: ep.key } }), { mode: 0o600 });
    writeFileSync(`${claude}/.claude.json`, JSON.stringify({ hasCompletedOnboarding: true, theme: "dark" }), { mode: 0o600 });
  }

  private get bin(): string {
    return this.s.path("bin", "iamhero");
  }

  /** Asks the hub to pair; approve gets the code this machine shows. */
  async pair(hub: string, approve: (code: string) => Promise<void>): Promise<void> {
    const file = this.s.path("pair.log");
    const out = openSync(file, "a", 0o600);
    const p = spawn(this.bin, ["connect", hub], { env: this.env, stdio: ["ignore", out, out] });
    const done = new Promise<number>((r) => p.once("exit", (c) => r(c ?? -1)));
    try {
      const code = await until("the pairing code", 20, () => /code\s+([A-Z0-9]{4}-[A-Z0-9]{4})/.exec(readFileSync(file, "utf8"))?.[1]);
      await approve(code);
      await until("the pairing", 30, () => p.exitCode !== null);
      if ((await done) !== 0) throw new Error(`pairing failed: ${readFileSync(file, "utf8").slice(-500)}`);
    } finally {
      p.kill();
    }
  }

  serve(): void {
    daemon(this.s, "runner", this.bin, ["serve"], this.env, this.data);
  }
}
