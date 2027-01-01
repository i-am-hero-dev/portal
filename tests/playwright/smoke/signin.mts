// The test user signs in the way everybody does: on the sign-in page.
import { createHmac } from "node:crypto";
import { readFileSync, statSync } from "node:fs";
import type { Page } from "@playwright/test";
import { until } from "./state.mts";
import type { Hub } from "./stack.mts";

export type SignIn = (page: Page) => Promise<void>;

/**
 * By the e-mail link. A hub without a mail server writes the link to its own
 * log, which only the check that started this hub can read.
 */
export function byLink(hub: Hub, email: string): SignIn {
  return async (page) => {
    const from = statSync(hub.log).size;
    await page.goto(`${hub.url}/login`);
    await page.getByLabel(/email/i).fill(email);
    await page.locator('form[action="/auth/magic-link"] button').click();
    await page.waitForURL("**/magic-link-sent");
    const link = await until("the sign-in link", 15, () => {
      const m = /"link":\s*"([^"]+)"/.exec(readFileSync(hub.log).subarray(from).toString("utf8"));
      return m && (JSON.parse(`"${m[1]}"`) as string);
    });
    await page.goto(link);
    await page.getByRole("button", { name: "Sign in" }).click();
    await page.waitForURL((u) => !u.pathname.startsWith("/auth") && u.pathname !== "/login");
  };
}

/** totp is empty for an account without two-factor sign-in. */
export type GitHubUser = { user: string; password: string; totp: string };

/** With the GitHub user made for this check (production has no e-mail link). */
export function byGitHub(hub: Hub, who: GitHubUser): SignIn {
  return async (page) => {
    const host = new URL(hub.url).host;
    const home = (u: URL) => u.host === host && !u.pathname.startsWith("/auth");
    await page.goto(`${hub.url}/login`);
    await page.locator('a[href="/auth/github"]').click();
    await page.waitForURL((u) => home(u) || u.host === "github.com");
    if (new URL(page.url()).pathname === "/login") {
      await page.locator("#login_field").fill(who.user);
      await page.locator("#password").fill(who.password);
      await page.locator('input[name="commit"]').click();
      if (who.totp) await page.locator("#app_totp").fill(totp(who.totp, Date.now()));
    }
    const allow = page.locator('button[name="authorize"][value="1"]');
    await until("the way back from GitHub", 40, async () => {
      if (home(new URL(page.url()))) return true;
      const no = who.totp ? "" : codeAsked(new URL(page.url()).pathname);
      if (no) throw new Error(no);
      if (await allow.isEnabled({ timeout: 500 }).catch(() => false)) await allow.click();
      return false;
    });
    if (new URL(page.url()).pathname === "/login") throw new Error("GitHub sign-in was refused");
  };
}

/** Why an account without the 2FA key cannot go on at this page of GitHub. */
export function codeAsked(at: string): string {
  if (!/^\/sessions\/(verified-device|two-factor)/.test(at)) return "";
  return `GitHub asks for a code (${at}): turn on 2FA for the test account and set SMOKE_GITHUB_TOTP`;
}

/** The six digits an authenticator app shows for the key (RFC 6238). */
export function totp(key: string, now: number): string {
  let bits = "";
  for (const c of key.toUpperCase().replace(/[\s=-]/g, "")) {
    const v = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567".indexOf(c);
    if (v < 0) throw new Error("the authenticator key is not base32");
    bits += v.toString(2).padStart(5, "0");
  }
  const secret = Buffer.from((bits.match(/.{8}/g) ?? []).map((b) => parseInt(b, 2)));
  const step = Buffer.alloc(8);
  step.writeBigUInt64BE(BigInt(Math.floor(now / 30_000)));
  const h = createHmac("sha1", secret).update(step).digest();
  const at = h[h.length - 1]! & 15;
  return String((h.readUInt32BE(at) & 0x7fffffff) % 1_000_000).padStart(6, "0");
}

/** Opens a page; signs in again when the session is gone. */
export async function open(page: Page, url: string, signIn: SignIn): Promise<void> {
  await page.goto(url);
  if (new URL(page.url()).pathname !== "/login") return;
  await signIn(page);
  await page.goto(url);
  if (new URL(page.url()).pathname === "/login") throw new Error("signed in, but the page still asks for a sign-in");
}
