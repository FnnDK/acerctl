// Keyboard: a schematic laptop keyboard (SVG), with or without the numeric
// keypad. Lit as one colour on single-colour backlights, or key by key from
// an RGB device's state.
import type { Dict } from '../core'
import { setEffectPreview, type LightDevice } from '../lightDevice'
import './Keyboard.css'

// The function row, then the main block as rows of key widths (in key units).
const ROWS = [
  [1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 2],
  [1.5, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1.5],
  [1.8, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 2.2],
  [2.3, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 2.7],
  [1.2, 1.2, 1.2, 1.2, 6, 1.2, 1.2, 1, 1, 1], // ends with the arrows: left, up over down, right
]
// The numeric keypad beside the main block: [column, row, width, height] in
// key units, rows counted as in ROWS; + and Enter take two rows.
const NUMPAD = [
  [0, 0], [1, 0], [2, 0], [3, 0],
  [0, 1], [1, 1], [2, 1], [3, 1, 1, 2],
  [0, 2], [1, 2], [2, 2],
  [0, 3], [1, 3], [2, 3], [3, 3, 1, 2],
  [0, 4, 2], [2, 4],
]
const KEY_UNIT = 34, KEY_GAP = 4, MAIN_WIDTH = 15 * KEY_UNIT, NUMPAD_GAP = 14, MARGIN = 14

// Each key carries its horizontal position (0-1) in data-x: zones are
// vertical slices of the keyboard, and colourless effects paint a rainbow.
// With the keypad it takes about the last quarter of the width, so on a
// 4-zone keyboard it is the fourth zone.
export function Keyboard(hasNumpad: boolean): string {
  const width = hasNumpad ? MAIN_WIDTH + NUMPAD_GAP + 4 * KEY_UNIT + 3 * KEY_GAP : MAIN_WIDTH
  const keys: string[] = []
  const rowTop = (row: number) => MARGIN + row * (KEY_UNIT + KEY_GAP) - (row === 0 ? 0 : 8) // row 0 is the function row
  const fixed = (value: number) => value.toFixed(1)
  // a key; corners: radius of its top and bottom corners
  const addKey = (x: number, y: number, keyWidth: number, keyHeight: number, corners: [number, number] = [5, 5]) => {
    const position = `data-x="${((x - MARGIN + keyWidth / 2) / width).toFixed(3)}"`
    const [top, bottom] = corners
    if (top === bottom) {
      keys.push(`<rect class="key" ${position} x="${fixed(x)}" y="${y}" width="${fixed(keyWidth)}" height="${keyHeight}" rx="${top}"/>`)
      return
    }
    keys.push(`<path class="key" ${position} d="M${fixed(x + top)} ${y}H${fixed(x + keyWidth - top)}A${top} ${top} 0 0 1 ${fixed(x + keyWidth)} ${y + top}V${y + keyHeight - bottom}A${bottom} ${bottom} 0 0 1 ${fixed(x + keyWidth - bottom)} ${y + keyHeight}H${fixed(x + bottom)}A${bottom} ${bottom} 0 0 1 ${fixed(x)} ${y + keyHeight - bottom}V${y + top}A${top} ${top} 0 0 1 ${fixed(x + top)} ${y}Z"/>`)
  }
  // the function row spans the whole width, over the keypad too
  const functionKeys = hasNumpad ? 19 : 15, functionKeyWidth = (width - KEY_GAP * (functionKeys - 1)) / functionKeys
  for (let i = 0; i < functionKeys; i++) addKey(MARGIN + i * (functionKeyWidth + KEY_GAP), rowTop(0), functionKeyWidth, KEY_UNIT - 10)
  ROWS.forEach((row, rowIndex) => {
    const units = row.reduce((sum, keyUnits) => sum + keyUnits, 0)
    const scale = (MAIN_WIDTH - KEY_GAP * (row.length - 1)) / (units * KEY_UNIT)
    let x = MARGIN
    row.forEach((keyUnits, keyIndex) => {
      const keyWidth = keyUnits * KEY_UNIT * scale, y = rowTop(rowIndex + 1)
      if (rowIndex === ROWS.length - 1 && keyIndex === row.length - 2) { // up and down share one key's place
        const halfHeight = (KEY_UNIT - KEY_GAP / 2) / 2
        addKey(x, y, keyWidth, halfHeight, [5, 0]) // square where the halves meet
        addKey(x, y + halfHeight + KEY_GAP / 2, keyWidth, halfHeight, [0, 5])
      } else addKey(x, y, keyWidth, KEY_UNIT)
      x += keyWidth + KEY_GAP
    })
  })
  if (hasNumpad) {
    for (const [column, row, keyUnits = 1, rowSpan = 1] of NUMPAD) {
      addKey(MARGIN + MAIN_WIDTH + NUMPAD_GAP + column * (KEY_UNIT + KEY_GAP), rowTop(row + 1), keyUnits * KEY_UNIT + (keyUnits - 1) * KEY_GAP, rowSpan * KEY_UNIT + (rowSpan - 1) * KEY_GAP)
    }
  }
  const viewWidth = width + 2 * MARGIN, viewHeight = 6 * (KEY_UNIT + KEY_GAP) + 12
  // keys keep one size in both layouts: 560 px for the 538-unit art without a keypad
  return `<svg class="keyboard" viewBox="0 0 ${viewWidth} ${viewHeight}" style="max-width:${Math.round(viewWidth * 560 / 538)}px"><rect class="body" x="1" y="1" width="${width + 26}" height="${viewHeight - 2}" rx="14"/><g class="keys">${keys.join('')}</g></svg>`
}

/** Single-colour backlight: the keys glow in the flavor's colour while it is on. */
export function setKeyboardLit(keyboard: SVGElement, isLit: boolean) {
  keyboard.classList.toggle('lit', isLit)
}

/** RGB keyboard: each key in the colour of its zone (or the rainbow), dimmed by the brightness. */
export function paintKeyboard(keyboard: SVGElement, lightState: Dict | undefined, device: LightDevice) {
  const colors: string[] = lightState?.colors ?? []
  const brightness = (lightState?.brightness ?? 0) / 100
  keyboard.classList.add('rgb')
  setEffectPreview(keyboard, lightState, device)
  keyboard.querySelectorAll<SVGElement>('.key').forEach(key => {
    const position = Number(key.dataset.x)
    let color = ''
    if (lightState && brightness > 0) {
      color = colors.length === 0 ? `hsl(${Math.round(position * 300)} 90% 60%)`
        : colors[Math.min(colors.length - 1, Math.floor(position * colors.length))]
    }
    // as the single-colour backlight (.lit): the colour on the border with a
    // glow, a faint tint inside; brightness dims the border and the glow
    key.style.fill = color ? `color-mix(in srgb, ${color} ${Math.round(4 + 4 * brightness)}%, #26212b)` : ''
    key.style.stroke = color ? `color-mix(in srgb, ${color} ${Math.round(35 + 65 * brightness)}%, #26212b)` : ''
    key.style.filter = color ? `drop-shadow(0 0 3px color-mix(in srgb, ${color} ${Math.round(55 * brightness)}%, transparent))` : ''
  })
}
