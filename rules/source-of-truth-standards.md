# Source of Truth Standards

Every fact, behavior, contract, rule, and documented claim must have one
authoritative owner. Other places reference that owner instead of restating it,
so a change updates one source and every consumer follows.

This rule defines the cross-cutting ownership and reference discipline. Domain
rules decide where each kind of fact belongs: `documentation-standards.md` for
documentation, `env-standards.md` and `config-standards.md` for configuration,
`database-standards.md` for data, and `meta-engineering.md` for rules and
skills. Do not repeat those domain ownership tables here.

---

# 1. One Authoritative Owner

- Give every fact, behavior, contract, schema, configuration shape, rule,
  skill, and documentation claim exactly one authoritative owner.
- The owner is the implementation, schema, template, example, rule, skill, or
  document that defines the fact. Implementation, schemas, and authoritative
  configuration examples own runtime behavior; rules and skills own agent
  behavior; the owning document owns its published usage and interface.
- Keep the owner near the behavior it defines. Another place may link to the
  owner or state only the local consequence needed to apply it.
- If two places claim authority, choose the owner and make the other a
  reference or remove the duplicate in the same change.

---

# 2. Reference Instead of Restating

- Link to the owner instead of copying definitions, policies, defaults, key
  lists, procedures, or ownership rules.
- A summary may orient the reader, but it must not become a second definition
  or a paraphrase that needs independent maintenance. When a statement would
  drift from the owner, replace it with a reference.
- Do not duplicate a rule in a skill or project document; route to the owning
  rule and keep only task-specific application.
- State local usage, examples, and consequences that belong to the consumer.
  Do not create parallel checklists or compatibility copies of the owner.

---

# 3. Generated and Verified Copies

- A generated copy, synchronized table, fixture, or snapshot is allowed only
  when it is clearly marked, derived from the owner, and verified against it.
- Make drift fail a check, test, or validation step; an unverified copy is a
  second source of truth and a defect.
- Tests may assert the owner's behavior without copying the owner's rationale
  or documentation. Code comments explain local intent and point to the owning
  rule or document instead of repeating policy.
- Domain rules define their own generated or synchronized artifacts; this rule
  requires the ownership link and verification, not a specific mechanism.

---

# 4. Changing and Reconciling

- Change the authoritative owner first, then update consumers, references,
  examples, tests, checks, and documentation in the same change.
- When an owner changes a contract that a check or test implements, update that
  check and its self-consistency tests in the same change; stale checks are
  defects.
- When two sources disagree, treat the owner as authoritative and reconcile the
  other in the same change; never patch a copy so the disagreement persists.
- When an owner moves, is renamed, or is removed, update every reference and
  remove orphaned copies. Do not keep a fallback copy for compatibility.

---

# 5. Enforcement

- Every machine-verifiable ownership invariant must have an automated check;
  project-specific checks cover local owners, and the shared checker covers
  shared rules, skills, documentation, and the canonical configuration contract.
- A checker is a verified implementation of the owners, not a second owner.
  Derive its expectations from the owner when practical, and self-consistency
  tests must fail when the owner's shape and the checker diverge.
- Automated links, generated copies, synchronized tables, and configuration
  contracts are checked in CI and by the lifecycle skills when their scope
  applies. Remove checks and tests when their owner or contract is removed.
- Design work identifies the owning source for changed facts, contracts, and
  configuration shapes and rejects parallel definitions.
- Review checks for duplicated authority, copied policy, stale references,
  unverified generated copies, and claims of checks or enforcement without a
  concrete mechanism; it rejects overengineering that creates a second owner.
- Audit reports duplicated or conflicting owners, stale copies, unverified
  generated material, broken references, and unverified check claims as
  findings, and verifies that links and checks cover the owner.
- Semantic ownership decisions remain a design, review, and audit
  responsibility; automated checks verify only the structural contracts they
  implement.
