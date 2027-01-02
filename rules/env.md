# Environment Variable Standards

These rules define how `.env` files are split, named, documented, and populated.

Configuration layering and format selection are owned by
`config.md`; this file owns the env-file contract.

Environment configuration is an interface. Keep it explicit, minimal, and
consistent: split by ownership, consistently named, explicit about defaults,
generated rather than hand-copied for secrets, empty-means-unset for
consumers, documented once, and never committed with real values. Prefer a
missing value that fails loudly over a placeholder that silently works.

---

# 1. File Ownership

- `.env` holds shared values and everything used for Compose interpolation (`DOMAIN`, tunnel tokens,
  host paths).
- `.env.<service>` (e.g. `.env.app`, `.env.media`) holds runtime values for exactly one service. A
  one-shot command from that service's own release/image (for example a `seed` job using the app
  image) counts as the same service and may load one additional narrow `.env.<job>` file for values
  that must never reach the long-running process (see §1.2).
- Load each long-running service with only its own `.env.<service>` file through `env_file`. A
  one-shot job may load the service file plus its narrow job file. `.env` is Compose interpolation
  input, not a service env file; forward the shared values a service needs explicitly under
  `environment:` (see `container.md` §4). Never inject another service's private secrets
  or the tunnel token; shared service tokens go only to the services that need them.
- Add real env files to `.gitignore`.
- Create real env files with mode `600`.
- Load only current variable names. Breaking renames and removals update examples,
  templates, and docs in the same change; never add legacy aliases or migration logic
  (`migration.md`).

## 1.1 Owner table

| File | Created/seeded by | Template | Generated on creation | Written later |
|---|---|---|---|---|
| `.env` | `web-deploy-env/scripts/bootstrap.sh` (Compose) or `web-deploy-env/scripts/k3s/bootstrap.sh` (K3s); shared `scripts/lib/env-init.sh` implementation | `web-deploy-env/deploy/compose/.env.example` | `MEDIA_API_TOKEN`, `AUTH_API_TOKEN`, `SPEECH_API_TOKEN`, `MESSAGE_API_TOKEN`, `MESSAGE_CONTENT_KEY` (app-only; never shared), PostgreSQL superuser/role passwords and DSNs for active services | `DEPLOYMENT_NAME` derived cache, written only by Compose `deploy.sh` or K3s `k3s/bootstrap.sh` |
| `.env.app` | `web-deploy-env/scripts/bootstrap.sh` | `web-deploy-env/deploy/compose/.env.app.example` plus the parent `.env.example` appended on creation | — | Missing active parent keys appended by the operator or the parent app bootstrap |
| `.env.seed` | `web-deploy-env/scripts/bootstrap.sh` | Parent `.env.seed.example` (toolkit `web-deploy-env/deploy/compose/.env.seed.example` fallback) | — | Missing active parent keys appended by the operator or the parent app bootstrap |
| `.env.media` | `web-deploy-env/scripts/bootstrap.sh` | `web-deploy-env/deploy/compose/.env.media.example` | — (no signing secret; media verifies auth-issued capabilities) | — |
| `.env.auth` | `web-deploy-env/scripts/bootstrap.sh` | `web-deploy-env/deploy/compose/.env.auth.example` | — | — |
| `.env.speech` | `web-deploy-env/scripts/bootstrap.sh` | `web-deploy-env/deploy/compose/.env.speech.example` | — (the management token lives in `.env`) | — |
| `.env.message` | `web-deploy-env/scripts/bootstrap.sh` | `web-deploy-env/deploy/compose/.env.message.example` | `MESSAGE_CURSOR_KEY` (service-only; never shared) | — |
| `.env.remote-dev` | `agent-dev-env/scripts/remote-dev.sh init` | `agent-dev-env/remote-dev/.env.remote-dev.example` | `REMOTE_DEV_AUTH_API_TOKEN`, `REMOTE_DEV_SPEECH_API_TOKEN`, `REMOTE_DEV_POSTGRES_PASSWORD`, `REMOTE_DEV_AUTH_DB_PASSWORD`, `REMOTE_DEV_MEDIA_DB_PASSWORD`, `REMOTE_DEV_MESSAGE_DB_PASSWORD`, `REMOTE_DEV_SPEECH_DB_PASSWORD`, `REMOTE_DEV_APP_DB_PASSWORD` | `REMOTE_DEV_PROJECT_NAME` by `up` |

`.env.app` is intentionally co-owned: when creating a new real file, the
toolkit copies its generic runtime template and, when present, appends the
parent app's `.env.example` guidance verbatim. `.env.seed` is co-owned the same
way: a parent `.env.seed.example` is the complete creation template when
present, with the toolkit `.env.seed.example` as the generic fallback. On an
existing real file, the operator or the parent app bootstrap may only append
missing active parent keys. The app service loads only `.env.app`; the one-shot
seed job loads `.env.app` and then `.env.seed`. No key may appear in both files.

## 1.2 Seed-Only Values

A value belongs in `.env.seed` when the one-shot seed job needs it and the
long-running service must not receive it. Typical examples are first-admin
credentials and one-time bootstrap tokens.

- `.env.seed` is not a general second configuration file. Use it only for
  values that cross the one-shot/long-running process boundary.
- The seed job loads `.env.app` first and `.env.seed` second. Do not define the
  same key in both files: the later file would shadow the app value and split
  the configuration.
- The app service never loads `.env.seed`, and the toolkit must not need an
  entrypoint filter, marker prefix, or app-specific key list to hide these
  values.
- The matching `.env.seed.example` template (`web-deploy-env/deploy/compose/`
  for the toolkit) and parent `.env.seed.example` are the authoritative key
  lists. Active keys are required and ship empty (§4).

---

# 2. Never Commit Secrets

- **Never commit** `.env`, `.env.<service>`, or any file containing secrets or deployment values.
  That includes tokens, passwords, API keys, signing secrets, session secrets, and real host paths.
- The only committable env files are templates: `.env.example` and `.env.<service>.example`.
  - The matching glob is `.env*.example`. Note that `.env.*.example` does **not** match
    `.env.example`.
- A template may be committed **only if it exposes no actual secrets or sensitive PII**. It must
  contain no real values: required assignments are empty, generated examples use an obvious marker
  such as `<openssl rand -hex 32>`, and optional defaults are commented out.
- Never put a real website domain, tunnel token, API key, password, session secret, customer name,
  email address, or IP address in a template.
- Review every template diff before committing: a pasted real value is the most common leak.

---

# 3. Naming

- Use `UPPER_SNAKE_CASE`.
- Prefix with the owning service when ambiguity is possible (`MEDIA_`, `APP_`).
- Prefix host-side paths with `HOST_` (`HOST_POSTGRES_DATA_DIR`); container-internal paths keep
  plain names (`MEDIA_DATA_DIR`).
- Use `*_DIR` for directories and `*_PATH` for files.
- Avoid names that differ only by a suffix or synonym (`..._DIR` vs `..._STORAGE_DIR`).
- Do not encode process boundaries in variable names. A value that must not
  reach the long-running process belongs in a separate env file (§1.2), not in
  a marker such as `BLANK_`, `HIDDEN_`, or `SECRET_`.

---

# 4. Required, Optional, Generated, and First-Boot

Example files must make the distinction obvious:

| Kind | Convention |
|---|---|
| Required | Uncommented and empty; a comment above states what to set. Never ship a plausible placeholder. |
| Optional (has a default) | Commented out, with the default noted |
| Generated | Commented out, noted as generated by the bootstrap script if missing |
| First-boot seed | Commented out, noted as seeding the initial database setting; the database becomes authoritative afterwards |

Document each default in one place (the example file or a single table), not several.

**Required values are empty, not placeholders.** A non-empty placeholder such as
`yourdomain.com` or `your_cloudflare_tunnel_token` can pass a non-empty check and
reach a service as if it were real configuration. An empty required value fails
loudly on first use by its consuming process, which owns required-value
validation (`config.md` §7). Comments carry the guidance. Scripts do
not scan for placeholder strings or preflight consumer-owned required values;
see `scripting.md` §9.2.

**Empty is unset.** An empty value is treated exactly like an absent variable. This is the canonical
rule for every consumer, including container configuration and build args (`container.md`
§4).

| Context | Use | Not |
|---|---|---|
| Shell, scripts, Compose interpolation | `${VAR:-default}` (empty and unset) | `${VAR-default}` (unset only) |
| Required-value checks | `[[ -z "${VAR:-}" ]]` | `[[ -z "$VAR" ]]` (fails under `set -u`) |
| TypeScript / JavaScript | `value \|\| fallback` | `value ?? fallback` |
| Python | `value or fallback` | `value if value is not None else fallback` |

- Example files comment out optional or generated values instead of assigning an empty string.
  Required values are the exception: they stay uncommented and empty.
- Do not distinguish “set but empty” from “unset” unless an external interface requires it; document
  the reason when it does.
- When an interpolated value is placed in a YAML/Compose scalar, quote it in the Compose file with
  double quotes; see `container.md` §4. In `.env` files, keep `KEY=value` unquoted for
  simple values and quote only when the value needs shell quoting (spaces or shell metacharacters).

## 4.1 Initialization

- **Active means required.** An active (uncommented) assignment in an example
  is required and ships with an empty value. When the real file is absent, it
  is created as a verbatim byte copy of its example; for a co-owned file with a
  toolkit template and a parent example, the new file contains both sources
  verbatim in order. The copying script does not rewrite, blank, or filter
  active assignments. Full-line comments and commented examples are preserved.
  Optional and generated values stay commented.
- **Copy on create.** Create the real file from its matching `<file>.example`
  only when the real file is absent. Never overwrite, modify, merge, migrate,
  or repair an existing real file. `--force` may replace project-owned
  templates and rebuild images, but never touches env files.
- Create the file atomically in the same directory and enforce mode `600`; fail
  loudly if the mode cannot be enforced.
- Required values start empty in a newly created real file because the
  template's active assignments ship empty (for example `DOMAIN`,
  `TUNNEL_TOKEN`, and the four `REMOTE_DEV_*` connection values). A template
  with a non-empty active value violates this contract; scripts do not repair
  it.

## 4.2 Parent Env Bootstrap

On a fresh project, the toolkit bootstrap already creates `.env.app` and
`.env.seed` with the parent example guidance included. A parent project may run
its own bootstrap step after the toolkit bootstrap to add newly introduced
missing required keys to existing `.env.app` and `.env.seed` files. That step
must be additive-only:

- add missing keys with empty values; never overwrite an existing value or
  remove a key;
- read the key list from the parent's matching example: `.env.example` for
  `.env.app`, `.env.seed.example` for `.env.seed`; never from a second
  template;
- use the shared env parser, not a second regex;
- write atomically, enforce mode `600`, and be idempotent;
- never introduce the same key in both `.env.app` and `.env.seed`.

The toolkit bootstrap remains copy-on-create and never modifies an existing
real env file, with the following narrow exceptions: the parent step may add
missing active parent keys as described above, and the derived `DEPLOYMENT_NAME`
cache in `.env` is written later only by Compose `deploy.sh` or K3s
`k3s/bootstrap.sh` (never rewriting other values). K3s lifecycle scripts other
than bootstrap recompute identity read-only and never rewrite `.env`.

`scripting.md` §15 owns the helper-level behavior; this section owns
the data contract.

---

# 5. Secrets

- Generate machine-generatable secrets (session keys, signing secrets, service tokens) in the
  bootstrap script.
- Be idempotent: generate only when the value is missing or empty; never overwrite a non-empty
  value.
- Bootstrap is not a migration script. Never move, delete, merge, or repair values for
  an old layout; update the env file to the current shape outside bootstrap
  (`migration.md`).
- Leave required secrets empty rather than shipping plausible placeholders (`changeme`,
  `replace-with-...`).
- Never bake secrets into images; inject them at runtime.

---

# 6. Precedence

The environment resolution order is owned by `config.md` §6. For env
files specifically:

- Compose reads `.env` for `${VAR}` interpolation; `.env.<service>` files are
  not interpolation sources.
- The one-shot seed job reads `.env.app` then `.env.seed`; the later file wins,
  which is why §1.2 forbids overlap.
- A shell export overrides a value only where Compose forwards it; see §7.

---

# 7. Lifecycle State and Shell Overrides

Lifecycle commands (`bootstrap`, `init`, `deploy`/`up`, `seed`, `down`) run as
separate processes and often from different shells. The owned env file is the
durable interface between them; the shell environment is a per-invocation
override.

- Generate and persist values in the owning env file. Never copy an exported
  value into the file, and never assume an export from one lifecycle command
  reaches the next.
- A shell value may override the file for that one command, following the order
  in `config.md` §6, but only where Compose forwards it:
  interpolation or an explicit `environment:` entry. A shell export does not
  rewrite a service's `env_file`; values consumed only from `.env.<service>`
  must be changed in that file. The override is not the stored value and must
  not be relied on by later commands. Scripts must not reject an override
  because it differs from the env-file value, including for generated service
  secrets; pass the effective value through and leave the file untouched.
- Scripts may export values to their child processes (for example Compose) for
  the duration of a command; that is process plumbing, not persistence.
- To change a durable value, edit the file or run the script's explicit
  persistence step.

`scripting.md` §9 defines the script-side lifecycle behavior; §15
defines env-file initialization; this section owns the data contract.

---

# 8. Documentation

- Example files are the authoritative variable list, including the parent's
  `.env.seed.example` for seed-only keys.
- Docs link to the examples and explain the file split; do not repeat the full list in multiple
  documents.
- State which service loads which file.
- Keep secrets out of docs, examples, and logs.

---

# 9. Service and Deployment Keys

- PostgreSQL services receive one standard PostgreSQL DSN in `DATABASE_URL`
  (including any TLS parameters) plus generic pool keys. Never add `*_DB_PATH`
  file paths, SQLite fallbacks, legacy aliases, or dual DSN parsing.
- Separate host mounts from container paths: `HOST_AUTH_KEY_DIR` is the host
  key directory mounted read-only as `AUTH_KEY_DIR` for serving auth replicas;
  `HOST_MEDIA_DATA_DIR` is the host root containing durable `data/`
  (`MEDIA_DATA_DIR`) and scratch `MEDIA_TMP_DIR`/`MEDIA_TUS_DIR`. Services have
  no data directory for database-backed state.
- Deployment backup configuration belongs to deployment env files, never
  service env files: `BACKUP_PERIOD` (positive `Nh`/`Nd` duration, default
  `24h`; explicit `off` disables automation), `BACKUP_RETENTION_DAYS`
  (default `7`), and `BACKUP_MAX_BYTES` (positive byte cap). There is no
  `BACKUP_RETENTION_COUNT`; the backup script or timer validates and enforces
  these values (`database.md` §11).
- Service selection belongs to parent deployment composition, not env flags.
  Never add service-enabled booleans or deployment-mode selectors such as
  `SPEECH_ENABLED`, `ENABLE_MEDIA`, or `K3S_MODE`; services receive only their
  runtime configuration (`config.md` §10).
