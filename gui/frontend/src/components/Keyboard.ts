// Keyboard: a schematic laptop keyboard (SVG), with or without the numeric
// keypad. Lit as one colour on single-colour backlights, or key by key from
// an RGB device's state.
import type { Dict } from '../core'
import { colorAt, litPartAttributes, setEffectPreview, type LightDevice } from '../lightDevice'
import './Keyboard.css'

// The main block under the function row, as rows of key widths in key units;
// every row adds up to MAIN_UNITS.
const ROWS = [
  [1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 2],
  [1.5, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1.5],
  [1.8, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 2.2],
  [2.3, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 2.7],
  [1.25, 1.25, 1.25, 1.25, 4.5, 1.25, 1.25, 1, 1, 1], // ends with the arrows: left, up over down, right
]
const MAIN_UNITS = 15
// The numeric keypad beside the main block, as on the ANV15-52: one key per
// row and column, three columns (0 is split like the keys above it).
const NUMPAD_COLUMNS = 3
// A 1-unit key is square; a key of n units spans n key pitches less one gap,
// so every row ends on the same edge.
const KEY_SIZE = 30, KEY_GAP = 4, KEY_PITCH = KEY_SIZE + KEY_GAP, KEY_RADIUS = 5
const MAIN_WIDTH = MAIN_UNITS * KEY_PITCH - KEY_GAP
const FUNCTION_KEY_HEIGHT = KEY_SIZE / 2, FUNCTION_ROW_GAP = 6 // function keys are half height
const NUMPAD_KEY_WIDTH = 24 // keypad keys are narrower than the main ones
const NUMPAD_WIDTH = NUMPAD_COLUMNS * (NUMPAD_KEY_WIDTH + KEY_GAP) - KEY_GAP
// The frame is concentric with the keys: the same padding on every side, and
// its corners round with the keys' radius plus that padding.
const FRAME_STROKE = 3, FRAME_PADDING = 12, FRAME_RADIUS = KEY_RADIUS + FRAME_PADDING
const KEYS_ORIGIN = FRAME_STROKE / 2 + FRAME_PADDING
const KEYS_HEIGHT = FUNCTION_KEY_HEIGHT + FUNCTION_ROW_GAP + ROWS.length * KEY_PITCH - KEY_GAP
const PIXELS_PER_UNIT = 560 / 538 // keys keep one on-screen size in both layouts
// The glow round each lit key, under it: its own colours spread a pixel and
// blurred, within a region big enough for the smallest key. An SVG filter, as
// WebKitGTK does not apply CSS filter functions (drop-shadow()) to SVG
// elements; on each key, not on the group, as WebKitGTK repaints a changed key
// only within its own filter region and would leave the group's glow stale.
const GLOW_FILTER = '<filter id="keyboard-glow" x="-30%" y="-60%" width="160%" height="220%" color-interpolation-filters="sRGB">'
  + '<feMorphology in="SourceGraphic" operator="dilate" radius="1"/>'
  + '<feGaussianBlur stdDeviation="1.5"/><feComponentTransfer><feFuncA type="linear" slope="0.55"/></feComponentTransfer>'
  + '<feMerge><feMergeNode/><feMergeNode in="SourceGraphic"/></feMerge></filter>'

// Each key carries its horizontal position (0-1) in data-x: zones are
// vertical slices of the keyboard, and colourless effects paint a rainbow.
// With the keypad, the main block takes the first three quarters and the
// keypad the last one, so on a 4-zone keyboard the keypad is the fourth zone.
// For the effect previews it also carries its height, its distance from the
// middle of the keys and its place on a route along the rows in turn, left
// to right and back (litPartAttributes).
export function Keyboard(hasNumpad: boolean): string {
  const width = hasNumpad ? MAIN_WIDTH + KEY_GAP + NUMPAD_WIDTH : MAIN_WIDTH
  const mainShare = hasNumpad ? 0.75 : 1
  const keys: string[] = []
  const rowTop = (row: number) => KEYS_ORIGIN + (row === 0 ? 0 : FUNCTION_KEY_HEIGHT + FUNCTION_ROW_GAP + (row - 1) * KEY_PITCH) // row 0 is the function row
  const positionOf = (centerX: number) => {
    const offset = centerX - KEYS_ORIGIN
    return offset <= MAIN_WIDTH ? mainShare * offset / MAIN_WIDTH
      : mainShare + (1 - mainShare) * (offset - MAIN_WIDTH) / (width - MAIN_WIDTH)
  }
  const fixed = (value: number) => value.toFixed(1)
  const rowCount = ROWS.length + 1, middleX = KEYS_ORIGIN + width / 2, middleY = KEYS_ORIGIN + KEYS_HEIGHT / 2
  const attributesOf = (x: number, y: number, keyWidth: number, keyHeight: number) => {
    const centerX = x + keyWidth / 2, centerY = y + keyHeight / 2, across = positionOf(centerX)
    const row = y < rowTop(1) ? 0 : 1 + Math.floor((y - rowTop(1)) / KEY_PITCH) // the halves of up/down share one row
    return litPartAttributes({
      x: across, y: (centerY - KEYS_ORIGIN) / KEYS_HEIGHT,
      distance: Math.hypot(centerX - middleX, centerY - middleY) / Math.hypot(width / 2, KEYS_HEIGHT / 2),
      path: (row + (row % 2 === 0 ? across : 1 - across)) / rowCount,
    })
  }
  // a key; corners: radius of its top and bottom corners
  const addKey = (x: number, y: number, keyWidth: number, keyHeight: number, corners: [number, number] = [KEY_RADIUS, KEY_RADIUS]) => {
    const attributes = attributesOf(x, y, keyWidth, keyHeight)
    const [top, bottom] = corners
    if (top === bottom) {
      keys.push(`<rect class="key" ${attributes} x="${fixed(x)}" y="${y}" width="${fixed(keyWidth)}" height="${keyHeight}" rx="${top}"/>`)
      return
    }
    keys.push(`<path class="key" ${attributes} d="M${fixed(x + top)} ${y}H${fixed(x + keyWidth - top)}A${top} ${top} 0 0 1 ${fixed(x + keyWidth)} ${y + top}V${y + keyHeight - bottom}A${bottom} ${bottom} 0 0 1 ${fixed(x + keyWidth - bottom)} ${y + keyHeight}H${fixed(x + bottom)}A${bottom} ${bottom} 0 0 1 ${fixed(x)} ${y + keyHeight - bottom}V${y + top}A${top} ${top} 0 0 1 ${fixed(x + top)} ${y}Z"/>`)
  }
  // count equal function keys over [left, left + rowWidth]
  const addFunctionKeys = (left: number, rowWidth: number, count: number) => {
    const keyWidth = (rowWidth - KEY_GAP * (count - 1)) / count
    for (let i = 0; i < count; i++) addKey(left + i * (keyWidth + KEY_GAP), rowTop(0), keyWidth, FUNCTION_KEY_HEIGHT)
  }
  const numpadLeft = KEYS_ORIGIN + MAIN_WIDTH + KEY_GAP
  // the function row: 17 keys over the main block and one per keypad column
  // (20 on the ANV15-52), or 15 without a keypad
  addFunctionKeys(KEYS_ORIGIN, MAIN_WIDTH, hasNumpad ? 17 : 15)
  if (hasNumpad) addFunctionKeys(numpadLeft, NUMPAD_WIDTH, NUMPAD_COLUMNS)
  ROWS.forEach((row, rowIndex) => {
    let x = KEYS_ORIGIN
    row.forEach((keyUnits, keyIndex) => {
      const keyWidth = keyUnits * KEY_PITCH - KEY_GAP, y = rowTop(rowIndex + 1)
      if (rowIndex === ROWS.length - 1 && keyIndex === row.length - 2) { // up and down share one key's place
        const halfHeight = (KEY_SIZE - KEY_GAP / 2) / 2
        addKey(x, y, keyWidth, halfHeight, [KEY_RADIUS, 0]) // square where the halves meet
        addKey(x, y + halfHeight + KEY_GAP / 2, keyWidth, halfHeight, [0, KEY_RADIUS])
      } else addKey(x, y, keyWidth, KEY_SIZE)
      x += keyWidth + KEY_GAP
    })
  })
  if (hasNumpad) {
    for (let row = 1; row <= ROWS.length; row++) {
      for (let column = 0; column < NUMPAD_COLUMNS; column++) {
        addKey(numpadLeft + column * (NUMPAD_KEY_WIDTH + KEY_GAP), rowTop(row), NUMPAD_KEY_WIDTH, KEY_SIZE)
      }
    }
  }
  const frameWidth = width + 2 * FRAME_PADDING, frameHeight = KEYS_HEIGHT + 2 * FRAME_PADDING
  const viewWidth = frameWidth + FRAME_STROKE, viewHeight = frameHeight + FRAME_STROKE
  return `<svg class="keyboard" viewBox="0 0 ${viewWidth} ${viewHeight}" style="max-width:${Math.round(viewWidth * PIXELS_PER_UNIT)}px">`
    + `<defs>${GLOW_FILTER}</defs><rect class="body" x="${FRAME_STROKE / 2}" y="${FRAME_STROKE / 2}" width="${frameWidth}" height="${frameHeight}" rx="${FRAME_RADIUS}" stroke-width="${FRAME_STROKE}"/>`
    + `<g class="keys">${keys.join('')}</g></svg>`
}

/** Single-colour backlight: the keys glow in the flavor's colour while it is on. */
export function setKeyboardLit(keyboard: SVGElement, isLit: boolean) {
  keyboard.classList.toggle('lit', isLit)
}

/** RGB keyboard: each key in the colour of its zone (or the rainbow), dimmed by the brightness. */
export function paintKeyboard(keyboard: SVGElement, lightState: Dict | undefined, device: LightDevice) {
  const brightness = (lightState?.brightness ?? 0) / 100
  keyboard.classList.add('rgb')
  setKeyboardLit(keyboard, brightness > 0) // the glow; the keys' own colours override the single colour
  setEffectPreview(keyboard.querySelector<SVGGElement>('.keys')!, lightState, device) // the keys, not the frame
  keyboard.querySelectorAll<SVGElement>('.key').forEach(key => {
    const color = colorAt(Number(key.dataset.x), lightState)
    // as the single-colour backlight (.lit): the colour on the border, which
    // glows, a faint tint inside; brightness dims the border and so the glow
    key.style.fill = color ? `color-mix(in srgb, ${color} ${Math.round(4 + 4 * brightness)}%, #26212b)` : ''
    key.style.stroke = color ? `color-mix(in srgb, ${color} ${Math.round(35 + 65 * brightness)}%, #26212b)` : ''
  })
}
