// Popover: the floating panel of a themed control (the dropdown's list, the
// colour picker's panel). It hangs from <body>, so it floats above dialogs,
// and at most one is open at a time. A press outside, a scroll behind it, a
// window resize or the window losing focus close it.
import './popover.css'

let closeOpenPopover: (() => void) | null = null

export interface Popover {
  isOpen(): boolean
  open(): void
  close(): void
}

interface PopoverOptions {
  anchor: HTMLElement // the button that opens it; gets .open and aria-expanded
  panel: HTMLElement
  place(): void // positions the panel; it is in the page, still invisible
  beforeOpen?(): void
  afterOpen?(): void
  beforeClose?(): void
  afterClose?(): void
}

export function createPopover(options: PopoverOptions): Popover {
  const { anchor, panel } = options
  const isOpen = () => panel.isConnected

  function open() {
    if (isOpen()) return
    closeOpenPopover?.()
    options.beforeOpen?.()
    panel.style.visibility = 'hidden'
    document.body.append(panel)
    options.place()
    panel.style.visibility = ''
    anchor.setAttribute('aria-expanded', 'true')
    anchor.classList.add('open')
    document.addEventListener('pointerdown', closeOnOutsidePress, true)
    document.addEventListener('scroll', closeOnScrollBehind, true)
    window.addEventListener('resize', close)
    window.addEventListener('blur', close)
    closeOpenPopover = close
    options.afterOpen?.()
  }

  function close() {
    if (!isOpen()) return
    options.beforeClose?.()
    panel.remove()
    anchor.setAttribute('aria-expanded', 'false')
    anchor.classList.remove('open')
    document.removeEventListener('pointerdown', closeOnOutsidePress, true)
    document.removeEventListener('scroll', closeOnScrollBehind, true)
    window.removeEventListener('resize', close)
    window.removeEventListener('blur', close)
    if (closeOpenPopover === close) closeOpenPopover = null
    options.afterClose?.()
  }

  // A press outside closes the panel and, as with a native popup menu, its
  // click goes nowhere: it must not dismiss a dialog or press a button behind.
  function closeOnOutsidePress(e: PointerEvent) {
    const target = e.target as Node
    if (panel.contains(target) || anchor.contains(target)) return
    close()
    swallowNextClick()
  }
  function closeOnScrollBehind(e: Event) {
    if (!panel.contains(e.target as Node)) close()
  }

  return { isOpen, open, close }
}

function swallowNextClick() {
  const swallow = (e: Event) => { e.preventDefault(); e.stopPropagation() }
  window.addEventListener('click', swallow, { capture: true, once: true })
  // no click after this press (a drag, say): forget it on the next press
  setTimeout(() => window.addEventListener('pointerdown', () => window.removeEventListener('click', swallow, true), { capture: true, once: true }))
}

/** The window's own area: #app, without the frameless window's shadow margin. */
export function windowBounds(): DOMRect {
  return document.getElementById('app')?.getBoundingClientRect() ?? new DOMRect(0, 0, innerWidth, innerHeight)
}

export const WINDOW_PADDING = 8 // a panel keeps this far from the window's edges

/** The room below and above an anchor, and whether a panel of panelHeight fits better above. */
export function verticalRoom(anchorRect: DOMRect, panelHeight: number, gap: number) {
  const bounds = windowBounds()
  const below = bounds.bottom - WINDOW_PADDING - anchorRect.bottom - gap
  const above = anchorRect.top - gap - bounds.top - WINDOW_PADDING
  return { bounds, below, above, isAbove: panelHeight > below && above > below }
}
