---
name: verify-ui
description: Verify UI behavior and interactions with explicit post-action assertions.
---

## What I do
- Verify a UI scenario end to end against the project's local deployment or isolated E2E
  stack: navigation, interaction, and post-action state.
- Prefer stable, accessible selectors and assert observable results.
- Capture evidence for each assertion and clean up the browser session.
- Prevent action hallucination: an interaction without a verified result is a failure.

## When to use me
Use after a UI change, when debugging a reported interaction failure, or for a sanity check
of a critical flow such as login or checkout.

## Execution Rules

- **Working artifacts:** **hard constraint** — when persisted, maintain the
  verification note at `docs/tmp/YYYY-MM-DDTHHMMSSZ-<topic>-ui-verification.md`
  following `agent-dev-env/rules/agent-artifacts.md` §4.

### Phase 1: Prepare
- **Model role:** operator-selected; use the primary reasoning model when interpreting
  failures or designing a new scenario.
- **Substrate:** Playwright is the default shared adapter. Follow project rules when the
  project uses another runner.
- **Environment:** confirm the app and its dependencies are running; use the project's
  documented local deployment or isolated E2E command. Local process stacks run inside the
  devcontainer without Docker; do not require a host deployment or host Docker daemon for
  browser verification. Ensure the project's Playwright browser is installed using its
  documented command when needed.
- **Rules:** route through `agent-dev-env/rules/rules.md`; load rules that govern the UI and
  the test layer.
- **Verification note:** when durable selector or flakiness findings are persisted, record
  them in the verification note named in Working artifacts; a simple pass needs no note.

### Phase 2: Locate and Interact
- **Selector order:** `getByTestId`, then `getByRole`, then `getByLabel`, then `getByText`.
- Use the project's real test or CLI invocation; do not invent a tool-call syntax. Prefer
  the project's isolated E2E wrapper when it owns stack setup, environment, or browser
  cache; do not bypass it with a bare Playwright command. A direct `npx playwright test
  <spec>` example applies only when the project documents it as its actual command.
- Perform one interaction at a time and assert the post-action state immediately.

### Phase 3: Assert and Verify
- Never assume an interaction succeeded. Assert the expected observable change: text,
  visibility, URL, network state, or persisted data.
- If the expected change is absent, the scenario fails.
- **Evidence:** record the assertion result and a screenshot or trace for failures.
- Re-run the scenario after a fix to prove the failure is gone.

### Phase 4: Cleanup and Report
- Close the browser context and leave the dev server in a clean state.
- Report the scenario, steps, assertions, result, and evidence.
- Record durable selector or flakiness findings in the verification note.

**Validation and completion**
- The scenario names the route, steps, and expected results.
- Every interaction has a post-action assertion.
- The result is pass or fail with evidence.
- Any persisted verification note satisfies `agent-artifacts.md` §4.
- The browser context is closed and no stray process remains.
- The project's local deployment or isolated E2E command ran in the devcontainer without
  relying on host-only Docker.
