# Go Standards

Baseline rules for Go backend services: language and runtime practice,
package design, concurrency, readability, and testing.

Keep Go code explicit and boring: small packages, injected dependencies,
propagated context, and errors that carry their cause. Prefer the standard
library until a dependency earns its place.

Use Go for backend services, HTTP/RPC APIs, background workers, and network
daemons where low baseline memory, single-binary artifacts, and readability
matter. Do not use it for interactive frontend UIs or presentation layers -
those belong in TypeScript web applications (see `typescript-standards.md`).

---

# 1. Language and Runtime

- Prefer the standard library (`net/http`, `encoding/json`, `context`,
  `log/slog`, `sync`) before adding third-party packages. Add a dependency
  only when it provides clear, proven value.
- Service logging uses the shared contract in `logging-standards.md`.
- Handle every returned error. Wrap it with context using
  `fmt.Errorf("...: %w", err)`. Never ignore an error without an explicit,
  documented reason.
- Pass `context.Context` as the first argument to network, I/O, and worker
  operations so deadlines, cancellation, and request scope propagate.
- Do not keep global mutable state. Construct dependencies in entrypoints
  and pass them explicitly into structs, handlers, and workers.

---

# 2. Package Design

- One binary per service: `cmd/<binary>` contains only `main` - configuration loading, dependency
  construction, and process lifecycle. No business logic.
- All service code lives under `internal/` (not importable outside the module). Name packages for
  the domain responsibility they own (`store`, `token`, `ratelimit`), not for the layer they sit in.
- Keep one transport package (HTTP handlers, routing, error translation) separate from the domain
  packages it calls.
- One data-access layer per service: every SQL statement lives in the store package, which maps rows
  to domain types. Handlers and domain code never see driver rows.
- Handlers are thin: parse and validate the request, orchestrate domain calls, write the result.
  Invariants and business rules live in named functions or domain packages, never inline in the
  handler. Cross-cutting behavior (auth, error translation) is middleware or one shared function,
  not repeated per route.
- Errors crossing a layer boundary are typed (wrapping the cause with `%w`); the transport layer
  maps them to status codes once. Internal details never reach the response.
- Define narrow interfaces where they are consumed, not up front.
- Use strongly typed structs for requests, responses, and domain state; do not
  model structured payloads as untyped maps. For a worked example of typed
  response envelopes and their contract tests, see the response-contract record
  in the `web-deploy-env` submodule (`docs/api-response-contracts.md`).

---

# 3. Concurrency and Lifecycle

- Keep goroutine lifecycles explicit with cancellation and completion
  signals (`context.Context`, `sync.WaitGroup`, channels with clear
  ownership).
- Never spawn unbounded goroutines. Bound native or CPU-heavy work with a
  semaphore or worker pool, and collapse duplicate concurrent work
  (singleflight) instead of repeating it.
- Handle termination signals so active requests drain and background
  workers stop without abrupt drops. Size the drain window for the slowest
  operation that cannot be cancelled, not just for HTTP handlers.

---

# 4. Readability

Prefer early returns, flat control flow, and clear function names over
clever abstractions, reflection, or heavy code generation.

---

# 5. Testing

Use table-driven subtests (`t.Run`) to cover normal paths, boundary inputs,
error cases, and concurrency behavior deterministically.

Run tests with the race detector (`go test -race`) for anything that shares
state between goroutines.

---

# 6. Static Frontend Assets

A Go service may serve small, static JavaScript and CSS assets for a narrow,
server-rendered UI: a login form, a terminal page, or a modest dashboard. That
is acceptable when the assets need no build step, package manager, or
client-side framework, and when the Go server remains the only authorization
boundary. Keep them:

- owner-served: embedded in the owning service binary and served same-origin
  from a versioned public route; consumers load that route and never vendor,
  fork, or re-bundle a copy;
- vendored or embedded in the binary, never fetched from a CDN at runtime;
- plain browser-compatible JavaScript in strict-mode IIFEs, with no framework
  runtime and no global state beyond one explicit namespace;
- limited to presentation and same-origin calls to authenticated server
  endpoints; never move authorization, validation, or secret handling into the
  browser;
- covered by the service's static tests and a restrictive CSP.

Choose the owner before choosing the language:

- A **service-owned client asset** is a narrow browser surface for one
  service's endpoints. The owning Go service keeps the source as the deployed
  artifact, embeds it, and serves it from a versioned route. Plain JavaScript
  is appropriate because the surface has no routing, component tree, or
  client-side domain state.
- An **application UI** owns routing, components, or domain state. Build it in
  TypeScript inside the application; do not host application UI from a Go
  service, and do not copy a service-owned client into the application bundle.
- Use a full TypeScript application (a Vue/Vite single-page application or
  another framework, per `typescript-standards.md` and `vue-standards.md`) when
  the UI has nontrivial state, routing, reusable components, or a team that
  benefits from type checking and a build pipeline. Do not add a Node build
  pipeline to a Go service just to serve a small buildless asset; if it needs a
  build step or type checking, it belongs in a TypeScript application. Do not
  let a static-asset directory grow into an untyped single-page application;
  move it to a TypeScript project instead.

A browser terminal is a permitted exception to the size guidance above. It is
one screen with no routing or reusable component tree, and the state it holds
(streaming output, resize, reconnect, input composition) is transport state the
server already owns. Keep such a client split into focused modules (session and
transport, rendering, optional voice, mobile input), embedded and
CSP-restricted, and covered by tests for its pure helpers. If it grows routing,
client-side domain state, or a component library, migrate it to TypeScript
rather than extending the exception.
