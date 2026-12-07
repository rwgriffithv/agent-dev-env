# Go Standards

Baseline rules for Go backend services: language and runtime practice,
package design, concurrency, readability, and testing.

Use Go for backend services, HTTP/RPC APIs, background workers, and network
daemons where low baseline memory, single-binary artifacts, and readability
matter. Do not use it for interactive frontend UIs or presentation layers -
those belong in TypeScript web applications (see `typescript-standards.md`).

---

# 1. Language and Runtime

- Prefer the standard library (`net/http`, `encoding/json`, `context`,
  `log/slog`, `sync`) before adding third-party packages. Add a dependency
  only when it provides clear, proven value.
- Handle every returned error. Wrap it with context using
  `fmt.Errorf("...: %w", err)`. Never ignore an error without an explicit,
  documented reason.
- Pass `context.Context` as the first argument to network, I/O, and worker
  operations so deadlines, cancellation, and request scope propagate.
- Do not keep global mutable state. Construct dependencies in entrypoints
  and pass them explicitly into structs, handlers, and workers.

---

# 2. Package Design

- One binary per service: `cmd/<binary>` contains only `main` - configuration loading, dependency construction, and process lifecycle. No business logic.
- All service code lives under `internal/` (not importable outside the module). Name packages for the domain responsibility they own (`store`, `token`, `ratelimit`), not for the layer they sit in.
- Keep one transport package (HTTP handlers, routing, error translation) separate from the domain packages it calls.
- One data-access layer per service: every SQL statement lives in the store package, which maps rows to domain types. Handlers and domain code never see driver rows.
- Handlers are thin: parse and validate the request, orchestrate domain calls, write the result. Invariants and business rules live in named functions or domain packages, never inline in the handler. Cross-cutting behavior (auth, error translation) is middleware or one shared function, not repeated per route.
- Errors crossing a layer boundary are typed (wrapping the cause with `%w`); the transport layer maps them to status codes once. Internal details never reach the response.
- Define narrow interfaces where they are consumed, not up front.
- Use strongly typed structs for requests, responses, and domain state; do not model structured payloads as untyped maps.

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
