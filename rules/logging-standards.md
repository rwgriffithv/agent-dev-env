# Logging Standards

Service logs are an operational interface: they explain failures, state
transitions, and domain outcomes to an operator. Keep them structured,
predictable, and quiet enough to be useful, and never expose secrets or user
content.

This rule owns logging behavior for backend services and long-running daemons.
Lifecycle script output belongs to `scripting-standards.md` §8, container log
drivers and retention to `container-standards.md`, and the threshold for adding
observability to `simplicity-standards.md`. Service documents record concrete
event names and domain-specific redaction rules as applications of this rule.

---

# 1. Output and Ownership

- Backend services write structured JSON to stdout, one object per event. Use
  the standard structured logger for the language (Go: `log/slog`) instead of
  formatting log lines by hand.
- Failures that occur before the logger exists, including invalid configuration
  and missing required startup inputs, go to stderr with a service prefix and a
  non-zero exit. Early diagnostic warnings may use the same stream.
- Services never write, rotate, or retain their own log files. The container or
  execution platform owns collection and retention; Compose logging settings
  follow `container-standards.md`.
- Log each failure once, at the boundary that owns the decision. Return errors
  with context to callers instead of logging the same error at every layer.

---

# 2. Level Configuration

- Use the generic `LOG_LEVEL` key for configurable service verbosity. Do not
  add service-prefixed variants or compatibility aliases; deployment-level
  overrides are mapped to `LOG_LEVEL` for each service.
- `LOG_LEVEL` is optional with default `info`. Empty or whitespace-only values
  are unset. Trim surrounding whitespace and compare case-insensitively; accept
  only `debug`, `info`, `warn`, and `error`, and reject every other value.
- The consuming service validates `LOG_LEVEL` at its configuration boundary
  before constructing runtime state. An invalid value fails startup with an
  error naming the variable and accepted values; there is no silent fallback
  (`config-standards.md` §7).
- Env templates document `LOG_LEVEL` as an optional value under the generic
  logging convention, not under a service-specific name
  (`env-standards.md`). Compose and scripts forward it without reimplementing
  its validation.

---

# 3. Event Selection and Levels

- Do not add HTTP access logging. Successful routine requests and health,
  readiness, and liveness probes produce no generic request-completion entry;
  repeated probe traffic must not fill service logs.
- Log unexpected internal failures at `error`, with request context when one
  exists. Expected client and domain failures are returned as stable response
  codes and are not logged as server failures.
- Log intentional lifecycle and domain events at `info` (or `warn` for
  recoverable degradation): startup and listening, shutdown, maintenance and
  worker outcomes, and session or operation outcomes needed by an operator.
  These events are metadata-only and follow §4 and §5.
- Use `debug` for optional diagnostic detail that is disabled by default. Debug
  entries obey the same field and privacy rules as higher levels.
- An event must have an operator or maintainer use. Do not add routine access
  entries, repeated cross-layer error entries, or unread counters
  (`simplicity-standards.md`).

---

# 4. Field Conventions

Use stable field names so operators and log queries do not need per-service
exceptions.

- Use `err` for the underlying error value (in Go, pass the `error` to
  `slog`). Do not store safe outcome codes in `err` or raw error values in
  `code`.
- Use `code` for a stable, non-sensitive error or outcome identifier. Keep the
  value set finite and documented in the owning service; never construct codes
  from error text or user input.
- Include `method` and `path` on HTTP internal-failure events, with no query
  string or fragment. Response-encoding failures include `status`.
- Put variable facts in attributes: identifiers, counts, byte totals,
  durations, modes, states, and stable outcomes. Keep `msg` a short, stable
  event description instead of interpolating values into it.
- Reuse the standard field names above across services and keep field names
  consistent within a service.

---

# 5. Privacy and Redaction

Treat every log entry as retained operational data, including at debug level.

- Never log credentials or secrets: passwords, API or management tokens,
  bearer or capability tokens, cookies, authorization headers, signing keys,
  or secret-bearing URLs and query strings.
- Never log request or response bodies, user-provided text, transcripts,
  uploaded or generated media, messages, or other user content, and never log
  raw database rows. Log identifiers, counts, and stable codes instead.
- Treat error text as potentially sensitive. Errors derived from external or
  user-controlled input can embed bodies, headers, or content; map expected
  failures to stable codes and redact or avoid logging their raw errors.
- Do not log arbitrary object dumps or structs that may gain sensitive fields
  later. Select explicit safe fields at the logging call site.
- Service-specific rules may forbid additional domain content; they never relax
  these requirements.

---

# 6. Verification

Logging is contract behavior and is tested alongside responses and
configuration.

- Inject or capture loggers in tests; do not assert against the process's
  shared stdout or stderr.
- Test that valid `LOG_LEVEL` values, including surrounding whitespace and mixed
  case, load successfully and that invalid values fail configuration loading.
- Test that successful routine requests and health or readiness probes emit no
  log entries, and that failure and domain events include the documented fields.
- Put a unique sensitive marker in request bodies and fields used by negative
  tests, then assert the marker never appears in captured logs.
