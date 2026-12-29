# CSS Standards

These rules define how stylesheets stay scoped, predictable, and owned by the
component or layout that renders the markup. They also define the visual quality
bar: UI is a product surface, so hierarchy, spacing, typography, color,
interaction states, and responsive behavior must be intentional and consistent
across the application.

Styles are part of the component contract: class names must communicate
ownership, selectors must not depend on unrelated DOM structure, and shared
visual language must come from tokens and shared primitives. Passing functional
tests does not excuse browser-default controls, cramped or sprawling layouts,
inconsistent spacing, or missing interaction states.

---

# 1. Visual Language and Hierarchy

- Establish a clear hierarchy on every screen: page title, section headings,
  readable body text, control labels, supporting hints, and one visually
  dominant primary action per region. Secondary, cancel, and destructive actions
  use subordinate button treatments.
- Build from shared design primitives: global tokens, base control styles,
  layout containers, form groups and grids, buttons, feedback messages, page
  headers, and section patterns. Do not recreate one-off control, button, or
  spacing styles in a component when a shared primitive exists.
- Apply the shared spacing, type, control-height, radius, border, and surface
  scale rather than inventing per-screen values. Token ownership and literal
  value limits are defined in Tokens and Theming.
- Keep layouts scannable and balanced: constrain long-form readable widths,
  maintain consistent section rhythm, avoid cramped clusters and excessive empty
  space, and ensure long text and identifiers wrap cleanly.
- Use color semantically (surface, border, text, muted, primary, success,
  warning, error) with sufficient contrast. Never rely on color alone; pair
  state colors with text, an icon, or a border.
- Do not leave unstyled browser defaults inside an otherwise styled
  application. Form controls, buttons, links, focus indicators, tables, and
  feedback must visibly belong to the shared design system.

---

# 2. Forms and Controls

- Forms use one consistent layout: labels sit consistently relative to their
  controls (for example, a shared label-above-control pattern), grids use the
  shared gaps, help text and validation messages appear in predictable
  positions, and related controls share a consistent grouped layout.
- Group form actions in a consistent action row with a visually dominant
  primary action. Keep destructive, cancel, and secondary actions subordinate
  and consistently placed.
- Style every control state: default, hover, focus-visible, active, disabled,
  readonly, pending, error, and success. Preserve a visible focus indicator and
  never remove an outline without an equally visible replacement.
- Style hints and validation messages in relation to the control they describe
  without causing jarring layout shifts. Style placeholder text as secondary
  supporting content, never as the visual replacement for the persistent label
  required by `vue-standards.md`.
- Compact inline controls (toolbars, filters, search rows, tag editors) still
  use the shared control appearance and align labels and controls consistently.
  Let them wrap and flex on narrow viewports instead of clipping.
- Keep base control styling shared and low-specificity. Component rules add
  layout, grouping, and state-specific differences rather than duplicating the
  full appearance of inputs, selects, textareas, checkboxes, or buttons.

---

# 3. Ownership and Slot Hooks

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

# 4. Naming and State

- Use lowercase kebab-case names that describe semantic role or structure
  (`card`, `card-media`, `nav-section`), not incidental appearance or temporary
  layout properties.
- Prefix hooks with the owning parent or component so names cannot collide
  across features.
- Use `data-*` attributes or ARIA state selectors for runtime state controlled
  by component logic (`[data-visible="true"]`, `[data-hydrated="true"]`,
  `[aria-expanded="true"]`). Use class names for stable structure and variants.
- Use the same class names for the same visual role across screens; do not
  invent screen-specific classes for an identical button, badge, hint, or
  feedback state.
- Use IDs for document anchors and form labels, never as styling selectors.

---

# 5. Selectors and Specificity

- Prefer flat, low-specificity class selectors. Scope descendant selectors
  under the component root or a parent-owned slot hook; do not reach across
  unrelated components.
- Keep base element and reset rules low-specificity (for example `:where()` or
  a cascade layer) so component classes and shared primitives remain easy to
  override without escalation.
- Group shared rules on one selector list instead of duplicating declarations
  across contexts.
- Fix shared primitives and tokens when multiple screens need the same change
  instead of adding page-specific override chains.
- Do not use `!important` for routine overrides. If a third-party or external
  stylesheet forces it, scope the rule narrowly and comment the reason.
- Keep new resets and global element selectors in one base section or cascade
  layer. Component rules must scope their element selectors to the component and
  must not leak broad tag selectors into unrelated markup.
- Use inline styles only for truly dynamic runtime values (for example a
  computed progress width or media position); theme, spacing, and static layout
  belong in stylesheets.

---

# 6. Tokens and Theming

- Define shared colors (including semantic feedback colors), typography,
  spacing, radii, borders, shadows, and z-index layers as custom properties in
  one root or theme layer, then reference those tokens.
- Prefer semantic tokens (`surface`, `border`, `muted`, `primary`, `success`,
  `warning`, `error`) over raw palette values in component rules so themes and
  state treatments stay coherent.
- Use tokens for shared values. One-off local geometry may stay literal when
  extracting a token would obscure intent; do not scatter duplicate colors,
  font sizes, spacing values, or radii across component rules.
- Use component-local custom properties for variant values when they keep one
  rule set readable; expose them on the component root rather than scattering
  multiple overrides.
- When a value or pattern repeats across screens, promote it to a token or
  shared primitive rather than maintaining parallel copies.

---

# 7. Layout, Media, and Interaction

- Use flexbox or grid and responsive sizing (`minmax()`, `min()`, `clamp()`)
  instead of fixed dimensions that clip or overflow content. Reserve fixed
  positioning for containers, overlays, and decorative backgrounds whose owner
  establishes the containing block.
- Make layouts adapt from narrow phones to wide desktops: form fields and
  action rows wrap, toolbars remain usable, content wraps instead of causing
  page-level horizontal overflow, and wide tables scroll inside a contained
  wrapper.
- Give replaced media (`img`, `video`, `canvas`) explicit dimensions or a sized
  container plus `object-fit` so loading does not shift layout.
- Keep interactive targets reachable and large enough to use. Follow the
  focus-visibility requirement in Forms and Controls.
- Honor `prefers-reduced-motion` for non-essential animation and transitions.

---

# 8. Lifecycle and Verification

- Change markup and CSS in the same change. When a class or element is removed,
  delete its selectors; do not keep compatibility classes or legacy selectors
  (`migration-standards.md`).
- Reuse existing component, layout, form, and slot hooks before adding wrappers
  or ad hoc classes.
- Verify the rendered result, not just compilation and tests: inspect affected
  pages at desktop and narrow viewport widths and in their loading, empty,
  error, pending, disabled, and focus states. Use browser checks, screenshots,
  or component/end-to-end tests where behavior or layout matters.
- Check sibling pages that share a primitive when changing it so the
  application keeps one coherent visual language.
