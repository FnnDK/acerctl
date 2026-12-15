---
name: code-conventions
description: acerctl's code conventions for every language — DRY and SOLID as this repository applies them, self-explanatory names (booleans with is/has/can/should/show, functions named for what they do, the idiomatic short names each language allows), and the rules for Go, shell, Python and the kernel modules. Read it before writing or reviewing code in acerctl and when naming things; for the GUI frontend also read gui-frontend.
---

# acerctl code conventions

These rules hold for new code and for code a change touches. Do not rename or
restructure untouched code just to follow them; leave it for the change that
works there next. The GUI frontend has its own skill on top of this one
(`gui-frontend`: components, pages, CSS); the kernel modules follow the
kernel's style instead (see **Kernel modules**).

## Principles: DRY and SOLID, as applied here

- **One responsibility per unit.** A file, package or function has one reason
  to change. If its description needs "and", it is two.
- **Callers compose; units behave.** Code that uses a unit (a component, a
  package, a helper) wires it up; it does not re-implement the unit's logic
  inline.
- **Repetition becomes an abstraction on the third copy**, or on the second
  when a helper for it already exists. Two similar lines that would need a
  parameter for every difference stay as they are.
- **Open for extension, closed for modification.** A unit takes what varies as
  an argument (a callback, an interface, a spec); it does not grow a branch per
  caller.
- **Small interfaces.** Export what callers need and nothing else; internals
  stay unexported.
- **Depend on the narrow thing.** A function gets the values it needs, not a
  whole state or struct it reads one field of.
- **YAGNI.** No parameter, option or export without a caller.

## Names

Names say what a thing is or does, as briefly as that allows.

- **Booleans** read as a yes/no question: `is…`, `has…`, `can…`,
  `should…`, `show…` (`isOpen`, `hasNumpad`, `canApply`, `shouldRefocus`,
  `showSeconds`; `is_installed` in shell and Python). Same for functions that
  return a boolean (`isSetupPending`, `has_command`).
- **Values and objects** are nouns for what they hold: `fanStates`,
  `chosenNames`, `buildDir`. Plural for collections.
- **Functions** start with the verb of what they do: `applyMode`,
  `loadInstalledApps`, `formatTemperature`, `install_all`. Pure accessors that
  return a value without side effects may be the noun of that value
  (`capabilities()`, `fanIds()`).
- **Event handlers** say what they do, not when they run
  (`closeOnOutsidePress`, not `onPointerDown`); subscriptions are `on…`.
- **No abbreviations** beyond common ones (`id`, `url`, `html`, `rpm`, `ac`,
  `gpu`, `cpu`, `min`, `max`, `avg`, `dir`).
- **No single-letter names**, with these exceptions:
  - `i`, `j`, `k` for loop indexes, in every language;
  - the idiomatic names of each language, listed in its section below (Go's
    receivers, `err`, `ok`…).
- **Units in the name** when a number has one and the type does not say it:
  `windowSeconds`, `TYPEAHEAD_MS`, `timeoutSec`.
- **Constants** in `UPPER_SNAKE_CASE` (TypeScript, shell, Python); otherwise
  the language's own casing (Go: MixedCaps; C: kernel style).

## Go (`daemon/`, `gui/*.go`)

- Packages by responsibility (`internal/hw`, `internal/scenarios`,
  `internal/appsync`…); `cmd/` only wires them and formats output.
- Go casing: MixedCaps; exported names start upper case. Names that are part
  of the D-Bus API (`Calibrating`, `ChargeLimit`, method names) are a contract:
  never rename them for style.
- Idiomatic short names, the only single letters besides loop indexes
  ([Go Code Review Comments](https://go.dev/wiki/CodeReviewComments),
  [Google Go Style Guide](https://google.github.io/styleguide/go/decisions)):
  - **Receivers**: one or two letters abbreviating the type, the same in every
    method of that type: `w *Watcher`, `s *Server`, `c *Client`. Never `this`
    or `self`.
  - `err` for errors, `ok` for the comma-ok result (`v, ok := m[k]` style
    lookups and type assertions), `ctx` for a `context.Context`, `mu` for a
    `sync.Mutex` field.
  - `t *testing.T` and `b *testing.B` in tests.
  - `r` and `w` for an `io.Reader`/`io.Writer` or an `*http.Request`/
    `http.ResponseWriter` parameter.
  Everything else follows the rules above (`isManual`, `pendingSteps`).
- Behaviour that depends on the firmware is tested against the model fixtures
  (`daemon/internal/hw/testdata/models`); CLI output changes update the
  transcripts with `sh tools/models-test.sh --update` in the same change.

## Shell (`tools/`, `packaging/`, `drivers/*/*.sh`)

- POSIX `sh` (`#!/bin/sh`), `set -eu` at the top; no bashisms.
- `UPPER_CASE` for environment variables and settings a caller may override
  (`KDIR`, `FLAVOR`, `DIST`) and for script-wide paths (`ROOT_DIR`,
  `MODELS_DIR`); `lower_case` for everything else. No single letters except
  `i` in a loop.
- Functions start with a verb (`install_all`, `remove_flavor`,
  `build_module`); a function that answers yes/no is `is_…`/`has_…` and
  returns its exit status.
- Quote expansions (`"$file"`) unless word splitting is the point, and say so
  in a comment when it is.

## Python (`tools/*.py`, `drivers/acer-wmi-lab/*.py`)

- PEP 8: `snake_case` for functions and variables, `CapWords` for classes,
  `UPPER_CASE` for constants; the naming rules above on top (`is_ready`,
  `read_report`, no `r`/`m`/`p`).
- Standard library first; a dependency outside it is named in the script's
  docstring with the package that provides it (`python3-websocket`).
- Tools are run with `python3 -I` and say how in their docstring.

## Kernel modules (`drivers/`)

The modules stay as close as possible to in-tree kernel code, so the kernel's
own rules apply and **the naming rules above do not**: the kernel prefers short
local names (`i`, `ret`, `tmp`, `dev`), `lower_snake_case`, and descriptive
names only for globals ([coding style](https://docs.kernel.org/process/coding-style.html)).

- Follow `Documentation/process/coding-style.rst` and the idioms of the
  neighbouring in-tree drivers (`drivers/platform/x86/acer-wmi.c`).
- Run checkpatch on what you change; new code adds no errors or warnings:
  `distrobox-host-exec sh -c 'perl /usr/src/kernels/$(uname -r)/scripts/checkpatch.pl --no-tree -f drivers/<module>/<file>.c'`
  (the host's kernel-devel ships it). The only accepted findings are the two
  warnings an out-of-tree compatibility check raises,
  `#if LINUX_VERSION_CODE >= KERNEL_VERSION(6, 15, 0)` (`LINUX_VERSION_CODE`,
  `CONSTANT_COMPARISON`); they go away when a module is upstreamed. Write
  `KERNEL_VERSION(6, 15, 0)` with spaces: without them checkpatch reports
  errors.
- `acer-wmi-battery` is vendored from upstream: keep upstream's style even
  where checkpatch complains, keep local changes small, and record each one in
  `UPSTREAM.md`.
- Probes only with "Get" methods; "Set" only with a validated, reversible
  format (`CLAUDE.md`).

## Before calling a change done

- `sh tools/ci.sh code` passes (gofmt, vet, Go tests, frontend `tsc` and build,
  app build); `sh tools/ci.sh modules` when a module changed.
- A visible GUI change also follows the checks in `gui-frontend`.
