# Configuration: The program of a host service

**Status: implemented.** It has run on a real host under systemd with SELinux
enforcing, not yet under launchd. After that this page goes, and its prose is
folded into [export.md](export.md).

## Why it changes

When a release was downloaded on the machine, `ctl install` kept any executable
already in `mnt/bin/`. It compared nothing and said nothing: a definition that
moved from `1.0.0` to `1.1.0` still ran `1.0.0`, and `latest` never moved.
`ctl` kept no record of what it installed, so it could not tell.

## Scope

This covers one case: a `release` downloaded by `ctl` on the machine. A bundle
that carries its program already separates the two steps, since
`rhumb deploy build` downloads and `ctl install` installs. Containers, `path`
and `package` programs keep their present behaviour.

## Commands

```text
ctl bin status      the declared, installed, downloaded and previous versions
ctl bin download    fetch the declared program; change nothing in use
ctl bin rollback    put the previous program back; use no network
ctl install         install the bundle, with the program chosen below
```

Every other command stays as it is. `ctl bin` alone prints its usage.
`bin rollback` replaces the file and does not touch the service; it prints
that `ctl reload` restarts the service with it. A program that is
downloaded and not installed stays downloaded.

## Three slots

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

## Which program install uses

`ctl install` takes the first slot that is what the definition declares, in the
order `next`, `current`, `previous`. When none is, it downloads.

A slot is what the definition declares when its source is the same and its
version is too; for `latest`, any version will do. So a changed fixed version
is always reached, `latest` moves only after `ctl bin download`, and an install
that has what it needs uses no network. Install prints the version it uses.

After a rollback, a fixed version is reached again by the next install. To stay
on the older one, declare it.

## Keeping the old program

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

## Ownership

A program that matches its record is `ctl`'s to replace, whatever source the
next bundle uses. Any other program in `mnt/bin/` that no record or
`.rhumb-managed` entry covers is refused, as the [ownership
policy](export.md#bundle-ownership-and-host-dependencies) requires.

## Structure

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
