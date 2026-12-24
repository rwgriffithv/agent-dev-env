# Configuration Standards

Configuration is an interface. Keep it explicit, minimal, and layered: choose
the narrowest layer that can own each value, keep secrets out of images and
committed files, and validate the contract at the boundary.

This rule defines the general model. The detailed contracts live in the rules
that own each layer:

- `env-standards.md` — env-file ownership, naming, value kinds, empty-is-unset,
  initialization, and env-file secrets.
- `container-standards.md` — image and container environment mechanics, the
  Dockerfile/Compose split, and Compose forwarding.
- `database-standards.md` §8 — schema and settings self-initialization.
- `seeding-standards.md` — first-boot content, accounts, and seed execution.
- `source-of-truth-standards.md` — ownership and reference discipline.
- `documentation-standards.md` §1 — documentation sources and configuration
  tables.

Service-specific rules and project documentation define their concrete keys and
defaults.

---

# 1. Layers and Ownership

- **Deployment values and secrets** belong in the environment of the process
  that needs them. `env-standards.md` owns the file split, naming, and env-file
  contract.
- **Topology and wiring** belong in Compose: services, networks, volumes,
  healthchecks, security settings, container paths, and derived service URLs.
  Compose is not a configuration store; `container-standards.md` owns the
  Dockerfile/Compose boundary.
- **Defaults and validation** belong in service code at the configuration
  boundary. A service must validate types, ranges, and required values before
  constructing its runtime.
- **Live, structured policy** belongs in the service's database-backed settings
  store when the service provides one. The environment seeds initial settings;
  the database is authoritative afterwards. `database-standards.md` §8 and
  `seeding-standards.md` own the initialization mechanics.
- **Structured files** (JSON/YAML/TOML) are justified only when the data is
  genuinely nested, non-secret, and not representable cleanly as scalar
  environment values. Document the exception; do not make it the default.

A service must read only the configuration it owns. Never inject another
service's private secrets, signing keys, or the tunnel token into its
environment; shared service tokens are forwarded only to the services that
need them.

---

# 2. Format Selection

- Prefer environment variables for runtime configuration in containerized
  services. They are supported by Compose, shell lifecycle scripts, Go, Node,
  CI, and tests without an additional parser. `env-standards.md` owns the
  file-level conventions.
- Use the format the surrounding tooling already supports:
  - Compose for topology and interpolation;
  - env files for service runtime and secrets;
  - the database settings store for live policy.
- Do not use Compose as the only configuration source. Compose cannot configure
  local development, direct service binaries, or test runners, and it still
  requires interpolation inputs for deployment-specific values.
- Do not introduce a second runtime format for the same values. No dual reads,
  legacy aliases, or compatibility shims.
- A structured file must have an owner, a documented schema, a validation path,
  and a reason it cannot be an env value or a database setting.

---

# 3. Compose Boundaries

- Compose owns service topology and wiring; `container-standards.md` §9 owns the
  Dockerfile/Compose split.
- Compose may derive service URLs and container-internal paths from deployment
  values. It must not hide application defaults or copy a service's full
  configuration into an `environment:` block.
- Forwarding, `env_file`, and YAML-quoting mechanics are owned by
  `container-standards.md` §4.
- Never put a real secret in a Compose file, a Dockerfile, or an image. Use the
  owning service's env file or a dedicated secret mechanism.
- A Compose file that is shipped as a template must remain safe to publish: only
  placeholders, defaults, and empty required values.

---

# 4. Value Kinds

Every key in an authoritative example must have a declared kind: required,
optional, generated, or first-boot seed. The conventions for env files are
owned by `env-standards.md` §4; structured files follow their documented schema
and validation path.

- Required values fail loudly; no plausible placeholder may pass a non-empty
  check.
- First-boot seeds are not live settings. Document where the live value is
  changed after initialization; `database-standards.md` §8 owns the authority
  transition.

---

# 5. Secrets

- Keep secrets in the owning service's env file or a dedicated secret
  mechanism. Never commit a literal secret, bake one into an image, or write
  one into a Compose file. A shared service token may be forwarded under
  `environment:` by interpolation when a service needs it; service-specific
  secrets (signing keys, the tunnel token) stay with their owner.
  `env-standards.md` §5 owns env-file generation and permissions;
  `container-standards.md` §4 owns image and Compose handling.
- Environment variables are visible to the service process and may appear in
  diagnostic output. Do not treat the process environment as a confidentiality
  boundary inside the container; use a dedicated secret mechanism when that
  boundary matters.

---

# 6. Precedence and Overrides

Document the resolution order for every layer that can supply the same value.
For containerized services the usual order is:

1. shell environment or command-line override;
2. Compose `environment:`;
3. service `env_file` entries (later files win);
4. image `ENV` and code defaults.

`env-standards.md` §6 applies this order to env files; `env-standards.md` §7
owns lifecycle and shell-override behavior.

- The shell is a per-invocation override, not durable storage. Persist a
  durable value in the owning file.
- Document overrides that actually work. Do not imply that a variable can be
  changed from a layer that is overridden later.

---

# 7. Validation and Contract Checks

## 7.1 Validation Ownership

- The process that consumes a configuration value owns its validation and error
  message: required values, types, ranges, enumerations, cross-field
  constraints, secret presence/entropy, and semantic validity. Validate at that
  process's configuration boundary before constructing runtime state.
- Lifecycle scripts do not preflight or reimplement consumer-owned checks. They
  own only what their own logic, host or filesystem safety, or deployment and
  project identity/path invariants require (`scripting-standards.md` §9.2).
  Bootstrap may print informational warnings; warnings do not fail the script.
- Config templates keep required values empty and scripts never hardcode
  placeholder lists (`env-standards.md` §4). Compose forwards consumer-owned
  values without required-value guards (`container-standards.md` §4).
- The configuration checker is a development and CI contract check, not a
  deployment preflight. It verifies files, templates, key placement, Compose
  forwarding, and parser agreement against the current shape.

## 7.2 Deployment Contract Checks

- Add a configuration check for the deployment contract. It should verify:
  - required values are present when required;
  - unknown keys are rejected in toolkit-owned files and warned about in
    project-owned files;
  - keys are placed in the file owned by the service that reads them;
  - every key read by a service is documented in an authoritative example;
  - every Compose interpolation variable is supplied or has a documented
    default;
  - templates keep required values empty and do not contain secrets;
  - real env files are mode `600` and ignored by version control;
  - duplicate parsers agree on a shared fixture.
- Keep the checker derived from the examples and source. Do not create a second
  hand-maintained full key list. A small explicit allowlist for intentional
  exceptions is acceptable.
- Run the checker in CI. Run it without incomplete-value allowances when the
  environment is fully configured; use an explicit incomplete mode for a fresh
  checkout.

---

# 8. Documentation

- Follow `source-of-truth-standards.md` and `documentation-standards.md` §1
  and, for env files, `env-standards.md` §8.
- Document the project-specific application: which service loads which file,
  the resolution order, and how to change a durable value.
- When configuration changes, update the example, the consumer, the checker,
  and the documentation in the same change.

---

# 9. Changing Configuration

- Treat a key rename or removal as an intentional breaking change. Update every
  consumer, template, checker, test, and document in the same change.
- Do not add legacy aliases, dual-format parsing, or migration logic to the
  application lifecycle; see `migration-standards.md`.
- Keep the current configuration shape when the existing behavior can be made
  clear with documentation. Prefer clear comments and validation over a
  needless rename.
- When a value becomes live policy, move the authority to the settings store
  and document that the environment value is only an initial seed.
