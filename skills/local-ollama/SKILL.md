---
name: local-ollama
description: Configure OpenCode to use a local Ollama model without bundling downloads
---

## What I do
- Guide opt-in local Ollama use in OpenCode.
- Point to the toolkit README as the source of truth for setup.
- Check reachability and verify the selected model.
- Enforce no default model, no automatic downloads, and no public exposure.

## When to use me
Use when the user asks to run a local model, configure Ollama with OpenCode, or troubleshoot
`host.docker.internal:11434` access from the devcontainer.

## Execution Rules

- **Operator announcement:** announce `Skill: local-ollama | Rules: <selected-rules>` at entry
  before substantive work, and announce every invoked or handed-off skill and its rules the
  same way before it proceeds; list only rules selected for the task.

### Phase 1: Confirm Opt-In
- **Model role:** operator-selected.
- **Substrate:** the "Local Ollama Models" section of `agent-dev-env/README.md` and
  `agent-dev-env/scripts/setup-host.sh`. No model is bundled or downloaded by the toolkit.
- Do not install Ollama or pull a model unless the user asks. `agent-dev-env` ships no default
  model and performs no downloads.
- Read the README's "Local Ollama Models" section (`agent-dev-env/README.md`) and follow it as
  the source of truth; do not duplicate the install, pull, or registration procedure here.

### Phase 2: Check Reachability
- From the devcontainer, run `curl -fs http://host.docker.internal:11434/api/tags`.
- If it fails, the host service is not installed, is not running, or is not bound to the
  Docker bridge gateway. Point the user to
  `./agent-dev-env/scripts/setup-host.sh --install-ollama` on the host.
- Never expose port `11434` publicly or bind it to `0.0.0.0`; Ollama has no authentication.

### Phase 3: Pull and Register
- Pull only the model the user requested; do not substitute another model or pull one "just in
  case."
- Register the model under `providers.ollama.models` in the project's `opencode.json` or the
  generated global config, per the README. The shared config already defines the provider
  endpoint; do not duplicate it.
- Do not commit user-specific model choices to `agent-dev-env`.
- Leave other providers alone; add the Ollama block without replacing their configuration.

### Phase 4: Verify and Report
- Select the model and confirm it answers a short prompt.
- Report the model, endpoint, config file changed, and verification result.
- State that no model download or default-model change was made by the toolkit.

**Validation and completion**
- The user explicitly opted in before any install or pull.
- The endpoint is reachable from the devcontainer and is not publicly exposed.
- Only the requested model is registered.
- A short prompt succeeds with the selected model.
- No default model or automatic download was added.
