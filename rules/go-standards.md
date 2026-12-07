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

- Organize packages around clear domain responsibilities.
- Define narrow interfaces where they are consumed, not up front.
- Use strongly typed structs for requests, responses, and domain state;
  do not model structured payloads as untyped maps.

---

# 3. Concurrency and Lifecycle

- Keep goroutine lifecycles explicit with cancellation and completion
  signals (`context.Context`, `sync.WaitGroup`, channels with clear
  ownership).
- Never spawn unbounded goroutines.
- Handle termination signals so active requests drain and background
  workers stop without abrupt drops.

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
