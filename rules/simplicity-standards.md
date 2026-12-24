# Simplicity Standards

Complexity is a cost paid on every read, review, and change. Add it only when it
prevents a failure that can actually occur at that point in the lifecycle. This
rule covers teardown guarantees, dead code, and speculative machinery. It does
not ask for minimalism at the expense of correctness, security, or a documented
platform requirement.

---

# 1. Core Principle

- Match the mechanism to the failure it prevents. If the failure cannot occur
  at that lifecycle stage, the mechanism is cost without benefit.
- Prefer the runtime's standard behavior, one clear owner, and a straight-line
  implementation over a second state machine.
- Write down the guarantee: required, best-effort, or impossible after close,
  cancellation, or shutdown. Do not imply a stronger guarantee than the code
  provides.
- Remove code that no longer serves a consumer. Dead code and speculative
  abstraction are not free; they are read and maintained on every change.

---

# 2. Match Guarantees to the Lifecycle

- Once a connection, context, or process is closing, do not add
  synchronization, retries, rechecks, or drain loops solely to guarantee a
  final write, acknowledgment, or cleanup. A closed peer cannot receive the
  last frame; a cancelled context cannot complete the final call.
- Best-effort is a valid contract when the peer is gone or the owner is
  shutting down. Document it plainly instead of implying delivery.
- If a final message is required for correctness, make it part of the protocol,
  test it, and give it a real path to the peer. Do not infer it from a
  best-effort teardown path.
- Prefer the lifecycle primitive the runtime already provides: close the owner,
  cancel the context, and let it release. A second cleanup path is justified
  only when it prevents corruption, a leak, or a security exposure.
- Do not "win" a race against shutdown unless losing it leaves a leak, corrupt
  state, or an unauthenticated path. A delayed exit is usually cheaper than
  extra machinery.

---

# 3. One Owner, One Cleanup

- Give each resource one owner responsible for release. Do not duplicate
  cleanup across callers, defer chains, and background workers.
- Guard real lifecycle races (an old handler clearing a newer registration)
  with the smallest ownership token or pointer check. Do not build a parallel
  state machine for a fact the owner already knows.
- Keep cancellation and completion signals explicit, but do not add layers of
  "just in case" release that the owner will perform anyway.
- When two cleanup paths are unavoidable, make them idempotent and document
  which one owns the state transition.

---

# 4. Dead Code and Compatibility Shims

- Remove unused functions, exports, constants, styles, and test-only wrappers.
  Tests are not consumers; a test that only exercises an unused API keeps the
  dead code alive.
- Remove compatibility wrappers, legacy branches, and old-interface shims
  (`migration-standards.md`). Update current consumers and delete the old path.
  "It might be useful" is not a consumer.
- Move the meaningful assertions to the live API before deleting a wrapper, so behavior
  coverage does not shrink.
- Remove stale comments and docs that describe the deleted path; do not leave a
  comment that claims a caller that no longer exists.
- Promote a helper to a shared module on the second real use. Do not create a
  shared abstraction for a single call site.

---

# 5. Speculative Machinery

- Do not add configuration, fallbacks, caches, queues, or state machines for a
  case that has not occurred. Add them when a real failure or a second consumer
  proves the need.
- Do not re-validate immutable internal state on every call. Validate at the
  boundary; trust values the module itself constructed.
- Do not duplicate validation across layers unless the lower layer is
  untrusted or the failure cost is high. Security boundaries are exempt.
- Prefer early returns and a small number of explicit states over a framework
  for two cases.
- Do not add observability, metrics, or logging that no one will read; keep the
  signals the operator actually uses.

---

# 6. Decision Test

Before adding machinery, answer:

1. What failure mode does this prevent?
2. Is that failure possible at this lifecycle stage?
3. What does the machinery cost in code, tests, and review?
4. Would the runtime's standard behavior or a simpler check be sufficient?
5. Is the guarantee observable and testable, or only theoretical?

If the failure is impossible at this stage, or the resource is already being
released, do not add the machinery. State the best-effort contract instead.

---

# 7. Exemptions

This rule is not a mandate to remove necessary complexity. The following are
not bloat and must not be removed under this rule:

- security checks, authorization, and untrusted-input validation;
- protocol handshakes, framing, and current requirements of a documented external
  contract;
- resource bounds that prevent unbounded memory, CPU, or connection growth;
- documented platform quirks and browser-specific workarounds;
- observability and error reporting needed to operate the service;
- one-shot jobs explicitly required by another rule.

When in doubt, keep the safety check and document why it exists.
