# Shell Output Capture

Shell commands consume context tokens and persistent storage when their output
is captured. Choose the output volume deliberately: retain full output only when
it is needed and bound noisy commands at the source.

---

# 1. Capture Policy

- **Retain full output when needed:** keep complete output for failures whose
  full trace matters, data that will be parsed or reused, or evidence a skill
  requires. Store large output in disposable scratch and inspect only the
  relevant parts.
- **Bound noisy commands:** pipe test, build, lint, log, and listing output
  through a focused tail or filter (for example `| tail -n 200`) so only useful
  output persists. Preserve the command's exit status, such as with
  `set -o pipefail`, so failures still fail the invocation.
- **Silence status-only probes:** redirect commands whose only result is success
  or failure to `/dev/null` and rerun with output when the probe fails.
- **Never hide failure evidence:** keep the failure summary needed for diagnosis
  and rerun narrowly when more output is required.
