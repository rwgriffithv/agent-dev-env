# Agent Artifact Locations

Where an agent writes determines whether the artifact survives. Choose the
location from the artifact's lifetime, not its size or kind.

---

# 1. Three Storage Tiers

| Lifetime | Location | Owner | Survives rebuild |
|---|---|---|---|
| Session state, history, and context | `.opencode-state/` in the workspace | OpenCode | yes |
| Disposable scratch and temp scripts | `/tmp/opencode/` | agent | no |
| Plans, audits, post-mortems, research notes | `docs/tmp/` in the workspace | agent | yes |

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
- Never reference a `/tmp/opencode/` path from committed code, documentation,
  or a plan. If another session, a later build, or the user must read it, it
  belongs in the workspace instead.
- Keep the working tree clean: no untracked probe scripts, fixtures, or logs in
  the repository root.

---

# 4. Working Documents

- Durable agent-written analysis goes in the project's `docs/tmp/` directory:
  feature plans, audit reports, post-mortems, and research notes.
- `docs/tmp/` lives in the workspace, so these documents persist across
  devcontainer launches and rebuilds. Projects gitignore it; treat it as local
  working material, not published documentation.
- The skill that creates the document owns its exact filename and template:

| Skill | Artifact |
|---|---|
| `architect-feature` | `docs/tmp/PLAN-<title>.md` |
| `audit-code-quality` | `docs/tmp/YYYY-MM-DD-audit-report.md` |
| `debug-failure-log` | `docs/tmp/YYYY-MM-DD-<issue-summary>-post-mortem.md` |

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
