---
name: local-ollama
description: Configure OpenCode to use a local Ollama model without bundling downloads
---

## What I do
- Explain the opt-in path for local Ollama models.
- Show how to pull a model and register it with OpenCode.
- Keep the toolkit model-agnostic: no default model and no automatic downloads.

## When to use me
Use when the user asks to run a local model, configure Ollama with OpenCode, or troubleshoot `host.docker.internal:11434` access from the devcontainer.

## Execution Rules
1. **Confirm opt-in.** Do not install Ollama or pull a model unless the user asks. `agent-dev-env` ships no default model.
2. **Check reachability.** From the devcontainer, run `curl -fs http://host.docker.internal:11434/api/tags`. If it fails, the host service is not installed/running or is not bound to the Docker bridge gateway (run `setup-host.sh --install-ollama` on the host).
3. **Install Ollama only on request.** On the host, run `./agent-dev-env/scripts/setup-host.sh --install-ollama`. This installs Ollama and, on systemd hosts, binds it to the Docker bridge gateway (not `0.0.0.0`) so devcontainers can reach it. Never expose `11434` publicly; Ollama has no authentication.
4. **Pull the model the user wants.** Example: `ollama pull qwen2.5-coder:7b`. Do not substitute a different model or pull one "just in case." Use `ollama list` to confirm it is present.
5. **Register the model with OpenCode.** Add an entry under `providers.ollama.models` in the project's `opencode.json` (or the generated global config):
   ```json
   {
     "providers": {
       "ollama": {
         "models": {
           "qwen2.5-coder:7b": { "name": "Qwen 2.5 Coder 7B" }
         }
       }
     }
   }
   ```
   The toolkit's default provider already points at `http://host.docker.internal:11434/v1`; do not duplicate it.
6. **Select it.** Use the OpenCode model picker, or set `model` to `ollama/<model>` in a project or global config. Confirm with a short prompt.
7. **No model downloads** in `setup-host.sh`, `bootstrap.sh`, or the devcontainer build.
8. **No default model** in the shared `opencode.json`.
9. **Do not commit user-specific model choices** to `agent-dev-env`.
10. **Leave other providers alone.** If the user wants a different provider, keep the Ollama block and add their config separately.
