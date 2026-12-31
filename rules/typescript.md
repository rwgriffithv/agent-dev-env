# TypeScript Standards

Baseline rules for TypeScript in web applications: the type system, runtime
boundaries, UI state and form contracts, code structure, and testability.

These rules own type-level contracts, validation, state modeling, and general
code quality. Vue component/view behavior is owned by `vue.md`; visual
design and styling are owned by `css.md`. Correct types are necessary
but not sufficient: code must be clear, explicit about user-facing states, and
easy to test and maintain.

Use TypeScript for browser applications and shared client-side tooling, plus
application-layer orchestration where a JavaScript runtime is required. Do not
use it for general-purpose backend services, where Go is preferred for its
lower baseline memory footprint, single-binary builds, and straightforward
concurrency (see `go.md`).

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
- Do not use non-null assertions or type assertions to silence uncertainty;
  narrow with an explicit check instead. Use `readonly` for contracts that must
  not be mutated.
- Exhaustively handle discriminated unions so a new state cannot silently fall
  through an unhandled branch.

---

# 2. Runtime Boundaries

Static types do not exist at runtime. Validate incoming requests, external
API responses, and untrusted payloads against a runtime schema before using
them.

- Database rows, `JSON.parse` results, storage entries, URL/query parameters,
  and raw form values are `unknown` until validated.
- Map each external source once into domain types at the boundary; components,
  stores, and views consume only the mapped domain shapes.
- Convert failures at every boundary into typed, user-safe results; never let
  raw exceptions, stack traces, or service internals reach the UI.

---

# 3. UI State and Form Contracts

- Model asynchronous and action state explicitly: separate discriminated
  states for loading, ready, empty, error, unavailable, pending, success, and
  failure instead of ambiguous boolean combinations that permit impossible
  states.
- Separate raw form drafts from validated domain values. Keep parsing,
  normalization, and validation in pure functions that return structured
  results with field- or action-scoped messages; never validate by type
  assertion.
- Preserve user input when validation or submission fails, and expose the
  structured result for the UI to render as required by `vue.md`.
- Model component props and emits as explicit contracts with narrowed types
  and typed event payloads; SFC declaration syntax belongs to
  `vue.md`.
- Keep display formatting, labels, and derived values in pure helpers or
  `computed` properties rather than duplicating logic in templates.

---

# 4. Code Structure

- Keep application code framework-neutral at its boundaries: UI code consumes a
  typed API client and domain types, never server internals, database drivers,
  or service secrets.
- Route entrypoints (views, route guards, API handlers, or service callers)
  parse input through the runtime boundary, then orchestrate named domain
  calls. Invariants and business rules live in domain functions or modules,
  never inline in the entrypoint.
- Keep domain rules as pure functions in framework-independent modules,
  unit-testable without rendering.
- Return structured results (discriminated unions) from async domain
  operations so callers handle every outcome explicitly.
- Group modules by feature or domain responsibility. Each feature colocates its
  modules, components, views, and tests and exposes explicit public entry points;
  everything else stays private to the feature.
- Consumers import another feature only through its public entry points, never
  its private internals (views, internal components, helpers, or tests). Type-only
  imports and re-exports follow the same import direction.
- Shared modules depend only on other shared modules or public feature contract
  entry points, never on a feature's private internals. Promote a module to a
  shared directory only when a second consumer exists.
- Projects declare their concrete public entry points and keep the single
  machine-enforced import allowlist (restricted-import patterns, layout checks,
  or equivalent) in one owning configuration; rules and tests reference that
  owner instead of duplicating the allowlist.
- Keep server-only concerns (database access, privileged service clients,
  secrets) out of browser import graphs; privileged logic belongs in the service
  tier.
- Treat project toolchain packages (compiler, linter, formatter, test runner,
  framework) as project dependencies pinned in the project manifest and
  lockfile, not global installs; invoke them from the project's local dependency
  tree.

---

# 5. Readability

- Write straightforward, traceable control flow with early returns, small named
  functions, and names that express intent. Avoid hidden side effects inside
  getters, type assertions, or module-level code.
- Delete dead code, commented-out implementations, and obsolete compatibility
  branches rather than keeping them alongside the current shape
  (`migration.md`).
- Prefer one clear implementation over speculative abstractions or parallel
  helpers. Comments explain local intent or constraints, not restate code.

---

# 6. Testing

- Unit-test domain helpers, state transitions, and boundary parsers directly,
  including each discriminated state and failure result.
- Cover request/response paths with integration tests.
- Test the edge cases the types cannot express at runtime: missing fields,
  wrong shapes, boundary values, and malformed input.

---

# 7. Bounded External Calls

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
