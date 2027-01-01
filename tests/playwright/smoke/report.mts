// What the check prints and keeps: times and states, never page or log text.
import { mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import path from "node:path";

type Line = { at: string; seconds: number; what: string; state: string };

export class Report {
  private readonly begun = Date.now();
  private readonly last = new Map<string, string>();
  readonly lines: Line[] = [];
  readonly facts: Record<string, string> = {};
  readonly dir: string;

  constructor(dir: string) {
    this.dir = dir;
    mkdirSync(dir, { recursive: true });
  }

  /** Writes a state down when it differs from the last one of the same thing. */
  state(what: string, state: string): void {
    if (this.last.get(what) === state) return;
    this.last.set(what, state);
    const seconds = Math.round((Date.now() - this.begun) / 100) / 10;
    this.lines.push({ at: new Date().toISOString(), seconds, what, state });
    console.log(`${seconds.toFixed(1).padStart(7)}s  ${what.padEnd(12)} ${state}`);
  }

  /** The states one thing went through, in order. */
  path(what: string): string[] {
    return this.lines.filter((l) => l.what === what).map((l) => l.state);
  }

  fact(name: string, value: string): void {
    this.facts[name] = value;
    console.log(`${" ".repeat(9)} ${name.padEnd(12)} ${value}`);
  }

  save(result: string): void {
    writeFileSync(path.join(this.dir, "report.json"), JSON.stringify({ result, ...this.facts, states: this.lines }, null, 2));
  }

  /** Deletes every artifact that holds one of the secrets, and says which. */
  dropSecrets(secrets: string[]): string[] {
    const bad: string[] = [];
    for (const f of readdirSync(this.dir, { recursive: true, withFileTypes: true })) {
      if (!f.isFile()) continue;
      const p = path.join(f.parentPath, f.name);
      const raw = readFileSync(p);
      if (!secrets.some((v) => v.length >= 6 && raw.includes(v))) continue;
      rmSync(p);
      bad.push(f.name);
    }
    return bad;
  }
}
