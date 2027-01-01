// What the check cannot show by itself. Run: node --test smoke/smoke.test.mts
import assert from "node:assert/strict";
import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { test } from "node:test";
import { cleanup } from "./cleanup.mts";
import { countSaid, inOrder, notTakingWork, trustKey } from "./flow.mts";
import { type Ask, remains } from "./remains.mts";
import { Report } from "./report.mts";
import { codeAsked, totp } from "./signin.mts";
import { State, run } from "./state.mts";

test("a code that nobody can give ends the sign-in and names the setting", () => {
  assert.match(codeAsked("/sessions/two-factor/app"), /SMOKE_GITHUB_TOTP/);
  assert.match(codeAsked("/sessions/verified-device"), /SMOKE_GITHUB_TOTP/);
  assert.equal(codeAsked("/login/oauth/authorize"), "");
});

test("the 2FA code is the one of RFC 6238", () => {
  const key = "GEZD GNBV GY3T QOJQ GEZD GNBV GY3T QOJQ"; // as GitHub shows it
  assert.equal(totp(key, 59_000), "287082");
  assert.equal(totp(key, 1_111_111_109_000), "081804");
  assert.throws(() => totp("not base32!", 0));
});

test("an artifact that holds a secret is deleted", () => {
  const dir = mkdtempSync(path.join(tmpdir(), "smoke-report-"));
  try {
    const report = new Report(dir);
    writeFileSync(path.join(dir, "bad.txt"), "before planted-secret-4711 after");
    writeFileSync(path.join(dir, "good.txt"), "running");
    assert.deepEqual(report.dropSecrets(["planted-secret-4711", ""]), ["bad.txt"]);
    assert.equal(existsSync(path.join(dir, "bad.txt")), false);
    assert.equal(existsSync(path.join(dir, "good.txt")), true);
  } finally {
    rmSync(dir, { recursive: true });
  }
});

// A Docker that keeps one container and one network of each label until they
// are removed, and can be told to refuse a command.
const fakeDocker = `#!/bin/sh
cd "$FAKE_DOCKER" || exit 1
echo "$*" >> calls
[ -f refuse ] && case "$*" in $(cat refuse)*) echo refused >&2; exit 1 ;; esac
case "$*" in
  info*) cat version ;;
  "ps -aq --filter label=cag.sandbox="*) [ ! -f agent ] || echo agent ;;
  "network ls -q --filter label=cag.sandbox="*) [ ! -f net ] || echo net ;;
  "ps -aq --filter label=com.docker.compose.project="*) [ ! -f database ] || echo database ;;
  "rm -f agent") rm -f agent ;;
  "network rm net") rm -f net ;;
  compose*down*) rm -f database ;;
esac
exit 0
`;

// A herdr with one terminal and one space of the check until the space is closed.
const fakeHerdr = `#!/bin/sh
cd "$FAKE_DOCKER" || exit 1
[ -f refuse ] && case "$(basename "$0") $*" in $(cat refuse)*) echo refused >&2; exit 1 ;; esac
case "$(basename "$0") $*" in
  "hc ls --json") [ -f space ] && printf '{"terminals":[{"address":"t1","cwd":"%s/project"}]}' "$(cat space)" || echo '{"terminals":[]}' ;;
  "hc get t1 --json") echo '{"labels":{"herdr.space":"sp1"},"argv":[]}' ;;
  "herdr-app ls") [ -f space ] && echo '{"spaces":[{"id":"sp1"},{"id":"other"}]}' || echo '{"spaces":[{"id":"other"}]}' ;;
  "herdr-app do space.close --id sp1"*) rm -f space ;;
esac
`;

async function withDocker(f: (s: State, docker: { set(name: string, text: string): void; drop(name: string): void; has(name: string): boolean }) => Promise<void>): Promise<void> {
  const dir = mkdtempSync(path.join(tmpdir(), "smoke-docker-"));
  const before = { path: process.env.PATH, fake: process.env.FAKE_DOCKER };
  mkdirSync(path.join(dir, "bin"));
  writeFileSync(path.join(dir, "bin/docker"), fakeDocker, { mode: 0o700 });
  for (const n of ["hc", "herdr-app"]) writeFileSync(path.join(dir, "bin", n), fakeHerdr, { mode: 0o700 });
  for (const n of ["agent", "net", "database"]) writeFileSync(path.join(dir, n), "");
  writeFileSync(path.join(dir, "version"), "29\n");
  process.env.PATH = `${path.join(dir, "bin")}:/usr/bin:/bin`;
  process.env.FAKE_DOCKER = dir;
  const s = State.create(40);
  s.m.project = `ihsmoke-${s.m.id}`;
  s.add("talks", "00000000-0000-4000-8000-000000000000");
  try {
    await f(s, {
      set: (n, text) => writeFileSync(path.join(dir, n), text),
      drop: (n) => rmSync(path.join(dir, n)),
      has: (n) => existsSync(path.join(dir, n)),
    });
  } finally {
    process.env.PATH = before.path;
    if (before.fake === undefined) delete process.env.FAKE_DOCKER;
    rmSync(s.dir, { recursive: true, force: true });
    rmSync(dir, { recursive: true, force: true });
  }
}

const manifest = (s: State) => existsSync(s.path("manifest.json"));

for (const [refused, still] of [
  ["compose", "container database"],
  ["rm", "container agent"],
  ["network rm", "network net"],
] as const) {
  test(`the manifest stays when "docker ${refused}" fails, and the next clean-up finishes`, () =>
    withDocker(async (s, docker) => {
      docker.set("refuse", refused);
      assert.deepEqual(await cleanup(s), [still]);
      assert.ok(manifest(s));
      docker.drop("refuse");
      // As the guard and a later check do: from the manifest alone.
      assert.deepEqual(await cleanup(State.open(s.dir)), []);
      assert.equal(manifest(s), false);
      for (const n of ["agent", "net", "database"]) assert.equal(docker.has(n), false, n);
    }));
}

test("the manifest stays when Docker does not say what is left", () =>
  withDocker(async (s, docker) => {
    docker.set("refuse", "volume ls");
    assert.match((await cleanup(s)).join(), /^unknown: docker volume failed/);
    assert.ok(manifest(s));
    docker.drop("refuse");
    docker.set("version", ""); // stopping: success without an answer
    assert.deepEqual(await cleanup(s), ["unknown: docker info does not answer"]);
    assert.ok(manifest(s));
    docker.set("version", "29\n");
    assert.deepEqual(await cleanup(s), []);
    assert.equal(manifest(s), false);
  }));

test("a herdr terminal keeps the manifest, whatever else herdr refuses", () =>
  withDocker(async (s, docker) => {
    docker.set("space", s.dir);
    docker.set("refuse", "herdr-app do");
    assert.deepEqual(await cleanup(s), ["herdr terminal t1", "herdr space sp1"]);
    docker.set("refuse", "hc get"); // the space is not known from the terminal, but from the manifest
    s.m.spaces = [];
    assert.deepEqual(await cleanup(s), ["herdr terminal t1"]);
    assert.ok(manifest(s));
    docker.drop("refuse");
    assert.deepEqual(await cleanup(State.open(s.dir)), []);
    assert.equal(manifest(s), false);
    assert.equal(docker.has("space"), false);
  }));

// The rule itself: it holds for every question remains() asks, also for one
// that is added later.
test("one question without an answer is enough to keep the manifest", () =>
  withDocker(async (s, docker) => {
    s.add("spaces", "sp1");
    for (const n of ["agent", "net", "database"]) docker.drop(n);
    const asked: string[] = [];
    assert.deepEqual(remains(s, (bin, args) => (asked.push([bin, ...args].join(" ")), run(bin, args))), []);
    assert.ok(asked.length >= 11, asked.join("\n"));
    const nth = (n: number, instead: () => string): Ask => {
      let i = 0;
      return (bin, args) => (i++ === n ? instead() : run(bin, args));
    };
    for (const [n, q] of asked.entries()) {
      const refused = () => {
        throw new Error("refused");
      };
      assert.throws(() => remains(s, nth(n, refused)), /refused/, q);
      // Silence is an answer only for a list of Docker, which is asked twice whether it is alive.
      if (!/^docker (ps|network|volume)/.test(q)) assert.throws(() => remains(s, nth(n, () => "")), Error, q);
    }
    const never: Ask = (bin, args) => {
      if (bin === "hc") throw new Error("refused");
      return run(bin, args);
    };
    assert.deepEqual(await cleanup(s, never), ["unknown: refused"]);
    assert.ok(manifest(s));
    assert.deepEqual(await cleanup(s), []);
    assert.equal(manifest(s), false);
  }));

test("a command counts only with all its steps in order", () => {
  const full = { state: "executed", queuedAt: "2026-01-01T00:00:01Z", deliveredAt: "2026-01-01T00:00:02Z", finishedAt: "2026-01-01T00:00:03Z" };
  assert.match(inOrder(full), /^queued .*:01Z, delivered .*:02Z, executed .*:03Z$/);
  assert.throws(() => inOrder({ ...full, deliveredAt: undefined }));
  assert.throws(() => inOrder({ ...full, deliveredAt: "2026-01-01T00:00:04Z" }));
  assert.throws(() => inOrder({ ...full, state: "delivered" }));
});

test("the trust question is answered by what the screen shows", () => {
  const screen = (no: string, yes: string) => ` Trust this folder?\n /private/tmp/x\n ${no} No, exit\n ${yes} Yes, I trust this folder\n enter to confirm · esc to cancel\n`;
  assert.equal(trustKey(screen("❯", " ")), "down");
  assert.equal(trustKey(screen(" ", "❯")), "enter");
  assert.equal(trustKey(screen(" ", " ")), "", "still being drawn");
  assert.equal(trustKey(""), "");
});

test("a message counts also when it came during a turn, its queue records do not", () => {
  const lines = [
    { type: "user", message: { content: "check it" } },
    { type: "attachment", attachment: { type: "queued_command", prompt: "check it" } },
    { type: "queue-operation", operation: "enqueue", content: "check it" },
    { type: "assistant", message: { content: "I will check it" } },
    { type: "user", message: { content: "something else" } },
  ].map((x) => JSON.stringify(x));
  assert.equal(countSaid([...lines, ""], "check it"), 2);
});

test("a runner that takes no work says why", () => {
  assert.equal(notTakingWork('{"msg":"runner serving"}\n'), "");
  assert.equal(notTakingWork('{"msg":"runner serving"}\n{"level":"info","msg":"not taking work","why":"0 GB of memory free, a run needs 1 GB"}\n'), "it said it takes no work: 0 GB of memory free, a run needs 1 GB");
  assert.match(notTakingWork('{"msg":"not taking work","why":"1 of 1 runs going"}\n'), /has taken a run/);
});
