# TypeScript Standards

Baseline rules for TypeScript in web applications: the type system, runtime
boundaries, code structure, and testability.

Use TypeScript for web applications, frontend interfaces, server-rendered
routes and actions, and application-layer orchestration. Do not use it for
general-purpose backend services, where Go is preferred for its lower
baseline memory footprint, single-binary builds, and straightforward
concurrency (see `go-standards.md`).

---

# 1. Type System

- Enable `strict`, `noUncheckedIndexedAccess`, and
  `exactOptionalPropertyTypes`. Do not weaken them per file.
- Do not use `any`. Use `unknown` and narrow it explicitly with type guards
  or schema parsers.
- Model distinct states and expected failures with discriminated unions
  instead of throwing untyped errors across layers or relying on implicit
  booleans.
- Prefer clear types, shallow nesting, and early returns over complex
  conditional types, deep generics, or heavy metaprogramming.

---

# 2. Runtime Boundaries

Static types do not exist at runtime. Validate incoming requests, external
API responses, and untrusted payloads against a runtime schema before using
them.

Database rows, `JSON.parse` results, and form values are `unknown` until
validated.

---

# 3. Code Structure

- Keep HTTP handlers, route entrypoints, and UI components focused on I/O
  and presentation.
- Isolate business rules and state transitions in small, pure, testable
  functions.
- Group modules by feature or domain responsibility, with clean public
  exports and minimal cross-module coupling.

---

# 4. Readability

Write straightforward, traceable control flow. Avoid hidden side effects
inside getters, type assertions, or module-level code.

---

# 5. Testing

- Unit-test domain helpers, state transitions, and boundary parsers
  directly.
- Cover request/response paths with integration tests.
- Test the edge cases the types cannot express at runtime: missing fields,
  wrong shapes, boundary values, and malformed input.

---

# 6. Guiding Principle

Types are a design tool, not decoration: make illegal states
unrepresentable, validate at the boundary, and keep the runtime honest.
