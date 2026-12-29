# Configuration: Export

`rhumb export` renders service configuration files from templates, the
[inventory](inventory.md) and secrets, and writes a chosen set of them to a
folder or a zip archive.

The templates and the values are in version control, the secrets they draw on are
not, and the rendered result is plaintext that leaves the machine only when
someone asks for it.

## Why it exists

The configuration it renders is kept as one directory per service, with one
value file per instance:

```text
confgen/
├── hysteria2/
│   ├── templates/server.yaml.tmpl
│   └── server/
│       ├── default.yaml
│       ├── u-node-group-09-01.yaml
│       └── u-node-group-09-01.sh
├── microbin/
└── ssserver/
```

Every instance has a `.sh` beside its values that calls the renderer with the
paths worked out from its own name. The scripts are copies of one another:
adding an instance means copying a script and editing it.

Three things follow, and this page addresses each:

- **Per-instance boilerplate.** An instance should be a few lines of values and
  nothing else.
- **Per-service difference.** Services differ in ways that matter — see
  [defaults](#two-kinds-of-defaults) — so the differences become a declaration
  read by one renderer rather than a script per instance.
- **Getting the result out.** Rendering prints to stdout, so collecting the
  files for a machine, or for a person, is done by hand.

### Names get unified

The directories are spelled four ways across three services — `server/` beside
`servers/`, `default.yaml` beside `defaults.yaml` — and the spellings are
accidents rather than decisions. They are unified as part of this work, and
nothing here is designed to keep an old name working: these files have one
consumer, who would rather rewrite them than carry the difference. A design that
finds a cleaner shape should take it and rename what it must.

## What it reads

### The generator root

the generator root (`--root`) holds the services and the inventory:

```text
~/confgen/
├── services/<service>/       confgen.yaml, templates, partials/, defaults
├── nodes/<group>/*.yaml       node files
├── nodes/<group>/*.instances/*.yaml  optional instance files
├── users.yaml
├── routes.yaml
└── networks.yaml
```

A subdirectory of `services/` is a service when it holds a `confgen.yaml`, so a
`README`, a scratch folder or a service still being written is skipped rather
than half-read.

The four files beside it are the inventory: the machines, the people, and the
chains between them. [`inventory.md`](inventory.md) describes them, and this page
assumes them.

### The service manifest

`services/<service>/confgen.yaml` declares what the renderer cannot infer. A
service is one program, so a manifest describes one inbound contract and the
files that program reads — one template and one output name for most of them,
a [`files` list](#a-service-that-reads-more-than-one-file) for a program that
reads several. A service whose program a bundle starts, in a container or on the
machine itself, holds a [`deploy.yaml`](#how-a-program-is-deployed-deployyaml)
beside it:

```yaml
# services/ssserver/confgen.yaml
secret:
  kind: base64
  bytes: 32

auth: per-principal
self:
  psk: {set: true}
template: templates/config.json.tmpl
defaults: element
output: config.json
```

```yaml
# services/ssserver/exports/link/confgen.yaml
template: templates/share.txt.tmpl
defaults: element
output: share.txt
upstream:
  shared: {}
```

`ssserver` and `sslocal` are two services rather than two forms of one: they
read configurations with nothing in common. An **export** is not a service at
all — nothing runs a QR code — so it lives in its service's own `exports/` and
its manifest has a template, a defaults kind, an output name, and
`upstream` when the credential it writes is partly the server's.
The directories a service holds are the ways it offers; nothing lists them a
second time. See
[which export a person receives](inventory.md#which-export-a-person-receives).

The keys in the table below are fixed. Every name around them — the services,
the templates, the output files — is this manifest author's, and no rule keys
off any particular spelling. The two lists are in
[fixed names and example names](inventory.md#fixed-names-and-example-names).

| Key | Meaning |
| --- | --- |
| `secret` | The shape of a generated credential for this service: `kind` and `bytes`, as in [the shape of a secret](inventory.md#the-shape-of-a-secret). Omitted, a printable random string. |
| `auth` | Whether this service's inbound side authenticates each principal separately: `per-principal` or `none`. Its own credentials are `self`'s business, not this key's. See [inventory](inventory.md#how-a-service-says-what-it-needs). |
| `template` | The template rendered for this service, relative to the service directory. The one-file form, written with `output`. |
| `files` | What this service writes when one file is not enough: a list of `template` and `output` pairs (optionally with `each`), and of `tree` entries, in the order written. A manifest declares this or `template` and `output`, never both. See [a service that reads more than one file](#a-service-that-reads-more-than-one-file) and [a directory of files](#a-directory-of-files). |
| `defaults` | How `defaults.yaml` applies: `document` or `element`. See below. Required wherever a template renders, even with no `defaults.yaml`; loading refuses a missing or unknown value. |
| `output` | The path the rendered file is written under, relative to the instance's directory — the name the program expects where it runs, such as `config.json` or `server.env`, or a path through directories such as `conf/app.conf`. See [output paths](#output-paths). |
| `accounts` | `person` when the account name a server sees is the person's username alone, rather than `<username>-<credential>`. Written only beside `auth: per-principal`. See [the account name](#the-account-name). |
| `rotation` | `disruptive` when this service's template cannot emit two accounts for one principal, so rotating it drops the connection instead of overlapping old and new. Omitted, it can. See [rotation](inventory.md#rotation). |
| `self` | This service's own secrets — credentials belonging to the instance rather than to anything reaching it — declared by name, each with its shape (`kind`, `bytes`), and optionally `set: true` for a family of values whose keys an instance declares, or `fields` for a credential made of several generated parts. One file per leaf, under `<instance>/self/`. It is the only place they are named, so `secret sync` generates what is declared and reports what is not. See [a service's own secrets](inventory.md#a-services-own-secrets). |
| `forwards` | `true` to pass transport bytes through without terminating the connection. This also passes the caller's identity. See [how a hop treats its caller](inventory.md#how-a-hop-treats-its-caller). |
| `identity` | `own` for a hop's own identity or `caller` to pass the caller's identity while terminating transport. With `forwards: true`, the hop always passes the caller's identity. |
| `dispatch` | How an instance that is the entrance for several routes tells one from another: `name`, the published name of the port each route reaches, which is what a reverse proxy matches on; or `port`, the port of this instance each route arrived on, which is what a relay listens on. Read only beside `downstreams: many`, written elsewhere it does not load, and `name` when left out. See [a service that fans out](inventory.md#a-service-that-fans-out). |
| `downstreams` | `many` when one instance of this service is the entrance for several routes — a reverse proxy in front of many web services — or omitted for the ordinary `one`. It is the only thing that relaxes the rule that a non-terminal hop has the same successor in every route through it, and it says nothing about credentials: a proxy forwards and does not authenticate, so declaring it hands the service nothing. See [a service that fans out](inventory.md#a-service-that-fans-out). |
| `dials` | What an instance of this service calls on its own node, by the name its templates use: `{service, port}`, resolved to the one instance of that service there, the nearest first, unless the instance writes a dial of that name. `credential` is `own`, the default, for the caller's own account at a port that authenticates per principal, or `none` for a caller that needs no account of its own. `values: {}` supplies the resolved target instance's authored values to the template's `dial` function. See [dialling a service by type](inventory.md#dialling-a-service-by-type) and [dialling a port that authenticates](inventory.md#dialling-a-port-that-authenticates). |
| `upstream` | What this service needs from the hop it dials, beyond the address, port and account every template is given, declared by name. Three names today: `certificate`, the self-signed certificate of the instance that answers, never its key; `shared`, the secrets that hop's port hands to everything granted on it, in the port's own order; and `values`, that hop's instance's own values, for a parameter the two ends have to agree on — a Hysteria2 obfuscation mode, a port-hopping range — written once on the instance that listens. A secret crosses from one instance to another because the program dialling declares it needs it, never because the one listening publishes it, so a service that writes nothing here is handed nothing. An export takes the same keys for the same reason. A declaration carries `optional: true` where the hop may hand over nothing, which is how one program obfuscating on one machine and not on another is written. A name rhumb does not understand is an error. See [what a service needs from its upstream](inventory.md#what-a-service-needs-from-its-upstream). |
| `limits` | What an instance of this service may use at most, unless it says otherwise. See [what a program may use](inventory.md#what-a-program-may-use). |

The defaults file is always `defaults.yaml` in the service directory, so it is
not declared.

There is no `secrets` key naming a file. Which credentials a service draws on is
derived from the inventory, and where each one lives is derived from what it
opens; see [Secrets](inventory.md#secrets).

Services are directories rather than two fixed names `server` and `client` so
that a protocol wanting a third — a relay, a bridge, a second client program —
gets one by adding a directory rather than by waiting for the renderer to grow
a case for it. Exports are directories for the same reason: a QR code is one
more directory, not a new case in the renderer.

### A service that reads more than one file

Most programs read one configuration file. Some read several, and the several
are one configuration: Samba keeps passwords nowhere near `smb.conf` — they are
NT hashes in an account table beside it.

Those are not two services. They are read by one program, they describe one
set of accounts, and a service each would put one truth behind two manifests
that could disagree — a share admitting an account the table does not hold
renders cleanly and authenticates nobody.

So a manifest may write `files` in place of `template` and `output`:

```yaml
# services/samba/confgen.yaml
auth: per-principal
accounts: person
defaults: document
files:
  - template: templates/smb.conf.tmpl
    output: smb.conf
  - template: templates/smbpasswd.tmpl
    output: smbpasswd
```

Every file renders from one `defaults.yaml` and one render context, in the
order declared, so what one names and what another holds come from the same
facts in one pass. The rules are the deployment's, for the same reasons:
duplicate fixed output names fail at load time, and an output ending in
`.sh` is written with the execute bit.

Writing `files` together with `template` or `output` is an error: the two say
the same thing, and a manifest holding both leaves which one renders up to
whoever reads the code.

| File entry key | Meaning |
| --- | --- |
| `template` | Template path relative to the service directory. |
| `output` | Output path relative to the instance directory. With `each`, it contains exactly one `{key}`. |
| `each` | Optional name of a top-level instance `values` mapping. The template renders once per key. Only a service's own template entries take `each`. |
| `tree` | Service directory to include in the output. See [a directory of files](#a-directory-of-files). |
| `exclude` | What to leave out of a `tree`. |

### One file per entry in a values mapping

A service can render its main configuration and one file per site from the
same instance:

```yaml
files:
  - template: templates/app.conf.tmpl
    output: app.conf
  - template: templates/site.conf.tmpl
    each: sites
    output: sites/{key}.conf
```

The instance supplies the keys:

```yaml
values:
  sites:
    alpha: {listen: apps, names: [a.example.com]}
    beta: {listen: edge, names: [b.example.com]}
```

This writes `app.conf`, `sites/alpha.conf` and then `sites/beta.conf`. In
`site.conf.tmpl`, `{{ (item).key }}` reads the current key and
`{{ (item).value.listen }}` reads its `listen` value. The template root
`$` keeps its usual meaning, including the full merged document with
`document` defaults. Only the instance's own `values.sites` supplies
entries to `each`. The main template can iterate `(instance).values.sites`
when it needs to refer to those files. A missing or empty mapping produces
no site files.
Calling `item` in a template for a file without `each` is a render error.

An `each` entry takes a nonempty mapping name, a template and exactly one
`{key}` in its output pattern. The placeholder requires `each`, and `each` cannot appear with
`tree`. Every mapping key must be nonempty, contain no slash and begin with
a character other than `.`. Expanded paths follow the same checks as other
outputs, including collisions. Loading the root reports invalid mappings,
keys and output paths per instance, against the file the instance is
declared in, since that is where its values are; `check` lists them. A file
that `deploy.yaml` places, or restarts on, through an `each` pattern alone is
reported when no instance renders it, since its key is then likely misspelt.

When a key is removed, the new bundle omits its file. If the files are in a
directory mount such as `sites`, install prunes the obsolete file. A
`restart_on` entry of `sites/` covers changes and removals below that
directory, including the removal of its last file.

### Output paths

Write paths relative to the runtime directory. For example, `etc/app.conf`
stays `etc/app.conf` in the export. On a host it becomes `mnt/etc/app.conf`.
A generated Compose service with an `etc` mount or a single-file `target`
uses the same machine path. The container target is independent. Each local
`state` name identifies one directory under `mnt/`.

Keep deployment files at the instance root, including `ctl`, manifests,
Compose files and setup scripts. Declared runtime environment files keep
their output paths under `mnt/`, including Compose `env_file` inputs. An output's path
never starts with `mnt/`; `restart_on`, `CHANGED` and every other mention of
an output use its path, not its place. A service that writes its own compose
file lays out its directory itself.

An output is refused where the manifest is when it is absolute, leaves the
directory (`..`), is not written the one clean way, holds a control character,
or is named `manifest.yaml` at any depth, the name of the
[manifest](#the-manifest) a reader finds instances by. Two outputs are refused
when they are the same path, differ only in case — an export may be written to
a filesystem that ignores it — or when one is a file and another needs it to be
a directory.

### A directory of files

A program may read more than configuration: a package of code a setup step
runs, an image a page shows, a directory of rules it loads whole. Listing each
as a template would make a template of what holds no variable — code an editor
then cannot check, `{{` written as `{{"{{"}}` — and a binary file could not be
written at all. So an entry of `files` may name a directory of the service:

```yaml
files:
  - template: templates/app.env.tmpl
    output: app.env
  - tree: bundle                  # every file below services/app/bundle
    output: ""                    # the prefix they are written under; "" is the top
    exclude: ["*.md", __pycache__]
```

Every regular file below `tree` is part of the render, in path order. One
ending in `.tmpl` is rendered with the same context as any template and
written without the suffix; any other is copied byte for byte, binary or not,
and nothing reformats it — the JSON layout below applies only to what a
template wrote. A copied file is executable when its source has an execute
bit, which git keeps. A symbolic link, or a tree with no file left once
`exclude` has run, is refused.

`exclude` takes patterns in a small part of gitignore's form: one without `/`
matches the last element of a path at any depth, such as `*.md` or
`__pycache__`; one with `/` matches the whole path inside the tree; one ending
in `/` matches a directory and everything below it. An excluded directory is
not read. A pattern matching nothing is not an error, since a cache directory
is there or not depending on what last ran. What a tree leaves out is said here
and nowhere else, so a README beside the code is out of the bundle because a
pattern says so, not because nothing happened to list it.

A tree is expanded when the root is loaded, so validation, the preview and the
export see the same files. Only a service's own `files` takes `tree`: an
export is one file by construction.

### Shared defines

A service whose files are one configuration often derives one thing for
several of them — the account table and the configuration naming it both
build the same list of accounts. Written in each template, the two copies can
drift apart, which is what one service with several files exists to prevent.
So a service may hold a `partials/` directory, whose every file is a set of
defines its templates share:

```text
services/app/
├── confgen.yaml
├── partials/accounts.tmpl    {{ define "accounts" }}…{{ end }}  {{ define "account-lines" }}…{{ end }}
└── templates/
    ├── app.conf.tmpl         {{ range $name, $a := fromYAML (include "accounts" .) }}…
    └── passwd.tmpl           {{ template "account-lines" . }}
```

The directory is the declaration, as `exports/` is: no key in
the manifest lists it, so nothing can name a partial that is not there or miss
one that is. Every partial is added to each of the service's own templates —
`template`, every `files` entry and every template of a `tree` — before it
runs, so a define in it reads the same functions and the same render context
as the template calling it. An export's template is not one of the
service's own and is given none, and nothing is shared between services. A
partial is never written: it is no output, and a `tree` may not be
`partials/` or below it.

A define is called with `{{ template "name" . }}`, which writes its output in
place, or with `include "name" ARG`, which returns it as a string, so a define
can build data: it writes the value with `toYAML`, and the caller reads it back
with `fromYAML`, an integer still an integer.

Every template of a service — its own and its exports' — is read once, when the root is loaded, and checked then, so `check`
reports these without rendering anything, and a render uses the templates as
they were loaded. A service's own templates are checked with its partials,
the others with none: a template or partial that will not parse; a partial
writing anything outside a define; a define two partials declare, or that a
partial and a template both declare, since text/template would otherwise let
one silently replace the other; a call naming no define; an `include` whose
name is not written out, which no check could follow, as `template` already
requires; and a define of a partial that no template reaches, directly or
through another define, the way a stale golden is an error. A partial is
followed once, from the first template reaching it, so a call it makes to a
define only some templates hold is checked against that template alone; the
others fail on it when they render. A service with any
of these renders nothing, refusing with the first rather than failing on what
it leads to. A file in `partials/` that is not a `.tmpl`, or a directory
there, makes the service's definition one that does not load, as a broken
manifest does. `include` nests at most 1000 deep, so a define including itself
fails instead of exhausting the stack.

### The account name

An account name is ordinarily `<username>-<credential>`, because a credential is
what is revocable and one person may hold two on one port; see
[credentials belong to the person](inventory.md#credentials-belong-to-the-person). A service whose accounts are POSIX
users writes `accounts: person`, and the name is the username alone.

Samba is the case. The name a client logs in with is the POSIX user that owns
their files, and `[homes]` resolves a home directory from it, so a suffix there
is a second name for the same account — one that either needs a username map
beside `smb.conf` to undo, or names every home directory after a credential.

It is the service's choice rather than a person's, and it changes the name
only. The secret is still the credential's, under the same path, so switching a
service to it regenerates nothing. What it gives up is a second credential per
person on that service's ports: two would be two accounts under one name, and
[rule 13](inventory.md#validation) reports it where the grant is written.

A template grouping by person rather than by account still has
[`grantees`](inventory.md#the-render-context), for a service that keeps the
ordinary name.

### Two kinds of defaults

`rhumb --root <dir> defaults <service>` prints the service-level
`defaults.yaml` as one JSON object, with the same values as the template
function `defaults()`. The command requires that file and a declared service.
It does not load the inventory or secrets; an unknown service, missing file
or invalid mapping produces an error naming the service and root-relative
defaults file, with no JSON. JSON uses the renderer's YAML-decoded types.
For example, `2026-01-01` becomes `"2026-01-01T00:00:00Z"`, `010`
becomes `8`, and `yes` remains a string. Quote scalars in YAML when the
original spelling must be preserved.

`defaults` is declared because the services genuinely differ, not because they
drifted.

- **`document`** — the defaults are a whole configuration, and an instance's
  `values` are merged over them, key by key, the instance winning. Hysteria2
  and MicroBin work this way: the TLS paths, the masquerade target and the
  MicroBin environment block are the baseline, and an instance overrides keys
  of it. What merges is `values` alone: `id`, `service`, `bind` and `ports`
  are rhumb's own, are reached through the `instance` function, and are not keys
  of the document. So the dot a template reads is the service's settings and
  nothing else, and `values` is the one place a node file writes them. See
  [an instance's own values](inventory.md#an-instances-own-values).
- **`element`** — the defaults are one entry of a list, and apply to *every*
  entry of that list in an instance. Shadowsocks works this way: an instance's
  `servers` is a list of services on different ports, and each one starts from
  the same baseline entry. Merging at the document level here would put the
  baseline's one-entry `servers` list against the instance's list rather than
  into each of its entries.

The existing Shadowsocks templates do the element-level merge themselves,
reading the defaults through a second datasource. Whether the renderer performs
it instead and hands the template a finished list is
[open](#open-questions).

Unknown keys are an error, as everywhere else rhumb reads configuration, so a
misspelled key cannot leave a setting quietly at its default.

### Instances

An instance is an entry in a node file's `instances` list, a mapping or list
entry in a file in the directory that node names under `instances.directory`,
or one derived from a user's access — see
[What is derived](inventory.md#what-is-derived). Nothing registers it: adding an
instance is adding a few lines to the node it runs on or a file to its instance
directory, and the next run lists it.

A node file that is not valid YAML, or an instance entry or file that is not a
mapping, is listed as **broken** with the parse error, rather than omitted — an
instance that silently stops appearing is worse than one that appears with a
reason it cannot be rendered.

### An instance is one file on one machine

One machine may hold several instances of one service: two Hysteria2 servers, or
several Shadowsocks clients reaching different servers. An instance is one
rendered configuration file, and the node it belongs to is the node file that
contains it or names its directory.

Two things follow:

- **No values file names a secret.** Which credential a rendered file carries
  follows from what it connects to and who it connects as, both of which the
  inventory states. A key typed into a values file and matched by hand against a
  server is the thing this replaces.
- **The instance name is free.** It is an identifier for the reader, not a host
  name the renderer parses. It must be unique across the inventory, because hops
  name instances with nothing to qualify them; beyond that nothing checks it.

### Output names do not vary

A service's `output` is one name for every instance of it, because the program
reading it expects one name wherever it runs. Two clients reaching different
servers both render to `config.json`, and are told apart by the directory the
export puts them in, not by the file name. Copying the right one to the right
machine is done by hand and deliberately so: a name that varied per instance
would mean editing a service unit to match every time.

### Sharing a computed instance value

The provider declares non-secret strings once in its service's
`confgen.yaml`. Expressions use its deployment context.

```yaml
provides:
  hostname: '{{ (node).alias }}-{{ (instance).id }}'
```

This expression requires the provider node's host to declare an `alias`.
The provider's `deploy.yaml` reads `{{ (instance).provides.hostname }}`.
The consumer adds this to its instance or to its service declaration under `processes`:

```yaml
upstream: {instance: node-a/exit, values: [hostname]}
```

Its template reads `{{ (upstream).Values.hostname }}`. The reference
needs no port. Check reports a missing instance, missing or empty
selected value, or a conflicting route upstream.

### How a program is deployed: deploy.yaml

A service's configuration says how the program behaves; `deploy.yaml` beside it
says how the program is fetched and started. It is one file per service, with
what holds however the program runs at its top level, and a section for each way
of running it:

```yaml
# services/example/deploy.yaml
ports: {web: tcp}               # shared by both sections
env_files: [server.env]
start: boot                     # or login, or manual
restart: always                 # or on-failure, or never
stop_timeout: 90s
host:                           # as a process of the machine
  binary: {name: example, path: /usr/bin/example}
  command: [/usr/bin/example, --conf, "{conf}/app.conf"]
container:                      # in a container
  files: {app.conf: {target: /etc/app.conf}}
  defaults: {image: "example:1"}
```

An instance whose `runtime` is `host` uses the `host` section, and one that runs
in a container the `container` section. A service writes the sections it needs, at
least one. An instance whose section is missing is rendered, and no bundle is built for it.

| Key | Meaning |
| --- | --- |
| `schedule` | The times at which a program runs that does its work and ends; see [schedules](#schedules). |
| `start`, `restart`, `stop_timeout` | When the program starts on its own, whether it is started again after it ends, and how long it has to stop; see [how a program is kept running](#how-a-program-is-kept-running). |
| `capabilities`, `drop_capabilities`, `new_privileges` | What the program may do beyond an ordinary user's rights; see [what a program may do](#what-a-program-may-do). |
| `ports` | Each port's transport: `tcp`, `udp` or `both`. The port's own `protocol` has to agree, unless this is `both`, which takes the number on both. Every port of an instance has to be named here, except that a service with only a `host` section, or its own compose file, may leave `ports` out. |
| `env_files` | Rendered files, by output path, that hold the program's [environment](#environment-files), in the order they are read. In a container one is installed `0600` unless `files` gives it a mode. One the service does not render is an error, and one that an `each` pattern renders only for other instances is left out. |
| `assets` | Archives of a GitHub release, or of any address, that bring configuration; see [release assets](#release-assets). Beside a `host` section, a destination is below `etc/`, and the container mounts that same name. |
| `host` | How it runs as a process of the machine; see [its program](#main-executable) and [its other fields](#other-host-definition-fields). |
| `container` | How it runs in a container, below. |

The keys at the top level are literal. In `host`, any string value may hold a template expression; in `container`, those
of `files.<path>.host`, `volumes`, `environment`, `defaults` and
`compose_storage` may, and the rest is literal. An expression is rendered with
the instance's view, which holds names and topology and never a credential: what
it gives ends up in a command line or a unit. Credentials go in a rendered file.
`rhumb check` reports what is wrong with the file, an expression in `host` that
will not parse included. What an expression becomes is checked when the instance
is rendered. What of `host` is not the same everywhere goes
[by platform](#a-program-that-differs-by-platform).

A `schedule` in the `host` section, which held the expression of one platform, is
refused: it is written at the top level, with its [times](#schedules). So are its
`capabilities`, which move to the top level, each by its plain name, and `cap_add`, `cap_drop` and
`no-new-privileges` under `container.privileges`, for which the top level has
[its own words](#what-a-program-may-do).

A `docker.yaml`, which held a container's part before, is refused: its `ports` and
`assets` move to the top level, each file with `env_file: true` to `env_files`,
`oneshot: true` becomes `start: manual`, `defaults.restart` becomes the top-level
`restart`, and everything else, unchanged, under `container`. A directory of host definitions,
once named by `--services`, is refused too: `<dir>/<service>.yaml` becomes the
`host` section, less its `assets` and `env_files`, and the files of
`<dir>/<service>/` move to `services/<service>/bin/`.

#### How a program is kept running

| Key | Value | Meaning |
| --- | --- | --- |
| `start` | `boot` | It starts with the machine. |
| | `login` | It starts when its user logs in, and ends when they log out. |
| | `manual` | Nothing starts it but `ctl start`. |
| | left out | It starts on its own the way its manager does it: at boot under systemd, at login under launchd, and with the container runtime. `ctl status` says which. |
| `restart` | `always` | However it ends, it is started again. This is what leaving it out means. |
| | `on-failure` | It is started again after it exits with an error or is killed. |
| | `never` | It is not started again. |
| `stop_timeout` | whole seconds, such as `30s` or `2m` | How long it has to end once it is asked to. Then it is killed. `90s` when left out, and the 60 seconds launchd allows at most there: a database that is cut short loses data. |

An instance's `deploy`, and that of a device profile that `runs` a program, may
write each key over its service's. What a manager cannot keep is refused when the
bundle is built, with what to write instead:

| | systemd | launchd | container |
| --- | --- | --- | --- |
| `start: boot` | yes | refused | yes, with `restart: always` only |
| `start: login` | refused | yes | refused |
| `start: manual` | yes | yes | yes, with `restart: on-failure` or `never` only |

macOS can start a program at boot, and systemd one at login, but each needs another
kind of registration, with other rights, which no bundle has yet. Docker has one
policy for both questions, so a container that it starts with itself is one that it
always starts again, and one that it always starts again starts with it.

- **Boot, for a container, is the start of its runtime.** Whether that starts with
  the machine is the machine's own setting, which ctl does not read or change.
- Docker applies a restart policy only once a container has been up for ten seconds.
- **launchd gives a program at most 60 seconds to end**, whatever its plist says. A longer
  `stop_timeout` is refused there, and one left out is 60 seconds. A container is stopped
  by its runtime, which gives it the time written.
- How long a manager waits before it starts a program again is its own: 5 seconds
  under systemd, and at least 10 between starts under launchd.
- A program on a [schedule](#schedules) takes no `restart`: writing both is an error.
  Its `start` says when the schedule is on, and is what its service manager can keep,
  for a container too.
- A service that writes its own compose file says these things there. Of the three it
  may write `start: manual`: installing then brings nothing up. On a schedule it may
  also write any `start` its service manager can keep, and `stop_timeout`.

`ctl` has the same commands however the program runs:

| Command | What it does |
| --- | --- |
| `install` | Puts the files in place and starts the program, now and as `start` says. A running one is started again with the new files. With `start: manual` one that does not run stays that way. |
| `start` | Runs it, and has it start on its own again. |
| `stop` | Stops it, and keeps it stopped: also when the machine starts or the user logs in, until `start`, `restart` or `install`. The container is kept. |
| `restart` | Stops it and starts it. A program that was stopped runs afterwards. |
| `status` | Its first line reads the same everywhere: whether the program runs, and when it starts on its own. The manager's own report follows. |
| `logs [-f] [-n lines]` | Its last lines, 100 unless `-n` says otherwise. `-f` goes on as they are written. |
| `uninstall` | Stops it and takes its registration back; its data stays. |

`install`, `start` and `restart` watch the program for five seconds. When it ends or
is started again within them, ctl shows its last lines and fails; what is installed
stays. With `restart: on-failure` or `never`, ending without an error is no failure.
This says that the program runs, not that it is ready to serve. ctl does not watch
the containers of a service's own compose file.

rhumb and ctl keep no record of this: whether a program is stopped is read from its
service manager or container runtime.

#### Schedules

A program that does its work and ends runs at the times `schedule` gives:

```yaml
schedule: {every: 15m}
```

```yaml
schedule:
  at: ["03:00", "15:30"]
  weekdays: [mon, thu]
  catch_up: true
```

| Key | Meaning |
| --- | --- |
| `every` | The interval between runs, in whole minutes from `1m` to `12h`. It is counted from midnight, so `15m` means :00, :15, :30 and :45 of each hour, whenever the schedule was started. An interval has to divide a day into equal parts: `7m` is refused. |
| `at` | One time as `HH:MM`, or a list of them. One of `every` and `at` is written. |
| `weekdays` | Only on these days: `sun`, `mon`, `tue`, `wed`, `thu`, `fri`, `sat`. |
| `monthdays` | Only on these days of the month, 1 to 31. A month without one skips it. `weekdays` and `monthdays` exclude each other: launchd runs on a day that is in either, and systemd on one that is in both. |
| `catch_up` | `true` runs the program once, as soon as it can, when a time passed while the machine was off or the schedule was stopped. Left out, such a time is lost. |

The times are those of the machine's own clock and time zone. systemd starts a run within
a second of its time, and launchd within a few. A time that the change
to summer time leaves out, or that the change back brings twice, is handled as the
service manager does it.

An instance's `deploy`, and that of a device profile that `runs` a program, may write
a `schedule`. It replaces the service's whole, rather than key by key. It cannot take
one away: a program that some instances run on a schedule and others keep running has
its `schedule` in the `deploy` of the first, and none in its service.

- **One run at a time.** A time that comes while the program still runs starts
  nothing. A run has no time limit, so one that hangs holds up the ones after it until
  `ctl stop`.
- **Sleep.** A time that passes while the machine sleeps runs once as it wakes,
  whatever `catch_up` says.
- **A schedule takes no `restart` and no `hooks`.** After a failure the program runs
  again at its next time. Hooks run once around a program that keeps running; put what
  they do in the program's own command.
- `stop_timeout` is how long a run has to end when `ctl stop` cuts it short.

The service manager of the machine keeps the schedule, for a container too: Docker has
none. What it cannot keep is refused when the bundle is built:

| | systemd | launchd |
| --- | --- | --- |
| `start: boot` | yes, the default | refused |
| `start: login` | refused | yes, the default: times pass unused while the user is logged out |
| `start: manual` | yes | yes |
| `catch_up: true` | yes | refused: launchd forgets the times at which it did not run |

With a schedule, the commands of `ctl` are about the schedule:

| Command | What it does |
| --- | --- |
| `install` | Puts the files in place and starts the schedule. It does not run the program. With `start: manual` a schedule that was not on stays off. |
| `start`, `restart` | Turn the schedule on. A run in progress goes on. |
| `stop` | Turns it off, also through the next start of the machine or login, and ends a run in progress. |
| `trigger` | Runs the program once now, the way the schedule does, waits for it and fails when it fails. During a run it waits for that one. launchd runs only what it has loaded, so there it needs the schedule to be on, and it holds a run back that comes within ten seconds of the last. |
| `status` | Its first line says whether the schedule is on, its times, and when it starts on its own. The next ones say that a run is in progress, or that the last one failed. |

**An install and a run.** No run begins while an install changes files: the schedule is
off meanwhile, and a time that passes then is lost unless `catch_up` is `true`. An
install that fails turns it on again. Under systemd a run in progress goes on, with its
own container, but what it reads from its files from then on may be new. A run of a
program that minds is ended first with `ctl stop`. launchd reads a changed job only once
it has let go of the old one, so there an install stops before it changes anything, or,
when the run began later, waits for its end.

**Host programs.** Under systemd a bundle registers a service of `Type=oneshot` and a
timer with an `OnCalendar=` for each time; under launchd one job with
`StartCalendarInterval`. For a script, render it as `run.sh` and write
`command: [/bin/sh, "{conf}/run.sh"]`.

**Containers.** Install creates the container and does not start it. At each time the
service manager runs `ctl launch`, which starts that same container, waits for it, and
ends with its exit code; so its logs stay in one place, and `ctl logs` shows them. A
changed one is created anew before its next run.

- The node has to write its `platform`, which says which service manager it has.
- Under systemd the schedule belongs to the machine, so `install`, `start`, `stop`,
  `trigger` and `uninstall` run as root, through `sudo` or `doas`. The runtime is asked
  as the user who ran that, by ctl and by each run, with that user's home and so their choice of runtime.
  An install stops before it changes anything when that user cannot use it. Under
  launchd they run as the user, so a mount with an `owner`, which needs it, is refused.
- `COMPOSE`, `DOCKER_HOST`, `DOCKER_CONTEXT` and `DOCKER_CONFIG` are kept from the
  install, when they are set; `sudo` and `doas` usually remove them.
- When the runtime is not up yet, a run waits for it for up to a minute.
- `reload` and `restart_on` do nothing, since each run reads its files anew. `setup` is
  refused: it is for a container that is up.
- What `ctl launch` itself says is in the journal under systemd, and in
  `.rhumb-schedule.log` of the instance's directory under launchd. `ctl status` shows
  its last lines.

A service that [writes its own compose file](#a-container-that-writes-its-own-compose-file)
names the script to run at each time as `run`. `ctl stop` ends the script and stops every
container of the project, those of `compose run` included.

**To and from a schedule.** Installing a bundle with a schedule over one that keeps the
program running stops that one. The other way around, run the installed
`ctl uninstall` first, which keeps the data; an install says so and changes nothing.
Under launchd a host program needs no such step.

#### What a program may do

```yaml
capabilities: [CAP_NET_ADMIN]    # beyond what every program gets
drop_capabilities: all           # none of what every program gets, or a list of them
new_privileges: false            # it may not gain rights as it runs
```

A capability is one right of the superuser, by the name the kernel gives it, such as
`CAP_NET_BIND_SERVICE` to listen below 1024. What every program gets without asking
differs, so each of the three is about that:

| | systemd | launchd | Container |
| --- | --- | --- | --- |
| Every program gets | none | no such thing | what the container runtime gives |
| `capabilities` | given, and no others can be | refused, but for `CAP_NET_BIND_SERVICE` | given |
| `drop_capabilities` | nothing to take away | nothing to take away, but for low ports, which stay | taken away, and then `capabilities` given |
| `new_privileges` left out | none can be gained | not restricted | none can be gained, unless the service says why it may be [the superuser](#a-container-that-runs-as-the-superuser) |
| `new_privileges: false` | the same | refused: nothing there enforces it | none can be gained |

- macOS lets the programs of every user listen below 1024 on all addresses together, and
  on no single one, `127.0.0.1` included. So a launchd bundle takes
  `CAP_NET_BIND_SERVICE`, and its plan says which of the two works. For the same reason
  `drop_capabilities` does not take those ports away there, and the plan says so.
- A systemd or a kernel older than a capability has no such thing, and systemd starts the
  program without it. `ctl install` asks first and stops, or says that this systemd
  cannot tell.
- In a container, a capability reaches a program that runs as its superuser. One that
  runs as an `account`, or as another user of the image, gets none, or, where it may gain
  rights, only what the image itself passes on; the plan of a build says so for an
  `account`.
- The names are those of `capabilities(7)`; any other is an error.
- They belong to the service. A service that writes its own compose file says them there.

#### A container that runs as the superuser

No host program runs as the superuser. A container does not either, unless its service
says why it has to, in one line:

```yaml
# services/sftp/deploy.yaml
drop_capabilities: all
capabilities: [CAP_SETGID, CAP_SETUID]
new_privileges: false
container:
  superuser: sshd changes to the user who logs in
```

- Without `superuser`, the program cannot gain rights as it runs, and an instance needs
  an `account`, or an image that runs as another user. `ctl install`, `start`,
  `restart` and `check` read that from the image once it is on the machine, and stop when
  it is the superuser or cannot be read. The instance's files and container stay as they
  are; an image that was just pulled stays too.
- With it, the program may be the container's superuser, and may gain rights as it runs
  unless `new_privileges: false` is written too. `drop_capabilities: all` has to be
  written, and `capabilities` then names each right the program needs. It
  is needed as well for a program that runs as another user and gains a capability from
  its own file.
- The reason is for a reader: the plan of a build shows it. It belongs to the service. An
  instance with an `account` runs as that one all the same.
- A rootless runtime, and one that maps its containers' users, makes the superuser of
  a container another user of the machine. There `ctl` does not ask.
- An image says whom it runs as by a name or a number. `ctl` takes any name but `root`
  for an ordinary user, also one the image itself gives the uid 0.
- The throwaway container of a [`check`](#checking-before-install) gains no rights as
  it runs, also when the service writes `superuser`: see
  [what a check may do](#what-a-check-may-do).

#### Whom a program runs as

In a container, `account` in an instance's `deploy` is the user inside it. A process of
the machine takes it too, in the `deploy` of its instance or device profile:

```yaml
# nodes/host-a.yaml
accounts:
  svc: {uid: 1001}
  bob: {uid: 1002, gid: 0, group: wheel}
instances:
  - id: app-01
    service: app
    deploy: {account: svc}
```

- The machine needs a user of that name with that uid and that primary group. `ctl
  install` compares them and stops before it changes anything when one differs. It
  creates no user.
- Under systemd the unit runs as that user, whoever installs it. When the service ran as
  another user until now, install stops and prints how to give it that user's files.
- Under launchd an agent runs as the user who installs it, so install stops for any
  other.
- The commands `ctl link` installs are for whoever runs it, or for everyone on the machine
  when its node writes `dirs.commands`, and never go to the account.
- Without `account`, the program runs as the user who had `ctl install` run as root, and
  goes on as that one whoever runs `ctl` later; under launchd, as whoever installs it.
- `ctl` learns who that user is from `sudo`, from `doas`, and from `run0`, which says it
  as `sudo` does. When nothing says it, install stops and asks for `account`.
- Under launchd the program belongs to the user it runs as, and could change its own
  files, its executable included. Under systemd those belong to root.

What `ctl` runs as a person again, such as a hook, a notice or the container runtime of
a schedule, it runs through `sudo` where there is one, and through `su` otherwise.

#### Environment files

A file of `env_files` holds a variable on each line:

```sh
# A comment, and blank lines, are left out.
APP_URL=https://example.com/?a=1&b=2
APP_KEY=$2a$10$example#not-a-comment
APP_TITLE=' with spaces around it '
```

- A name has letters, digits and `_`, and does not begin with a digit.
- The value is everything after the `=`, as it stands: `$`, `\`, `#` and quotes
  inside it mean nothing.
- Single quotes around the whole value are taken off, and nothing between them is
  changed. A value that begins or ends with a space needs them.
- A line that is not a variable, a value that begins with a double quote and one
  holding a control character are errors. The error gives the file and the number of
  the line, and quotes nothing.

The programs that read such a file, a service manager and a container runtime, each
have their own rules for quotes and `$`. So a bundle carries the file rewritten in a
form they all read alike, and the program gets the same values however it runs. A
service that writes its own compose file gets its files as they were rendered.

#### In a container

For a containerised instance something writes a compose file, and most of
one is the same for every program: one project per instance, a container name,
the container networks it joins with its alias and fixed address, each port
published at the addresses the model derives, and a script that creates the
networks and directories and copies the files into place. Only a little of it is
the program's own: its image, where in the container it reads each rendered file,
what state it keeps.

So `container` says only that, as data, and the compose file is generated from it
by `rhumb deploy build`. No service writes a compose template:

```yaml
# services/caddy/deploy.yaml
ports: {http: tcp, https: tcp}            # every port the instance declares
env_files: [caddy.env]                    # the container's environment, 0600
container:
  mounts:                                 # a directory of the instance's, mounted
    conf: {target: /etc/caddy}            # holds the output conf/Caddyfile
  files:
    index.html: {host: "{{ (instance).values.static_root }}"}
  state: {data: /data, config: /config}   # kept across reinstalls
  volumes:                                # machine paths every instance mounts
    - {source: "{{ (instance).values.static_root }}", target: "{{ (instance).values.static_root }}", ro: true}
  reload: [caddy, reload, --config, /etc/caddy/Caddyfile]
  defaults:                               # what an instance's deploy overrides
    image: d0u9/caddy-cloudflare:latest
    container_name: srv.caddy
```

| Key | Meaning |
| --- | --- |
| `files` | Where a rendered file goes, by output path: `target` mounts it alone at that container path; `host` copies it to that machine directory, under its output path, and mounts nothing; `external: true` beside `host` says the file is outside the instance by design, so storage checks do not report it, and is refused without `host` or for a place inside `mnt/`. A file named nowhere is installed into the instance's directory at its output path. `mode` is its permission bits, `0644` unless written, `0600` for an env file; an executable file gets an execute bit wherever its mode has a read bit, so `0644` is `0755` and `0600` is `0700`. A file inside a mount takes neither `target` nor `host`, and is not one of `env_files`. A path covered by an `each` pattern may be absent on an instance. Its placement settings apply only when it renders. |
| `runtime` | Logical output directories placed beneath `mnt/`, including files used by setup scripts and custom Compose. File modes still come from `files`. Management scripts stay at the instance root. A directory no output is in is refused. |
| `mounts` | Directories of the instance's directory, by their path there, mounted at `target`; each holds every output below it. An empty mount is allowed when an `each` output pattern declares files below that directory. A mount inside another mount or a `state` directory is an error. Read-only unless `writable`. `mode` applies to its files, and a directory whose files only their owner reads is itself `0700`, and any other at least `0755`; install sees to that each time. Install preserves untracked files even in a read-only mount. `owner`, a numeric `uid` or `uid:gid`, gives the directory and its files to that user — the program's user inside the image, for a program that refuses files it does not own, or that runs as an `account` and writes into a `writable` mount — and makes install run as root; see [an owned mount](#an-owned-mount). Not [on every machine](#how-a-machine-keeps-containers-apart). |
| `state` | What the program keeps between runs, by name: a container path, kept in `mnt/<name>` of the instance's directory, or `{target, named: true}` for a named volume. Reinstalling leaves it alone, its owner and mode included; who owns a new one is under [an account and its files](#an-account-and-its-files). |
| `volumes` | Machine paths every instance mounts, in the shape of an instance's `deploy.volumes`, which are added after them. |
| `environment` | Set in the container as written. A `$` reaches it unchanged, as in every value of a generated Compose file. So does one in a file of `env_files`. |
| `privileges` | What only a container can be given, in the terms of the Compose Specification: `devices`, a list of `SOURCE[:TARGET[:rwm]]`; `sysctls`, a mapping; `read_only`, `true` for a filesystem of its own it cannot write; `tmpfs`, a list of `PATH[:OPTIONS]`; `security_opt`, a list of `NAME=VALUE`. What holds for a program anywhere is [at the top level](#what-a-program-may-do). |
| `superuser` | Why the program may be the container's superuser, in one line. Left out, it may not: see [a container that runs as the superuser](#a-container-that-runs-as-the-superuser). |
| `reload` | Run by `ctl install` and `ctl start` in a container that goes on running, for a program that does not reread its configuration. One that install starts or replaces has read it. |
| `restart_on` | The outputs whose change restarts a container that goes on running after `ctl install`, for a program that reads them only at start: an output path, or a directory ending in `/` for every output below it, each naming a rendered output or a path or directory covered by an `each` pattern. A file install removes from a mount counts as changed. One that install creates, replaces or starts has read them; one that keeps crashing is restarted at once. Excludes `reload`. A program that rewrites a file in a writable mount makes it differ on every install, so each install restarts it. |
| `entrypoint` | An optional program and its literal arguments, started in place of the image's own, such as `[/bin/sh, -c, "prepare && exec app"]`. They reach the container as written, and the list names a program. The image's default arguments are then not used either: write those the program needs here or in `command`, whose arguments follow these. A shell that starts the program last does so with `exec`, so that the program gets the signal to stop. A `check` runs its own command instead. This setting belongs to the service and cannot appear beside `compose`. |
| `command` | An optional list of literal arguments. They reach the container as written. An empty list clears the image command. This setting belongs to the service and cannot appear beside `compose`. |
| `check` | A command the program checks its configuration with, such as `[app, --check-config, /etc/app/app.conf]`. Optional: a service without it installs as it always has. With it, `ctl install` runs it before replacing any file whenever install would change one, and `./ctl check` runs it on demand; see [checking before install](#checking-before-install). It cannot read `state` that another mount lies inside. Refused beside `compose`. |
| `setup` | A file of the service, by output path, a shell script, run on the machine after the container starts, from the instance's directory — with `start: manual`, once `ctl start` has started it — with `CONTAINER` set to its name, `RUNTIME` to the container runtime's command, such as `docker`, and `CHANGED` to a file listing, one per line, the outputs install changed or removed since setup last succeeded (`/dev/null` when none): what only this program needs done once it is up, such as creating its accounts, and what only it knows how to apply, such as reloading what changed. `./ctl setup [ARGS]` runs it again with ARGS, which is how one setup program also answers questions about the running instance. It may not be inside a mount. |
| `defaults` | The keys an instance's [`deploy`](inventory.md#what-a-container-needs-beyond-the-model) may override. |

**A mount over part of a named volume owns that part.** A program that keeps
its state in a volume at `/data` can still read `/data/conf` from the service:
mount `conf` there, and the bind mount sits over that path of the volume.
Whatever the volume held at that path is then hidden in the container, and
nothing the program or a person would write there survives, so mount only a
directory the program does not write.

**A file mounted alone is seen anew only after a restart.** Install replaces
a file with a new one, and a running container keeps reading the one it was
started with. So a file placed with `files.<path>.target` suits one whose
change restarts the program anyway; a program that rereads a file while
running wants the directory holding it mounted instead. Such a file is
read-only in the container, like every mount that is not `writable`.

**Code is copied, data is rendered.** A setup step that is a program of
several files is a directory of a [tree](#a-directory-of-files), copied as it
is and mounted where the container can run it; what varies per instance is
one rendered data file beside it, outside every mount, with mode `0600`, that
the setup script hands the program on stdin:

```yaml
# deploy.yaml
container:
  mounts:
    tools/app_setup: {target: /opt/app_setup}
  files:
    input.json: {mode: "0600"}
  setup: tools/setup.sh
```

```sh
# tools/setup.sh, copied, not a template
"$RUNTIME" exec -i -w /opt "$CONTAINER" python3 -m app_setup "$@" < input.json
```

The program's modules import one another, report their own line numbers, and
can be checked where they are written; the secret input reaches no other
container. `"$@"` is what `./ctl setup ARGS` passes on, so the same program
can answer questions about the running instance.

**Only a string value may hold an expression.** It is rendered with the view a
configuration template has, plus the instance's `deploy` over the defaults as
the document, and `(instance).subnets`, the ranges of the container networks it
joins. A value that renders empty drops what it is part of — a mount, a file's
placement — which is the one way anything here is conditional. The file itself
is never a template: the deployment tool reads its structure before anything is
rendered, which is what lets it generate the compose file for every service the
same way.

A bundle is built for `runtime: docker` only. A `podman` instance is rendered and
exported, and starting it is yours; building its bundle is refused.

The export writes the rendered files and the [manifest](#the-manifest), which
carries the resolved `container`; no compose file and no script are exported.
`rhumb deploy build <export-dir> --to <bundle>` writes them from the manifest
alone: `compose.yaml`, the files, and a `ctl` whose `install` copies the bundle
into the instance's directory, after which the bundle may be deleted, creates the
networks and directories, places the files, retires obsolete tracked files, and starts the container. A replaced or
removed file of the instance's directory is kept in its `.<tool>-backup/`,
outside every mount, so a program reading a whole directory never reads an old
copy; names beginning `.<tool>-` are ctl's, and an output taking one is refused,
also when its `host` leads back into the instance's directory.
A replaced file outside the instance's directory is kept there too, under
`.<tool>-external/` and its full path: `/srv/www/index.html` goes to
`.<tool>-backup/.<tool>-external/srv/www/index.html`, and install prints both
paths. The backup directory has mode `0700` and its files `0600`, and they
belong to the user who ran install, through `sudo`, `doas` or neither, whatever the mode and
owner of the original: that user can then read the old content.

Install records placed paths in `.<tool>-placed` (mode `0600`), relative to the
instance's directory when they are inside it. No output may use the bundle's own
names there: `ctl`, `manifest.yaml`, `compose.yaml`, `compose.check.yaml`, `files/`. It backs up
obsolete internal files before removal and removes empty parents up to
the mount boundary. It reports obsolete external files and leaves them
in place. When a backup cannot be kept, because the file cannot be read, or the
backup's place cannot be written or is reached through a link, install stops
before replacing or removing any file. From before the first file it changes until
the last one, install keeps `.<tool>-placing`, which lists the files placed so far.
It lets a retry replace what an interrupted install left, and tells `ctl start` that
the install did not finish. When an installed instance lacks a declared data directory,
install reports that it starts empty and stops until that is approved with
`--accept-empty-data` or on a terminal.
Before placing files, install checks for a file where it needs a directory
or a directory where it needs a file. It refuses a conflict with an untracked
path and clears obsolete placements before writing their replacements. This
also lets a case-only rename work on a case-insensitive filesystem. The
latest backup of a path is at that path in the backup directory, and each older
one at the same path in a `.history.*` directory of its own, whose modification
time says when it was moved there. ctl never deletes a backup, so clear old ones
by hand when they take too much space. With no record yet nothing is removed; a
failed install keeps the record it had.

The instance's directory is the compose project's, so
its name is the project's name and a named volume's prefix.

Install prints every output it changed or removed. With `restart_on`, a change
to an output it names is recorded in `.<tool>-restart-pending` inside the
instance's directory before the file is replaced, and the marker is cleared
only after starting or restarting succeeds, so a failed installation can be
retried even when the files already match. Container state, rather than the
presence of an installed compose file, determines whether an extra restart is
needed: a container that `compose up -d` created, replaced or started has read
the new files and is not restarted. With `start: manual`, install leaves a
stopped container and its marker to `ctl start`.

`ctl start` finishes a restart or a `reload` that a failed install left to do. When
the install stopped before every file was in place, it says so and leaves a running
container as it is, since only some of the files are new: run `ctl install` again.

With `setup`, every change is appended to `.<tool>-changed`, which setup
reads as `CHANGED` and install removes only once setup has succeeded: a setup
that fails sees the same changes, and any made since, on the next install.
The restart marker and the list are consumed separately, so a restart that
succeeded is not repeated while setup keeps failing.

#### Checking before install

A service that declares `check` has its new files checked before install
replaces any of them. Install writes the bundle's files into
`.<tool>-next/` in the instance's directory, laid out as the directory is,
and runs the check in a throwaway container of the image from
`compose.check.yaml`, which `rhumb deploy build` writes beside `compose.yaml`:
the same image and pull policy, user and environment, the bundle's mounts
and env files read
from the stage, every other mount and named volume read-only except the state
left out below, no network, no port, and no rights
beyond [those of a check](#what-a-check-may-do). When the check fails install stops: nothing is placed,
removed or restarted, and the stage is deleted. It runs on first install and when install would
change the generated Compose file, replace a configuration file, or remove
a file it placed before. An install
with nothing new starts at once; `./ctl check` runs it regardless and changes
nothing. A checker that has to write where it reads, such as into its state,
cannot be a check: everything it sees is read-only. A writable mount that holds
bundle files is seen as the stage, so the check sees the bundle's files there
and not what the program wrote beside them.

State that another mount lies inside, such as `state` at `/config` with a file
mounted at `/config/app.conf`, is left out of the check, whether it is a
directory or a named volume: the inner mount needs a mount point there, which
may not exist yet and which a check, changing nothing, may not create. Such a
check cannot read the state, on a first install or any later one. It sees the
mounts inside it and, around them, whatever the image itself holds at that path,
which the running instance may not see. `ctl` names each state it leaves out.
Targets are compared as declared: when the image links one path to another, name
both mounts by the same path, or the check fails to start.

Checks never delete Docker volumes. A volume created during a check may remain.

#### What a check may do

The throwaway container of a check has no capability that its program does not have, so
a check does not pass where the program then lacks a right. Nor has it one beyond what
the container runtime gives every container, so it cannot undo its read-only mounts:

- `drop_capabilities` holds for the check too.
- With `drop_capabilities: all`, those of `capabilities` that every container gets are
  given back, such as `CAP_SETUID`. Any other, such as `CAP_SYS_ADMIN`, is not.
- It gains no rights as it runs, and gets none of the `privileges` but the SELinux
  labels in `security_opt`.

A checker that needs more cannot be a check.

#### An owned mount

Owned mounts require an explicit root invocation of a trusted bundle.
Install changes ownership of the mount directory and the files it places
there. It leaves existing application data alone. Control scripts, placement
records and parent directories must stay under trusted administrative control.
Stop concurrent writers during installation. Path checks cannot protect a
script that an attacker can replace or a directory swapped during a write.

#### An account and its files

What install writes belongs to whoever runs it, while the program of an instance with an
`account` runs as that one. When the two differ, `ctl install` and `ctl check` compare the owners and
modes install would leave with the account, before they pull an image or change anything,
and stop when the program could not

- read a file of `mounts`, or one with a `target`. Write its `mode` as `0644`, which
  leaves it to the mode `0700` of `mnt/` to keep the machine's other users out, or give
  the mount an [`owner`](#an-owned-mount);
- write into a `writable` mount. It needs an `owner`, unless its directory is there and
  lets the account write;
- write its `state`. Data that is there keeps its owner, and ctl prints the commands that
  give it to the account. A directory that is still to be made needs one install as root,
  which gives it to the account; later installs need no root.

Install stops too when a mount without an `owner` has a directory of another user, which
it could not manage.

It goes by owner, group and mode alone, and sees neither an access list nor a further
group the container is given. Of `state` it looks at the directory, not at what is in it.
It compares nothing for a program without an `account`, whose user only the image knows,
for a superuser that may pass over modes, in a named volume, or where containers run in a
virtual machine.

At its end install warns when other users of the machine can get into `mnt/`, and leaves
its mode as it is.

#### How a machine keeps containers apart

A container runtime may confine its containers in ways the compose file does not show.
`ctl install`, `start` and `check` ask it, and stop before anything changes when the
instance cannot run so, or when it does not answer.

**SELinux.** Where it confines containers, a container uses only files labelled for them.

- The instance's own files below `mnt/` are labelled for every container, by the runtime
  each time the container starts and by install for what it places. Elsewhere this does
  nothing. When install cannot label a file, it says so and goes on: the next start does.
- A mount from outside the instance is never labelled, since other programs use it too.
  `ctl` asks the policy whether containers may read it, or write it unless it is `ro`,
  and otherwise says how to label it. It asks about the mounted path itself, not about
  what is below it.
- For something of the system's, such as a socket, write
  `privileges: {security_opt: [label=disable]}`: SELinux then lets that container alone,
  and `ctl` does not ask. The container of a `check` runs with the same `label=` options.

**User numbers.** A rootless runtime, and one that maps its containers' users, gives a
container numbers of its own: 1001 in it is not 1001 on the machine. There `ctl` refuses
an instance with an `account` or a mount with an `owner`. A mapping runtime also makes
the container's root a user who may not write the instance's directories, which `ctl`
does not check. A rootless runtime cannot put a container on
[a network of the machine](inventory.md#a-container-on-a-network) or on
[the machine's own](inventory.md#a-container-on-its-nodes-network) either, and the
gateway where a container dials a program of the machine is not the machine's there: `ctl`
refuses both.

**Machines that are not Linux** run containers in a virtual machine. It passes files
through, but not their owner, nor what is mounted among them later, so building refuses
an `owner`, a volume's `propagation` and `network_of` for such a node. When the node does not write its
`platform`, `ctl` asks the machine and refuses them there.

A service that writes its own compose file sees to all of this there.

#### A container that writes its own compose file

Some programs do not fit the shape above — several one-shot containers, each with its
own mounts and network, run one after another. Such a service renders its compose file
like any other file and names it:

```yaml
# services/ai-digest/deploy.yaml
schedule: {at: "06:00"}
container:
  compose: compose.yaml    # a file the service renders; installed as compose.yaml
  # Run at each time of the schedule, with RUNTIME as setup has it. It starts the
  # containers, and its exit code is that of the run. `ctl logs` shows what it prints.
  run: run.sh
  setup: setup.sh
  # Run before `ctl uninstall` stops the project, with RUNTIME as setup has it.
  teardown: teardown.sh
```

Without a `schedule` there is no `run`: install then brings the project up, or, with
`start: manual`, leaves it down for something else to start.

rhumb still owns the rest: it creates the networks the instance joins, the
instance's directory (`deploy.dir`, which with `start: manual`, a `schedule` and that
schedule's `start` and `stop_timeout` is all its `deploy` then takes), places the files and runs `setup`. Everything the compose file says is the
service's, so `mounts`, `state`, `volumes`, `environment`, `privileges`, `superuser`, `reload`,
`restart_on`, a file's `target`, and any default but `dir` are refused beside
`compose`: they would be ignored. So are `ports`, `env_files`, `assets`, `restart`,
`capabilities`, `drop_capabilities`, `new_privileges`,
`stop_timeout` and any `start` but `manual`, unless a `host` section uses them; on a
schedule, `start` and `stop_timeout` are about its runs. Node `logging` is not inherited, and `deploy.logging`
is refused.

rhumb does not read that compose file, so migration previews and `ctl`
report that its storage is unknown. A service whose author reviewed it says so, and lists the
machine paths outside `mnt/` that it mounts by design:

```yaml
container:
  compose: compose.yaml
  compose_storage:
    external: [/srv/www/example-news]   # [] when all storage is in mnt/
```

The fixed warning is then gone, and the check of live mounts still reports every
other one outside `mnt/`, named volumes included, but none kept in memory. A path stands for a bind mount
of exactly that path, not for what is below it. It may hold an expression, and
one that renders empty is dropped; it must be absolute and outside `mnt/`.
`compose_storage` is refused without `compose`: a volume there takes
`external: true`.

The declaration is the author's word. Three things stay unseen: a one-shot
container is usually gone before `ctl` could read its mounts, a declaration that
differs from the compose file is not noticed, and named volumes and an image's
anonymous volumes are not reported before a container holds them.

### Where a container's ports are published

The addresses the container runtime binds a port at are derived, never
written, and the manifest carries them. An expression in `deploy.yaml` reads
them as `mapping "<port>"`:

- An edge or a dial between two instances sharing a
  [container network](inventory.md#container-networks) asks for nothing: it
  never reaches the host. A backend behind a proxy on a shared container
  network, entered by nothing else, publishes nowhere, and its mapping is
  empty.
- A port entered by hops or dials from its own node, from outside its container
  network, publishes on `127.0.0.1`. A
  reverse proxy's backend is this case, and a backend published on every
  interface because someone typed it is what the derivation removes.
- A port entered from another node publishes on this node's address on the
  network that edge resolved, when that address is a literal one, and on
  `0.0.0.0` when it is a name — a container runtime binds addresses, and a
  node writing `internet: example.net` has not given it one.
- A port neither an edge nor a dial enters — one reached from a browser, or by a resolver's
  clients, which this inventory does not model — publishes the same way as
  the second case, on every network this node answers on: it is reached from
  outside, and nothing here says from where. A node with no address anywhere
  publishes on `0.0.0.0`, since there is no interface to name and publishing
  nothing renders a container nobody can reach. A container that is
  [a member of a network](inventory.md#a-container-on-a-network) publishes
  nothing here: outside reaches it at its own address.
- A port some route starts at is reached from outside too, whatever else
  enters it, and publishes the same way. A web interface behind a proxy on
  its own node, kept reachable directly as a way in when the proxy is down,
  is this case: loopback for the proxy, this node's address for the route
  starting at it.

**It is a list, because the two above are not exclusive and neither is one
network.** A port a proxy beside it dials and another machine dials is
reached at loopback *and* at this node's address, and publishing one of the
two leaves the other end dialling a number nothing published. A machine with
a port on each of two segments answers on both, and one address would leave
the second segment with nothing listening. The addresses come in the
inventory's [preference order](inventory.md#networks-and-how-an-address-is-chosen),
loopback first, so a rendered file does not change because a network was
added above another — and `0.0.0.0` among them takes the whole port, since it
already covers every interface and a second bind on one of them would fail.

**On its node's network nothing is published for a program.** For a host process and for a
container with [`network_of: node`](inventory.md#a-container-on-its-nodes-network) the
same addresses are where the program itself has to listen, which its template reads
with `listen`. A container beside it dials the gateway of a container network, so that
address is among them, after loopback.

The number is the port's number on both sides of the mapping. There is no other
number to choose from: the program's own configuration is rendered from the same
field, so a mapping that changed it would point at a listener that does not
exist. The [one-to-one rule](inventory.md#what-runs-the-process) stops being a
convention here, because both spellings now come from one field.

**The manifest and the compose file carry no secret.** The credential the
instance holds is in a rendered file, which `deploy.yaml` names by its output:
one of `env_files`, or in a mount. A password inlined in a compose file would be in a file
people paste into chat, and would make two files that must be rotated together
out of one.

**rhumb still does not deploy.** It renders these files and stops: it opens no
connection to any machine, runs no container runtime, copies nothing anywhere,
and reads nothing back. Rendering is local and offline, and a rendered file
carrying plaintext credentials is a reason to keep it that way: what leaves this
machine, and how, stays the operator's decision and their transport. What is
in that file beyond ports and mounts — the image and its tag, volumes, restart
policy — is the service's `deploy.yaml` and the instance's `deploy` over its
defaults. [Deployment is not
here](inventory.md#boundaries) is unchanged. Generating the file that a
deployment tool consumes is not deploying, in the same way that rendering
`config.json` has never been running the server.

### Targets and selectors

The unit of everything below is a target, and a target is one instance.

A selector is one or more `<field>:<value>` terms, separated by spaces. **Terms
naming one field are alternatives, and different fields narrow each other.** A
value may contain `*`:

```text
node:host-a                          everything that machine runs
user:dana                            everything every device of one person needs
service:hysteria2                    one service
route:home-sea                       every instance along one chain
instance:ss-sea01                    one
node:u-node-group-09-*                        a machine name with a wildcard
user:erin export:link                one person, one way
export:link export:json              either way, whoever holds it
node:laptop profile:singbox          one use of one device
```

A shared route also selects every member serving the site and its bound
backend. Members with no destination still render the unavailable site.

A bare word with no field is an instance name.

`profile:` picks among the files a device with
[profiles](inventory.md#a-device-with-several-profiles) is written out as, and
matches nothing else: a machine's instances, a device without profiles and a
file a person carries have no profile.

Alternatives within a field are what make picking several ways of handing one
credential over possible — a Shadowsocks server is written out as a share URI
and as a `config.json` alike, and a hand-over sometimes wants one, sometimes
both. It is also what makes a shell's own brace expansion do what it looks like
it does, since `export:{link,json}` expands to exactly those two terms:

```bash
rhumb export user:erin export:{link,json}
```

The selector reads fields rather than a `<service>/<instance>` path
because the machine is a field. A path glob could only pick out one machine's
instances when the machine's name had been written into each instance's name,
and `user:` and `route:` could not be expressed at all — while those two are the
exports performed most often, one per person and one per chain.

A selector matching no target is an error naming the selector, not an empty
export.

`rhumb targets` writes every target found, with its status, to stdout and
returns without opening the TUI, as App reports
describes. It is how a reader checks what the generator root holds, and what a
selector will match, without rendering anything.

## Rendering

A target renders from four inputs:

1. the service's `defaults.yaml`,
2. the instance's own values, applied over the defaults at the level the
   service declares,
3. what the inventory derives for it — the node, the resolved upstream, the
   principals holding a grant on each port, and the secrets those imply,
4. the target itself — its service and instance names, as a datasource named
   `target`.

The third is the whole of [`inventory.md`](inventory.md) arriving as data, and
its shape is pinned there as
[the render context](inventory.md#the-render-context): it is the contract
between the inventory and every template, so changing it is a breaking change.

The context is a set of datasources rather than one deep-merged mapping so that
the values stay exactly what the service's own configuration says, with nothing
reserved inside them, and so a template that fails can be told which level it
was reading.

Secrets are read at render time and held only as long as the render. They are
not written anywhere except the output the export publishes.

### The template language

The existing templates are gomplate. Across all three services they use ten
functions: `coll.Append`, `coll.Has`, `coll.Merge`, `coll.Omit`, `coll.Slice`,
`data.ToJSON`, `data.ToYAML`, `dict`, `ds` and `required`.

rhumb installs one binary and may not call a `gomplate` on `PATH`, so gomplate
is compiled in or it is not used. gomplate does work as a library —
`gomplate.NewRenderer` with the datasources given as `RenderOptions`, which
renders these templates unchanged — but importing the whole of it brings its
datasource backends with it. Measured against a stripped 1.6 MB empty program,
with rhumb itself at 24.6 MB today:

| What is imported | Binary | Added |
| --- | --- | --- |
| `gomplate/v4` | 84.3 MB | +82.7 MB |
| `gomplate/v4/coll` and `/data` | 18.7 MB | +17.1 MB |
| `gomplate/v4/coll`, marshalling YAML and JSON directly | 3.6 MB | +2.0 MB |
| nothing | 1.6 MB | 0 |

The first line pulls in 155 modules — the AWS, Azure and Google Cloud SDKs,
`k8s.io/client-go`, Vault, Consul and OpenTelemetry — for datasource backends
this reads none of, since every datasource here is a local file. Most of the
second line is `cuelang.org/go`, behind `data`'s CUE parser.

**The last line is the one taken: gomplate is not a dependency.** The functions
are small — `coll.Merge` is a twenty-five line recursive map merge where the
override wins and a list replaces a list rather than merging into it — and
`Masterminds/sprig`, the obvious alternative at +5.1 MB, does not carry a
`toYaml` at all, so that would be paid for and then written anyway.

Not inheriting gomplate's function set means not inheriting its spelling either.
`coll.Merge` is a function named `coll` returning a struct with a `Merge`
method, a namespace worked around rather than a namespace; with the names free,
they are flat:

| Function | What |
| --- | --- |
| `merge` | Merge maps, later argument losing, lists replaced whole. |
| `omit`, `pick` | A map without, or with only, the named keys. |
| `has` | Whether a map has a key or a list holds a value. |
| `append`, `slice`, `dict` | Building a list or a map in a template. |
| `toYAML`, `toJSON` | `yaml.Marshal` and `json.Marshal`, which rhumb already has. |
| `fromYAML` | The value YAML text holds, decoded as the render context is, so an integer is an integer `eq` and `printf "%d"` take. |
| `item` | The current entry of a file with [`each`](#one-file-per-entry-in-a-values-mapping), as `key` and `value`. |
| `include` | A define's output as a string rather than written in place, `include "name" ARG`, so data a [shared define](#shared-defines) builds comes back through `fromYAML`. The name is a literal string, as `template`'s is. |
| `required` | The value, or an error naming what is missing. |
| `regexMatch` | Whether a string matches a Go `regexp` pattern in full, unlike sprig's: `regexMatch "[a-z0-9-]+" .id`. An invalid pattern is a render error naming it. It runs at export; `check` renders nothing. |
| `b64` | base64url without padding, which is what a share URI's userinfo is. |
| `join` | Values joined by a separator, which is how the protocols taking more than one credential take them: a Shadowsocks 2022 password is the server's PSK and the user's own, joined by a colon — `join ":" (upstream).Shared` beside `(upstream).Secret`, for a manifest that declared it needs them. |
| `nthash` | The NT hash of a password, as 32 uppercase hexadecimal characters: the MD4 digest of its UTF-16 little-endian encoding, which is the value SMB proves knowledge of. It is not a password hash and nothing treats it as one — it is unsalted, and knowing it is knowing the password — so a file holding one is as sensitive as the password it stands for. |
| `bcrypt` | The bcrypt hash of a password, at the default cost of Go's `x/crypto/bcrypt`, for a program that checks a password without holding it: `{{ range principals "web" }}{{ printf "%s:%s\n" .Name (bcrypt .Secret) }}{{ end }}` writes one account a line. An empty password and one over 72 bytes, which is all bcrypt reads, are errors. Every render draws a new salt, so two exports of the same input differ and both hashes match the password: installing the later one reports the file changed, and restarts the program if `restart_on` names the file, and a migration report lists the instance. |
| `ageEncrypt` | Text encrypted under a passphrase, as an armored [age](https://age-encryption.org) file that `age -d` opens by asking for it: `printf "TOKEN=%s\n" (secret "token") \| ageEncrypt (secret "passphrase")`, for credentials a person unlocks where they are deployed. Declare the passphrase as `kind: opaque`, so that a person chooses it. An empty passphrase, one with a line break and empty text are errors. The file is as strong as the passphrase, and the secrets root holds both. Every render encrypts anew, so two exports of the same input differ: installing the later one reports the file changed and keeps the one it replaced among the instance's backups, and a migration report lists the instance. A kept file still opens with the passphrase it was made under: after a leak, replace the credentials too, not the passphrase alone. Leave it out of `restart_on` if the program reads it when needed. |
| `certFingerprint` | The SHA-256 of a PEM certificate, as uppercase hexadecimal pairs joined by colons, for a client that pins the certificate: `certFingerprint (upstream).Certificate`, or `certFingerprint (secret "tls" "main" "cert")` for the instance's own. In a chain it is the first certificate's. Text that is no certificate is an error. |
| `certPublicKeyPin` | The SHA-256 of a PEM certificate's public key, in base64, for a client that pins the key. It stays the same when a certificate is signed again with its key. |
| `secret` | The instance's own secret of a given name, narrowed by further arguments: a key for a `set` name, a field for a name with `fields`, both for a name with both. Given fewer arguments than the name has levels, it returns the map of what is under it. |

| `mapping` | Where a container runtime publishes one of this instance's ports on the machine it runs on: `.Addresses`, one per network it is reached over, and `.Number`. Both are derived, and it is read only in a [`deploy.yaml` expression](#where-a-containers-ports-are-published) — every other render is handed none. |
| `listen` | The addresses the program itself listens at on one of its ports, by port name, as a list: `0.0.0.0` in a container with a network of its own; [on its node's network](inventory.md#a-container-on-its-nodes-network) the `bind` it writes, or else every address the port is reached at. A port the instance does not have is an error. |
| `upstreams` | Every upstream of a program that is one process over several routes — a device profile that `runs` it — each resolved as `upstream` is, with `route` and `service` (what it authenticates against) beside. With one route, `upstream` is that one too; with more, `upstream` fails naming them, so a program that takes one says so where it is rendered. |
| `replace` | Every occurrence of a string replaced, for a value two programs write differently — a port range `first-last` in the inventory is `first:last` to sing-box. |
| `names` | Network DNS records: `.Name`, `.Type`, `.Value`, `.Source`; includes CNAMEs. See [names on a network](inventory.md#names-on-a-network). |
| `flatnames` | The same table with CNAME chains resolved to IP records; fails on invalid chains. For hosts-only backends. |
| `published` | The name one of this instance's own ports answers to, by port name, or empty. A service behind a reverse proxy renders the same string the proxy matches its site block on — `DOMAIN=https://{{ published "web" }}` — so the two cannot disagree. See [the name a port is published at](inventory.md#the-name-a-port-is-published-at). |

Beside them, one accessor per datasource — `defaults`, `node`, `instance`,
`upstream`, `downstreams`, `principals`, `grantees` and `target` — which is how a template reads
[the render context](inventory.md#the-render-context). They are functions
rather than fields of one value so that a template naming a level that does
not exist for it, an `upstream` on a terminal instance, fails where it is
written.

`secret` is new, and replaces the loop every template currently opens with: each
walks the whole secrets file with `coll.Has` to find the entry whose `servers`
list holds its key. That loop goes away entirely. A per-principal credential
arrives in the context already matched to the principal that holds it, and
`secret` is left for an instance's own secrets — a TLS key, an administrative
password — named rather than searched for. A name that matches nothing is an
error naming it rather than an empty `dict` that fails further down.

`merge`'s behaviour is pinned by tests rather than by a dependency, the
list-replaces-list rule above especially: element-level defaults exist precisely
because of it.

The cost this accepts is error messages. `text/template`'s own are poor —
`executing at <.foo>: nil pointer evaluating interface {}.foo` says nothing
about which instance failed — so every render error is wrapped with its service,
service and instance before it reaches the page, and `required` says what was
missing and where it was looked for.

## What is written

A rendered file whose output name ends in `.json` is indented two spaces per level,
keeping its keys in the order the template wrote them. This applies to the
page, Show and the command line alike. A template writes JSON the way that is
easiest to template; an export is read by a person first. Output that does not
parse is written unchanged, so the server that reads it reports the error.

Every export publishes under its destination by one rule:

```text
<kind>/[<owner>/]<name>/...
```

| Kind | Holds | Name |
| --- | --- | --- |
| `files` | rendered files and manifests | `<service>/<instance>` |
| `bundles` | deploy bundles a front end builds from an export | `<service>/<instance>` |
| `artifacts` | [node artifacts](#node-artifact-export) | `<artifact>` |

The owner is the node the target belongs to. It is left out when everything
selected has the same owner, and present as soon as there are two.

The name of a bundle or an artifact is left out when it is the owner's only one:
a node with one artifact publishes its files directly under `artifacts/`. This
follows what the inventory gives the node, not what was selected, so exporting
one of several keeps its name and never lands among the others. `files` always
keeps the name.

The kinds never share a directory, so one destination can hold all three.
Separate exports of different nodes can write to the same paths: give each node
its own destination. A directory, a ZIP and the paths of `--format yaml` use the
same rule. `rhumb deploy build` builds one bundle and writes it to exactly the
directory `--to` names.

A node's bundle or artifact changes path when the node goes from one to several
or back. An export removes nothing at the old path, so the old copy stays beside
the new one, its `ctl` included. A bundle installed where it was unpacked keeps
its data there: [move it](#a-bundle-that-changes-path) before deleting the old
copy.

One node:

```text
files/
├── hysteria2/hy2-sea01/config.yaml
├── microbin/bin-sea01/server.env
└── ssserver/ss-sea01/config.json
```

Several:

```text
files/
├── u-node-group-09-01/
│   └── hysteria2/hy2-sea01/config.yaml
└── macbook/
    ├── hysteria2-link/macbook-jp-hysteria2-link/share.txt
    ├── ssserver-link/macbook-sea-ssserver-link/share.txt
    └── ssserver-json/macbook-sea-ssserver-json/config.json
```

A deployment is filed under the service it runs; a file written for a person,
under the service and the way it was written. Both halves are needed, since an
export's name is unique only within its service and two services each offering
a `link` would otherwise share a directory. A device gets one directory per way
the services it reaches offer, unless it narrows with its own `export`.

The owner of files for someone with no device file is the person, since there
is no node: beside other owners, theirs are under `files/friend-a/`.

### The manifest

The schema is defined once, in package `bundle`. It is the whole contract
between export and deployment; neither side keeps a separate schema.

Every instance on a node also writes `manifest.yaml` beside its files, whether
it runs on the host or in a container. A file written for a person has none,
because nothing deploys it -- unless it is a device profile that names, with
`runs`, the service whose program reads it on the device. That manifest has
`runtime: host`, the profile's `service` as `runs` names it, its `files`, and its
`limits` when there are any: the program listens where the file says, so there
are no ports or networks to carry, and no account but the one it [runs as](#whom-a-program-runs-as). The manifest is what a deployment
tool reads in place of the inventory: the derived values a deployment needs, and
nothing the tool would have to interpret.

```yaml
schema: 1                 # a reader refuses a schema it does not know
node: node-8-server-linux-01
instance: caddy-01
service: caddy
runtime: docker           # the instance's runtime, host when unset
platform: linux/amd64     # the node's platform, when it writes one
service_manager: systemd  # the node's service manager, when it writes one
files:                    # every file written for this instance, in order
  - path: Caddyfile
  - path: setup.sh
    executable: true
ports:                    # by name; bind is the derived host mapping
  - {name: https, port: 443, bind: [10.0.30.10], published: server.example.com}
networks:                 # container networks joined, with a fixed address
  - {name: tailnet, subnet: 172.29.250.0/24, address: 172.29.250.10}
network_of: node          # instead of networks, for a container on its node's network
gateways:                 # container networks at whose gateway that one listens
  - {name: apps, subnet: 172.29.0.0/24, gateway: 172.29.0.1}
node_gateway: 172.29.0.1  # where a container on networks of its own dials a program on its node's
memberships:              # networks its container is itself a member of
  - {network: home, subnet: 10.0.0.0/24, gateway: 10.0.0.1, parent: lan0, ip: 10.0.0.21, mac: "02:00:00:00:00:21", ipv6: true}
accounts: {}              # the node's accounts for a container, or the one a process runs as
account: svc              # which of them a process of the machine runs as, when it says
dir: /srv/apps/caddy      # where a process of the machine is installed; a container says it below
dir_root: /srv/apps       # the node's dirs.host, when that is what dir is in
commands: /usr/local/bin  # where ctl link puts commands, when its node says
limits: {memory: 1g}      # what it may use at most; see how limits are enforced
host: {}                  # a host instance's program, from deploy.yaml
container: {}             # a containerised instance's container, resolved
```

`gateways` is with `network_of` alone. `ctl install` creates those networks when they
are missing, as it does `networks`, because the program cannot listen at a gateway
that is not there; the container joins none of them.

`memberships` is what an instance's
[`networks`](inventory.md#a-container-on-a-network) becomes: a macvlan network
on the node's uplink device, holding the container's `ip` and `mac` and its
default route. `ctl install` creates it, and refuses a network of that name with
another driver, device, subnet or gateway. The device is a physical one of its
own, or one end of a veth pair whose other end is a port of the bridge that
leads to the network. A bridge itself is a poor choice, with kernel faults
reported, and a bridge's port is refused as busy. With a veth pair the node and
its containers also reach each other at their own addresses, which macvlan
prevents on a shared device. The device must exist before the container starts,
at boot too: Docker does not retry a container whose device was missing. It
needs Docker 28 and Compose 2.33.1, the first with `gw_priority`; `ctl install`
and `ctl start` ask for both versions and stop before changing anything on an older
one. Docker takes a device name of at most 15 letters, digits, `-` and `_`; a
build refuses another. `ipv6`, written only when true, enables IPv6 on that one
interface, through Docker's per-interface sysctls; the Docker network itself
stays IPv4, so turning it on needs no new network. The machine's kernel needs
`CONFIG_IPV6_ROUTE_INFO`, or the container does not start. A service writing its
own compose file cannot have a membership.

`host_port` appears on a port only when the host publishes it under another
number. `deploy` is carried as the templates see it and is not given a schema
here: its keys are each service's own mechanism, which belongs to the tool
that deploys it. An instance's `values` are not in the manifest; they
configure the program, and reach it through its rendered files.

For a service with a [`container` section](#in-a-container),
the manifest carries `container` instead of `deploy`: the instance's `dir`,
container `name` and `hostname`, `image`, `logging`, `user`, `dns`,
`env_files`, `environment`, every bind mount with its absolute `source` (and
`create` and any `owner` for the ones inside `dir` that installing makes, and
`state` for the ones that keep the program's state), named `volumes`,
`privileges`, `superuser`, `reload`, `restart_on` and `setup`, with no expression
left in any of them. `logging` is omitted when no layer declares it; otherwise
it contains the selected driver and optional string-valued options. Each port
gains its `transport`, and each file its
`place` — relative to `dir`, or an absolute machine path — and `mode`, with
`external` when it is outside by design. A service writing its own compose file
has `compose` in place of the fields of a generated one, and `compose_storage`
when it declares that. `start`, `restart`, `stop_timeout`, `capabilities`,
`drop_capabilities` and `new_privileges` stand beside the section
the instance uses, as they were written; one that nobody writes is left out. It is
everything `rhumb deploy` needs, and all it reads.

### How limits are enforced

The manifest's `limits` is what an instance may use at most, as
[the inventory writes it](inventory.md#what-a-program-may-use), with its
service's defaults already merged in. It is omitted when nobody declares any.

Each platform's adapter translates the values, and refuses what the platform
cannot keep: rhumb never drops or rounds a limit. `unlimited` needs
nothing enforced, so every platform accepts it.

| Platform | Enforced by |
| --- | --- |
| Containers | Docker, through the Compose file's `mem_limit`, `memswap_limit`, `cpus`, `pids_limit` and `ulimits` |
| systemd | the unit's `MemoryMax=`, `MemorySwapMax=`, `CPUQuota=`, `TasksMax=` and `LimitNOFILE=` |
| launchd | the plist's `NumberOfFiles`, for `open_files`. Its other limits hold for one process or one user, never for a program with the processes it starts, so building refuses a finite one |

**The machine is asked first.** Before it changes anything, `ctl install` checks
that the machine enforces every finite limit, and stops when it does not or
does not say so. `ctl start` and `ctl check` ask too.

**Containers.** Docker discards a limit its kernel cannot enforce with only a
warning, so ctl reads the support from `docker info`; it also refuses more
`cpus` than the machine has. Docker counts swap together with memory, so `swap`
needs a finite `memory`, and a `memory` without `swap` is written with unlimited
swap, because Docker would otherwise limit swap as well. A service manager may
give every container a `pids` limit that Docker's own setting for none leaves in
force, so `pids: unlimited` is written as the most processes Linux can have.
Docker takes at least 6m of memory and 0.01 CPUs. The container that runs `check`
has the same limits. A service writing its own Compose file sets its own.

**Linux.** Containers and units are both held by its cgroups, which take at most
4194304 `pids` and count memory in whole pages, rounding a limit down to them.

**Open files.** The number is both what a process starts with and the most it can raise
that to. A machine has a highest number: `fs.nr_open` on Linux, `kern.maxfilesperproc` on
macOS. `ctl install` refuses more than that. It cannot ask when the containers of a
machine run in a virtual one; there the container fails to start.

**systemd.** The settings hold for the whole unit, its hooks included, and for each
run of a scheduled one. They need the unified cgroup hierarchy with the memory,
cpu or pids controller the limit is enforced by, a systemd that knows the
setting, and for `swap` a kernel that accounts for swap. `CPUQuota=` takes whole
percents, so `cpus` has at most two decimals.
`ctl run` starts the program outside its unit or agent, so no limit applies, and says so.

**launchd.** With `unlimited`, or with nothing written, launchd still favours the
programs a person is using over a background one. That is a priority, not a limit.

**What it uses.** `ctl status` shows, for a running container or unit, what it
uses, the limits in force and how often it was restarted, which is how a program
that keeps running out of memory shows. The values are as Docker and systemd
report them, so an older systemd may leave some out.

### Bundle ownership and host dependencies

This policy governs host dependencies and deployment changes. The protection
below covers systemd units and timers, launchd plists and exposed command
shims. It does not manage arbitrary device rules, accounts, custom hooks or
files written by package scripts.

**Separate management from application files.** Each instance has its own
`mnt/` directory relative to the instance root. Rhumb determines placement.
Service definitions use logical paths such as `etc/app.conf`, without a
`mnt/` prefix.

- Keep `ctl`, Compose definitions, setup scripts, ownership records and
  other deployment metadata at the instance root. Regenerate this layer
  from the deployment definitions. It owns startup and service registration.
- Keep application binaries and private tools in `mnt/bin/`, configuration
  in `mnt/etc/`, and mutable state in `mnt/var/`. Runtime environment files
  belong under `mnt/` too. For Docker, put instance-owned mounts and state
  there. Do not add a launcher such as `mnt/run`.
- Manage only declared placements and recorded files. Never infer ownership
  from a containing directory. Preserve files the application or operator
  created, including files beside managed configuration. A fresh management
  layer must not silently claim existing files.
- Treat the instance's whole directory as the unit of migration. `mnt/` holds
  the data, and `ctl` and its records beside it keep managing that data after
  the move. Moving it does not start the service or reproduce host
  integrations. Report storage and dependencies outside it in migration
  plans. Require explicit confirmation at install and migration when there
  is a risk of missing data or dependencies.

**Resolve host dependencies per instance.** Container images supply their
own application tools. For a host service, prefer a version selected by the
service definition and carried with the instance. For example, two instances
can use different versions of a command-line tool even when the host has no
copy. Use a standalone executable or a local build when practical. Resolve
private tools first in the instance's own execution environment. Never change
the system or login `PATH`, or install private binaries into a shared bin
directory.

Use an existing system program only when explicitly declared and compatible
with the required version. When a local build is impractical, request a
system package explicitly. A failed local install must stop and report the
failure. It must never trigger an automatic package-manager fallback.

**Make host changes visible and optional.** Build shows the proposed
changes. Install checks the live host and asks for confirmation before
changing it. This includes system packages, device rules, service manager
registrations, accounts and permissions. Show the reason, exact destination
paths, operations, ownership and permission changes. For packages, show
the package, version, command and impact. Identify existing files that would
be replaced and the backup location. Default to no. Stop if the plan changes
or a required backup cannot be made.

Back up existing files before replacement. Record only changes made for this
instance. On uninstall, preview and confirm host changes, restore backed-up
files and leave unrelated or subsequently modified files alone. Never
automatically remove shared system packages.

### Approval and recovery on the host

Build reports prospective registrations, external executables and system
packages. On the target, review the paths, owner, mode and backup location
printed by `ctl`. A host change needs an affirmative answer on a terminal, or
`--yes`. `--accept-external-storage` does not approve host changes. System
packages have a separate prompt.

`--yes`, or `-y`, after a `ctl` command approves what that command would ask
about, so a script can run it without a terminal: `./ctl install --yes`.
Each plan is still printed, and every check that refuses still refuses. It
chooses nothing: `uninstall` deletes `mnt/var/` only with `--purge`, and
`install` keeps an image already there unless `--pull` is given. Review the
plan before scripting it.

An argument a command has no use for is refused before anything happens, so neither
a misspelt option nor one of another command is passed over in silence. Every
command takes `--yes`, and `--help`, or `-h`, which only prints the commands. The
others belong to these:

| Option | Container bundle | Host bundle |
| --- | --- | --- |
| `--pull` | `install` | |
| `--purge` | | `uninstall` |
| `--accept-external-storage` | `install`, `start`, `restart`, `uninstall` | `install` |
| `--accept-empty-data` | `install`, `start`, `restart`, but not with a `compose` file of the service's own | |
| `--accept-takeover` | `install`, `start`, `restart` | `install` |

`setup` and `bin` read their arguments themselves, `--help` included, so
`./ctl setup --help` runs the setup script.

`--yes` does not approve what can lose data. In a container bundle, `install`
and `start` stop in these cases. Each is approved by its own option, or by
answering on a terminal when `--yes` is not given:

| Found | Option |
| --- | --- |
| A data directory of an installed instance does not exist, because it was lost or an update adds the mount | `--accept-empty-data` |
| The instance's container exists, but its directory holds no installed instance, because its disk is not mounted or `dir` changed | `--accept-empty-data` |
| The directory belongs to another instance, such as before a rename | `--accept-takeover` |

`install` of a host bundle stops for the last case too, with the same option.
When the other instance is still registered with the service manager, or its
containers would be left behind, no option approves it: run the `ctl uninstall`
in its directory first, which keeps the data.

Pass these for that one run. Do not keep them in a script. `ctl` cannot see
every loss: a data directory that is itself a mount point still exists, empty,
when its disk is not mounted, and once the container is removed as well, a lost
instance looks like a first install.

A refusal stops that step. Earlier completed steps, including package
transactions, may remain in place.

Before replacing an existing regular file, `ctl` keeps its first copy in
`.<filename>.rhumb-managed/original` beside the target. This private
directory also records ownership and fingerprints. Retain it through
upgrades. Later updates keep the initial backup. Uninstall, disable or
unlink can restore that file, including its original permissions, or remove
a file created by this instance. A changed file or backup, an unsafe link
or an unrecognized registration stops replacement. Resolve the difference
before retrying. `rhumb deploy gc` applies the same checks when the bundle is
gone, then restores the original or removes the file. A systemd unit belongs to
root, so `gc` does not remove it, with `--yes` either: it prints a script to run
as root, which makes the same checks, stops the unit, and puts back the unit it
had replaced, enabled and running as that was. An entry `gc` cannot read is
reported after the others and hides none of them. When it finds nothing, it names
the directories it looked in.

Linux restores ordinary enabled and active states. A failed service counts as
inactive and a restarting one as active, so both accept a fix or an uninstall. Custom boot links and
nonstandard unit states are outside this guarantee. File replacement is
per file. Do not run concurrent installers. An interruption may require
manual inspection of the receipt and original before retrying. Keep a
separate backup of application data.

### Runtime data and migration

Copy the instance's whole directory with the service stopped, keeping owners
and permissions, or use an application-consistent backup. At the same path on
the new machine, run the `ctl install` inside it. At another path `ctl`
refuses every command: set the instance's `dir` to the new path, then build a
bundle and install it over the directory. On Linux the user that owns
`mnt/var/` must exist on the new machine.

For host commands `{conf}` expands to the runtime root. A declared output
`etc/app.conf` is addressed as `{conf}/etc/app.conf`. Machine-installed
executables must be available on the destination. `ctl install` registers the
service again.

Migration previews and `ctl` report named volumes, external mounts and absolute
external file placements not marked `external: true`, and custom Compose
layouts without `compose_storage`. Review read-only dependencies too. A declaration changes only
these reports, never how a file is placed, tracked or removed. A migration
preview lists what it covers apart from the warnings, since those paths do not
move with the instance's directory.
`ctl install` reports symlinks below `mnt/` that lead out of the instance.
`ctl install`, `ctl start` and `ctl uninstall` check live container
mounts, except binds marked `external: true` or listed in `compose_storage`.
Generated Compose also checks the local image for anonymous volumes before
startup, except at a path `tmpfs` keeps in memory. A volume an older container
left at such a path is still reported until that container is removed.
Reports say whether a path is a host path or a container path. That of a volume
is the container runtime's: a host path, or one inside the virtual machine the
runtime runs in.
`ctl install`, `ctl start` and `ctl check` first pull an image that is
not on the machine, so the check reads the image that runs. `ctl install` keeps an image
already there unless `--pull` is given or the user answers yes to its prompt;
with `--yes` or without a terminal it keeps it. The compose file sets `pull_policy: never`,
so compose never pulls an image the check has not read. Custom Compose skips
the image check; its `ctl install` asks the same question before it changes
anything and runs `compose pull` on yes. Check actual mounts after startup. For custom Compose,
review all services, including inactive profiles, by hand.

`ctl uninstall` checks storage before stopping containers or
running teardown. It preserves Docker volumes and leaves orphan containers
alone. Save anonymous volume IDs before removal. A new container may attach
a fresh volume even when the original volume still exists.

When storage is external or uncertain, these commands ask `Continue? [y/N]`.
Without a terminal, approve with `--accept-external-storage`, which answers
only this question, or `--yes`, after the verb.
Approval does not copy external data.
Migration previews flag declared storage on both sides. Applying the plan
requires confirmation and does not transfer runtime data.

A host instance's bundle picks its release by `platform`, and registers with the
node's [`service_manager`](inventory.md#what-runs-the-process): without one,
launchd for `darwin` and a systemd system service for `linux`. Every `ctl`
command that registers, starts or reads the service first asks whether that
manager runs the machine, and stops before changing anything if not. `ctl
install` also stops on a machine whose processor cannot run programs of the
bundle's `platform`; where it cannot tell, such as for `arm` on `aarch64`, it
says so and goes on. The manager decides what the bundle may contain; see the
refusals for [run modes](#how-a-program-is-kept-running) and for
[capabilities](#what-a-program-may-do).

`ctl install` copies the bundle into the instance's `deploy.dir` when there is
one. The top-level `.rhumb-managed` records individual files. Updates replace
only managed files and retire obsolete ones. They preserve unrelated files
even beside generated configuration. An untracked file blocking an incoming
path stops the update. Keep the ownership record with the installation.
Configuration below `mnt/` that install replaces with other content, or removes,
is kept in `.<tool>-backup/`, in one directory per install.
The unpacked bundle can be deleted after a successful separate install. Without a
`deploy.dir` the instance is installed in its service's directory below
[the node's `dirs.host`](inventory.md#where-programs-are-installed). Under systemd one of
the two has to say where, since the program's files belong to root there; install registers
the unit and starts it, now and at boot unless `start` is `manual`. The unit runs
as [its account](#whom-a-program-runs-as), with the install dir's `mnt/var/` as its working directory. Without an
account, later commands keep the owner of `mnt/var/` as the service user, whoever runs them.

With SELinux enforcing, systemd may not start a program below `/srv`: the
system policy labels that tree as data. Add one rule for the node's `dirs.host`, here
`/srv/apps`, once on each such machine:

```sh
sudo semanage fcontext -a -t bin_t '/srv/apps/[^/]+/mnt/bin(/.*)?'
```

`ctl install` asks the loaded policy first. When systemd could not start the
program it stops before changing anything and prints the rule for this path. It
never changes the policy itself. After copying the files it runs `restorecon` on
the instance's `mnt/bin`, so the label survives a later relabelling. Containers
need no rule: systemd starts nothing from their directory.

A bundle directory without `.rhumb-managed` is not rebuilt in place. Build into
a new directory, stop the service and move its data to `mnt/` before installing.

On macOS the bundle stays where it was unpacked unless `deploy.dir` or `dirs.host` says
otherwise. Install makes the program a LaunchAgent, which starts now and at every
login; it says so and asks first. With `start: manual` the plist is beside `ctl`
instead, where nothing loads it at login. `ctl stop` tells launchd to leave the agent
unloaded, which launchd remembers, and `ctl start` takes that back.

On either system install puts nothing on `$PATH`: a bundle's commands run
from its `mnt/bin/`, and `ctl link` puts them in
`~/.local/bin` for whoever wants them there, or in the node's
[`dirs.commands`](inventory.md#where-programs-are-installed). `ctl unlink` takes them off,
wherever they were linked and whoever did it. Under systemd a service's files belong to root
and its group. When it has `expose`, everyone on the machine may run the programs in its
`mnt/bin/`, and still reads none of its other files.
`rhumb deploy gc` looks below the home, and with `--commands DIR` there too.

A device profile that `runs` a program is one instance and one bundle,
whatever routes it takes; its manifest names the `profile` and the `routes`
its configuration was rendered with. The export narrows those routes with
`route:` terms in the selector — `node:laptop profile:singbox route:sea-hy2` is
the same program over only that route, this once.

The service manager knows the instance as `<prefix>.<node>.<instance>`: the
systemd unit `/etc/systemd/system/<label>.service` and the launchd label and
LaunchAgent plist. `<prefix>` is `--label-prefix`, `rhumb` when not given;
`rhumb deploy gc` takes the same flag to find the systemd and launchd entries
built under it.
A bundle built under one prefix and rebuilt under another is refused, since
its `ctl` names another label, unless `--relabel` is given and the bundle is the
same node and instance. A macOS bundle is refused even then: it is installed
where it is, and its launchd entry under the old label would be left behind, so
`ctl uninstall` it first.

<a id="host-programs"></a>

rhumb holds no service definitions: the `host` section of a service's
[`deploy.yaml`](#how-a-program-is-deployed-deployyaml) says how its program is
fetched and started. The export carries it in the manifest, so a build reads
nothing but the export. A service may ship files in `services/<service>/bin/`,
copied as they are; they are exported beside the manifest in `bin/` and put in
the bundle's `mnt/bin/`. Its subdirectories are left out. A link in it or in
its place is an error, and so is a file with the name of a program the bundle
holds. `requires` names programs the machine must have, which install checks
for. The program's `PATH` is `mnt/bin/`, then the directory of each required program
that whoever runs install finds outside the system's own directories, such as one of a
version manager, and then those of the system. Install prints what it adds. It refuses
one in a directory named `shims`: such a stand-in picks a version by a person's own
settings, which a service does not have. With the real program's directory first on
`PATH`, install takes that one. The rest of
the `PATH` of that person is not passed on, so a program that needs a command names it.
`ctl run` uses the `PATH` the installed service has.
A release whose binary is not at the
top of its archive names it with `member`.

<a id="host-bundle-refusals"></a>

A `command` reaches the program as written: only `{bin}` and `{conf}` are
replaced, a `$` or `%` stays, and an argument is one line. The program of a hook
or a `notice` is a path, beginning with `/`, `{bin}/` or `{conf}/`.

A definition may name `hooks`: a `start` command that runs as the service user before
the program starts, each time it does, and a `stop` command that runs after it ends. A
program whose start hook fails does not start. A hook whose program is missing or empty
is left out, so a rendered script opts out by rendering nothing.

Under both managers `ctl` itself reads the environment files and runs the hooks, as the
service user: a unit or plist names `ctl launch` or `ctl hook`. systemd may not read
these files itself where SELinux enforces its policy, since they are below `/srv`, nor
start a script there. On Linux, uninstall runs `stop` once more, for a unit that was
not running. launchd has no hooks, so `ctl launch` stays beside the program there and
passes on the signal to stop. When launchd kills it, because the program took longer
than `stop_timeout` to end, the stop hook does not run.

On Linux, run the commands that change the service as root, through `sudo` or `doas`. The
unpacked bundle belongs to root or to the user who runs them that way, no other user can
write to it, and it holds no symbolic link; `ctl` refuses any other and says what to do.
`sudo` or `doas` decides who may become root, so `ctl` asks for no group. `install` makes
the control directory and the executables root's, so that the service cannot write to
them: keep them so. Run foreground commands as the service user. Lifecycle changes
require intact registration records and matching installed files.


#### A bundle that changes path

A bundle installed where it was unpacked, the default on macOS, holds its
running data in its own `mnt/var/`. When an export puts it at
[another path](#what-is-written), the new copy starts without that data, and
deleting the old directory deletes the data. Move it first:

1. In the old directory run `./ctl uninstall`, without `--purge`, which would
   delete the data.
2. Move `mnt/var/` from the old directory to the new one, before installing.
3. In the new directory run `./ctl install`.
4. Delete the old directory only once the service runs with its data.

A bundle that installs to a directory of its own, the default on Linux or with
`deploy.dir`, keeps its data there and is not affected.

### Caller identity in bundles

`deploy.Options.Tool` identifies the caller in host and Compose control script
comments, the marker of command shims and systemd units (`# <tool>-bundle:
<bundle-dir>`) and macOS plist metadata (`<Tool>Bundle`, with the first letter
uppercased, as in `ExampleBundle`). It accepts letters, digits, hyphens and
underscores. The default is `rhumb`, which writes `written by rhumb deploy`. A
custom tool writes `written by <tool>`. Tool identity is independent of
`LabelPrefix`. Both `deploy build` and `deploy gc` take
`--tool`.

`deploy.Scan` finds the leftovers of one tool, by the mark in a shim or a systemd
unit and by the key in a plist. An empty `Tool` selects `rhumb`. A unit written
before units carried the marker is found once its bundle is installed again.

To change the tool name, run the old bundle's `ctl unlink` or remove its
shims before rebuilding. Then run the new bundle's `ctl link`. On macOS, a
plist keeps the old tool's key until `ctl install` writes it again. On Linux, a unit keeps the
old tool's marker until `ctl install` does.
The new `unlink` and garbage collector ignore the old markers, and
`link` refuses to replace an old shim. For rollback, unlink with the
current tool, rebuild with the previous name and relink.

### Release assets

A service's `deploy.yaml` can bring configuration files from a public GitHub release, or
from any other address. List one archive per managed subtree:

```yaml
assets:
  - github: example-org/dashboard
    version: latest
    name: dashboard.tar.gz
    destination: etc/dashboard
    overlay: {config.js: dashboard-settings.js}
    required: [index.html, config.js]
  - url: https://downloads.example.com/icons-2.4.tar.gz
    sha256: 0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0
    destination: etc/icons
```

`url` and `sha256` name one archive on any server: its digest says what it is, so there is
no `latest`. Its name is the end of the address's path; `name` replaces it, for an address
that ends in none or in one another asset has. The address holds no user or password. The
manifest carries it whole, and what is printed or recorded in a bundle leaves out its query,
which may be a token. Everything below holds for both forms.

`github`, `version`, and the optional `tag` follow the binary release
convention. A fixed version fills the tag template. `latest` uses GitHub's
latest full release at build time. `name` is the exact uploaded asset name.
Asset names are unique within a service. The archive must be a `.tar.gz` or `.tgz` (the same gzip tar) whose SHA-256 digest GitHub or the definition gives, regular files
and directories. Its internal layout is preserved. The builder limits each
archive to 256 MiB downloaded, 512 MiB expanded and 20,000 entries.

For a container, the destination must name a read-only mount of
`container`. Any valid relative mount name is allowed. The archive is
installed below the instance's `mnt/` root. For example, with
`destination: resources`:

```yaml
container:
  mounts:
    resources:
      target: /app/resources
```

Assets require generated Compose. A change in the resolved asset version, archive digest or applied overlay
changes a service label in `compose.yaml`; `ctl install`'s
`compose up -d` then recreates that container. Unchanged asset identities
leave the Compose configuration unchanged. Install checks the private copy
of incoming files and includes the assets in the configuration check, if
one is declared. The placement ledger removes previous asset files that
are no longer supplied, preserving unrelated files.

A host destination must be below `etc/`. Each asset owns its destination
subtree. Destinations may
share parents. They may not overlap one another or rendered files. Overlay
keys are paths inside that subtree. Values are paths in the export, as listed
in `manifest.yaml`. An overlay can replace the exact archive file or add one.
The original rendered file is still carried at its rendered path. Required
paths name regular files after overlays are applied.

Build verifies the archive before extracting it and prepares the whole bundle
before publishing it. A batch prepares every bundle before publishing any,
then publishes each individually. Rebuilding an existing bundle stages inside
that directory. If the publishing process stops partway through replacement,
the next build restores the prior bundle before retrying. This is process
recovery on builders with directory locking, including Linux and macOS.
`.rhumb-release/assets.yaml` (under `files/` in a container bundle) records
the repository, resolved tag, asset ID, digest and destination. The adjacent
index verifies the final configuration, including the overlaid files and
container control files.
`--download` chooses when the main binary is fetched. Installing a built
bundle needs no network for its assets.

For host services, on install the new ctl checks a private copy of the incoming managed files before
preparing the binary or changing the installed files or service. The check uses `sha256sum` when available and `shasum -a 256` otherwise. Keep the old bundle to
reinstall its recorded asset version. Install new bundles from a separate
directory into the existing installation path. Where macOS currently uses
an in-place bundle, set `deploy.dir` to that installation path to upgrade from
a separate directory. A preflight failure leaves the previous install usable.
A later filesystem or service-manager failure follows the manager's existing
install behavior.

#### Local asset overrides

`rhumb deploy build <export-dir> --to <bundle> --asset dashboard.tar.gz=./archive.tar.gz`
replaces the declared asset with a local gzip tar archive. The option may be
repeated for different declared names. In a batch, each matching instance
uses the override; a local archive that changes during the batch is refused.
Duplicate or unmatched names are errors. The builder
computes SHA-256 from the exact local archive it extracts; the same archive
limits, overlays, validation and installation apply. The built receipt
records the local source and digest, without the source path. The declaration
and exported manifest remain unchanged. Overridden assets need no GitHub
request; other assets retain their usual release selection.

### A program that differs by platform

```yaml
host:
  binary: {name: app, package: app}
  packages: {app: {apt: {name: app}, dnf: {name: app}}}
  command: ["{bin}/app"]
  platforms:
    darwin:
      binary: {name: app, path: /opt/app/bin/app}
      packages: {}
```

- `platforms` names a system, such as `darwin`, or a system with an architecture, such
  as `linux/arm64`, as a node's `platform` does. The narrower one goes over the wider.
- Each field written there replaces the one of `host` as a whole: nothing is merged.
  To have none there, write `[]` for a list, `{}` for `packages`, and `{start: []}` for
  `hooks`.
- What `host` itself says is for every platform that is not named, so it has to be
  complete.
- The node of an instance has to write its `platform`; `rhumb check` reports one that
  does not. The program is chosen as the instance is exported, so a build with another
  `--platform` is refused.

### Other host definition fields

`--platform` overrides the node's `platform`. With neither, a host bundle is
refused: the machine that builds it says nothing about the one it is for. The
files of `env_files` are read by `ctl` right before the program, as its
environment, so no secret is written into the unit or the plist.

A systemd unit gives the program no capability but those of
[`capabilities`](#what-a-program-may-do), such as `CAP_NET_BIND_SERVICE` for a server
on 80 and 443: they are both the ambient set and the bounding set, so the program runs
as its user with that one power and no other. Both managers and `ctl run` set `HOME` to `mnt/var/` and point the XDG data, config, state
and cache directories there, so what a program keeps there, such as
Caddy's certificates, stays in the install dir across reinstalls.

### Private host tools

Declare extra executable dependencies with `tools` in a host service
definition. Each entry uses the same `name` and source fields as `binary`.
For example, a service can ship two private tools:

```yaml
tools:
  - name: example-filter
    release:
      version: "1.2.3"
      url: https://example.test/releases/{version}/filter-{target}
      targets: {linux/amd64: linux-x64}
  - name: example-index
    go: {package: example.test/index, version: v1.0.0}
```

Build resolves each tool for the service platform. Releases need an explicit
version used in the download URL or tag. Go tools need a versioned module
and the selected Go SDK. A tool cannot use `latest`, `package` or `path`.
The main executable's `--bin` and `--download` choices do not override tools.
If a tool fails to build, publication stops without installing a system
package. Tool names must be distinct from the main executable, other tools
and shipped files.

Tools are executable files in `mnt/bin/` and follow the same ownership
rules as generated configuration. The service and `ctl run` search this
directory first. Installer commands and the calling shell keep their own
search paths. Keep host prerequisites in `requires`.

**Programs that `ctl install` itself needs** are on the plan of a build: `curl`, `tar` and
the archive's unpacker for a release downloaded on the machine, and `gzip` for a Go
program. `ctl install` looks for those this install comes to
need, and for `requires`, and names all that are missing before it changes anything. With
[system packages](#system-packages) it looks once those are installed, since they may
provide them.
Beyond them every `ctl` uses the POSIX utilities, `sha256sum` or `shasum`, and the machine's
service manager or container runtime. `install` and `check` first look for those a minimal
system may leave out, such as `cmp` or `awk`.

### System packages

Declare Linux host dependencies in `packages`. Each entry has a local key
and the package that provides it for each package manager. A package
can supply the main executable. Other entries are auxiliary dependencies
and work with any main executable source.

```yaml
binary: {name: example-agent, package: agent}
packages:
  agent:
    apt: {name: example-agent, version: "1.4-2"}
    dnf: {name: example-agent-core, version: "1.4-2.el9"}
  codec:
    apt: {name: example-codec, version: "3.0-1"}
    dnf: {name: example-codec, version: "3.0-1.el9"}
  tls:
    apt:
      debian-12: {name: libexample3}
      debian: {name: libexample3t64}
    dnf: {name: example-libs}
command: ["{bin}/example-agent"]
```

- Without a `version`, the package is the one the distribution offers, and any that is
  installed already will do. Its name has to be the package's own, not one that another
  package provides. With one, that exact version is wanted: the complete Debian
  package version, or the RPM epoch, version and release. Distributions drop old versions
  from their repositories, so an exact one stops being installable in time.
- A manager's package may be written for each distribution instead: by the `ID` of its
  `os-release` file, such as `debian`, or with its `VERSION_ID`, such as `debian-12`, which
  goes first. A distribution that is not named is refused, one made from another
  included.
- The installer uses APT with dpkg-query or DNF with rpm. On a machine with both it takes
  the one the distribution is made with, as `os-release` says, and stops when that is
  neither.
- An explicit local binary override skips its main package only.

Exact installed versions need no action. Another version than the one written
stops installation. For missing packages the installer prints the command,
simulates the transaction, refuses upgrades, downgrades and removals,
then asks for confirmation (default no), or takes `--yes` as the answer. It
repeats the simulation before running the command and stops if the plan differs. The package
manager may prompt again; under `--yes` it is run
with `-y`, which with DNF also imports the signing keys the configured
repositories name, without asking. The installer verifies installed versions
afterward. No index refresh is requested. DNF plans from the package
lists it has; without any, install stops and says to run `dnf makecache`. It downloads the
packages themselves only once the plan is approved. Uninstall leaves system packages in
place. Package scripts may affect the whole machine.

### Main executable

A service's `host` section names where its program comes from under
`binary`, with exactly one of:

- `release` is a published archive. By default `ctl install` downloads it
  on the machine, which needs `curl` and the network there; `--download
  build` downloads it when the bundle is built, so the bundle carries the
  program. Without `--download`, a node's own `download` decides. With `github: owner/repo`, `version: latest` is the newest release,
  looked up when it is downloaded, and `url` may be only the asset's name.
  `tag` is the release's tag around `{version}`, `v{version}` by default
  (Hysteria's is `app/v{version}`). A `url` naming no tar archive is the
  binary itself, and one naming another package, such as `.zip`, a bare `.gz`
  or `.deb`, is refused.
- `package` references a key in [system packages](#system-packages).
  The package must provide `binary.name` on the host's executable search path.
- `path` names an executable already on the machine. If the bundle has no
  executable to install, `ctl install` keeps the existing one. If it is
  missing and no source can supply it, install reports the expected path
  before changing configuration or service state.
- `go: {package: example.test/tool, version: v1.0.0}` builds a Go main package
  for the manifest platform. Select `--download build` and give the absolute
  path to the Go SDK executable with `--go-toolchain` or `RHUMB_GO_TOOLCHAIN`.
  `rhumb` reads `RHUMB_GO_TOOLCHAIN` when the flag is absent; a front end
  passes the flag. The version can also be `latest`, which builds whatever
  is newest at build time, so two builds may differ. The build disables
  cgo, uses `-trimpath` and `-ldflags "-s -w"`, and shares the selected
  SDK's module cache and proxy settings (`GOMODCACHE`, `GOPROXY`,
  `GOSUMDB`, `GOPRIVATE`, `GONOPROXY`, `GONOSUMDB`). The bundle carries a gzip-compressed
  executable, which `ctl install` stages before replacing the installed
  files. The target needs gzip and installs without the Go SDK.
  `settings: {GOARM: "6"}` chooses among the processors of an architecture, by the
  toolchain's names such as `GOARM` and `GOAMD64`, and each counts for its own
  architecture only. One that is not written is the toolchain's default, whatever the
  building machine has set. A program that needs cgo has to come from another source,
  since building it takes a C compiler for the target.

#### A program downloaded on the machine

When `ctl` downloads a `release` itself, downloading and installing are
separate steps, and the previous program is kept. A bundle that carries its
program separates them already: `rhumb deploy build` downloads and `ctl install`
installs. Containers and `path` and `package` programs have none of what
follows.

##### Commands

```text
ctl bin status      the declared, installed, downloaded and previous versions
ctl bin download    fetch the declared program; change nothing in use
ctl bin rollback    put the previous program back; use no network
ctl install         install the bundle, with the program chosen below
```

`ctl bin` alone prints its usage.
`bin rollback` replaces the file and does not touch the service; it prints
that `ctl restart` restarts the service with it. A program that is
downloaded and not installed stays downloaded.

##### Three slots

| Slot | Place | Meaning |
| --- | --- | --- |
| `current` | `mnt/bin/<name>` | the program in use |
| `next` | `.rhumb-bin/next` | downloaded, not in use |
| `previous` | `.rhumb-bin/previous` | what `current` replaced |

Each has a record in `.rhumb-bin/`: its version, its source (the release URL
before the version is filled in) and its SHA-256. A slot counts only while its
file matches its record. `.rhumb-bin/` is at the instance root, outside `mnt/`,
with the owner and permissions of the other control files. A bundle unpacked
elsewhere uses the instance's slots too, so a program can be downloaded ahead
of an install.

`next` can be downloaded again. `previous` cannot when upstream has withdrawn
that version.

##### Which program install uses

`ctl install` takes the first slot that is what the definition declares, in the
order `next`, `current`, `previous`. When none is, it downloads.

A slot is what the definition declares when its source is the same and its
version is too; for `latest`, any version will do. So a changed fixed version
is always reached, `latest` moves only after `ctl bin download`, and an install
that has what it needs uses no network. Install prints the version it uses.

After a rollback, a fixed version is reached again by the next install. To stay
on the older one, declare it.

##### Keeping the old program

- A download is fetched and unpacked in a temporary directory, checked to be a
  program, and only then moved into `next`. Connections time out, a stalled
  transfer is ended, and retries are bounded.
- `ctl install` downloads before it changes configuration, the program or the
  service. When the download fails it stops, and the old program keeps running
  with the old configuration. System packages are the exception: they are
  approved and installed before it.
- The program is replaced by renaming a complete copy over it, so
  `mnt/bin/<name>` always holds a program.
- The replaced program becomes `previous` only after the new one is in place.
  An interruption at any point leaves both, and the next command finishes the
  replacement.
- Rollback is never automatic: the new program may have changed its data into a
  form the old one cannot read.

The SHA-256 finds a file changed or damaged after the download. It does not
prove what upstream published; a release definition declares no digest.

##### Ownership

A program that matches its record is `ctl`'s to replace, whatever source the
next bundle uses. Any other program in `mnt/bin/` that no record or
`.rhumb-managed` entry covers is refused, as the [ownership
policy](#bundle-ownership-and-host-dependencies) requires.

##### Structure

`ctl` is split by what is managed. `bin` manages the program file and knows
nothing about the service. The systemd and launchd scripts manage the service
and know nothing about downloads. `ctl install` is the one place that uses both.

- The module is one shell file, `deploy/ctl_bin.sh`, embedded and written into
  `ctl` in full. It is not a template: Go writes the values it needs as
  variables above it.
- It offers `bin_main` for its commands, and `bin_select` and `bin_use` for
  install. Its subcommands and usage are its own.
- It replaces the program through the existing `stage_binary` and
  `publish_binary`, which own permissions and ownership. On Linux
  `label_programs` runs after every replacement, a rollback included: a program
  without its SELinux label does not start.
- Each control script gains one line, which hands `bin` to `bin_main`.
- A bundle whose program is not downloaded on the machine does not contain the
  module.

A later group, such as `image`, is another file of the same form and another
such line: two levels, the thing and then the verb, with a verb meaning the
same in every group.

Whatever runs on the machine is written out in full in `ctl`, so it can be
read before it is run.

A test renders every containerised instance and checks that the ports,
networks, addresses, container name and deploy volumes of the compose.yaml
beside the manifest, or composed from it for a service with a `container` section, agree
with it; the test lives in rhumb's `cli` package. Set `RHUMB_ROOT` and `RHUMB_SECRETS`
to run the same check against a real generator root.

An export renders every target first, and publishes only once all of them have
rendered. A failure anywhere reports the target and the error and writes
nothing — a half-written folder of configuration is the one outcome worth
ruling out, since what is missing from it is not visible in it.

Publication is the toolbox's existing one: a checked temporary file linked to
its final name, as `cred/vault.md` describes, so
an export cannot silently replace a folder or an archive that is already there.

Exporting the same selection twice is the normal case, though — a machine's
configuration changes and is sent again — so a destination already holding
these files is a question, not a failure. The plan names every file and marks
the ones already on disk, and the confirmation asks about replacing them; a
replaced file is written through the same temporary file, renamed over the old
one, so a reader sees either the old file or the new one. Answering no writes
nothing at all, including the files that were not in the way: a bundle written
half from this export and half from the last one is not a thing anyone asked
for.

On a terminal these commands wait for the answer. Without one, a file or pipe
included, they stop with an error at once instead of asking.
`--yes` answers that question only when nothing is in the way. Replacing a file
from a script is `--overwrite`, because `--yes` means "do not ask me what I
already told you" and not "whatever is there, discard it".

### Writing to stdout

`--to -` writes to stdout instead of into a directory. The one command wanted
most often is a share URI on its way to a clipboard or a QR encoder, and a
directory holding one file, made to be read once and deleted, is a detour
through the disk that the credential did not need to take.

```bash
rhumb export user:erin export:link --to - | pbcopy
```

**Stdout carries the rendered bytes and nothing else.** The plan and the
plaintext warning go to stderr, so a program reading the pipe reads the file a
directory would have held, byte for byte, whatever its format.

**One file, or an error.** `--to -` with a selector matching several files
fails, naming each of them. Two rendered files concatenated are no longer
either of them — a `config.json` following a `share.txt` parses as neither —
and separators that made them readable to a person would take the pipe away
from every program. The error names what matched, because narrowing the
selector is what the caller does next.

`--format yaml` is the other half: every file on one stream, each keeping the
path it would have had in a bundle.

```yaml
files:
  - path: erin/ssserver-link/erin-default-sea-01-ssserver-link/share.txt
    content: |
      ss://...
  - path: dana/ssserver-json/dana-default-sea-01-ssserver-json/config.json
    content: |
      {"server": "..."}
```

It is a document rather than a concatenation: `yq -r '.files[0].content'` hands
back the file, and nothing is lost by the file next to it. A rendered file that
is not valid UTF-8 cannot be a YAML scalar, so it carries `encoding: base64`
and says how to read itself back rather than being written out mangled.

The two are separate spellings because they answer different questions. `--to
-` alone is "give me this file"; `--format yaml` is "give me these files and
their names". One flag meaning both would make the shape of the output depend
on how many targets a selector happened to match, which is the thing a script
cannot handle.

`--format` needs `--to -`; against a directory it is an error, since a bundle
already carries paths in its layout. `--overwrite` against `--to -` is an error
too: it replaces files a destination already holds, and stdout holds none.
Neither `--yes` nor the confirmation applies, because nothing is replaced and
nothing is left behind — the pipe is the answer.

## Secrets leaving the machine

Everything an export writes is plaintext. It is the same material the vault
holds encrypted, in the form a server reads it.

- The secrets tree is a root of its own, outside the generator root (`--root`) and so outside the
  repository the inventory lives in; a directory that is not under the
  repository cannot be committed by accident, which a `.gitignore` entry only
  promises. An export destination is not covered by that, so the export destination
  defaults outside any repository, and a destination inside one is a warning on
  the confirmation dialog naming the repository.
- The confirmation dialog names every file to be written and says that the
  result is plaintext.
- A plain `.zip` sent to someone is the secret in transit. The recipients and
  sealing `rhumb cred` already has answer this: an archive encrypted to a host or
  a group, published as `.zip.age`, is the same export with `seal` in front of
  the writer. Encrypt the archive separately before transferring it.

rhumb does not claim more than the process boundary allows here either: a
rendered file is on disk, and what the reader then does with it — a copy, a
backup, a chat window — is outside what this page can promise.

## Configuration

Every command takes the generator root and the secrets root as `--root` and
`--secrets`, or from `$RHUMB_ROOT` and `$RHUMB_SECRETS`. `export` writes to
`--to <dir>`, `--zip <file>` or `--to -`. A program embedding the `cli`
package passes the same three directories in a `cli.Settings`.

## Open questions

- **Where the element-level defaults merge happens.** Now that the renderer owns
  the function set, it can merge each list entry against the defaults itself and
  hand the template a finished list, or keep handing the defaults over for the
  template to merge as the Shadowsocks templates do today. The first makes the
  templates shorter and the manifest's `defaults: element` meaningful to the
  renderer; the second keeps the renderer from knowing which key holds the list.
- **What `(unmanaged user)` labels.** `--targets` groups by node and falls back
  to the user's key for targets with no node, marking those groups
  `(unmanaged user)`. The group is right — a credential no device names has no
  machine to sit under — but the words read as a statement about the person,
  and a person with a node file and a person-carried credential appears twice,
  once under their device and once under their own key with that label. A
  reader asks whether `dana` is managed or not, which is not the question the
  line answers. Whether to reword it, to say what the group is instead of what
  the person is, or to leave the grouping and the wording alone, is open.
The per-instance `.sh` files are not among these: they are deleted with the
directory rename, not kept working alongside the manifest.

## Deferred

- **Encrypted archives.** `--encrypt-to <host|group>`, writing `.zip.age`
  through `internal/cred/seal` and the recipient folder, so an export can be
  handed over without the plaintext leaving the vault's model. Deferred to keep
  the first pass to rendering and writing, not because the design is unclear.
- **Checking every target.** Rendering all targets and reporting only the
  failures answers "did that secrets change break a host?", which today is
  answered by exporting and reading. It is the preview with no output and no
  selection, and is worth its own report once rendering exists.
- **Installing to a host.** Copying an export to the machine it is for, over
  SSH, with the service reload that follows. It is a different problem — reach,
  permissions, restart — and putting it behind the same key would make a
  transfer look like a render.

## Device network inventory

A node's `host` reference resolves [device network inventory](inventory.md#device-network-inventory)
before rendering. Existing `(node).networks`, edge/dial targets, proxy DNS and
container publication continue to consume effective addresses. Interface IPs
are not automatically added to publication or used to replace external ingress
values. This is not an OS networking or NAT-port configuration operation.

## Node artifact export

```sh
rhumb --root examples/conf artifact export node:laptop tools --to ./out
rhumb --root examples/conf artifact export node:laptop tools --zip ./tools.zip
```

Select one exact node and one declared artifact. Both a directory
and a ZIP hold it under `artifacts/`, or `artifacts/<artifact>/` when the node
has several, as [every export](#what-is-written) does.
Choose one destination per invocation. Existing directories
are reused. As with service export, confirm replacements interactively or
use `--overwrite --yes` to replace matching files or the ZIP unattended.
`--yes` alone refuses collisions. Directory export leaves unrelated files
and previously exported files no longer selected in place. Use a fresh
directory or ZIP for an exact file set. The command
checks the generator root and builds the selected files before writing.
A filesystem failure may leave an incomplete directory. Discard it before
retrying. The ordinary service selector and service export stay separate.

Define `artifacts/tools/artifact.yaml` relative to the generator root.

```yaml
files:
  - template: order.tmpl
    output: order.txt
  - each: enabled
    tree: parts/{key}
```

Each entry names one `copy` file, `template` file or `tree` directory.
Paths are relative to the artifact directory. Output defaults to the same
path. Symlinks, special files, escaping paths and output collisions fail.
Trees copy files literally, including foreign template syntax. Only explicit
Go templates receive `.Node` (the ID), `.Values` and the `keys` function.
Use `{{range keys "enabled"}}{{.}}{{end}}` for the same declaration order
as `each`. Each selects a top-level mapping and replaces one `{key}` in
the tree and, if specified, its output. Keys must be single path components.

Keep source trees and values free of credentials. Only an explicit
`exports` mapping on the node binding reads the secrets store. For example,
add this mapping alongside `values` under the laptop's `tools` binding:

```yaml
exports:
  private/link.txt: {user: guest, export: link}
```

This places one existing user export at `artifacts/private/link.txt` under `--to`.
The user and export must identify exactly one personal file or file for
this node. Other devices' files are excluded. Missing or ambiguous matches,
unsafe paths and collisions fail. No access is granted. Only name users
whose credentials this node is trusted to receive. The file is rendered
by regular export and never passed to artifact templates. Checking the
binding needs no secret values. Export requires the configured store and
renders every file before publishing. Both directory and ZIP outputs contain
plaintext. Export writes data files and archives with mode `0600`, including
on replacement. Use a fresh output directory when removing a dependency
because unrelated files remain in an existing directory.

Files inside selected trees are copied without content filtering.

Keep the configured secrets directory disjoint from each artifact source.
Export checks both directions, including resolved directory aliases, before
reading the manifest. This check uses path metadata only. Without a configured
store, no directory can be identified as the store. Each tree selected by
`each` must contribute at least one file. `rhumb check` plans all declared
artifacts without publishing them and reports missing manifests, invalid
paths, template errors and empty selections within an expanded tree.

### Shared ingress destinations

For a [shared ingress](inventory.md#names-on-a-network), `downstreams` keeps
the source site's published name, aliases and proxy options. The destination
instance, address and port describe the local binding. Test `.Missing`
before rendering a forwarding directive. An unbound site has no destination
and the template chooses its response.

```gotemplate
{{ range downstreams }}
{{ .Published }} {{ if .Missing }}unavailable{{ else }}{{ .Address }}:{{ .Number }}{{ end }}
{{ end }}
```
