---
name: debug-failure-log
description: Root cause analysis protocol for transforming runtime logs/stack traces into actionable code fixes.
---

## What I do
- Map runtime error traces to specific lines of code.
- Identify the "Blame" (last changed code) and "Blast Radius" (affected dependencies).

## When to use me
Use when a runtime failure, stack trace, or failing log needs root-cause analysis instead of a guessed fix.

## Execution Rules

### Phase 1: Contextualization
- Use `manage-memory` to see if this error pattern (or similar logs) has been encountered previously.
- Extract the file path, line number, and function name from the stack trace.
- **Go panics:** the trace starts with `panic: ...` and `goroutine N [running]:`, then frames like `pkg.Func(args...)` followed by `/path/file.go:line`. Read the first frame in application code (ignore `runtime/` internals) and note the goroutine ID - other goroutines' traces often reveal the real culprit (e.g. a blocked lock).

### Phase 2: Analysis
- Use `explore-code` to read the offending file and its immediate dependencies.
- **Hypothesis Testing:** Formulate a theory: "Does this look like a null pointer, a race condition, or a configuration drift?"
    - **Go examples:** nil pointer dereference on an optional field, a data race on shared state, a goroutine/`defer` leak, channel deadlock, or context cancellation being ignored.

### Phase 3: Verification (The "Repro")
- If the issue is complex, create a small reproduction script in `/tmp/opencode/` (disposable scratch, discarded on rebuild) or, if it is a webdev frontend issue, use `playwright-ui-test` to trigger the specific error path.
- **Go repros:** `go test -run TestName -count=1 ./pkg` (bypasses the test cache), `go test -race ./pkg` for concurrency bugs, `GOTRACEBACK=all ./server` for full goroutine dumps, `dlv test ./pkg -- -test.run TestName` for a debugger, and `go tool pprof` on a `-cpuprofile`/`-memprofile` when the symptom is load-related.
- **Do not** attempt a fix until you have a reliable way to verify that the error occurs.

### Phase 4: Documentation (Replaces Memory)
Instead of saving to memory, create a file (working material: it persists across rebuilds and is not published documentation):
- **Path:** `docs/tmp/YYYY-MM-DD-[issue-summary]-post-mortem.md`
- **Required Template:**
  - **Issue:** Summary of the bug.
  - **Symptoms:** Logs/Stack traces.
  - **Root Cause:** Technical explanation.
  - **Fix:** Code block or description of the fix.
  - **Prevention:** Steps to avoid regression.
