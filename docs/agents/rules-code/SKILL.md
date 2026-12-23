---
name: rules-code
description: Mandatory rules for writing code. Read before any change to code, scripts or tests, small fixes included.
---

# Writing code

The same failures keep coming back: a rule decided again by each caller, two
independent facts carried by one flag, derived data written into authored
data, and a new kind of thing that one consumer forgets. These rules prevent
them. A change that cannot keep a rule stops and says so rather than adding a
special case; a mechanism that cannot do what was asked is reported with the
real options, not shipped as the nearest thing.

## Before writing

- **Settle the model first — mandatory.** Before non-trivial code, say which
  facts are authored and which another system owns, what kind of output is
  being made (live view, curated list, one-time migration, standing
  configuration), how each output stays current when its facts change, and
  which extension point it uses at what cost on upgrade. Present that and
  implement after agreement. The smallest diff never outranks the right model.
- **A rejected result means a broken rule.** Find which rule the design broke
  and fix the model; do not swap in the next workaround for the visible
  symptom.
- **Look before writing — mandatory.** Before writing a helper or a loop,
  search the language's standard library first, then this repository, then the
  dependencies already in use, and use what exists. A hand-written version of
  something one of them already has is not written, even once. This covers
  sorting, searching, membership, keys and values of a map, copying and
  comparing collections, splitting and trimming strings, choosing the first
  non-empty value and copying a directory tree. A helper two modules need
  lives once, in the lowest module that owns its concern. To change how
  another program behaves, use its documented interfaces and extension points,
  verified on the version in use. A new dependency is the user's decision,
  presented with its maintenance state and what breaks without it.
- **Consult the ownership table.** The project keeps a table, named in its
  part of `AGENTS.md`, of what to do, the owner to use, and what not to write
  instead. Look there before writing a helper, a loop or a type. When a second
  caller needs something with no row, add the row and its owner in the same
  change, before the code.
- **Known violations are listed, not copied.** Code that predates a rule is
  listed under the known violations in `AGENTS.md`. Do not copy or extend it,
  nor any unlisted code found to break a rule: report that instead. Remove
  each line in the change that fixes it.
- **A pattern waits for its second use.** The patterns named below are
  introduced only once a second kind or a second caller exists; with one, a
  plain function is enough. Code that does not follow one yet is a known
  violation.

## Facts

- **One source of truth.** What the user writes is the truth. Everything
  computable from it is computed, never written a second time. State that
  another system owns (what a running program discovers or creates) is read
  from that system when used, never copied in as a snapshot.
- **One owner per fact.** A fact about the model is computed by one function
  or method in the module that owns it. Callers never rebuild it from a local
  copy, closure or loop. If two modules need it, it moves down to its owner; a
  caller that needs a variant gives the owner a parameter.
- **A derived model answers through methods** (*read model*), enumerating
  everything for display included. A caller with a new question adds a method;
  it does not scan the model's collections itself. This holds across
  repositories: a caller of another project's model adds the method there.
- **Validation reports; it does not re-derive.** Checking reads resolved and
  derived results and reports problems; it does not parse or compute a second
  time. One function owns "what is wrong with this input", and every command
  that refuses bad input calls it.
- **Data stays out of code.** Data — paths, addresses, names, lists, tables,
  defaults, thresholds, templates — lives in configuration read at run time,
  found through a configured root: a setting, an environment variable, a
  command-line option, or a path derived from the program's own location. Code
  never hard-codes a data path and never embeds data in its source or build
  artifact. The only exception is when the developer asks for it; the embedded
  value then lives in one named place that says why.

## Modules

- **One reason to change per module.** A module serves one concern, whatever
  the length of its functions. When unrelated changes keep landing in the same
  file, it is split by concern.
- **Dependencies point down.** Modules form layers, and an import goes only to
  a lower one. Two modules never import each other, directly or through
  others; what both need moves into a module below them. An entry point may
  import what it starts. Any other exception is named with its reason.
- **Side effects have one owner each.** Writing, creating, moving and deleting
  files, writing secrets and records, starting processes and serving pages go
  through the one function that owns each effect's safety (atomic replacement,
  durability, refusing an existing name, permissions, request checks). Nothing
  else performs the effect directly.
- **State belongs to a value.** The state of a session, a page or a request
  lives in the value its constructor or handler builds, never in module-level
  variables.
- **Functions stay short.** A function stays within the length the project
  sets in `AGENTS.md`, unless it is one flat table. Longer work is split into
  named steps that each do one thing. The ceiling is a signal, not the goal: a
  split follows the steps of the work, and short functions do not excuse a
  module that does too much.
- **Deliberate duplication is written down.** Code that looks alike but
  changes for different reasons stays apart. The project names each such pair
  with the reason, so nobody merges it later.

## Kinds and types

- **Kinds go behind an abstraction** (*strategy with a registry*). When
  several kinds share a behaviour, the owning module defines one abstraction
  (interface, trait, protocol or abstract type), one file per implementation,
  and one registry that is the only list of them. Generic code iterates the
  registry; it never switches on the kind or reads each kind's own fields.
  Adding a kind is one implementation plus one registry entry, so a forgotten
  case fails to build or fails a test.
- **Shared layers know no kind** (*contribution registry*). A module every
  feature passes through — configuration, the shell, the command line, the
  declarations they read — holds the mechanism, never one feature's settings,
  commands or names. Each feature declares what it adds as a typed part, and
  the mechanism iterates the parts without knowing their types. Adding a
  feature touches no shared module.
- **One property per flag.** A declaration that would answer two independent
  questions is split before the second meaning is added.
- **One shape per concept.** Wherever a concept is exposed (an API, a template
  context, a report), it has one type. A new accessor for it returns that
  type; a new type with the fields of an existing one reuses it.
- **One kind of thing per collection.** A collection never mixes kinds that
  callers must tell apart by field values; each kind gets its own type and
  collection.
- **Several ways of writing one fact become one record** (*adapter*), through
  one constructor, and nothing downstream sees which form it was.
- **Value objects have one constructor.** Small values compare by value. A
  value with invariants is never assembled field by field at call sites.

## Programs that load what a user wrote

These apply when the program reads declarations, such as configuration or an
inventory, and derives results from them.

- **Authored data stays authored.** The types that hold what the user wrote
  hold only that, plus parse bookkeeping. Nothing writes into them after
  loading. Derived facts live in the derived model and are read through it.
- **Stages are immutable** (*pipeline*). Load what the user wrote, resolve
  references once, derive facts, assemble outputs, write. Each stage reads the
  previous stage's result and returns a new value; none edits what an earlier
  stage returned. A stage that needs a modified copy asks the owner of the
  type for one deep copy, never copies parts by hand.
- **Every reference is declared once.** A field that names another object is a
  reference kind. Resolving, validating and renaming it go through that one
  declaration, which also knows where the reference sits in the source files.
  A new reference kind ships with a rename test.

## Programs that configure or deploy others

- **Control plane and data plane are separate.** The control plane decides
  what should exist and how it is configured: declarations, rendering,
  deployment, reconciliation. The data plane does the work: requests, records,
  messages. They are separate modules with one declared interface. The data
  plane reads the configuration the control plane produced, never the control
  plane's internals, and never changes that configuration. The control plane
  is never on the per-request path.

## Tests and finishing

- **Test changed behaviour.** Add focused tests with invented data for it;
  update examples and their tests when formats change.
- **Lock behaviour before moving code.** Write characterization tests or
  snapshots against the current code, in a change of their own, and keep them
  unchanged through the refactor.
- **Snapshots change only on purpose.** An update is explicit, and its change
  says why each changed file changed. A snapshot nothing produces any more is
  an error. Snapshots contain invented data only.
- **Run the project's test, lint and format checks before every commit.**
