# CSS Standards

These rules define how stylesheets stay scoped, predictable, and owned by the
component or layout that renders the markup. Styles are part of the component
contract: class names must communicate ownership, selectors must not depend on
unrelated DOM structure, and shared visual language must come from tokens.

---

# 1. Ownership and Slot Hooks

- Every component owns the class names in its own markup and the rules that
  style its internals.
- When a parent component places, sizes, or themes a child, pass an explicit
  slot class from the parent and style that hook. Do not use a child's internal
  class names as the placement selector or assume its DOM shape with selectors
  such as `.parent > picture` or `.parent .child-root`.
- Name slot hooks for the parent and role, not after the child's internal
  markup or class names (for example `.panel-media` or `.panel-video`, not
  `.panel .child-root` or `.panel > picture`). The hook stays valid if the
  child's internal markup changes.
- Shared fill or layout rules that apply wherever a slot appears must live on
  the slot hook once, not be repeated for each parent context. Keep ancestor
  context selectors for context-specific differences only (for example
  `.panel-preview .panel-overlay`).
- A slot hook may need a few descendant rules scoped under it to make replaced
  media or child-rendered overlay layers fill the slot (for example
  `.panel-media img` or `.panel-media .child-poster`). Keep those rules to
  layout fitting; general appearance belongs on the child component's own
  classes or props, and the slot hook remains the placement selector.
- A parent-owned slot hook must be used by a stylesheet or documented as a
  named external styling contract. Do not add a slot solely for tests or
  possible future use. Variant classes encode stable component state (see
  Naming and State); they do not justify an otherwise unused parent-owned slot
  hook.

Example:

```html
<div class="panel">
  <picture class="panel-media">
    <img src="/photo.jpg" alt="" width="640" height="360">
  </picture>
</div>
```

```css
.panel-media { position: absolute; inset: 0; width: 100%; height: 100%; }
.panel-media img { display: block; width: 100%; height: 100%; object-fit: cover; }
```

---

# 2. Naming and State

- Use lowercase kebab-case names that describe semantic role or structure
  (`card`, `card-media`, `nav-section`), not incidental appearance or temporary
  layout properties.
- Prefix hooks with the owning parent or component so names cannot collide
  across features.
- Use `data-*` attributes or ARIA state selectors for runtime state controlled
  by component logic (`[data-visible="true"]`, `[data-hydrated="true"]`,
  `[aria-expanded="true"]`). Use class names for stable structure and variants.
- Use IDs for document anchors and form labels, never as styling selectors.

---

# 3. Selectors and Specificity

- Prefer flat, low-specificity class selectors. Scope descendant selectors
  under the component root or a parent-owned slot hook; do not reach across
  unrelated components.
- Group shared rules on one selector list instead of duplicating declarations
  across contexts.
- Do not use `!important` for routine overrides. If a third-party or external
  stylesheet forces it, scope the rule narrowly and comment the reason.
- Keep new resets and global element selectors in one base section or cascade
  layer. Component rules must scope their element selectors to the component and
  must not leak broad tag selectors into unrelated markup.

---

# 4. Tokens and Theming

- Define shared colors, spacing, radii, typography, shadows, and z-index layers
  as custom properties in one root or theme layer, then reference those tokens.
- Use tokens for values shared across components or themes. One-off local
  geometry may stay literal when extracting a token would obscure intent; do
  not duplicate a shared palette across component rules.
- Use component-local custom properties for variant values when they keep one
  rule set readable; expose them on the component root rather than scattering
  multiple overrides.

---

# 5. Layout, Media, and Interaction

- Use flexbox or grid and responsive sizing (`minmax()`, `min()`, `clamp()`)
  instead of fixed dimensions that clip or overflow content. Reserve fixed
  positioning for containers, overlays, and decorative backgrounds whose owner
  establishes the containing block.
- Give replaced media (`img`, `video`, `canvas`) explicit dimensions or a sized
  container plus `object-fit` so loading does not shift layout.
- Preserve visible focus indicators; never remove an outline without a visible
  replacement. Keep interactive targets reachable and large enough to use.
- Honor `prefers-reduced-motion` for non-essential animation and transitions.

---

# 6. Lifecycle and Verification

- Change markup and CSS in the same change. When a class or element is removed,
  delete its selectors; keep a compatibility class only for a named external
  consumer with a migration path.
- Reuse existing component and slot hooks before adding wrappers or ad hoc
  classes.
- Verify affected contexts, responsive sizes, and stateful selectors (including
  overlays and visibility attributes) in component or end-to-end tests where
  behavior matters.
