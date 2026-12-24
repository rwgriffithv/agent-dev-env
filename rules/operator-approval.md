# Operator Approval Gates

Some decisions belong to the operator, not the agent. Stop and ask before an action that
changes direction, ownership, public behavior, data, security, or deployment. This rule
defines when to stop, how to ask, and how to record the answer.

---

# 1. Stop Conditions

Stop and ask when any of these applies:

- Requirements are contradictory, incomplete, or ambiguous.
- Two or more viable designs have material trade-offs.
- Structure or ownership is unclear: module boundaries, file placement, public naming, or
  which repository owns the change.
- The change touches a high-impact boundary: public API, schema or data model, breaking
  data/configuration shape, auth or security, deployment, or a major dependency.
- A rule must be bent, or two rules conflict.
- The action would discard, revert, or overwrite user work.
- The audit cannot reach a final pass with only a few Nits without a structural change, or a
  finding's severity is contested.
- A fix-versus-accept decision carries material risk.

Do not ask for every minor choice. Batch related questions and proceed on reversible,
in-scope details.

---

# 2. Question Format

Present each item with:

- **Decision:** the specific question, phrased so it can be answered with one option.
- **Options:** viable choices and their trade-offs.
- **Recommendation:** the preferred option and evidence.
- **Impact:** what changes, breaks, or becomes harder with each option.

Do not present a recommendation as already decided.

---

# 3. Approval Record

Record every item in the working plan or audit report under `Operator Approval Required`:

| ID | Decision | Options / recommendation | Impact | Status | Operator answer |
|---|---|---|---|---|---|
| A1 | ... | A / B | ... | Pending | |

- **ID:** a stable label.
- **Status:** `Pending`, `Approved`, `Rejected`, or `Deferred`.
- **Operator answer:** the selected option, rationale, and date.
- A `Deferred` item records its scope and the condition that reopens it.

---

# 4. Gate Rules

- A plan may be updated with proposed decisions before approval, but a required item stays
  `Pending` until answered.
- Do not start implementation while a required item is `Pending`.
- Do not silently resolve, ignore, or reword a `Pending` item.
- `design-change` records design and scope decisions in the same format.
- `review-council` may add or revise items; it must not answer them.
- `implement-change` stops if a new item appears; it does not invent an answer.
- `audit-change` records fix-versus-accept and architectural decisions in the same format.
- The reduced flow still requires operator approval; it skips review, not the gate.

---

# 5. Ownership

The operator owns direction, priority, risk acceptance, and irreversible actions. The agent
owns analysis, options, recommendations, and execution within the approved scope. When the
two conflict, the operator decides and the decision is recorded.
