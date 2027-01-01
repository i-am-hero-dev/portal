// The folder of one check. Everything the check starts is written down here
// before or right after it starts, so that cleanup.mts can remove it, and only
// it, also when the check itself is gone.
import { spawnSync } from "node:child_process";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, realpathSync, renameSync, writeFileSync } from "node:fs";
import { userInfo } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

export const smokeDir = path.dirname(fileURLToPath(import.meta.url));
export const repoRoot = path.resolve(smokeDir, "../../..");
// Short on purpose: the runner puts unix sockets below it.
const base = realpathSync("/tmp");
const prefix = "ihsmoke-";

export type Manifest = {
  id: string;
  createdAt: string;
  expiresAt: string;
  mainPID: number;
  /** Processes this check started itself. */
  pids: number[];
  /** The local hub of this check, "" when it checks another one. */
  hub: string;
  /** Docker compose project, "" when the hub is not ours. */
  project: string;
  /** Agent runs of this check. */
  runs: string[];
  /** Conversations of this check; the agent's containers carry their ids. */
  talks: string[];
  /** Herdr spaces opened by a take-over of this check. */
  spaces: string[];
};

export class State {
  readonly dir: string;
  readonly m: Manifest;

  private constructor(dir: string, m: Manifest) {
    this.dir = dir;
    this.m = m;
  }

  static create(ttlMinutes: number): State {
    const dir = mkdtempSync(path.join(base, prefix));
    chmodSync(dir, 0o700);
    const now = Date.now();
    const s = new State(dir, {
      id: path.basename(dir).slice(prefix.length).toLowerCase(),
      createdAt: new Date(now).toISOString(),
      expiresAt: new Date(now + ttlMinutes * 60_000).toISOString(),
      mainPID: process.pid,
      pids: [],
      hub: "",
      project: "",
      runs: [],
      talks: [],
      spaces: [],
    });
    s.save();
    return s;
  }

  static open(dir: string): State {
    const real = realpathSync(dir);
    if (path.dirname(real) !== base || !path.basename(real).startsWith(prefix)) {
      throw new Error(`${dir} is not a folder of this check`);
    }
    return new State(real, JSON.parse(readFileSync(path.join(real, "manifest.json"), "utf8")));
  }

  /** The folders of all checks on this machine. */
  static all(): string[] {
    return readdirSync(base)
      .filter((n) => n.startsWith(prefix) && existsSync(path.join(base, n, "manifest.json")))
      .map((n) => path.join(base, n));
  }

  save(): void {
    const p = this.path("manifest.json");
    writeFileSync(p + ".tmp", JSON.stringify(this.m, null, 2), { mode: 0o600 });
    renameSync(p + ".tmp", p);
  }

  add(list: "runs" | "talks" | "spaces", value: string): void {
    if (value && !this.m[list].includes(value)) {
      this.m[list].push(value);
      this.save();
    }
  }

  path(...p: string[]): string {
    return path.join(this.dir, ...p);
  }

  mkdir(...p: string[]): string {
    const d = this.path(...p);
    mkdirSync(d, { recursive: true, mode: 0o700 });
    return d;
  }
}

/** The person's real home folder; the test runner gets another one. */
export const realHome = userInfo().homedir;

export function alive(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
}

/** Runs a program and returns what it printed; its failure is an error. */
export function run(bin: string, args: string[], opt: { env?: NodeJS.ProcessEnv; cwd?: string; input?: string } = {}): string {
  const r = spawnSync(bin, args, { encoding: "utf8", maxBuffer: 32 << 20, ...opt });
  if (r.error) throw r.error;
  if (r.status !== 0) throw new Error(`${path.basename(bin)} ${args[0] ?? ""} failed: ${(r.stderr || r.stdout).trim().slice(-1500)}`);
  return r.stdout;
}

/** The same, for a step whose failure is an answer. */
export function tryRun(bin: string, args: string[]): string {
  const r = spawnSync(bin, args, { encoding: "utf8", maxBuffer: 32 << 20 });
  return r.status === 0 ? r.stdout : "";
}

/** Every process of this machine whose command line fits. */
export function processes(match: (command: string) => boolean): number[] {
  return run("/bin/ps", ["-axww", "-o", "pid=,command="])
    .split("\n")
    .map((l) => /^\s*(\d+)\s+(.*)$/.exec(l))
    .filter((m) => m !== null && match(m[2]!))
    .map((m) => Number(m![1]));
}

/** The keepers that the runner of the check in dir started. */
export const keepers = (dir: string) => processes((c) => c.startsWith(`${dir}/bin/iamhero keep`));

type HerdrTerminal = { address: string; space: string; argv: string[] };

/** Live herdr terminals that were opened in dir. */
export function herdrTerminals(dir: string): HerdrTerminal[] {
  const list = tryRun("hc", ["ls", "--json"]);
  if (!list) return [];
  const all = (JSON.parse(list) as { terminals: { address: string; cwd?: string }[] }).terminals;
  return all.filter((t) => t.cwd?.startsWith(dir + "/")).flatMap((t) => {
    const got = tryRun("hc", ["get", t.address, "--json"]);
    if (!got) return [];
    const d = JSON.parse(got) as { argv?: string[]; labels?: Record<string, string> };
    return [{ address: t.address, space: d.labels?.["herdr.space"] ?? "", argv: d.argv ?? [] }];
  });
}

/** The running containers of one session's agent. */
export function agentBoxes(talk: string): string[] {
  return run("docker", ["ps", "-q", "--filter", `label=cag.sandbox=kept-${talk}`]).split("\n").filter(Boolean);
}

export const sleep = (ms: number) => new Promise<void>((r) => setTimeout(r, ms));

/** Asks again until there is an answer; what names the wait in the error. */
export async function until<T>(what: string, seconds: number, ask: () => Promise<T | undefined | false | null> | T | undefined | false | null, every = 500): Promise<T> {
  const end = Date.now() + seconds * 1000;
  for (;;) {
    const got = await ask();
    if (got) return got as T;
    if (Date.now() > end) throw new Error(`waited ${seconds} s for: ${what}`);
    await sleep(every);
  }
}
