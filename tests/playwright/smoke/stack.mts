// The local hub of one check: its own databases, hub and waiter, built from
// this checkout. Nothing of the developer's own hub or .env is used.
import { spawn } from "node:child_process";
import { randomBytes } from "node:crypto";
import { openSync, readFileSync } from "node:fs";
import { createServer } from "node:net";
import path from "node:path";
import { State, alive, repoRoot, run, smokeDir, until } from "./state.mts";

export type Hub = { url: string; /** The hub's own log, "" when it is not ours. */ log: string };

export function dockerHost(): string {
  return run("docker", ["context", "inspect", "--format", "{{.Endpoints.docker.Host}}"]).trim();
}

function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const s = createServer();
    s.once("error", reject);
    s.listen(0, "127.0.0.1", () => {
      const a = s.address();
      s.close(() => (a && typeof a === "object" ? resolve(a.port) : reject(new Error("no free port"))));
    });
  });
}

/** Starts a program that outlives a crash of this one, and writes down its pid. */
export function daemon(s: State, name: string, bin: string, args: string[], env: NodeJS.ProcessEnv, cwd: string): number {
  const log = openSync(s.path(`${name}.log`), "a", 0o600);
  const p = spawn(bin, args, { cwd, env, detached: true, stdio: ["ignore", log, log] });
  if (!p.pid) throw new Error(`${name} did not start`);
  p.unref();
  s.m.pids.push(p.pid);
  s.save();
  return p.pid;
}

export function build(s: State, names: string[]): void {
  s.mkdir("bin");
  for (const n of names) run("go", ["build", "-o", s.path("bin", n), `./cmd/${n}`], { cwd: repoRoot });
}

export async function startStack(s: State): Promise<Hub> {
  build(s, ["hub", "waiter", "seed"]);
  s.m.project = `ihsmoke-${s.m.id}`;
  s.save();
  const compose = ["compose", "-p", s.m.project, "-f", path.join(smokeDir, "compose.yml")];
  run("docker", [...compose, "up", "-d", "--quiet-pull"]);
  const at = (service: string, port: number) => run("docker", [...compose, "port", service, String(port)]).trim();
  const port = await freePort();
  const url = `http://localhost:${port}`;
  s.m.hub = url;
  s.save();
  const env: NodeJS.ProcessEnv = {
    PATH: process.env.PATH,
    HOME: s.mkdir("hub-home"),
    APP_ENV: "development",
    APP_PORT: String(port),
    APP_BASE_URL: url,
    PAGES_BASE_URL: `http://pages.localhost:${port}`,
    MONGO_URI: `mongodb://${at("mongo", 27017)}`,
    MONGO_DATABASE: "smoke",
    REDIS_URI: `redis://${at("redis", 6379)}`,
    TEMPORAL_HOST: at("temporal", 7233),
    ENCRYPTION_KEY: randomBytes(16).toString("hex"),
  };
  await until("the database", 60, () => {
    try {
      run(s.path("bin", "seed"), [], { cwd: repoRoot, env });
      return true;
    } catch (e) {
      if (/connection refused|server selection|EOF/i.test(String(e))) return false;
      throw e;
    }
  });
  const hub = daemon(s, "hub", s.path("bin", "hub"), [], env, repoRoot);
  const waiter = daemon(s, "waiter", s.path("bin", "waiter"), [], env, repoRoot);
  await until("the hub", 60, async () => {
    for (const [name, pid] of [["hub", hub], ["waiter", waiter]] as const) {
      if (!alive(pid)) throw new Error(`the ${name} stopped: ${readFileSync(s.path(`${name}.log`), "utf8").slice(-1500)}`);
    }
    try {
      return (await fetch(`${url}/healthz`)).ok;
    } catch {
      return false;
    }
  });
  return { url, log: s.path("hub.log") };
}
