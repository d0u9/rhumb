---
name: rules-project
description: Mandatory rules for a repository's own rules. Read before setting up or editing AGENTS.md, and before adding or changing a test or lint rule that enforces a rule.
---

# Keeping a project's rules

## What each project writes down

The project's part of `AGENTS.md`, outside the generated block, states:

- **Storage policy.** Where persistent state may live: for each host or
  environment, the allowed paths, the partition or filesystem behind each, and
  the disk or array behind that; where backups go. "None" if the project keeps
  no state.
- **Modules.** Each module, the one concern it owns, and which modules it may
  depend on, listed from the bottom up. Name the guard for each limit.
- **Files.** Which modules read and which write files, and what.
- **Ownership table.** What to do, the owner to use, what not to write
  instead; kept in its own document and checked by a test.
- **Logging.** The logging abstraction, the adapter and entry point that bind
  it to a library, the meaning of each level, and where records go.
- **Function length.** The ceiling this project uses (60–100 lines).
- **Formats.** Whether old formats keep working or change in place.
- **Checks.** The commands that must pass before a commit.
- **Known violations.** Code that does not follow the rules yet, one line
  each.

Rules refer only to what the repository itself contains, so a clone has all of
them.

## Guards

- **Guard what can be checked.** A rule a test can enforce (which modules may
  depend on which, which names may appear where, which fields a type may hold,
  how long a function may be) gets that test. Prose alone is for what no test
  can see.
- **Guard first what is costly to get wrong.** Dependencies, side effects and
  private data come before style. A new check that has to understand the code
  uses the language's own parser or linter. Where only text matching is
  available and it keeps needing patches, the rule is left to review and
  listed as such.
- **Guards only get stricter.** Code moves to satisfy a guard; the guard is
  never loosened to let code pass. A guard over existing debt keeps an
  allowlist that may only shrink.
- **Name guards where they exist.** A rule says which test guards it; a rule
  without a guard says nothing, and a missing guard is not permission.
- **Guard side effects and duplicates.** A test lists where direct file
  writes, moves and deletes and process launches may appear; anywhere else
  fails. Identical function bodies and identical record shapes in different
  modules fail unless allowlisted. Shared layers fail on naming a feature.
  Absolute paths and embedded data files in source fail unless allowlisted.
- **Guard the repository's language.** Where a project can, a test fails on
  another script outside the files the language rule allows, with existing
  text as a shrinking list of known violations.
- **Rules and guards stay in step.** A test fails when the rules name a guard
  that does not exist, and when a guard is not named there; the ownership
  table is checked against the code the same way.
- **Rules without a guard are listed.** Each rule no test can see is listed
  with the reason, and is kept by review.
