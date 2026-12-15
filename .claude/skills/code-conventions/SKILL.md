---
name: code-conventions
description: acerctl's code conventions — DRY and SOLID as this repository applies them, self-explanatory names (booleans with is/has/can/should/show, functions named for what they do), and how the GUI frontend is split into components. Read it before writing or reviewing code in acerctl, before deciding whether something becomes a component or a helper, and when naming things.
---

# acerctl code conventions

These rules hold for new code and for code a change touches. Do not rename or
restructure untouched code just to follow them; leave it for the change that
works there next.

## Principles: DRY and SOLID, as applied here

- **One responsibility per module.** A file has one reason to change: a
  component changes when its behaviour or look changes, a page when what it
  shows changes, `core.ts` when the daemon bridge or a shared helper changes.
  If a description of a file needs "and", it is two files.
- **Pages compose; components behave.** A page builds markup from components
  and wires them to daemon calls. It never re-implements a component's logic
  (selection marking, drag state, open/close, placement) inline.
- **Repetition becomes an abstraction on the third copy**, or on the second
  when a component or helper for it already exists. Two similar lines that
  would need a parameter for every difference stay as they are.
- **Open for extension, closed for modification.** A component takes what
  varies as an argument (a callback, a spec, a class name); it does not grow a
  branch per page. Example: `ChartLine` takes `liveNote` instead of knowing
  that a GPU sleeps.
- **Small interfaces.** Export what callers need and nothing else: the markup
  function, the binding function and its handle. Internals stay unexported.
- **Depend on the narrow thing.** A component gets an element, a value or a
  callback, not the whole `state`; only pages and `main.ts` read `state`.
- **YAGNI.** No parameter, option or export without a caller.

## Names

Names say what a thing is or does, as briefly as that allows.

- **Booleans** read as a yes/no question: `is…`, `has…`, `can…`,
  `should…`, `show…` (`isOpen`, `hasNumpad`, `canApply`, `shouldRefocus`,
  `showSeconds`). Same for functions that return a boolean
  (`isDropdownFocused`, `isSetupPending`).
- **Values and objects** are nouns for what they hold: `backdrop`,
  `lightState`, `fanStates`, `chosenNames`. Plural for collections.
- **Functions** start with the verb of what they do: `renderChips`,
  `setProgress`, `bindSlider`, `loadInstalledApps`, `formatTemperature`,
  `showPage`. Pure accessors that return a value without side effects may be
  the noun of that value (`capabilities()`, `profiles()`, `fanIds()`).
- **Event handlers** say what they do, not when they run:
  `closeOnOutsidePress`, not `onPointerDown`. Subscriptions are `on…`
  (`onStateChange`, `onSample`).
- **No abbreviations** beyond common ones (`id`, `url`, `html`, `rpm`, `ac`,
  `gpu`, `cpu`, `min`, `max`, `avg`). No single letters, except `i` for a loop
  index, `e` for an event in a one-line callback, `err` in Go, and `t()` for
  translations (the i18n convention).
- **Units in the name** when a number has one and the type does not say it:
  `windowSeconds`, `TYPEAHEAD_MS`.
- **Constants** in `UPPER_SNAKE_CASE`; everything else in camelCase (TS) or
  the language's own style (Go: MixedCaps, C: kernel style).
- **CSS classes** are named after their component (`.dropdown`,
  `.dropdown-list`, `.color-picker-panel`); parts inside one are short and
  scoped under it (`.chart-gauge .value`).

## GUI frontend (`gui/frontend/src/`)

Framework-less TypeScript: pages build HTML strings, then wire the elements.

```
core.ts          daemon bridge (state, samples, calls), formatting, DOM helpers, toasts
components/      one component per file, its CSS beside it
pages/           one page per file; page.ts is the contract main.ts drives
main.ts          sidebar, page switching, sampling rate, connection overlay
style.css        the layer order; palette, shell, building blocks (base) and page styles (pages)
```

### When something becomes a component

Make it a component when it has **behaviour or a structure of its own that is
used in more than one place** (or is big enough to hide from its page):
`Dropdown`, `ColorPicker`, `Dialog`, `SegmentedControl`, `Slider`, `Switch`,
`ProgressBar`, `ChartGauge`, `ChartLine`, `Keyboard`, `AppPicker`. A look
that is only CSS (cards, badges, chips, buttons, notes, stat tiles) stays a
class in `style.css`. Domain helpers that are not UI (`lightDevice.ts`) live
beside `core.ts`, not in `components/`.

### Complex components get a folder

A component whose parts have responsibilities of their own lives in a folder
with its name: its own file, its subcomponents and shared helpers, each with
its CSS, and an `index.ts` that exports only what pages use. `AppPicker/`
is one: `apps.ts` (the app data, icons, the "applied by" label), `AppsField`
(the chips field) and `AppPicker` (the dialog). Do it only when there is that
need: a long component whose parts make no sense apart (`Dropdown`,
`ColorPicker`, `ChartLine`) stays one file.

The folder's `index.ts` is its public entry and only re-exports. Files inside
the folder import each other by path, never through `index.ts` (that is how
import cycles start), and nothing else does either: pages import from the
folder (`../components/AppPicker`), not from its inner files. There is no
`index.ts` for `components/` as a whole.

### Component shape

```ts
// Name: one paragraph on what it is and what it keeps in sync.
import './Name.css'

/** The markup; attr marks the element for the page. */
export function Name(attr: string, …): string            // PascalCase, returns HTML

export interface NameHandle { … }                        // what the page may do later
export function bindName(element, …callbacks): NameHandle // wires behaviour
```

- The markup function is named after the component and returns a string, so
  pages keep composing templates. Behaviour comes from `bind…`/`mount…`/
  `create…` (`create…` when the component builds its own element, as
  `createChartLine`).
- A component that stands in for a native input (`Dropdown`, `ColorPicker`)
  keeps the input as the source of truth (`nativeInput.ts`) and shares the
  floating panel logic (`popover.ts`): never a second copy of open/close,
  outside-press or placement code.
- Each component's CSS is wrapped in `@layer components { … }`. The order
  `@layer base, components, pages;` is declared once, at the top of
  `style.css`: `base` (palette, resets, shell, building blocks) < `components`
  < `pages` (page styles, and rules that place a component in a context, such
  as `.setting > .dropdown`). A later layer wins whatever the specificity or
  the load order, so never raise a selector's specificity or reorder imports
  to win a conflict: put the rule in the right layer. Every rule goes in a
  layer (unlayered CSS beats them all); third-party CSS (uPlot) is the one
  unlayered exception and is overridden only with `!important`. Inside the
  `components` layer, a component imports its CSS last, after the components
  it uses, so it can refine them.
- Data attributes are the page's hooks (`data-speed`, `data-win`); classes are
  for styling. Do not select by class from a page.

### Pages

- A page file exports one factory returning `Page` (`pages/page.ts`).
- Use `find`, `setText`, `setHtml` and `setHidden` from `core.ts` instead of
  `querySelector(...)!.classList.toggle('hidden', …)` chains.
- Daemon calls go through `runAction`, which toasts errors; a switch flipped
  by the user uses `bindSwitch`, which flips back when the call fails.
- Texts come from `i18n.ts` (`t('key')`); the repository is English, the
  Portuguese lives only there.

## Go (`daemon/`, `gui/*.go`)

- Packages by responsibility (`internal/hw`, `internal/scenarios`,
  `internal/appsync`…); `cmd/` only wires them.
- Go naming: MixedCaps, short receiver names, `err`, `ok`; the boolean and
  verb rules above still hold for everything else (`isManual`, `applyMode`).
- Behaviour that depends on the firmware is tested against the model fixtures
  (`daemon/internal/hw/testdata/models`); CLI output changes update the
  transcripts with `sh tools/models-test.sh --update` in the same change.

## C (`drivers/`)

Kernel style (`scripts/checkpatch.pl`): it wins over the rules above where they
differ. Keep functions small and named for what they do; probes only with
"Get" methods.

## Before calling a change done

- `sh tools/ci.sh code` passes (gofmt, vet, Go tests, frontend `tsc` and build,
  app build).
- A visible GUI change is checked on screen (`wails dev` against the
  simulated daemon); a refactor that should change nothing visible is compared
  with screenshots before and after. Small spacing shifts that follow
  naturally from cleaner markup are fine: do not add code (placeholders,
  invisible characters, magic margins) only to keep the old spacing.
