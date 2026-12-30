# Agent Artifact Locations

Where an agent writes determines whether the artifact survives. Choose the
location from the artifact's lifetime, not its size or kind.

---

# 1. Three Storage Tiers

| Lifetime | Location | Owner | Survives rebuild |
|---|---|---|---|
| Session state, history, and context | `.opencode-state/` in the workspace | OpenCode | yes |
| Disposable scratch and temp scripts | `/tmp/opencode/` | agent | no |
| Plans, audits, dependency reports, post-mortems, research notes | `docs/tmp/` in the workspace | agent | yes |

Never substitute one tier for another. In particular, do not keep durable work
in `/tmp`, and do not use the repository tree as scratch space.

---

# 2. Persistent Agent State

- OpenCode persists sessions, prompt history, context, and tool output under
  the workspace's `.opencode-state/` directory. The local devcontainer
  bind-mounts it to `~/.local/share/opencode` and `~/.local/state/opencode`;
  the remote dev container shares only the data directory
  (`~/.local/share/opencode`) so sessions resume across both. Context and
  session handoffs survive local devcontainer teardown and rebuilds; the
  remote-dev runtime state (prompt history and TUI state) is intentionally
  per-container and resets when that container is recreated.
- Treat the directory as OpenCode-owned: do not write project files into it,
  do not delete or relocate it, and do not copy it into the repository.
- Never run `rm -rf`, `git clean`, or another cleanup command against
  `.opencode-state/` or `~/.local/share/opencode`: they are the same
  bind-mounted directory, so deleting it destroys the host's session database
  and every other session in the project. Use a disposable checkout or
  `/tmp/opencode/` for destructive test fixtures instead.
- It is gitignored and may contain sensitive conversation data; never commit,
  share, or paste its contents into documentation.
- Carry context forward by resuming sessions, not by relying on `/tmp` or on
  files the agent happens to leave behind.

---

# 3. Disposable Scratch

- Put temporary scripts, one-off probes, generated fixtures, downloaded
  artifacts, and large tool output in `/tmp/opencode/`.
- The image creates the directory for the runtime user; it is container-local
  and discarded when the container is rebuilt.
- Never reference a specific file or subdirectory under `/tmp/opencode/` from committed
  code, documentation, or a plan; naming the scratch directory itself is allowed. If another
  session, a later build, or the user must read a specific artifact, it belongs in the
  workspace instead.
- Keep the working tree clean: no untracked probe scripts, fixtures, or logs in
  the repository root.

---

# 4. Working Documents

- Durable agent-written analysis goes in the project's `docs/tmp/` directory:
  plans, audit reports, post-mortems, research notes, review records, dependency
  reports, implementation statuses, UI verification notes, and ad hoc working
  notes.
- This section owns the general incremental-artifact contract for every
  persisted agent working document, including artifacts created ad hoc or by
  any skill. Create or open the document when persistence begins and update it
  as important findings, decisions, and progress emerge. Rewrite, edit, or
  append as appropriate; update the content instead of keeping an append-only
  journal or progress log.
- Important incremental progress must be persisted in the artifact itself before
  continuing. Do not carry substantive thinking through one or more context
  compactions without preserving that progress in the artifact.
- Skills that persist no working document (for example `explore-code` and
  `local-ollama`) have no artifact obligation. Artifact-owning skills reference
  this section and record their own triggers instead of restating this contract.
- `docs/tmp/` lives in the workspace, so these documents persist across
  devcontainer launches and rebuilds. Projects gitignore it; treat it as local
  working material, not published documentation.
- Every persisted working-document filename starts with the UTC timestamp
  `YYYY-MM-DDTHHMMSSZ-` (for example `2026-12-25T013600Z-`). The creating skill owns
  the artifact name after that prefix and its template. This table delegates to the
  owner; follow the skill:

| Artifact | Owner |
|---|---|
| Plan | [`design-change`](../skills/design-change/SKILL.md) |
| Implementation status | [`implement-change`](../skills/implement-change/SKILL.md) |
| Audit report | [`audit-change`](../skills/audit-change/SKILL.md) |
| Post-mortem | [`diagnose-failure`](../skills/diagnose-failure/SKILL.md) |
| Research note | [`web-research`](../skills/web-research/SKILL.md) |
| Review record | [`review-council`](../skills/review-council/SKILL.md) |
| Dependency audit and update report | [`update-dependencies`](../skills/update-dependencies/SKILL.md) |
| UI verification note | [`verify-ui`](../skills/verify-ui/SKILL.md) |

`review-council` owns its review record filenames and `implement-change` updates
the existing plan's implementation status; see their skills for how they record
decisions and progress. Other persisted notes use `docs/tmp/` or another
gitignored directory, preferring `docs/tmp/`, and follow the timestamp prefix
above.

- Permanent documentation (architecture, decisions, reference) does not belong
  in `docs/tmp/`. Follow `documentation-standards.md` and the project's own
  documentation layout.

---

# 5. Choosing a Location

Decide in this order:

1. Is OpenCode managing it (session, history, context)? Leave it in
   `.opencode-state/`; do not write there by hand.
2. Must a later session, rebuild, or the user read it? Put analysis in
   `docs/tmp/` and deliverables in the repository.
3. Otherwise it is disposable: write it to `/tmp/opencode/`.
