# AGENTS.md

## Public repository — privacy is mandatory

**This repository is public. Anyone can access, copy and retain its contents
and Git history. Never put private, personal, confidential or deployment-specific
data in this repository, even temporarily or in an untracked or ignored file.**

- This applies to code, comments, docs, examples, tests, fixtures, snapshots,
  logs, screenshots, generated files, commit messages and PR descriptions.
- Never include real credentials, tokens, passwords, keys, secrets, personal
  records, account identifiers, local user paths, hostnames, addresses or network
  inventories. Encryption, redaction of only the secret, and `.gitignore` do not
  make real private data suitable for this public repository.
- Use wholly synthetic cases: `alice`, `bob`, `host-a`, `node-1`; domains under
  `example.com`, `example.net`, `example.org` or `.test`; IPs in `192.0.2.0/24`,
  `198.51.100.0/24`, `203.0.113.0/24` or `2001:db8::/32`; invented private
  networks such as `10.0.0.0/24`; invented MACs starting `02:00:00`.
- Keep real configuration, inputs, secrets and outputs outside the repository.
  Reproduce bugs with invented data; implement generic capabilities here and
  keep deployment-specific definitions in private configuration.
- Check changes and generated artifacts for private data before staging or
  sharing. Never bypass privacy hooks (`--no-verify`) or disguise rejected values.
- If real data seems necessary, stop and ask the maintainer for a synthetic
  alternative. If private data is found, stop propagating it and report without
  quoting it. Deleting it in a later commit does not undo disclosure.

## No concrete services — mandatory

**rhumb is a public, general tool. It does not know what its users deploy.
Never add a concrete service to rhumb: no deploy definition, shipped script,
template, embedded asset or special case for a named program, in the binary or
anywhere else in the repository.**

- The only exceptions are `examples/` and tests. Both stay synthetic, and
  nothing in them is embedded in the binary.
- Tests exercise rhumb's own behavior, never the deployment of a specific
  service. A test needing a service uses an invented definition, such as
  `deploy/testdata/services/`.
- Definitions a user deploys live in that user's configuration, read through
  `--services <dir>`. Nothing falls back to a definition inside rhumb.

## Project and boundaries

- Go library and `cmd/rhumb` CLI. `engine` loads and renders without writing;
  `cli` exposes commands with explicit directories for embedding in other tools.
- The inventory is the source of truth; derive addresses, ports, routes,
  principals and deployment values instead of duplicating them in templates.
  Keep service-specific behavior in declarations/templates, not hard-coded
  deployment names or addresses.
- Read [inventory](docs/inventory.md), [links](docs/links.md) and
  [export](docs/export.md) before changing their respective contracts. Update
  docs only for confirmed decisions, and keep examples synthetic and working.
- Preserve package boundaries among inventory, topology, validation,
  derivation, rendering, engine, bundle, secret storage, publication,
  deployment and CLI. Reuse existing computations rather than copying them
  into callers.
- rhumb never names the tools that embed it or a user's private configuration.
  Output, comments, docs and examples say "a front end" or "a caller";
  a test guards this.
- derive computes graph facts — grants, principals, edges, what authenticates.
  engine only assembles template context from them and never re-decides one.
- cli is wiring: flags, stdin, prompts, exit codes. Domain logic lives in its
  package — migration in migrate. A test holds cli/migrate*.go to the wiring
  file.
- secretstore is storage: paths, files, sync, generate. It imports no inventory
  or derive. What an inventory implies is engine's.
- `bundle` defines the manifest schema once and imports no other rhumb
  package. `deploy` imports only `bundle` from rhumb; the manifest is the
  whole contract between export and deployment.

- One concern lives in one place, named for what varies.
- Define a rule once; callers reuse it.
- Dependencies point toward the domain, never back toward consumers.
- Lock behavior in characterization tests before moving code; keep those
  tests unchanged through the refactor.
- Guard mechanically checkable rules with tests rather than prose alone.

## Host service managers — mandatory

- `deploy/host.go` holds the internal manager interface, `managerFor`,
  shared `hostCtl` data and shell template blocks: `requires`, `notice`,
  `install_binary`, `self_signed`, `command_line`, `unlink_shims`, `link`.
- `deploy/systemd.go` owns systemd refusals, its ctl template and service unit.
  Schedule and timer behavior is implemented only in `systemd.go`.
  `deploy/launchd.go` owns launchd refusals, its ctl template and plist,
  and discovery and bootout of its leftover entries.
- `deploy/build.go`, `describe.go` and `gc.go` are generic. Manager and
  GOOS string literals belong outside them; `boundary_test.go` enforces
  this boundary. Move code instead of weakening the guard.
- Refusal rules are defined once in each manager's `check`; Build and
  Describe use the same checks in the same order.
- Docker is a runtime, outside this interface; its code remains in
  `deploy/docker.go` and `ctl.go`.
- Golden changes require a commit explaining each intended behavior change.
  Preserve control-script bytes during refactors and run syntax checks.

## Configuration, secrets and output

- Resolve roots and secret directories through the existing explicit settings
  (`--root`/`RHUMB_ROOT`, `--secrets`/`RHUMB_SECRETS`); do not assume a real
  deployment or read private configuration to construct repository fixtures.
- Secrets stay separate from inventory and templates. Treat rendered configs,
  manifests, archives, share links and QR codes as potentially sensitive;
  keep real outputs outside the repository and secrets out of diagnostics.
- Preserve the separation of checking/rendering, writing exports and executing
  deployment operations. Do not deploy, sync real secrets or run exported
  scripts as a side effect of testing or checking.
- Respect existing publication and secret-storage safeguards. Do not weaken
  validation or overwrite private inputs to make an operation succeed.

## Validation

- Keep changes scoped; add focused synthetic tests for changed behavior.
  Update examples and their load/validation tests when formats change.
- Run relevant package tests; use `go test ./...` for repository-wide validation.
  No real networks, credentials or deployments in tests or fixtures.
