// Removes what one check started. A resource is removed only when it is in the
// check's manifest or runs from the check's own folder.
//
//   node cleanup.mts <folder>          now
//   node cleanup.mts --watch <folder>  when its time is over (the guard that
//                                      every check leaves running)
import { readdirSync, rmSync } from "node:fs";
import { pathToFileURL } from "node:url";
import { type Ask, domain, keeperJobs, lines, own, remains, talks } from "./remains.mts";
import { State, alive, herdrTerminals, processes, run, sleep, tryRun } from "./state.mts";

async function stop(pids: number[]): Promise<void> {
  const signal = (sig: NodeJS.Signals) => {
    for (const p of pids) {
      try {
        process.kill(p, sig);
      } catch {
        // already gone
      }
    }
  };
  signal("SIGTERM");
  for (let i = 0; i < 20 && pids.some(alive); i++) await sleep(250);
  signal("SIGKILL");
}

/**
 * Removes what the check started and returns what is still there or could not
 * be told; empty when all is gone. The manifest is deleted only then (see
 * remains.mts), so the guard and later checks can finish the rest.
 */
export async function cleanup(s: State, ask: Ask = run): Promise<string[]> {
  let left: string[] = [];
  try {
    await remove(s);
    // launchd and herdr take a moment to let go.
    for (let i = 0; i < 6; i++) {
      if (i) await sleep(500);
      left = look(s, ask);
      if (!left.length) break;
    }
    if (left.length) return left;
    // The manifest goes last: a file that cannot be deleted must not hide the rest.
    for (const f of readdirSync(s.dir)) {
      if (f !== "manifest.json") rmSync(s.path(f), { recursive: true, force: true, maxRetries: 5, retryDelay: 500 });
    }
    rmSync(s.dir, { recursive: true });
    return [];
  } catch (e) {
    return [(e as Error).message];
  }
}

function look(s: State, ask: Ask): string[] {
  try {
    return remains(s, ask);
  } catch (e) {
    return [`unknown: ${(e as Error).message}`];
  }
}

/** Asks for every removal. Whether it worked is what remains() finds out. */
async function remove(s: State): Promise<void> {
  // Also a space that was opened when the check was gone already.
  for (const t of herdrTerminals(s.dir)) s.add("spaces", t.space);
  for (const id of s.m.spaces) tryRun("herdr-app", ["do", "space.close", "--id", id, "--confirmed", "true"]);
  await stop(own(s));
  for (const job of keeperJobs(s)) tryRun("/bin/launchctl", ["bootout", `${domain()}/${job}`]);
  for (const id of talks(s)) {
    const label = `label=cag.sandbox=kept-${id}`;
    for (const c of lines(tryRun("docker", ["ps", "-aq", "--filter", label]))) tryRun("docker", ["rm", "-f", c]);
    for (const n of lines(tryRun("docker", ["network", "ls", "-q", "--filter", label]))) tryRun("docker", ["network", "rm", n]);
  }
  if (s.m.project) tryRun("docker", ["compose", "-p", s.m.project, "down", "-v", "--remove-orphans", "--timeout", "3"]);
  await stop(own(s));
}

/** Removes checks of this machine whose time is over; the others stay. */
export async function sweep(): Promise<string[]> {
  const gone: string[] = [];
  for (const dir of State.all()) {
    const s = State.open(dir);
    if (Date.parse(s.m.expiresAt) > Date.now()) continue;
    if (!(await cleanup(s)).length) gone.push(s.m.id);
  }
  return gone;
}

async function watch(dir: string): Promise<void> {
  for (;;) {
    let s: State;
    try {
      s = State.open(dir);
    } catch (e) {
      if ((e as NodeJS.ErrnoException).code === "ENOENT") return; // the check removed itself
      await sleep(60_000);
      continue;
    }
    if (Date.parse(s.m.expiresAt) <= Date.now()) {
      // The pid can be somebody else's by now.
      try {
        await stop(processes((c) => c.includes("smoke/main.mts")).filter((p) => p === s.m.mainPID));
        if (!(await cleanup(s)).length) return;
      } catch {
        // asked again below
      }
      await sleep(60_000);
      continue;
    }
    await sleep(5000);
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const [a, b] = process.argv.slice(2);
  if (a === "--watch" && b) await watch(b);
  else if (a) {
    const left = await cleanup(State.open(a));
    if (left.length) {
      console.error(`still there: ${left.join(", ")}`);
      process.exitCode = 1;
    }
  }
}
