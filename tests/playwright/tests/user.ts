import { expect, request, test as base } from "@playwright/test";

// userEmail is the test user of a worker. Playwright gives the number of a worker that
// died to the next one, so there are never more users than workers. scripts/browser-tests.sh
// gives these users their plan before the tests: keep the two the same.
export const userEmail = (worker: number) => `e2e-w${worker}@example.com`;

type State = Awaited<ReturnType<Awaited<ReturnType<typeof request.newContext>>["storageState"]>>;

// test signs every worker in as a user of its own. A spec clears the projects of its
// user, and tests of one worker never run at the same time: nobody else loses a project.
// A spec that makes its own user sets an empty storageState.
export const test = base.extend<object, { user: { email: string; state: State } }>({
  user: [
    async ({}, use, info) => {
      const email = userEmail(info.parallelIndex);
      const ctx = await request.newContext({ baseURL: info.project.use.baseURL });
      const resp = await ctx.post("/auth/dev-login", { data: { email } });
      expect(resp.ok(), `sign in ${email}: ${resp.status()}`).toBeTruthy();
      const state = await ctx.storageState();
      await ctx.dispose();
      await use({ email, state });
    },
    { scope: "worker" },
  ],
  storageState: async ({ user }, use) => use(user.state),
});

export { expect };
