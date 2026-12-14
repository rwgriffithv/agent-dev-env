# Client IP Standards

How services determine the real client IP behind proxies and tunnels, for
rate limiting, audit logs, and abuse response. A wrong client IP silently
breaks per-client limits (everyone shares the proxy's bucket) or lets
clients spoof their identity.

The trust model has two tiers: **public traffic carries
`CF-Connecting-IP` from the edge; internal traffic is authenticated by
tokens.** A forwarded IP header is never an identity, and only the app
tier's own assertion is trusted for internal hops.

This rule is the policy. The consuming project records its concrete
topology, trusted headers, and proxy configuration in its own
documentation, and every other document references that record instead of
restating it.

---

# 1. The Socket Address Is Usually the Proxy

Behind a tunnel/reverse proxy, the TCP peer is the proxy or the calling
application container - never the browser. The real client IP exists only
if a trusted intermediary forwards it in a header. Resolve it in exactly
one helper per service and use that helper everywhere (rate-limit keys,
audit `ip` fields, logs); never read proxy headers ad hoc at call sites.

---

# 2. Trust Only Private Peers

Honor forwarded-IP headers **only** when the socket peer is on a private
network (RFC 1918, loopback, link-local, IPv6 ULA/loopback, including
`::ffff:`-mapped forms) - the same private-address predicate the service
uses to decide `trustProxy`. From a public peer, ignore all forwarded
headers and use the socket address. Clients must never be able to rotate
their rate-limit bucket by sending their own headers.

Private-peer trust is necessary but not sufficient: the edge proxy is a
private peer too, so the peer address alone never justifies trusting an
arbitrary header. Only the headers in §3 are ever read.

---

# 3. Header Contract

- `CF-Connecting-IP` - set by the Cloudflare edge (any client-supplied
  value is overwritten there) and passed through the tunnel and Caddy
  (`header_up`). This is the **only edge-sourced** header a service may
  use as the client IP, and only under §2.
- `X-Forwarded-For` - **never used as identity.** It has append
  semantics: Cloudflare preserves an incoming value and appends to it, so
  the leftmost entry is client-controlled and can rotate buckets. Only
  entries appended by your own trusted proxies are trustworthy; if a
  deployment truly needs it, walk from the right past known proxies -
  never take the first entry. Strip it at the edge on public routes
  (Caddy: `header_up -X-Forwarded-For`) so a future route cannot
  accidentally trust a client-influenced chain.
- `X-Client-IP` - an **app-tier assertion**, trusted only by a
  backend-only service (one with no edge route) and only from a private
  peer. The app derives it at its own edge from `CF-Connecting-IP`
  (validated as an IP literal), never from a browser-supplied value.
  Edge-facing services must ignore it entirely, and the edge proxy strips
  any client-supplied value on public routes (Caddy:
  `header_up -X-Client-IP`).

---

# 4. Validate Before Trusting

A forwarded candidate counts only if it parses as an IP literal
(`net.isIP` or equivalent): take the first comma-separated entry, trim
it, validate it, otherwise fall through to the next source and finally
the socket/`req.ip`. Never bucket or log raw header strings - garbage
values become attacker-controlled keys and log content.

---

# 5. Precedence by Topology

- **Edge -> proxy -> service:** `CF-Connecting-IP`, then the socket
  address. All validated.
- **App tier -> backend-only service:** `X-Client-IP` (the app's
  assertion, private peer only), then `CF-Connecting-IP`, then the socket.
- **Direct local development:** socket address.

A service reachable **both** ways must classify **per route**: trust is a
property of the route's exposure, not the service's. Edge-facing routes
never trust `X-Client-IP`; backend-only routes may. If a route cannot be
classified explicitly, treat it as edge-facing. The media service, for
example, serves both public reads and internal API calls and therefore
never trusts `X-Client-IP`.

For deployments built on `web-deploy-env`, the route classes and credential
model are owned by its
[service exposure model](../../web-deploy-env/docs/service-exposure.md). Link
to that model rather than restating its taxonomy.

Document which topology each service uses and which header its buckets
key on. If an app tier does not forward the client IP, state plainly that
its users share the app container's bucket.

---

# 6. Uses and Limits

Use the resolved IP for rate-limit keys, audit metadata, and ban lists -
one resolution path for all three. Never use it for authorization: that
is what tokens and signed grants are for. Health endpoints stay exempt
from limiting.

Prefer per-client buckets over per-identifier lockouts: an identifier
bucket lets anyone lock a known username out for the window. Per-account
brute-force protection should not block a request that presents the
correct password.
