// Lighting devices as System.Capabilities describes them, and what the GUI
// derives from a device and its state (shared by the Lighting page and the
// Keyboard component).
import type { Dict } from './core'

export interface LightDevice {
  effects: string[]
  with_color: string[]
  with_speed: string[]
  with_direction: string[]
  zones: number
  speed: [number, number]
  directions: string[]
  readback: boolean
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

/** Sets the preview animation of an element: data-fx picks the keyframes, --fx-dur follows the speed. */
export function setEffectPreview(node: HTMLElement | SVGElement, lightState: Dict | undefined, device: LightDevice | undefined) {
  node.dataset.fx = lightState?.effect ?? ''
  if (lightState?.speed && device) {
    const [slowest, fastest] = device.speed
    const fraction = fastest > slowest ? (lightState.speed - slowest) / (fastest - slowest) : 0.5
    node.style.setProperty('--fx-dur', `${(4 - 3.2 * fraction).toFixed(2)}s`)
  }
}
