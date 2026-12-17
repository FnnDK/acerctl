// Lighting devices as System.Capabilities describes them, and what the GUI
// derives from a device and its state (shared by the Lighting page and the
// Keyboard and LaptopBack components): colours and the effect previews.
import type { Dict } from './core'
import './lightDevice.css'

export interface LightDevice {
  effects: string[]
  with_color: string[]
  with_speed: string[]
  with_direction: string[]
  zones: number
  speed: [number, number]
  directions: string[]
  readback: boolean
  /** Changes are off until a lighting test confirms the device's format (acerd answers NotAllowed). */
  locked: boolean
}

/** What the daemon shows before a device was ever set (hw.LightDevice.Default). */
export function defaultLightState(device: LightDevice): Dict {
  return { effect: device.effects[0], brightness: 50, colors: ['#ffffff'], speed: Math.round((device.speed[0] + device.speed[1]) / 2) }
}

/** How many colours an effect takes on this device. */
export function colorCount(device: LightDevice, effect: string): number {
  if (!device.with_color.includes(effect)) return 0
  return effect === 'static' && device.zones > 0 ? device.zones : 1
}

/**
 * The colour of a part at horizontal position 0-1: its zone's colour, or for
 * colourless effects one hue (neon) or the rainbow across, turned by the
 * preview's --fx-hue (lightDevice.css); '' while off.
 */
export function colorAt(position: number, lightState: Dict | undefined): string {
  if (!lightState?.brightness) return ''
  const colors: string[] = lightState.colors ?? []
  if (colors.length > 0) return colors[Math.min(colors.length - 1, Math.floor(position * colors.length))]
  const hue = lightState.effect === 'neon' ? 0 : Math.round(position * 300)
  return `hsl(calc(${hue}deg + var(--fx-hue, 0deg)) 90% 60%)`
}

const fractionalPart = (value: number) => value - Math.floor(value)
// a fixed number 0-1 that looks random from one seed to the next
const scatter = (seed: number) => fractionalPart(Math.sin(seed * 12.9898) * 43758.5453)
const COLUMNS = 16 // the columns rain, snow and lightning fall down

/**
 * The attributes of one lit part of a device's drawing (a key, a slice of the
 * light bar, a bar of the logo), all 0-1: data-x, its place across, picks its
 * zone's colour (colorAt); the effect previews (lightDevice.css) move it by
 * --x, --y (down), --d (its distance from the middle), --path (its place along
 * a route through all the parts; across by default) and two fixed phases that
 * look random, --r its own and --c its column's.
 */
export function litPartAttributes(place: { x: number, y: number, distance: number, path?: number }): string {
  const { x, y, distance, path = x } = place
  const variables = { x, y, d: distance, path, r: scatter(1 + 97 * x + 31 * y), c: scatter(1 + Math.round(x * COLUMNS)) }
  return `data-x="${x.toFixed(3)}" style="${Object.entries(variables).map(([name, value]) => `--${name}:${value.toFixed(3)}`).join(';')}"`
}

/** Sets the preview animation of an element: data-fx picks the keyframes (none while off), data-fx-dir the way, --fx-dur follows the speed; all previews keep in step. */
export function setEffectPreview(node: HTMLElement | SVGElement, lightState: Dict | undefined, device: LightDevice | undefined) {
  node.dataset.fx = lightState?.brightness ? lightState.effect : ''
  node.dataset.fxDir = lightState?.direction ?? ''
  if (lightState?.speed && device) {
    const [slowest, fastest] = device.speed
    const fraction = fastest > slowest ? (lightState.speed - slowest) / (fastest - slowest) : 0.5
    node.style.setProperty('--fx-dur', `${(4 - 3.2 * fraction).toFixed(2)}s`)
  }
  // every preview's cycle counts from the page's time origin, not from when
  // its effect was set, so devices on the same effect and speed pulse together
  for (const animation of node.getAnimations({ subtree: true })) animation.startTime = 0
}
