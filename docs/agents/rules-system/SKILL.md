---
name: rules-system
description: Mandatory rules for changing systems. Read before installing, deploying or scheduling anything, or changing system, shell, tool or remote-host configuration, also when only writing a script that does it.
---

# Changing systems

These add to the scope of action in `AGENTS.md`, which says what needs
permission. They say how to ask for it and how to do the work.

## Asking

- **Describe each operation.** Identify the host, resolved path, ownership,
  permissions, purpose, impact and rollback, with both ends of a copy or move.
  Wait for explicit approval for each affected path and operation. A
  conventional system path, a drop-in or a create-only guard does not grant
  permission. If a target is uncertain, limit work to read-only discovery and
  explain what is unknown.
- **Check before authoring automation.** Apply the same limits before encoding
  an external write in defaults, templates, roles, generated artifacts,
  scripts, builds, tests, installers or commands for the user to run. Review
  every creation, modification, replacement and deletion the action can
  trigger, including indirect writes on other hosts. Keeping the source in the
  project or handing execution to the user does not authorize those effects.
  Approval to implement automation does not authorize deployment.

## Configuration

- **Keep configuration work within scope.** First check the installed
  version's supported settings and existing integrations. If they cannot meet
  the request, explain the gap and wait for explicit approval before adding a
  client, wrapper, hook, background service or separate credential file. This
  applies even to a single command packaged as a script. Check the scope of
  action before choosing installation destinations.
- **Prefer configuration drop-ins.** When the installed version supports the
  setting in a drop-in directory (such as `*.d/`), use a dedicated
  project-owned fragment and preserve the main file and unrelated fragments.
  Choose the directory and filename by the tool's documented precedence and
  merge rules, with a numeric prefix only when filename order matters. Verify
  the effective setting. If precedence is unclear, stop and ask before
  writing.

## Shell

- **Keep shell operations local.** For installs, configuration and runs, use
  the narrowest native command (such as `mise install-into`) or explicit path
  option that works. Check for shared writes and changes to defaults. Use
  environment variables only when those controls fall short, scoped to one
  command or, for several commands, a subshell. Keep scratch variables local.
  Never persist a temporary setting in a shell profile or user config.
- **Restore the shell on every exit.** Change the current shell's environment
  only as a last resort. On success, failure, early return or interruption,
  restore each variable's previous value and export status at each nesting
  level. Preserve the distinction between unset and empty.
- **Make changes visible across prompts.** While a temporary environment
  affects later commands, show a prominent, non-secret label in every prompt
  and provide a clear way to leave it. Tie the label to the active state. If
  visibility or restoration cannot be guaranteed, leave the current shell
  untouched.
