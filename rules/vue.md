# Vue Standards

Baseline rules for Vue 3 single-page applications built with Vite, Vue Router,
and Pinia: component structure, view composition, forms and UI states, feature
boundaries, routing, and accessibility.

These rules own Vue component and view behavior. Visual design, layout, and
styling details are owned by `css.md`; type contracts, validation, and
code structure are owned by `typescript.md`. A view is not complete
until it is readable, semantically structured, responsive, and explicit in
every UI state.

These rules apply alongside `typescript.md` and `css.md`.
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
- Keep templates shallow and readable. Extract repeated markup, complex
  conditionals, or form/state handling into child components, composables, or
  pure helpers instead of growing a view into a dense template.
- Reuse shared layout, page-header, form, feedback, action, and table
  components before creating a page-specific equivalent; compose views from
  primitives rather than restyling controls locally.
- Give interactive controls semantic markup, labels, keyboard access, and
  appropriate ARIA state; focus visibility and reduced-motion styling are owned
  by `css.md`. Prefer native buttons, links, inputs, selects,
  fieldsets, and labels over clickable `div` or `span` elements.

---

# 2. Views, Forms, and UI States

- Give every view a clear semantic structure: a page heading, ordered section
  headings, landmarks where appropriate, and grouped actions. Do not skip
  heading levels to change text size. Visual hierarchy and action emphasis are
  owned by `css.md`.
- Render every state modeled for the view (see UI State and Form Contracts in
  `typescript.md`) with readable feedback and a recovery path where
  one exists. Never leave a blank or stale screen while loading or after an
  action fails.
- Forms use persistent visible labels for every control, except intentionally
  compact controls that still have an accessible name. Use `fieldset` and
  `legend` for related groups, native `form` submission with an explicit submit
  button, and the shared label/control/hint/error and action-row patterns from
  `css.md`.
- Render field- and action-scoped validation feedback from structured results
  (owned by `typescript.md`), and do not discard user input when
  validation or submission fails. Do not use placeholders as labels.
- Disable submit actions only while an action is pending or genuinely
  unavailable, and indicate pending work in the control label so duplicate
  submissions are prevented without hiding why the action is unavailable.
- Give compact row or toolbar controls (filters, search, inline actions)
  accessible names and the same validation and feedback behavior as full-page
  forms; follow `css.md` for their visual alignment and wrapping.
- Compose views from the shared responsive layout primitives rather than
  assuming a wide viewport or suppressing overflow at the page level; layout
  behavior is owned by `css.md`.

---

# 3. Feature Boundaries

- Group application code by feature or domain. Each feature owns its API module,
  types, components, and views; shared UI primitives and utilities live in
  dedicated shared directories only after a second consumer exists.
- Route views load lazily from an explicit route table. A view imports its own
  feature modules plus shared modules; features import another feature only
  through its public entry points (`typescript.md` §4).
- Shared presentational components are domain-agnostic layout and UI primitives.
  They receive data and behavior through props/emits or declared public feature
  contracts; they own no domain/API state and never import a feature's private
  internals.
- A single shared API client is the only module that performs raw network I/O.
  Feature API modules call that client and own boundary validation and mapping
  per `typescript.md`; components and stores consume only mapped
  domain types.

---

# 4. State Management

- Use Pinia setup-store syntax (`defineStore(id, () => { ... })`) only for
  API-backed domain state shared across routes, views, or a persistent layout
  shell, including state read by a layout and mutated from a nested route. Give
  each resource exactly one owning feature store; shared presentational
  components never define or own a store.
- Keep Pinia out of component-local UI state: form drafts and validation,
  pending/error/success messages, disclosure/drawer/breakpoint state, and
  route-scoped page data stay in `ref`/`computed` or component-local
  composables.
- Keep transient transport and media state local so it tears down with the
  component: uploads, progress, polling, streaming connections, playback, and
  action submissions do not belong in a store.
- Use props/emits or `provide`/`inject` for small presentation or
  subtree-scoped context that does not need app-wide access. Do not build an
  ad hoc reactive singleton or a fallback composable that duplicates shared
  domain state; API-backed cross-route state belongs in a feature store.
- Do not use Pinia as a persistence layer. Browser storage, session storage,
  and IndexedDB remain explicit storage helpers; never persist secrets, session
  tokens, or browser-only encryption keys in stores or storage beyond what the
  security contract explicitly requires.
- Keep stores thin: state, derived values, and actions that call the feature
  API module. Do not put transport parsing, DOM work, or component lifecycle
  hooks in a store; the owning component or layout coordinates mount, refresh,
  and teardown.
- Invalidate or refetch explicitly after mutations; do not rely on implicit
  cache magic, event buses, or background polling. Fetch a fresh capability or
  resource when the contract requires it rather than reusing stale state.
- Guard overlapping loads with request generations or cancellation so an older
  response cannot overwrite newer state, and abort or ignore in-flight work when
  its owner unmounts.
- Clear user-scoped or route-layout stores, pending requests, and private state
  when the owning layout unmounts or on logout or an authoritative `401`/`403`.
- Unit-test store actions directly for success, empty/error, stale-response,
  and reset behavior.

---

# 5. Routing and Guards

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

# 6. Async Work and Lifecycle

- Handle every promise: await it, return it, or attach an explicit rejection
  handler. Never leave floating promises or unhandled rejections.
- Cancel or ignore stale work when a component unmounts or route parameters
  change; release timers, listeners, observers, and polling when no longer
  needed.
- Couple async lifecycle with the view state model owned in
  `typescript.md` and rendered under Views, Forms, and UI States.
- Make external script loaders idempotent and failure-aware: reuse an already
  loaded script, expose a retry path, and do not request when the feature is
  unavailable.
- For realtime connections, require bounded reconnect with backoff, heartbeat
  detection, cleanup on unmount, and no unbounded auth-failure retry loop.

---

# 7. Testing

- Unit-test Pinia store actions directly; pure domain helpers, state
  transitions, and boundary parsers are tested under `typescript.md`.
- Mount views and components with Vue Test Utils using real Pinia and a memory
  Vue Router; assert user-visible states and accessible roles/labels rather
  than internals.
- Cover route guards, signed-out/admin matrices, loading/empty/error/not-found
  states, form validation and pending states, and critical browser flows
  (uploads, streaming, encryption) in end-to-end tests where unit tests cannot
  prove the integration.
- Verify functional browser flows here; verify rendered responsive layout and
  visual states as required by `css.md`.
