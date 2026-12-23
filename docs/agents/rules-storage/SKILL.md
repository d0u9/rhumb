---
name: rules-storage
description: Mandatory rules for where data lives. Read before a program writes a new file, database, cache or history, before adding or moving a service that keeps state, and before touching a volume, disk, backup or operating-system install.
---

# Storing data

These add to the data section of `AGENTS.md`, which says where state may live
and which actions need approval.

- **Every piece of persistent state has a declared home.** For each service,
  program or task that keeps state (databases, history, accounts, tokens,
  uploads, caches that cannot be rebuilt), the project writes down three
  facts: the resolved path on the host, the filesystem or partition that holds
  that path, and the physical disk or array behind it. "A volume", "the
  default location" or "the data directory" is not an answer.
- **Resolve, do not assume.** A storage mechanism that picks its own location
  (a container runtime's named volume, an application's default data
  directory, a package's state path) is resolved to its real path, partition
  and disk on the target host before it is used. The answer follows the host's
  configuration, not the mechanism's documentation, so it is checked on the
  host in use. If it cannot be checked, the change stops and asks.
- **Prefer explicit paths.** Declare state as an explicit path on the
  persistent storage (a bind mount, a configured data directory). A mechanism
  whose location depends on another program's setting is used only when the
  policy allows it and the setting is verified.
- **Check before every change.** Adding a service, changing its state
  declaration, copying an existing service as a template, moving a host or
  reinstalling an operating system each starts by listing every piece of state
  with its path, partition and disk. Existing state found outside the policy
  is reported before any other work, never copied into new code.
- **Survive a reinstall.** For every host, the project can say which data
  survives wiping the operating-system disk. Anything that would not is a
  violation to report, not a detail.
- **Backups are named too.** Where a backup exists, it has the same three
  facts, and it does not sit on the same disk as the data it protects.
