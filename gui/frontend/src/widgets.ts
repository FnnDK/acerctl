// Gauges, dropdowns and the page contract.

import type { Dict, State } from './core'
import { icon } from './icons'

export interface Page {
  el: HTMLElement
  live: boolean // wants Monitor samples while shown
  update(s: State): void
  sample?(s: Dict): void
  shown?(): void
}

// paintRange fills a range input up to its value with the flavor gradient.
export function paintRange(range: HTMLInputElement) {
  const lo = Number(range.min), hi = Number(range.max)
  const p = hi > lo ? ((Number(range.value) - lo) * 100) / (hi - lo) : 0
  range.style.background = `linear-gradient(90deg, var(--g1), var(--g3) ${p}%, var(--surface-3) ${p}%)`
}

const R = 62
const C = 2 * Math.PI * R
const ARC = 0.75 * C

export function gaugeHtml(key: string, label: string): string {
  return `<div class="gauge" data-g="${key}">
    <svg viewBox="0 0 160 150">
      <g transform="rotate(135 80 80)">
        <circle class="track" cx="80" cy="80" r="${R}" fill="none" stroke-width="11" stroke-linecap="round" stroke-dasharray="${ARC} ${C}"/>
        <circle class="bar" cx="80" cy="80" r="${R}" fill="none" stroke="url(#ggrad)" stroke-width="11" stroke-linecap="round" stroke-dasharray="${ARC} ${C}" stroke-dashoffset="${ARC}"/>
      </g>
      <text class="val" x="80" y="86" text-anchor="middle">–</text>
      <text class="unit" x="80" y="108" text-anchor="middle"></text>
    </svg>
    <div class="label">${label}</div>
    <div class="sub num">&nbsp;</div>
  </div>`
}

export function setGauge(root: ParentNode, key: string, frac: number | null, text: string, unit: string, sub = '', hot = false) {
  const g = root.querySelector(`[data-g="${key}"]`)
  if (!g) return
  const bar = g.querySelector('.bar') as SVGCircleElement
  const f = frac == null || !isFinite(frac) ? 0 : Math.max(0, Math.min(1, frac))
  bar.setAttribute('stroke-dashoffset', String(ARC * (1 - f)))
  bar.setAttribute('stroke', hot ? 'var(--danger)' : 'url(#ggrad)')
  g.querySelector('.val')!.textContent = text
  g.querySelector('.unit')!.textContent = unit
  g.querySelector('.sub')!.textContent = sub || ' '
}

// ---------- dropdowns ----------
// WebKitGTK opens a <select> as a GTK popup menu that CSS cannot reach, so the
// open list never matched the theme. dropdowns() hides each native select and
// puts a button and a themed listbox in its place. The select stays the source
// of truth: pages build its options, read and set .value, and get the usual
// input/change events. Keyboard as in the ARIA select-only combobox: arrows,
// Home/End, PageUp/PageDown, Enter/Space, Esc, Tab, Alt+arrows and type-ahead.

const valueProp = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value')!
const indexProp = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'selectedIndex')!
let ddSeq = 0
let closeOpen: (() => void) | null = null // the open list, at most one

// dropdowns replaces every select under root that has no dropdown yet.
export function dropdowns(root: ParentNode) {
  root.querySelectorAll('select').forEach(s => { if (!s.dataset.dd) dropdown(s) })
}

// ddFocused is true while the user is on the dropdown that stands in for sel
// (document.activeElement is the dropdown's button, never the hidden select).
export function ddFocused(sel: HTMLSelectElement): boolean {
  const a = document.activeElement
  return a === sel || (!!a && a === sel.nextElementSibling && a.classList.contains('dd'))
}

const fold = (s: string) => s.normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase().trim()

export function dropdown(sel: HTMLSelectElement): HTMLButtonElement {
  const id = `dd${++ddSeq}`
  const btn = document.createElement('button')
  btn.type = 'button'
  btn.className = 'dd'
  btn.setAttribute('role', 'combobox')
  btn.setAttribute('aria-haspopup', 'listbox')
  btn.setAttribute('aria-expanded', 'false')
  btn.setAttribute('aria-controls', id)
  const name = sel.getAttribute('aria-label') ?? sel.previousElementSibling?.textContent?.trim()
  if (name) btn.setAttribute('aria-label', name)
  btn.innerHTML = `<span class="dd-value"></span>${icon('chevron')}`
  const shown = btn.firstElementChild as HTMLElement
  const list = document.createElement('div')
  list.className = 'dd-list'
  list.id = id
  list.setAttribute('role', 'listbox')

  sel.dataset.dd = id
  sel.tabIndex = -1
  sel.setAttribute('aria-hidden', 'true')
  sel.after(btn)

  let active = -1 // option under the keyboard or the pointer while open
  let typed = '', typedAt = 0

  const opts = () => Array.from(sel.options)
  const enabled = (i: number) => { const o = sel.options[i]; return !!o && !o.disabled && !(o.parentElement as HTMLOptGroupElement | null)?.disabled }
  const isOpen = () => list.isConnected

  // sync shows the select's state on the button and in the open list.
  const sync = () => {
    shown.textContent = sel.selectedOptions[0]?.textContent ?? ''
    btn.disabled = sel.disabled
    if (!isOpen()) return
    if (sel.disabled) { close(); return }
    list.querySelectorAll<HTMLElement>('[data-i]').forEach(o => o.setAttribute('aria-selected', String(Number(o.dataset.i) === sel.selectedIndex)))
  }
  // Pages set .value or .selectedIndex directly: keep the button in step.
  Object.defineProperty(sel, 'value', { configurable: true, get: () => valueProp.get!.call(sel), set: v => { valueProp.set!.call(sel, v); sync() } })
  Object.defineProperty(sel, 'selectedIndex', { configurable: true, get: () => indexProp.get!.call(sel), set: v => { indexProp.set!.call(sel, v); sync() } })
  // ... and new options, labels, disabled flags or selected attributes.
  new MutationObserver(() => { if (isOpen()) render(); sync() })
    .observe(sel, { childList: true, subtree: true, characterData: true, attributes: true })
  // A click on the select's <label> lands on the hidden select: focus the button.
  sel.addEventListener('click', () => btn.focus())
  sel.addEventListener('focus', () => btn.focus())

  function render() {
    list.innerHTML = opts().map((_, i) => `<div class="dd-opt" role="option" id="${id}-${i}" data-i="${i}"
      aria-selected="${i === sel.selectedIndex}"${enabled(i) ? '' : ' aria-disabled="true"'}><span></span>${icon('check')}</div>`).join('')
    list.querySelectorAll<HTMLElement>('[data-i] > span').forEach((s, i) => { s.textContent = sel.options[i].textContent })
    if (active >= sel.options.length) active = -1
    if (active >= 0) setActive(active)
  }

  function setActive(i: number, scroll = true) {
    list.querySelector('.dd-opt.active')?.classList.remove('active')
    active = i
    const o = list.querySelector<HTMLElement>(`[data-i="${i}"]`)
    if (!o) { btn.removeAttribute('aria-activedescendant'); return }
    o.classList.add('active')
    btn.setAttribute('aria-activedescendant', o.id)
    if (!scroll) return
    // by hand: scrollIntoView could also scroll the page behind the list
    if (o.offsetTop < list.scrollTop) list.scrollTop = o.offsetTop - 4
    else if (o.offsetTop + o.offsetHeight > list.scrollTop + list.clientHeight) list.scrollTop = o.offsetTop + o.offsetHeight - list.clientHeight + 4
  }

  // step moves the active option by n enabled options, stopping at the ends.
  function step(n: number) {
    const dir = Math.sign(n)
    let i = active, left = Math.abs(n)
    for (let j = active + dir; j >= 0 && j < sel.options.length && left > 0; j += dir) if (enabled(j)) { i = j; left-- }
    if (i === -1) i = edge(dir > 0 ? 1 : -1)
    if (i >= 0) setActive(i)
  }
  // edge is the first (1) or last (-1) enabled option.
  function edge(from: 1 | -1): number {
    const n = sel.options.length
    for (let k = 0; k < n; k++) { const i = from > 0 ? k : n - 1 - k; if (enabled(i)) return i }
    return -1
  }

  function choose(i: number) {
    if (!enabled(i) || i === sel.selectedIndex) return
    indexProp.set!.call(sel, i)
    sync()
    sel.dispatchEvent(new Event('input', { bubbles: true }))
    sel.dispatchEvent(new Event('change', { bubbles: true }))
  }

  // Type-ahead: letters typed within 700 ms form one prefix; the same letter
  // again cycles through the options that start with it.
  function typeahead(ch: string) {
    const now = Date.now()
    typed = now - typedAt > 700 ? ch : typed + ch
    typedAt = now
    const q = fold(typed)
    if (!q) return
    const cycle = [...q].every(c => c === q[0])
    const needle = cycle ? q[0] : q
    const n = sel.options.length
    const start = cycle || active < 0 ? active + 1 : active
    for (let k = 0; k < n; k++) {
      const i = (start + k + n) % n
      if (enabled(i) && fold(sel.options[i].textContent ?? '').startsWith(needle)) { setActive(i); return }
    }
  }

  // place puts the list under the button, or above it when the window has
  // more room there, kept inside the window (#app, without the shadow margin).
  function place() {
    const r = btn.getBoundingClientRect()
    const win = document.getElementById('app')?.getBoundingClientRect() ?? new DOMRect(0, 0, innerWidth, innerHeight)
    const gap = 4, pad = 8
    list.style.minWidth = `${r.width}px`
    list.style.maxWidth = `${win.width - 2 * pad}px`
    list.style.maxHeight = 'none'
    const want = Math.min(list.offsetHeight, 320)
    const below = win.bottom - pad - r.bottom - gap, above = r.top - gap - win.top - pad
    const up = want > below && above > below
    list.style.maxHeight = `${Math.max(Math.min(want, up ? above : below), 40)}px`
    list.style.top = up ? 'auto' : `${r.bottom + gap}px`
    list.style.bottom = up ? `${innerHeight - r.top + gap}px` : 'auto'
    list.style.left = `${Math.max(win.left + pad, Math.min(r.left, win.right - pad - list.offsetWidth))}px`
    list.classList.toggle('up', up)
  }

  function open(at?: number) {
    if (isOpen() || sel.disabled) return
    closeOpen?.()
    render()
    list.style.visibility = 'hidden'
    document.body.append(list)
    place()
    list.style.visibility = ''
    setActive(at ?? (enabled(sel.selectedIndex) ? sel.selectedIndex : edge(1)))
    btn.setAttribute('aria-expanded', 'true')
    btn.classList.add('open')
    document.addEventListener('pointerdown', onOutside, true)
    document.addEventListener('scroll', onScroll, true)
    window.addEventListener('resize', onWindow)
    window.addEventListener('blur', onWindow)
    closeOpen = close
  }

  function close() {
    if (!isOpen()) return
    list.remove()
    btn.setAttribute('aria-expanded', 'false')
    btn.removeAttribute('aria-activedescendant')
    btn.classList.remove('open')
    document.removeEventListener('pointerdown', onOutside, true)
    document.removeEventListener('scroll', onScroll, true)
    window.removeEventListener('resize', onWindow)
    window.removeEventListener('blur', onWindow)
    if (closeOpen === close) closeOpen = null
    typed = ''
  }

  // A press outside closes the list and, as with a native popup menu, its click
  // goes nowhere: it must not dismiss a dialog or press a button behind.
  function onOutside(e: PointerEvent) {
    const t = e.target as Node
    if (list.contains(t) || btn.contains(t)) return
    close()
    const swallow = (ev: Event) => { ev.preventDefault(); ev.stopPropagation() }
    window.addEventListener('click', swallow, { capture: true, once: true })
    // no click after this press (a drag, say): forget it on the next press
    setTimeout(() => window.addEventListener('pointerdown', () => window.removeEventListener('click', swallow, true), { capture: true, once: true }))
  }
  function onScroll(e: Event) { if (!list.contains(e.target as Node)) close() }
  function onWindow() { close() }

  btn.addEventListener('click', () => { if (isOpen()) close(); else open() })
  btn.addEventListener('keydown', e => {
    const k = e.key
    if (e.ctrlKey || e.metaKey) return
    let done = true
    if (!isOpen()) {
      if (k === 'ArrowDown' || k === 'ArrowUp' || k === 'Enter' || k === ' ' || k === 'F4') open()
      else if (k === 'Home') open(edge(1))
      else if (k === 'End') open(edge(-1))
      else if (k.length === 1 && !e.altKey) { open(); typeahead(k) }
      else done = false
    } else if (e.altKey && (k === 'ArrowUp' || k === 'ArrowDown')) {
      if (k === 'ArrowUp') choose(active)
      close()
    } else if (k === 'ArrowDown') step(1)
    else if (k === 'ArrowUp') step(-1)
    else if (k === 'Home') setActive(edge(1))
    else if (k === 'End') setActive(edge(-1))
    else if (k === 'PageDown' || k === 'PageUp') {
      const h = list.querySelector<HTMLElement>('.dd-opt')?.offsetHeight || 32
      step((k === 'PageDown' ? 1 : -1) * Math.max(1, Math.floor(list.clientHeight / h) - 1))
    } else if (k === 'Enter' || (k === ' ' && !(typed && Date.now() - typedAt < 700))) { choose(active); close() }
    else if (k === 'Escape') { close(); e.stopPropagation() }
    else if (k === 'Tab') { choose(active); close(); done = false } // focus moves on as usual
    else if (k.length === 1 && !e.altKey) typeahead(k)
    else done = false
    if (done) e.preventDefault()
  })

  list.addEventListener('mousedown', e => e.preventDefault()) // keep the focus on the button
  list.addEventListener('pointermove', e => {
    const o = (e.target as HTMLElement).closest<HTMLElement>('[data-i]')
    if (o && Number(o.dataset.i) !== active && enabled(Number(o.dataset.i))) setActive(Number(o.dataset.i), false)
  })
  list.addEventListener('click', e => {
    const o = (e.target as HTMLElement).closest<HTMLElement>('[data-i]')
    if (!o || !enabled(Number(o.dataset.i))) return
    choose(Number(o.dataset.i))
    close()
    btn.focus()
  })

  sync()
  return btn
}
