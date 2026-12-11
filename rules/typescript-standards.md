# TypeScript Standards

Baseline rules for TypeScript in web applications: the type system, runtime
boundaries, code structure, and testability.

Use TypeScript for web applications, frontend interfaces, server-rendered
routes and actions, and application-layer orchestration. Do not use it for
general-purpose backend services, where Go is preferred for its lower
baseline memory footprint, single-binary builds, and straightforward
concurrency (see `go-standards.md`).

Types are a design tool, not decoration: make illegal states unrepresentable,
validate at the boundary, and keep the runtime honest.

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

- Server-first: default to server-rendered code; client components are leaves that own interactivity only, never data access or secrets.
- Route entrypoints (pages, route handlers, server actions) parse and validate input at the boundary, then orchestrate domain calls. Invariants and business rules live in named functions or domain modules, never inline in the entrypoint.
- Keep domain rules as pure functions in framework-independent modules, unit-testable without rendering.
- One mapping layer per external source (database row, API payload) into domain types; no other module sees the raw shape.
- Return structured results (discriminated unions) across the server-to-client boundary; never throw raw errors at the client.
- Colocate route-specific components, actions, and tests with the route; promote a module to a shared directory only when a second consumer exists.
- Keep server-only modules (database access, service clients, secrets) out of client component import graphs.
- Group modules by feature or domain responsibility, with clean public exports and minimal cross-module coupling.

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

# 6. Bounded External Calls

- Give every call to an external service a finite time budget appropriate to
  the operation. A hung dependency must fail; it must not block the request or
  page indefinitely.
- Implement the budget in the service client or transport layer, not in the
  page or component that consumes it. Use the runtime's cancellation primitive
  (for example `AbortSignal.timeout` in web runtimes) so the request is
  cancelled, not just ignored.
- `Promise.race` and `Promise.allSettled` aggregate outcomes; they do not
  cancel the underlying work. Do not use them as a substitute for a timeout.
- Use per-call budgets: interactive reads should fail fast; uploads, streaming,
  and long-running jobs need their own larger budgets.
- Catch the failure at the boundary, log it with context, and return a typed
  result. Do not silently discard a timeout.
