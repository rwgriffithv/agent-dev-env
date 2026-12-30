---
name: diagnose-failure
description: Root-cause analysis for runtime logs and stack traces.
---

## What I do
- Map a runtime failure to the code path that produced it.
- Distinguish the trigger from the root cause and the blast radius.
- Require a reliable reproduction before changing code.
- Record a post-mortem with evidence, fix, and prevention.

## When to use me
Use when a runtime failure, stack trace, failing log, or flaky behavior needs root-cause
analysis instead of a guessed fix.

## Execution Rules

- **Working artifacts:** create or open the diagnosis/post-mortem record when evidence and
  hypothesis work begins and keep it current as findings and evidence are verified, per
  `agent-dev-env/rules/agent-artifacts.md` §4.

### Phase 1: Contextualize
- **Model role:** primary reasoning model.
- **Record:** open `docs/tmp/YYYY-MM-DDTHHMMSSZ-<issue-summary>-post-mortem.md` and record
  verified symptoms, evidence, and hypotheses there as the investigation proceeds.
- **Rule routing:** start from `agent-dev-env/rules/rules.md`; load only rules that govern the
  failing code and its runtime.
- **Substrate:** the shared rule router; the project's logs, runtime, and debug commands.
- Extract the file, line, function, and environment from the failure.
- **Stack traces:** identify the first frame in application code and ignore runtime internals.
  For Go panics, the trace starts with `panic: ...` and goroutine frames like
  `pkg.Func(args...)` followed by `/path/file.go:line`; note the goroutine ID because another
  goroutine often reveals the real culprit. This is an example; use the language's equivalent.
- **History:** check `docs/` and `docs/tmp/` for prior post-mortems or known issues.

### Phase 2: Analyze
- Use `explore-code` to read the offending path and its immediate dependencies.
- Form a hypothesis and list the evidence for and against it: nil or optional value, race,
  leak, deadlock, configuration drift, or contract mismatch.
- Name the smallest code path that can explain the symptom.

### Phase 3: Reproduce and Verify
- Build a reliable reproduction before fixing. Put disposable scripts in `/tmp/opencode/`.
- Use the project's test and debug commands. Go examples: `go test -run TestName -count=1`,
  `go test -race`, `GOTRACEBACK=all`, `dlv`, and `go tool pprof`; these are examples, not
  requirements.
- For browser-driven failures, use `verify-ui` to trigger the error path when the project
  supports UI verification.
- **Gate:** do not fix until the reproduction fails for the expected reason.
- Require a regression test that fails before the fix and passes after, or document why a test
  is not feasible.

### Phase 4: Fix and Post-Mortem
- Apply the smallest fix that addresses the root cause; do not fold in unrelated cleanup.
- Re-run the reproduction and the relevant project checks.
- Finalize the post-mortem opened in Phase 1 at
  `docs/tmp/YYYY-MM-DDTHHMMSSZ-<issue-summary>-post-mortem.md` with:
  - Issue and impact.
  - Symptoms and environment.
  - Evidence and reproduction commands.
  - Root cause.
  - Fix and verification.
  - Prevention and follow-up.
- Link the post-mortem from the final response.

**Validation and completion**
- The failure is reproduced, or the inability to reproduce is documented with evidence.
- The root cause is supported by evidence, not correlation alone.
- The fix passes the reproduction and the relevant test suite.
- A regression test exists, or its absence is justified.
- The post-mortem is written and linked.
