// ColorPicker: WebKitGTK opens an <input type="color"> as GTK's colour
// dialog, a separate window in the desktop's GTK theme (Adwaita on GNOME,
// Breeze-GTK on KDE) that CSS cannot reach, so it never matched the app.
// mountColorPickers() hides each colour input and puts a swatch button and a
// themed panel in its place. The input stays the source of truth: pages set
// and read .value and get the usual events, input while a colour is being
// dragged and change once one is picked (on release, a preset, Enter in the
// hex field, or a key press).
import { t } from '../i18n'
import { hookAssignments, nativeAccessor } from './nativeInput'
import { createPopover, verticalRoom, WINDOW_PADDING } from './popover'
import './ColorPicker.css'

// LED colours: full saturation and value, and white.
const PRESETS = ['#ff0000', '#ff6a00', '#ffd000', '#00ff40', '#00e5ff', '#0050ff', '#8000ff', '#ff00c8', '#ffffff']
const PANEL_GAP = 6

type HSV = [number, number, number] // hue 0-360, saturation and value 0-1

const openInputs = new WeakSet<HTMLInputElement>()
const valueAccessor = nativeAccessor(HTMLInputElement.prototype, 'value')
const clampUnit = (value: number) => Math.min(1, Math.max(0, value))

function hexToHsv(hex: string): HSV {
  const packed = parseInt(hex.slice(1), 16)
  const red = (packed >> 16 & 255) / 255, green = (packed >> 8 & 255) / 255, blue = (packed & 255) / 255
  const max = Math.max(red, green, blue), range = max - Math.min(red, green, blue)
  let hue = 0
  if (range) hue = max === red ? (green - blue) / range % 6 : max === green ? (blue - red) / range + 2 : (red - green) / range + 4
  return [(hue * 60 + 360) % 360, max ? range / max : 0, max]
}

function hsvToHex([hue, saturation, value]: HSV): string {
  const channel = (offset: number) => {
    const sector = (offset + hue / 60) % 6
    return Math.round(255 * (value - value * saturation * Math.max(0, Math.min(sector, 4 - sector, 1))))
  }
  return '#' + [channel(5), channel(3), channel(1)].map(byte => byte.toString(16).padStart(2, '0')).join('')
}

/** Whether the panel of input is open: pages refreshing their state leave its value alone meanwhile. */
export function isColorPickerOpen(input: HTMLInputElement): boolean {
  return openInputs.has(input)
}

/** Replaces every colour input under root that has no picker yet. */
export function mountColorPickers(root: ParentNode) {
  root.querySelectorAll<HTMLInputElement>('input[type=color]:not([data-color-picker])').forEach(mountColorPicker)
}

function mountColorPicker(input: HTMLInputElement) {
  input.dataset.colorPicker = ''
  const button = document.createElement('button')
  button.type = 'button'
  button.className = 'color-picker'
  button.setAttribute('aria-haspopup', 'dialog')
  button.setAttribute('aria-expanded', 'false')
  button.setAttribute('aria-label', input.closest('label')?.textContent?.trim() || t('light.color'))
  button.innerHTML = '<span></span>'
  input.after(button)
  const swatch = button.firstElementChild as HTMLElement

  const panel = document.createElement('div')
  panel.className = 'popover color-picker-panel'
  panel.setAttribute('role', 'dialog')
  panel.setAttribute('aria-label', t('light.color'))
  panel.innerHTML = `<div class="color-picker-area" tabindex="0" role="slider" aria-label="${t('cp.sv')}"><i></i></div>
    <div class="color-picker-hue" tabindex="0" role="slider" aria-label="${t('cp.hue')}" aria-valuemin="0" aria-valuemax="360"><i></i></div>
    <div class="color-picker-row"><span class="color-picker-current"></span><input class="color-picker-hex" maxlength="7" spellcheck="false" autocomplete="off" aria-label="${t('cp.hex')}"></div>
    <div class="color-picker-presets">${PRESETS.map(color => `<button type="button" data-color="${color}" style="--color: ${color}" aria-label="${color}"></button>`).join('')}</div>`
  const area = panel.querySelector('.color-picker-area') as HTMLElement // saturation (x) and value (y)
  const hueBar = panel.querySelector('.color-picker-hue') as HTMLElement
  const hexField = panel.querySelector('.color-picker-hex') as HTMLInputElement
  const currentSwatch = panel.querySelector('.color-picker-current') as HTMLElement

  let hsv: HSV = [0, 0, 1]
  let committedValue = '' // the value of the last change event
  const readValue = () => valueAccessor.get!.call(input) as string

  const popover = createPopover({
    anchor: button,
    panel,
    beforeOpen() {
      hsv = hsvFrom(readValue())
      committedValue = readValue()
      openInputs.add(input)
      renderPanel()
    },
    place: placePanel,
    afterOpen: () => area.focus(),
    beforeClose: commit, // a hex code typed without Enter
    afterClose: () => openInputs.delete(input),
  })
  const closePanel = (shouldRefocus = false) => {
    popover.close()
    if (shouldRefocus && button.isConnected) button.focus()
  }

  // Pages set .value directly: keep the swatch in step.
  const showValue = () => { swatch.style.background = readValue() }
  hookAssignments(input, 'value', valueAccessor, showValue)
  showValue()
  // A click on the input's <label> lands on the hidden input: open the
  // panel instead of GTK's dialog.
  input.addEventListener('click', e => { e.preventDefault(); openPanel() })
  button.addEventListener('click', () => (popover.isOpen() ? closePanel() : openPanel()))

  function openPanel() {
    if (!input.disabled) popover.open()
  }

  // Keeps the hue (and saturation) of greys and black, which have none.
  function hsvFrom(hex: string): HSV {
    const next = hexToHsv(hex)
    if (next[2] === 0) return [hsv[0], hsv[1], 0]
    if (next[1] === 0) next[0] = hsv[0]
    return next
  }

  function renderPanel() {
    const [hue, saturation, value] = hsv, hex = hsvToHex(hsv)
    area.style.setProperty('--hue', hue.toFixed(1))
    ;(area.firstElementChild as HTMLElement).style.cssText = `left: ${saturation * 100}%; top: ${(1 - value) * 100}%; background: ${hex}`
    ;(hueBar.firstElementChild as HTMLElement).style.cssText = `left: ${hue / 3.6}%; background: hsl(${hue} 100% 50%)`
    area.setAttribute('aria-valuetext', `${Math.round(saturation * 100)} %, ${Math.round(value * 100)} %`)
    hueBar.setAttribute('aria-valuenow', String(Math.round(hue)))
    currentSwatch.style.background = hex
    if (document.activeElement !== hexField) hexField.value = hex
    panel.querySelectorAll<HTMLElement>('[data-color]').forEach(preset => preset.setAttribute('aria-pressed', String(preset.dataset.color === hex)))
  }

  // Shows a colour and gives it to the input (input event); with
  // shouldCommit it also reports it to the page (change event).
  function setColor(next: HSV, shouldCommit = false) {
    hsv = next
    renderPanel()
    const hex = hsvToHex(next)
    if (readValue() !== hex) {
      input.value = hex
      input.dispatchEvent(new Event('input', { bubbles: true }))
    }
    if (shouldCommit) commit()
  }
  function commit() {
    if (readValue() === committedValue) return
    committedValue = readValue()
    input.dispatchEvent(new Event('change', { bubbles: true }))
  }

  // Follows the pointer over a surface, as x and y in 0-1, until release.
  function trackDrag(surface: HTMLElement, colorAt: (x: number, y: number) => HSV) {
    surface.addEventListener('pointerdown', e => {
      if (e.button !== 0) return
      e.preventDefault()
      surface.focus()
      surface.setPointerCapture(e.pointerId)
      const follow = (move: PointerEvent) => {
        const rect = surface.getBoundingClientRect()
        setColor(colorAt(clampUnit((move.clientX - rect.left) / rect.width), clampUnit((move.clientY - rect.top) / rect.height)))
      }
      const release = () => {
        surface.removeEventListener('pointermove', follow)
        surface.removeEventListener('pointerup', release)
        surface.removeEventListener('pointercancel', release)
        commit()
      }
      follow(e)
      surface.addEventListener('pointermove', follow)
      surface.addEventListener('pointerup', release)
      surface.addEventListener('pointercancel', release)
    })
  }
  trackDrag(area, (x, y) => [hsv[0], x, 1 - y])
  trackDrag(hueBar, x => [Math.min(x * 360, 359.9), hsv[1], hsv[2]])

  // Keyboard: arrows move by 1 (with Shift by 10) percent or degrees.
  area.addEventListener('keydown', e => {
    const step = e.shiftKey ? 0.1 : 0.01
    const delta = ({ ArrowLeft: [-step, 0], ArrowRight: [step, 0], ArrowUp: [0, step], ArrowDown: [0, -step] } as Record<string, number[]>)[e.key]
    if (!delta) return
    e.preventDefault()
    setColor([hsv[0], clampUnit(hsv[1] + delta[0]), clampUnit(hsv[2] + delta[1])], true)
  })
  hueBar.addEventListener('keydown', e => {
    const step = e.shiftKey ? 10 : 1
    const nextHue = ({ ArrowLeft: hsv[0] - step, ArrowDown: hsv[0] - step, ArrowRight: hsv[0] + step, ArrowUp: hsv[0] + step, Home: 0, End: 359.9 } as Record<string, number>)[e.key]
    if (nextHue === undefined) return
    e.preventDefault()
    setColor([Math.min(359.9, Math.max(0, nextHue)), hsv[1], hsv[2]], true)
  })
  hexField.addEventListener('input', () => {
    const typed = hexField.value.trim().replace(/^#?/, '#').toLowerCase()
    if (/^#[0-9a-f]{6}$/.test(typed)) setColor(hsvFrom(typed))
  })
  hexField.addEventListener('keydown', e => { if (e.key === 'Enter') { e.preventDefault(); commit(); hexField.select() } })
  hexField.addEventListener('blur', () => { commit(); renderPanel() })
  panel.querySelector('.color-picker-presets')!.addEventListener('click', e => {
    const preset = (e.target as HTMLElement).closest<HTMLElement>('[data-color]')
    if (preset) setColor(hsvFrom(preset.dataset.color!), true)
  })
  panel.addEventListener('keydown', e => {
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); closePanel(true) }
  })
  // Tab out of the panel (not to its own swatch) closes it.
  panel.addEventListener('focusout', e => {
    const next = e.relatedTarget as Node | null
    if (next && !panel.contains(next) && next !== button) closePanel()
  })

  // Puts the panel under the swatch, right-aligned with it, or above it when
  // the window has more room there, kept inside the window.
  function placePanel() {
    const anchorRect = button.getBoundingClientRect()
    const width = panel.offsetWidth, height = panel.offsetHeight
    const { bounds, isAbove } = verticalRoom(anchorRect, height, PANEL_GAP)
    panel.style.top = `${isAbove ? Math.max(bounds.top + WINDOW_PADDING, anchorRect.top - PANEL_GAP - height) : anchorRect.bottom + PANEL_GAP}px`
    panel.style.left = `${Math.max(bounds.left + WINDOW_PADDING, Math.min(anchorRect.right - width, bounds.right - WINDOW_PADDING - width))}px`
    panel.classList.toggle('up', isAbove)
  }
}
