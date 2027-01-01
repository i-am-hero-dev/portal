// What a check still has on this machine.
//
// The rule: the manifest is deleted only after every question here was
// answered and every answer was "nothing". So there is no fallback in this
// file: a failed question, or an answer that cannot be read, is an error.
import { readdirSync } from "node:fs";
import { State, run } from "./state.mts";

/** Runs a program and returns what it printed; throws when it fails. */
export type Ask = (bin: string, args: string[]) => string;

export const lines = (s: string) => s.split("\n").map((l) => l.trim()).filter(Boolean);

/** For questions that always have something to say: silence is no answer. */
function told(ask: Ask, bin: string, args: string[]): string {
  const out = ask(bin, args);
  if (!out.trim()) throw new Error(`${bin} ${args[0]} does not answer`);
  return out;
}

/** Processes that run a program from the check's own folder. */
export function own(s: State, ask: Ask = run): number[] {
  return lines(told(ask, "/bin/ps", ["-axww", "-o", "pid=,command="]))
    .map((l) => /^(\d+)\s+(.*)$/.exec(l))
    .filter((m) => m?.[2]!.startsWith(`${s.dir}/bin/`))
    .map((m) => Number(m![1]));
}

export const domain = () => `gui/${process.getuid!()}`;

/** The launchd jobs of the keepers that this check started. */
export function keeperJobs(s: State, ask: Ask = run): string[] {
  if (process.platform !== "darwin") return [];
  return lines(told(ask, "/bin/launchctl", ["list"]))
    .map((l) => l.split(/\s+/)[2] ?? "")
    .filter((label) => /^dev\.iamhero\.keeper\.ihk-[0-9]+$/.test(label))
    .filter((label) => told(ask, "/bin/launchctl", ["print", `${domain()}/${label}`]).includes(s.dir + "/"));
}

/** Ids of the check's agents: from the manifest and from the runner's records. */
export function talks(s: State): string[] {
  let records: string[] = [];
  try {
    records = readdirSync(s.path("data/keeper-registry"));
  } catch (e) {
    if ((e as NodeJS.ErrnoException).code !== "ENOENT") throw e; // the runner has not started a session
  }
  const ids = records.map((f) => f.replace(/\.json$/, ""));
  return [...new Set([...s.m.talks, ...ids])].filter((id) => /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/.test(id));
}

function herdr(s: State, ask: Ask): string[] {
  const { terminals } = JSON.parse(ask("hc", ["ls", "--json"])) as { terminals: { address: string; cwd?: string }[] };
  const left = terminals
    .filter((t) => {
      if (!t.cwd) throw new Error(`herdr does not say where terminal ${t.address} runs`);
      return `${t.cwd}/`.startsWith(`${s.dir}/`);
    })
    .map((t) => `herdr terminal ${t.address}`);
  if (s.m.spaces.length) {
    const { spaces } = JSON.parse(ask("herdr-app", ["ls"])) as { spaces: { id: string }[] };
    left.push(...spaces.filter((x) => s.m.spaces.includes(x.id)).map((x) => `herdr space ${x.id}`));
  }
  return left;
}

function docker(s: State, ask: Ask): string[] {
  const left: string[] = [];
  const labels = talks(s).map((id) => `cag.sandbox=kept-${id}`);
  if (s.m.project) labels.push(`com.docker.compose.project=${s.m.project}`);
  // A stopping Docker reports success with an empty list, so it must answer
  // before and after.
  const alive = () => told(ask, "docker", ["info", "--format", "{{.ServerVersion}}"]);
  alive();
  for (const label of labels) {
    for (const [what, args] of [["container", ["ps", "-aq"]], ["network", ["network", "ls", "-q"]], ["volume", ["volume", "ls", "-q"]]] as const) {
      left.push(...lines(ask("docker", [...args, "--filter", `label=${label}`])).map((id) => `${what} ${id}`));
    }
  }
  alive();
  return left;
}

/** Everything that is still there; throws when that cannot be told. */
export function remains(s: State, ask: Ask = run): string[] {
  return [
    ...own(s, ask).map((p) => `process ${p}`),
    ...keeperJobs(s, ask).map((job) => `launchd job ${job}`),
    ...herdr(s, ask),
    ...docker(s, ask),
  ];
}
