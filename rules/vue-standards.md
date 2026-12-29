# Vue Standards

Baseline rules for Vue 3 single-page applications built with Vite, Vue Router,
and Pinia: component structure, feature boundaries, state, routing, and
accessibility.

These rules apply alongside `typescript-standards.md` and `css-standards.md`.
Vite build configuration, route policy, and framework version pins are
project-owned.

---

# 1. Components

- Use single-file components with `<script setup lang="ts">`, then `<template>`,
  then `<style scoped>` when styles are needed.
- Write global styles (tokens, reset, base elements) only in dedicated base
  stylesheets; everything else stays scoped to its component.
- Import components, composables, and types explicitly. Do not rely on
  auto-import plugins, file-based routing, or generated virtual type layers.
- Type props and emits with type-based declarations (`defineProps<...>()`,
  `defineEmits<...>()`); provide defaults explicitly.
- Keep components focused on presentation and interaction. Data fetching and
  transport concerns belong in a feature API module; domain rules stay in pure
  helpers or the server tier.
- Give interactive controls semantic markup, labels, keyboard access, visible
  focus, and appropriate ARIA state; honor reduced-motion preferences.

---

# 2. Feature Boundaries

- Group application code by feature or domain. Each feature owns its API module,
  types, components, and views; shared UI primitives and utilities live in
  dedicated shared directories only after a second consumer exists.
- Route views load lazily from an explicit route table. A view imports its own
  feature modules plus shared modules; features never import another feature's
  internals.
- A single shared API client is the only module that performs raw network I/O.
  Feature API modules call that client and own their payload validation and
  mapping; components and stores consume the resulting domain types.
- Validate every external payload at the boundary and map it once into domain
  types. Do not pass raw transport shapes through components or stores.

---

# 3. State Management

- Use Pinia setup-store syntax (`defineStore(id, () => { ... })`) for genuine
  cross-route state only. Component-local state stays in `ref`/`computed`.
- Keep stores thin: state, derived values, and actions that call the feature API
  module. Do not put transport parsing or DOM work in a store.
- Never persist secrets, session tokens, or browser-only encryption keys in
  stores or storage beyond what the security contract explicitly requires.
- Clear user-scoped stores, pending requests, and upload state on logout or an
  authoritative `401`/`403`.
- Invalidate or refetch explicitly after mutations; do not rely on implicit
  cache magic.

---

# 4. Routing and Guards

- Define routes in one explicit table with lazy view imports and route metadata
  (title, robots/noindex, layout, authorization needs).
- Implement navigation policy (auth redirects, role checks, not-found handling,
  signed-out states) centrally in a router guard. Keep guards UX-only; the
  server remains the authorization authority and returns the error status.
- Preserve URL paths, query parameters, and deep links. On navigation, update
  document metadata and manage focus/scroll for the new view.
- Distinguish "unauthorized route" (redirect) from "signed-out view" (render a
  sign-in prompt without redirecting) according to the project's route matrix.
- Resolve session state through the application's API before authorizing admin
  routes, and avoid fetching protected data before a redirect.

---

# 5. Async Work and Lifecycle

- Handle every promise: await it, return it, or attach an explicit rejection
  handler. Never leave floating promises or unhandled rejections.
- Cancel or ignore stale work when a component unmounts or route parameters
  change; release timers, listeners, observers, and polling when no longer
  needed.
- Model loading, empty, error, and ready states explicitly in views; preserve
  accessible error recovery.
- Make external script loaders idempotent and failure-aware: reuse an already
  loaded script, expose a retry path, and do not request when the feature is
  unavailable.
- For realtime connections, require bounded reconnect with backoff, heartbeat
  detection, cleanup on unmount, and no unbounded auth-failure retry loop.

---

# 6. Testing

- Unit-test pure domain helpers, API validation, and store actions directly.
- Mount views and components with Vue Test Utils using real Pinia and a memory
  Vue Router; assert user-visible states and interactions rather than internals.
- Cover route guards, signed-out/admin matrices, loading/error/not-found states,
  and critical browser flows (uploads, streaming, encryption) in end-to-end
  tests where unit tests cannot prove the integration.
