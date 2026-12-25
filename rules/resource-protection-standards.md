# Resource Protection Standards

Backend services protect the resources they expose and consume. Protection must
be enforced by the owning server with server-side state, not delegated to
callers, capability claims, or deployment edge rules. This rule defines the
shared authority model, response contract, and verification expectations for
rate limiting, concurrency, queues, and other capacity controls.

This rule owns cross-service protection principles. Concrete routes, setting
keys, defaults, error codes, and limits belong to the owning service
documentation and implementation. Deployment wiring belongs to the deployment
architecture documentation in `web-deploy-env`.

---

# 1. Authority and Ownership

- The service that exposes or consumes a resource owns its protection. Limits
  are enforced server-side from authoritative server state.
- Capability claims, client values, and configuration inputs may narrow what a
  caller is allowed to do, but never widen a server limit. Effective limits
  are bounded by the live server policy and any hard ceiling.
- Treat per-grant budgets as delegated lease bounds, not as a replacement for
  per-subject, per-principal, or shared capacity controls.
- Keep distinct scopes separate and named for the resource they protect. Do not
  charge two policy meanings against one mislabeled counter.
- Shared process, queue, storage, or worker capacity is enforced independently
  of any caller key.
- Explicit delegation in an approval plan may narrow these rules for a
  documented route class; it does not silently relax the default.

---

# 2. Choosing a Key

Match the limiter key to the resource being protected:

- Edge flood control may key on a resolved client address before credentials
  are verified. Follow `client-ip-standards.md` for trusted resolution; never
  trust caller-controlled forwarding or identity headers.
- Authenticated and capability operations key on the verified principal,
  subject, grant, or session identifier after validation.
- Backend-only services key on verified service identity or principal, not on
  client-address headers unless an explicit contract delegates a real client
  address to them.
- Shared capacity uses an unscoped process or resource key.
- Include the route class or resource kind in edge limiter keys so traffic on
  one class does not consume another class's bucket.

An edge admission bucket counts attempts before handler work, including
requests later rejected by origin, authentication, authorization, or payload
validation. Domain counters charged only for admitted work must run after those
checks and must not consume state on rejection.

---

# 3. Limit and Counter Semantics

- Rejected operations do not consume domain quota or lease budget. Check and
  increment related counters atomically, or otherwise prove that a rejection
  leaves them unchanged.
- Do not charge a domain budget when a request is rejected by a shared
  concurrency or admission gate before work starts.
- Live policy changes apply to existing grants where the policy is a server
  ceiling. Lowering a ceiling clamps the next request against the new value.
- Expiry, reset, window duration, and admission outcomes are explicit and
  tested. State the reset semantics in the owning service documentation.
- A shared limiter library may own mechanical fixed-window bucket behavior.
  Domain gates that combine budgets, expiry, concurrency, or capacity stay with
  the domain that owns those invariants.

---

# 4. Bounded In-Memory State

In-memory counters are the default for single-process services unless a
distributed store is an explicit deployment requirement.

- Every growing map or cache must have a live or configured upper bound. An
  expiry sweep trigger alone is not a bound if unexpired entries can grow
  without limit.
- Clean up expired entries first, then evict non-current entries when the map
  remains above its bound. Never evict the caller's own active bucket in a way
  that silently resets its limit.
- Bound each map independently and make the bound live-configurable when other
  service limits are live-configurable.
- Inject time for deterministic tests. Define when sweep state initializes so
  tests do not depend on wall-clock construction time.
- Document that process-local state resets on restart and is not coordinated
  across replicas. Do not claim distributed guarantees from a local limiter.
- Normalize invalid limits, windows, and bounds defensively, and test the
  normalization at the package boundary.

---

# 5. HTTP Protection Responses

- Use `429` for caller-scoped outcomes: rate or cooldown limits, per-caller
  concurrency or active-resource caps, and terminal per-grant or per-account
  budgets.
- Use `503` for shared temporary capacity, queue or worker saturation, or a
  required dependency or capacity being unavailable. Keep domain-specific
  storage quota statuses separate.
- Return the service's stable error-code body and `Cache-Control: no-store` on
  protection errors and refusals. Do not let an error or refusal be cached.
- Emit `Retry-After` only as an integer delta-seconds value of at least `1`,
  rounded up, when retry timing is meaningful and bounded. Prefer the computed
  reset delay for fixed-window limits.
- A small fixed minimum backoff is allowed only for bounded temporary capacity
  queues, and the owning documentation must describe it as a minimum backoff,
  not a drain estimate.
- Omit `Retry-After` for terminal quotas or leases, permanent unavailability,
  and shared backlogs whose drain time cannot be bounded. Never emit an
  HTTP-date value.
- Do not emit legacy `RateLimit-*` headers or draft rate-limit quota headers.
  Do not disclose limit values, remaining counts, or reset timestamps unless an
  explicit contract requires them.

---

# 6. WebSocket and Streaming Boundaries

- Protection middleware may reject an HTTP upgrade request with a normal HTTP
  protection response before the upgrade completes.
- After a connection is upgraded, HTTP response headers no longer apply.
  Existing protocol errors, session limits, duration limits, message-size
  limits, and concurrency controls govern unless the protocol explicitly
  defines in-band rate-limit errors.
- Do not add a new post-upgrade protection protocol merely to reuse an HTTP
  status and header contract. Document the pre-upgrade versus post-upgrade
  boundary in the owning protocol documentation.

---

# 7. Edge and Dependency Boundaries

- Edge and CDN controls may supplement protection but are never the authority
  for application limits. The service must enforce its own bounds.
- Follow `client-ip-standards.md` for trusted address resolution and private
  peer assumptions. Do not derive identity or limits from arbitrary request
  headers.
- Fail closed when a required verifier or dependency is unavailable on a
  capability or management path. Public immutable resources may continue when
  explicitly documented.
- Keep management and health routes outside edge flood buckets only when they
  remain hidden from public ingress and reachable only on the protected
  backend boundary.

---

# 8. Ownership and Documentation

- One rule owns cross-service protection principles, one deployment document
  owns the deployment architecture and service matrix, and each service
  document owns its published routes, stable error codes, and special cases.
- Define concrete setting keys, defaults, and ranges in the owning service's
  settings definitions. Define environment names in its configuration layer
  and first-boot examples in its template. Service documentation references
  these owners instead of duplicating value tables.
- Keep each protection fact near the code that enforces it. Do not create
  parallel policy checklists or compatibility copies.
- Record breaking protection-contract changes as current-shape changes. Do not
  add migration, version-detection, or compatibility branches for old response
  headers, status codes, or setting rows.

---

# 9. Verification

Protection behavior is a tested contract, not only a configuration value.

- Test allowed and rejected boundaries, reset and expiry, key isolation between
  resource classes, map bounds, live setting changes, and rejected requests
  leaving domain counters unchanged.
- Assert both presence and absence of `Retry-After`, and assert absence of
  retired quota headers on success and rejection responses.
- Test trusted and rejected client-address sources at the HTTP boundary,
  including spoofed headers, public peers, and invalid address values.
- Test edge rejection before handler work where it changes observable
  accounting, and test pre-upgrade rejection for WebSocket routes.
- Verify shared capacity and queue-full paths with their documented status,
  code, and retry behavior. Run race-enabled tests for concurrent limiter and
  domain-gate state.
- Use host verification for real edge, tunnel, load, and resource-profile
  behavior that unit and service tests cannot prove locally.
