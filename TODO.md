# TODO (agent-dev-env source of truth)

> Prune completed items before committing this file.

## Deferred — Ollama as opt-in

- **Status:** deferred; the operator will prompt when this is scheduled.
- **Scope:** slim down Ollama model downloads and configuration so the local
  models are opt-in rather than part of the required default install. Audit 6
  N5 removed the invalid template `model` override; this item covers the
  broader download/configuration surface.
