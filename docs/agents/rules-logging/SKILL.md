---
name: rules-logging
description: Mandatory rules for logs and diagnostics. Read before adding or changing log output, progress or debug messages, warnings, or how errors are reported, swallowed or retried.
---

# Logging

Code depends on a logging abstraction, never on a logging library. Replacing
the library changes one adapter and the place that wires it, and no call site.

- **One abstraction.** Where the language supports interfaces, traits,
  protocols or abstract types, the project uses one logging interface
  everywhere: the language's standard logging facade when its backend can be
  replaced, otherwise a small one the project declares. This holds from the
  first caller, as an exception to introducing a pattern only with a second
  kind or caller.
- **Bound at the composition root.** Only the program's entry point chooses
  the library and connects it through one adapter, with level, format and
  destination read from configuration. No other module imports the library,
  names its types or configures it. The logger is passed in as a dependency,
  not read from a global.
- **One logging module where there is no abstraction.** In a language without
  such types, shell scripts included, one module owns a function per level,
  and every diagnostic goes through it. Only that module knows how and where a
  record is written.
- **No ad-hoc diagnostics.** `print`, `echo`, `console.log`, direct writes to
  standard error and local helpers such as `errmsg` are not used for
  diagnostics. A program's result, its prompts and the final error a command
  reports are its user interface, not logs: they go through the one owner of
  that output, and logs never mix into standard output.
- **Libraries return errors.** A reusable library reports failure to its
  caller and chooses no logging backend. If it must log, it accepts the
  abstraction from its caller and is silent by default.
- **Handle an error once.** An error is returned with context or logged where
  it is handled, not both. An error deliberately ignored is logged there with
  the reason it is safe to continue; none is discarded silently.
- **Structured and levelled.** A record has a level, a constant message and
  named fields; values are not formatted into the message. The project uses
  one set of levels, each with one meaning, and one name per field.
- **No secrets.** Credentials, tokens, decrypted content, personal data and
  request bodies are never logged at any level.
- **Guarded.** A test or lint rule fails on an import of the logging library
  outside its adapter and the entry point, and on a direct diagnostic write
  outside the logging module and the owners of user-facing output.
