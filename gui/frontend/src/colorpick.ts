// ---------- colour pickers ----------
// WebKitGTK opens an <input type="color"> as GTK's colour dialog: a separate
// window in the desktop's GTK theme (Adwaita on GNOME, Breeze-GTK on KDE) that
// CSS cannot reach, so it never matched the app. colorPickers() hides each
// colour input and puts a swatch button and a themed popover in its place.
// The input stays the source of truth: pages set and read .value and get the
// usual events, input while a colour is being dragged and change once one is
// picked (on release, a preset, Enter in the hex field, or a key press).
import { t } from './i18n'

// LED colours: full saturation and value, and white.
const PRESETS = ['#ff0000', '#ff6a00', '#ffd000', '#00ff40', '#00e5ff', '#0050ff', '#8000ff', '#ff00c8', '#ffffff']

type HSV = [number, number, number] // hue 0-360, saturation and value 0-1

let closeOpen: (() => void) | null = null // the open popover, at most one
const editing = new WeakSet<HTMLInputElement>()
const valueProp = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!
const clamp = (v: number) => Math.min(1, Math.max(0, v))

function toHSV(hex: string): HSV {
  const n = parseInt(hex.slice(1), 16), r = (n >> 16 & 255) / 255, g = (n >> 8 & 255) / 255, b = (n & 255) / 255
  const max = Math.max(r, g, b), d = max - Math.min(r, g, b)
  let h = 0
  if (d) h = max === r ? (g - b) / d % 6 : max === g ? (b - r) / d + 2 : (r - g) / d + 4
  return [(h * 60 + 360) % 360, max ? d / max : 0, max]
}

function toHex([h, s, v]: HSV): string {
  const f = (n: number) => { const k = (n + h / 60) % 6; return Math.round(255 * (v - v * s * Math.max(0, Math.min(k, 4 - k, 1)))) }
  return '#' + [f(5), f(3), f(1)].map(x => x.toString(16).padStart(2, '0')).join('')
}

// colorEditing is true while the popover of inp is open: pages refreshing
// their state should leave its value alone meanwhile.
export function colorEditing(inp: HTMLInputElement): boolean {
  return editing.has(inp)
}

// colorPickers replaces every colour input under root that has no picker yet.
export function colorPickers(root: ParentNode) {
  root.querySelectorAll<HTMLInputElement>('input[type=color]:not([data-cp])').forEach(colorPicker)
}

function colorPicker(inp: HTMLInputElement) {
  inp.dataset.cp = ''
  const btn = document.createElement('button')
  btn.type = 'button'
  btn.className = 'cp'
  btn.setAttribute('aria-haspopup', 'dialog')
  btn.setAttribute('aria-expanded', 'false')
  btn.setAttribute('aria-label', inp.closest('label')?.textContent?.trim() || t('light.color'))
  btn.innerHTML = '<span></span>'
  inp.after(btn)
  const swatch = btn.firstElementChild as HTMLElement

  const pop = document.createElement('div')
  pop.className = 'cp-pop'
  pop.setAttribute('role', 'dialog')
  pop.setAttribute('aria-label', t('light.color'))
  pop.innerHTML = `<div class="cp-sv" tabindex="0" role="slider" aria-label="${t('cp.sv')}"><i></i></div>
    <div class="cp-hue" tabindex="0" role="slider" aria-label="${t('cp.hue')}" aria-valuemin="0" aria-valuemax="360"><i></i></div>
    <div class="cp-row"><span class="cp-now"></span><input class="cp-hex" maxlength="7" spellcheck="false" autocomplete="off" aria-label="${t('cp.hex')}"></div>
    <div class="cp-presets">${PRESETS.map(c => `<button type="button" data-c="${c}" style="--c: ${c}" aria-label="${c}"></button>`).join('')}</div>`
  const sv = pop.querySelector('.cp-sv') as HTMLElement
  const hue = pop.querySelector('.cp-hue') as HTMLElement
  const hex = pop.querySelector('.cp-hex') as HTMLInputElement
  const now = pop.querySelector('.cp-now') as HTMLElement

  let hsv: HSV = [0, 0, 1]
  let committed = '' // the value of the last change event
  const isOpen = () => pop.isConnected
  const get = () => valueProp.get!.call(inp) as string

  // Pages set .value directly: keep the swatch in step.
  const sync = () => { swatch.style.background = get() }
  Object.defineProperty(inp, 'value', { configurable: true, get, set: v => { valueProp.set!.call(inp, v); sync() } })
  sync()
  // A click on the input's <label> lands on the hidden input: open the
  // popover instead of GTK's dialog.
  inp.addEventListener('click', e => { e.preventDefault(); open() })
  btn.addEventListener('click', () => isOpen() ? close() : open())

  // from keeps the hue (and saturation) of greys and black, which have none.
  function from(c: string): HSV {
    const n = toHSV(c)
    if (n[2] === 0) return [hsv[0], hsv[1], 0]
    if (n[1] === 0) n[0] = hsv[0]
    return n
  }

  function render() {
    const [h, s, v] = hsv, c = toHex(hsv)
    sv.style.setProperty('--h', h.toFixed(1))
    ;(sv.firstElementChild as HTMLElement).style.cssText = `left: ${s * 100}%; top: ${(1 - v) * 100}%; background: ${c}`
    ;(hue.firstElementChild as HTMLElement).style.cssText = `left: ${h / 3.6}%; background: hsl(${h} 100% 50%)`
    sv.setAttribute('aria-valuetext', `${Math.round(s * 100)} %, ${Math.round(v * 100)} %`)
    hue.setAttribute('aria-valuenow', String(Math.round(h)))
    now.style.background = c
    if (document.activeElement !== hex) hex.value = c
    pop.querySelectorAll<HTMLElement>('[data-c]').forEach(b => b.setAttribute('aria-pressed', String(b.dataset.c === c)))
  }

  // set shows a colour and gives it to the input (input event); commit then
  // reports it to the page (change event).
  function set(next: HSV, then = false) {
    hsv = next
    render()
    const c = toHex(next)
    if (get() !== c) {
      inp.value = c
      inp.dispatchEvent(new Event('input', { bubbles: true }))
    }
    if (then) commit()
  }
  function commit() {
    if (get() === committed) return
    committed = get()
    inp.dispatchEvent(new Event('change', { bubbles: true }))
  }

  // drag follows the pointer over an area, as x and y in 0-1, until release.
  function drag(area: HTMLElement, at: (x: number, y: number) => HSV) {
    area.addEventListener('pointerdown', e => {
      if (e.button !== 0) return
      e.preventDefault()
      area.focus()
      area.setPointerCapture(e.pointerId)
      const move = (ev: PointerEvent) => {
        const r = area.getBoundingClientRect()
        set(at(clamp((ev.clientX - r.left) / r.width), clamp((ev.clientY - r.top) / r.height)))
      }
      const up = () => {
        area.removeEventListener('pointermove', move)
        area.removeEventListener('pointerup', up)
        area.removeEventListener('pointercancel', up)
        commit()
      }
      move(e)
      area.addEventListener('pointermove', move)
      area.addEventListener('pointerup', up)
      area.addEventListener('pointercancel', up)
    })
  }
  drag(sv, (x, y) => [hsv[0], x, 1 - y])
  drag(hue, x => [Math.min(x * 360, 359.9), hsv[1], hsv[2]])

  // Keyboard: arrows move by 1 (with Shift by 10) percent or degrees.
  sv.addEventListener('keydown', e => {
    const d = e.shiftKey ? 0.1 : 0.01
    const step = ({ ArrowLeft: [-d, 0], ArrowRight: [d, 0], ArrowUp: [0, d], ArrowDown: [0, -d] } as Record<string, number[]>)[e.key]
    if (!step) return
    e.preventDefault()
    set([hsv[0], clamp(hsv[1] + step[0]), clamp(hsv[2] + step[1])], true)
  })
  hue.addEventListener('keydown', e => {
    const d = e.shiftKey ? 10 : 1
    const to = ({ ArrowLeft: hsv[0] - d, ArrowDown: hsv[0] - d, ArrowRight: hsv[0] + d, ArrowUp: hsv[0] + d, Home: 0, End: 359.9 } as Record<string, number>)[e.key]
    if (to === undefined) return
    e.preventDefault()
    set([Math.min(359.9, Math.max(0, to)), hsv[1], hsv[2]], true)
  })
  hex.addEventListener('input', () => {
    const v = hex.value.trim().replace(/^#?/, '#').toLowerCase()
    if (/^#[0-9a-f]{6}$/.test(v)) set(from(v))
  })
  hex.addEventListener('keydown', e => { if (e.key === 'Enter') { e.preventDefault(); commit(); hex.select() } })
  hex.addEventListener('blur', () => { commit(); render() })
  pop.querySelector('.cp-presets')!.addEventListener('click', e => {
    const b = (e.target as HTMLElement).closest<HTMLElement>('[data-c]')
    if (b) set(from(b.dataset.c!), true)
  })

  // place puts the popover under the swatch, right-aligned with it, or above
  // it when the window has more room there, kept inside the window (#app,
  // without the shadow margin).
  function place() {
    const r = btn.getBoundingClientRect()
    const win = document.getElementById('app')?.getBoundingClientRect() ?? new DOMRect(0, 0, innerWidth, innerHeight)
    const gap = 6, pad = 8, w = pop.offsetWidth, h = pop.offsetHeight
    const below = win.bottom - pad - r.bottom - gap, above = r.top - gap - win.top - pad
    const up = h > below && above > below
    pop.style.top = `${up ? Math.max(win.top + pad, r.top - gap - h) : r.bottom + gap}px`
    pop.style.left = `${Math.max(win.left + pad, Math.min(r.right - w, win.right - pad - w))}px`
    pop.classList.toggle('up', up)
  }

  function open() {
    if (isOpen() || inp.disabled) return
    closeOpen?.()
    hsv = from(get())
    committed = get()
    editing.add(inp)
    pop.style.visibility = 'hidden'
    document.body.append(pop)
    render()
    place()
    pop.style.visibility = ''
    btn.setAttribute('aria-expanded', 'true')
    btn.classList.add('open')
    document.addEventListener('pointerdown', onOutside, true)
    document.addEventListener('scroll', onScroll, true)
    window.addEventListener('resize', onWindow)
    window.addEventListener('blur', onWindow)
    pop.addEventListener('keydown', onKey)
    pop.addEventListener('focusout', onFocusOut)
    closeOpen = close
    sv.focus()
  }

  function close(refocus = false) {
    if (!isOpen()) return
    commit() // a hex code typed without Enter
    pop.remove()
    editing.delete(inp)
    btn.setAttribute('aria-expanded', 'false')
    btn.classList.remove('open')
    document.removeEventListener('pointerdown', onOutside, true)
    document.removeEventListener('scroll', onScroll, true)
    window.removeEventListener('resize', onWindow)
    window.removeEventListener('blur', onWindow)
    pop.removeEventListener('keydown', onKey)
    pop.removeEventListener('focusout', onFocusOut)
    if (closeOpen === close) closeOpen = null
    if (refocus && btn.isConnected) btn.focus()
  }

  function onKey(e: KeyboardEvent) {
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(true) }
  }
  // Tab out of the popover (not to its own swatch) closes it.
  function onFocusOut(e: FocusEvent) {
    const to = e.relatedTarget as Node | null
    if (to && !pop.contains(to) && to !== btn) close()
  }
  // A press outside closes the popover and, as with a native popup, its click
  // goes nowhere: it must not dismiss a dialog or press a button behind.
  function onOutside(e: PointerEvent) {
    const tg = e.target as Node
    if (pop.contains(tg) || btn.contains(tg)) return
    close()
    const swallow = (ev: Event) => { ev.preventDefault(); ev.stopPropagation() }
    window.addEventListener('click', swallow, { capture: true, once: true })
    // no click after this press (a drag, say): forget it on the next press
    setTimeout(() => window.addEventListener('pointerdown', () => window.removeEventListener('click', swallow, true), { capture: true, once: true }))
  }
  function onScroll(e: Event) {
    if (!pop.contains(e.target as Node)) close()
  }
  function onWindow() {
    close()
  }
}
