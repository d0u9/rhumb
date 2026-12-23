# AGENTS.md

## Public repository — privacy is mandatory

**This repository is public. Anyone can access, copy and retain its contents
and Git history. Never put private, personal, confidential or
deployment-specific data in this repository, even temporarily or in an
untracked or ignored file.**

- This applies to code, comments, docs, examples, tests, fixtures, snapshots,
  logs, screenshots, generated files, commit messages and PR descriptions.
- Never include real credentials, tokens, passwords, keys, secrets, personal
  records, account identifiers, local user paths, hostnames, addresses or
  network inventories. Encryption, redaction of only the secret, and
  `.gitignore` do not make real private data suitable for this public
  repository.
- Use wholly synthetic cases: `alice`, `bob`, `host-a`, `node-1`; domains under
  `example.com`, `example.net`, `example.org` or `.test`; IPs in `192.0.2.0/24`,
  `198.51.100.0/24`, `203.0.113.0/24` or `2001:db8::/32`; invented private
  networks such as `10.0.0.0/24`; invented MACs starting `02:00:00`.
- Keep real configuration, inputs, secrets and outputs outside the repository.
  Reproduce bugs with invented data; implement generic capabilities here and
  keep deployment-specific definitions in private configuration.
- Check changes and generated artifacts for private data before staging or
  sharing. Never bypass privacy hooks (`--no-verify`) or disguise rejected
  values.
- If real data seems necessary, stop and ask the maintainer for a synthetic
  alternative. If private data is found, stop propagating it and report without
  quoting it. Deleting it in a later commit does not undo disclosure.

## No concrete services — mandatory

**rhumb is a public, general tool. It does not know what its users deploy.
Never add a concrete service to rhumb: no deploy definition, shipped script,
template, embedded asset or special case for a named program, in the binary or
anywhere else in the repository.**

- The only exceptions are `examples/`, `docs/fixtures/` and tests, and
  nothing in them is embedded in the binary. New material in them is
  synthetic. The real program names already in `examples/` and
  `docs/fixtures/` stay, as a deliberate exception: they show a service
  definition as a user writes one. Goldens rendered from them rename those
  programs first, so no golden spells one.
- Tests exercise rhumb's own behavior, never the deployment of a specific
  service. A test needing a service uses an invented definition, such as
  `deploy/testdata/services/`.
- Definitions a user deploys live in that user's configuration, read through
  `--services <dir>`. Nothing falls back to a definition inside rhumb.

## Packages

Each package owns one concern. Listed from the bottom up: a package imports
only packages listed above it, and the stricter limits noted. A guard is
named where one exists; a missing guard is not permission.

- `diag` defines `Problem`, the one record every stage reports a problem
  in; `FileProblem`, `TemplateProblem` and `OutputProblem`, the ways a
  problem names its file — the second with a position, the third for what
  an instance writes; and `ReadFailure`, why a file would not
  read without the path a problem already names. It imports no package of
  rhumb's.
- `internal/logging` owns the literal container logging value and parser shared
  by `inventory`, `confgen` and `bundle`. It depends on no rhumb package,
  guarded by `TestLoggingHasNoRhumbDependencies`.
- `inventory` reads and normalises the generator root's inventory files.
  Authored instances, overrides and processes have separate types; an
  instance and a process share `Program`. Load diagnostics are in
  `Root.Problems`. Guarded by `internal/shape/kinds_test.go`.
  `Root.Unreadable` is the table files among them that will not parse, from
  `TableFiles`, the one list of those files;
  `internal/shape/tablefiles_test.go` checks the list.
  `Root.Clone` is the one deep copy of an inventory;
  `inventory/clone_test.go` checks it shares nothing.
- `internal/argv` owns literal command argument decoding for `confgen` and
  `bundle`. It depends on no rhumb package.
- `internal/relpath` owns portable payload paths and collision checks for
  `confgen`, `bundle` and `deploy`. `TestRelpathHasNoRhumbDependencies` keeps
  it independent of all rhumb packages. Export-specific reserved names stay in
  `confgen`.
- `internal/releaseasset` owns the common release asset declaration and static
  checks for host and container services. It depends only on `internal/relpath`,
  guarded by `TestReleaseAssetHasOnlyPathDependency`.
- `confgen` reads service manifests, including a hop’s `identity` policy and a
  dial’s `credential`, and lists a service's `partials/`.
- `bundle` defines the export-to-deploy manifest schema once.
- `publish` writes a file atomically and verified; `ntlm` computes the NT
  hash.
- `resolve` indexes nodes and instances, builds each declared process
  from its members, and checks inventory references once, before
  derivation. It imports only `inventory` and `diag`.
  Guarded. It declares every reference kind once, in `resolve/refs.go`:
  where each occurrence is written, who holds it and, for the kinds
  migrate renames, how to rename it. `resolve/classified_test.go` fails on
  an inventory field that is neither a reference kind nor plain data.
  `validate` reads occurrences through it and resolves each target kind in
  one table, `validate/references.go`; `validate/references_test.go`
  requires every target kind to be resolved there or by one named stage.
  `Graph.ContainerRouter` supplies the resolved local instance and fixed
  address for a container network. `Graph.ContainerRouterProblems` supplies
  its reference failures to validation.
- `derive` computes graph facts from a resolved inventory and its
  manifests: edges, addresses, access, principals, names, dials.
  `Entrances` owns published names and where they receive connections.
  `Successors` and `ExportServices` answer from the resolved hops alone,
  so validation reads them for roots that do not derive. Each
  Access records its route-user, route-hop, route-origin, link or dial
  sources; each source kind implements `accessSource` and is listed once
  in `accessSources`, and `Model.EdgeSource` alone decides which kind an
  edge is.
  Only the core grant function creates Access, guarded by
  `derive/access_test.go`. Its
  `Model` answers through methods over unexported fields, so no caller
  scans it; it keeps the graph and manifests it was built from. It
  writes nothing into the inventory; `engine/authored_test.go` checks
  that loading leaves each golden root's inventory as read.
- `secretstore` stores secrets: paths, files, sync, generate, moves. It
  imports only `confgen`, for value shapes, `publish`, to create files,
  and `diag`.
  Guarded.
- `validate.Check` is the one check for input problems. Checks
  that share a traversal use one registry entry in `validate/rules.go`. The
  registry retains report order and `validate/rules_doc_test.go` guards the
  documented rule IDs. A rule computes what it reads through
  `checkContext` methods, never state an earlier rule left;
  `validate/independence_test.go` runs the rules in reverse. Every command
  that writes or prints from the resolved inventory refuses it through
  `engine.RefuseInvalid`. Service defaults queries read only the service
  declaration and its defaults file, independently of inventory validation.
  Derivation reports address failures before validation. Rule 15 reads an
  optional view of the secret directory.
- `target` and `topology` are read-only views of a derivation: targets and
  selectors, and the connectivity graph a front end draws.
- `render` executes templates over a context it is given. Upstreams, dials
  and link peers share `Reach`. Targets and process members share
  `InstanceContext`. Every template is made by `newTemplate`, and
  `ParseService` is the one judge of a group of templates and the
  partials they share. It imports only `confgen`, `ntlm` and `diag`,
  guarded by `render/boundary_test.go`.
- `engine` loads a root through `inventory`, `confgen`, `resolve` and `derive`,
  and stops with `Unreadable` before resolving when a table file will not
  parse; `rhumb check` lists those problems alone. It
  builds instance contexts only through `instanceContext`, turns a service
  or an export into one `renderSpec` through the `renderSources` registry, renders
  manifests, and joins derived access with secret storage (implied paths
  and value shapes). It reads secrets only through `SecretSource`, guarded
  by `engine/secret_source_test.go`.
  `engine.ExportKind` owns where every kind of export is published;
  `RenderAll` keeps owner-qualified paths, which identify a file.
  `engine.AccessPath` is the one place an access becomes a secret path. It
  writes no file itself and never decides a graph fact.
- `deploy` builds a bundle from an export. `bundle` is its sole domain
  dependency; the manifest is the whole contract. It also uses the standalone
  path primitive, `internal/relpath`, and the shared release asset declaration. Guarded.
- `migrate` plans, previews and applies inventory changes. Guarded against
  importing `cli`. It names every YAML key it edits through
  `inventory.YAMLKey`, guarded by `migrate/yamlkeys_test.go`.
- `cli` is wiring: flags, stdin, prompts, exit codes. `cli.Commands`
  registers command names, usage and actions. Each command, and each
  subcommand, declares its flags once as `Option`s; actions read them
  through `Flags`, which panics on a name or kind the command does not
  declare. A command line reaches an action through `cli.Execute`, an
  embedder's values through `cli.Call`; both check values through one
  constructor. `cli.LoadValid` is how a command loads a root it refuses
  when invalid. `cli.Destination` is where an export is published:
  `LocalTarget` here, or what an embedder resolves through
  `Settings.Destination`. `cli/flags_declared_test.go` fails on a flag read but
  not declared, or declared but not read. `cmd/rhumb` reads the
  registry, guarded by `cmd/rhumb/command_boundary_test.go`. The migration
  wiring is in `cli/migratecli.go`.
- `internal/golden`, `internal/testfixture` and `internal/shape` serve
  tests only.

Only these touch files. Reading: `inventory` and `confgen` (inventory and
manifests), `engine` (every template once, while loading, through
`loadTemplates`, which a render then reads them from; defaults and copied
files while rendering), `secretstore`
(the secrets root), `deploy` (an export and service definitions) and
`migrate` (the files it edits). Writing: `secretstore`, `migrate`, `deploy`
(bundles) and `cli` (exports through `publish`, and `init`). `derive`,
`validate`, `target`, `topology` and `render` touch no files.

rhumb never names the tools that embed it or a user's private
configuration. Output, comments, docs and examples say "a front end" or "a
caller". Guarded by `cli/consumer_boundary_test.go`.

## Model integrity — mandatory

The same failures keep coming back: a rule decided again by each caller,
two independent facts carried by one flag, derived data written into
authored data, and a new kind of thing that one consumer forgets. These
rules prevent them. A change that cannot keep a rule stops and says so
rather than adding a special case.

- **Source of truth.** The inventory is the truth. Addresses, ports,
  routes, principals and deployment values are derived, never duplicated
  in templates. Service-specific behaviour lives in a service's
  declarations and templates, never in rhumb's code.
- **One owner per fact.** A fact about the model (whether a service
  forwards, fans out or dispatches by name; where a route's credential
  ends; which entrance and name a port is reached at; which instance an ID
  names and whether a broken node counts) is computed by one exported
  function or method in the package that owns it. Callers never rebuild it
  from a local closure or loop. If two packages need it, it moves down to
  its owner; a caller needing a variant gives the owner a parameter.
- **Kinds go behind an interface.** When several kinds share a behaviour
  (host managers, references between inventory objects, sources of access,
  render views of one concept, bundle runtimes), the owning package defines
  an interface and one registry of its implementations. Generic code
  iterates the registry; it never switches on the kind or walks each kind's
  own fields. Adding a kind is implementing the interface plus one registry
  line, so a forgotten case fails to compile instead of being missed.
- **Authored data stays authored.** `inventory` types hold what the files
  say, plus parse bookkeeping and normalised forms that `inventory.Load`
  itself produces. Nothing writes into an `inventory.Root` after `Load`
  returns; derived facts live in `derive.Model`. Guarded by
  `inventory/authored_test.go`, which lists every field no file writes and
  every field of `Root`; adding to either list is a design change.
- **Every reference is declared once.** A field that names another
  inventory object (a hop, a link's `from` or `to`, a dial, a process
  member, a `principal`, a user's `access`) is a reference kind. Resolving,
  validating and renaming it in a migration go through that one
  declaration. A new reference kind ships with a migration rename test.
- **One property per flag.** A declaration that would answer two
  independent questions is split before the second meaning is added.
  `forwards` says how bytes travel; how a hop's caller authenticates is a
  separate property.
- **One shape per concept in the render context.** An accessor for a
  concept the context already exposes returns the existing type.
- **Validation reports; it does not re-derive.** `validate` reads resolved
  and derived results and reports problems. It does not parse references
  or recompute topology a second time.

### Patterns

Each pattern is used for the reason given, and only once a second kind or a
second caller exists; with one, a plain function is enough. Where the code
does not follow one yet, "Known violations" says so.

- *Pipeline of immutable stages.* `inventory.Load`, then resolution
  (references checked once), then `derive.Model`, then engine assembly,
  then output. Each stage reads the previous stage's result and returns a
  new value; no stage edits what an earlier stage returned.
- *Strategy with a registry*, for behaviour that varies by kind: one
  interface in the owning package, one file per implementation, one
  registry that is the only list of them. `deploy/host.go` with
  `managerFor` is the model.
- *Adapter*, for several authoring forms of one fact: each form (a route
  with `users.yaml`, a route hop, a link, a dial) becomes the same record
  through one constructor, and nothing downstream sees which form it was.
- *Read model with query methods.* `derive.Model` answers questions through
  methods (`UpstreamAccess`, `DialAccess`, `PublishedOn`). A caller with a
  new question adds a method there; it does not scan the model's slices
  itself.
- *Value objects with one constructor.* `Hop`, `Rename`, `Principal` and
  `secretstore.Path` compare by value. A value with invariants is built by
  one constructor, never assembled field by field at call sites.

## Host service managers — mandatory

Before changing bundle layout, dependencies, installation or migration,
read [bundle ownership and host dependencies](docs/export.md#bundle-ownership-and-host-dependencies).
The policy records design decisions. It grants no permission to change a host.

`runtimeFor` in `deploy/runtime.go` reads the `bundleRuntimes` registry.
The host runtime uses `managerFor` to read the `hostManagers` registry.

- `deploy/host.go` holds the internal manager interface, `managerFor`,
  shared `hostCtl` data and shell template blocks: `requires`, `notice`,
  `install_binary`, `prepare_binary`, `self_signed`, `command_line`,
  `copy_in`, `unlink_shims`, `link`; from `deploy/protected.go`, `protected`,
  which guards every file registered outside the instance; and, from `deploy/asset_ctl.go`, `asset_preflight`.
- `deploy/options_ctl.go` owns the options every ctl shares, `--yes` among
  them. A new prompt in a ctl honours `YES`, or an option of its own when a yes
  can lose data, so a script can always answer it.
- `deploy/ctl_bin.sh` owns downloading, recording and choosing a program that
  ctl fetches on the machine; `deploy/ctl_bin.go` writes it into ctl with its
  variables. It names no service manager.
- `deploy/systemd.go` owns systemd refusals, its ctl template, its unit
  files, and schedules and timers. `deploy/launchd.go` owns launchd
  refusals, its ctl template and plist, and discovery and bootout of its
  leftover entries.
- `deploy/build.go`, `describe.go` and `gc.go` are generic: manager and
  GOOS string literals belong outside them. Guarded by
  `deploy/boundary_test.go`; move code instead of weakening the guard.
- `deploy/packages.go` holds the `packageManagers` registry, with one
  `packages_<manager>.go` per package manager.
- Refusals are defined once, in each manager's `check`; Build and Describe
  call it and agree.
- `containerRuntime` builds and describes Compose bundles in
  `deploy/docker.go`, with control script support in `deploy/ctl.go`.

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

## Changing code

- Read [inventory](docs/inventory.md), [links](docs/links.md) and
  [export](docs/export.md) before changing their contracts. Update docs only
  for confirmed decisions; keep examples working.
- Formats and APIs change in place: no aliases, shims or schema-version
  bumps for an old form.
- Before moving code, lock its behaviour in characterization tests or
  goldens, in a commit of their own, and keep them unchanged through the
  refactor.
- A golden changes only on purpose, with `-update`, in a commit that says
  why each changed file changed. A stale golden is an error. Goldens never
  spell out a real program name.
- Keep changes scoped; add focused synthetic tests for changed behaviour.
  Update examples and their load and validation tests when formats change.
- **Look before writing — mandatory.** Before writing a helper or a
  loop, search the Go standard library first, then this repository, and
  use what exists. A hand-written version of something either one already
  has is not written, even once. In particular: `slices` and `maps` for
  sorting, searching, contains, keys, clones and comparison (never the
  `sort` package or a loop doing the same); `strings.Cut`, `CutPrefix` and
  `CutSuffix`; `cmp.Or` for the first non-empty value; `errors.New` for a
  fixed message; `os.CopyFS` for copying a tree. A helper two packages
  need lives once, in the lowest package that owns its concern, never as a
  copy per package. Guarded by `internal/shape/stdlib_test.go`.
- A function stays within 80 lines, unless it is one flat table such as a
  template function map. Longer work is split into named steps that each
  do one thing. Guarded by `internal/shape/length_test.go`, whose
  allowlist is empty; a flat table gets an exemption there when one exists.
- Run `go test ./...`, `go vet ./...` and `gofmt -l .`. No real networks,
  credentials or deployments in tests or fixtures.

## Known violations

These predate the rules above. Do not copy or extend them; remove each line
in the change that fixes it.

None at present. A change that cannot keep a rule adds its line here.
