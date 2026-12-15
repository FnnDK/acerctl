---
name: gui-frontend
description: acerctl GUI frontend conventions (gui/frontend/src, framework-less TypeScript under Wails) — when something becomes a component, the component and folder shapes, index.ts, CSS cascade layers, how pages use components, frontend naming details, and the before/after screenshot check. Read it with code-conventions before writing or reviewing GUI code or styles.
---

# acerctl GUI frontend

On top of `code-conventions` (principles, names), which still applies here.
Framework-less TypeScript: pages build HTML strings, then wire the elements.

```
core.ts          daemon bridge (state, samples, calls), formatting, DOM helpers, toasts
components/      one component per file, its CSS beside it
pages/           one page per file; page.ts is the contract main.ts drives
main.ts          sidebar, page switching, sampling rate, connection overlay
style.css        the layer order; palette, shell, building blocks (base) and page styles (pages)
```

## Responsibilities

- **Pages compose; components behave.** A page builds markup from components
  and wires them to daemon calls. It never re-implements a component's logic
  (selection marking, drag state, open/close, placement) inline.
- A component takes what varies as an argument instead of knowing about pages:
  `ChartLine` takes `liveNote` rather than knowing that a GPU sleeps.
- A component gets an element, a value or a callback, not the whole `state`;
  only pages and `main.ts` read `state`.
- A component exports its markup function, its binding function and that
  function's handle; internals stay unexported.

## When something becomes a component

Make it a component when it has **behaviour or a structure of its own that is
used in more than one place** (or is big enough to hide from its page):
`Dropdown`, `ColorPicker`, `Dialog`, `SegmentedControl`, `Slider`, `Switch`,
`ProgressBar`, `ChartGauge`, `ChartLine`, `Keyboard`, `AppPicker`. A look
that is only CSS (cards, badges, chips, buttons, notes, stat tiles) stays a
class in `style.css`. Domain helpers that are not UI (`lightDevice.ts`) live
beside `core.ts`, not in `components/`.

## Complex components get a folder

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

## Component shape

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
- Data attributes are the page's hooks (`data-speed`, `data-win`); classes are
  for styling. Do not select by class from a page.

## CSS

- **Cascade layers.** The order `@layer base, components, pages;` is declared
  once, at the top of `style.css`: `base` (palette, resets, shell, building
  blocks) < `components` (each component's CSS, wrapped in
  `@layer components { … }`) < `pages` (page styles, and rules that place a
  component in a context, such as `.setting > .dropdown`). A later layer wins
  whatever the specificity or the load order, so never raise a selector's
  specificity or reorder imports to win a conflict: put the rule in the right
  layer.
- Every rule goes in a layer (unlayered CSS beats them all); third-party CSS
  (uPlot) is the one unlayered exception and is overridden only with
  `!important`.
- Inside the `components` layer, a component imports its CSS last, after the
  components it uses, so it can refine them.
- **Class names** follow the component (`.dropdown`, `.dropdown-list`,
  `.color-picker-panel`); parts inside one are short and scoped under it
  (`.chart-gauge .value`).

## Pages

- A page file exports one factory returning `Page` (`pages/page.ts`).
- Use `find`, `setText`, `setHtml` and `setHidden` from `core.ts` instead of
  `querySelector(...)!.classList.toggle('hidden', …)` chains.
- Daemon calls go through `runAction`, which toasts errors; a switch flipped
  by the user uses `bindSwitch`, which flips back when the call fails.
- Texts come from `i18n.ts` (`t('key')`); the repository is English, the
  Portuguese lives only there.

## Names specific to the frontend

On top of the general rules: `e` for the event in a one-line callback, and
`t()` for translations (the i18n convention), are allowed single letters.

## Checking a change

- `sh tools/ci.sh code` passes (it type-checks and builds the frontend).
- A visible change is checked on screen: `wails dev` against the simulated
  daemon (`gui/README.md`), in the flavors it touches.
- A refactor that should change nothing visible is compared with screenshots
  before and after (`tools/gui-screenshots.py` for the pages). Small spacing
  shifts that follow naturally from cleaner markup are fine: do not add code
  (placeholders, invisible characters, magic margins) only to keep the old
  spacing.
- README screenshots are retaken in the last PR into `dev` before the
  `dev` → `main` PR, not in every UI change.
