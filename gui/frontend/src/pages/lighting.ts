import { App, capabilities, elementFrom, find, runAction, setHidden, type Dict } from '../core'
import { isColorPickerOpen, mountColorPickers } from '../components/ColorPicker'
import { isDropdownFocused, mountDropdowns } from '../components/Dropdown'
import { Keyboard, paintKeyboard, setKeyboardLit } from '../components/Keyboard'
import { bindSegmentedControl, SegmentedControl, type SegmentedControlHandle } from '../components/SegmentedControl'
import { bindSlider, Slider, type SliderControl } from '../components/Slider'
import { colorCount, defaultLightState, setEffectPreview, type LightDevice } from '../lightDevice'
import { t } from '../i18n'
import type { Page } from './page'

const deviceLabel = (id: string) => (t('light.dev.' + id) === 'light.dev.' + id ? id : t('light.dev.' + id))

function paintSwatch(swatch: HTMLElement, lightState: Dict | undefined, device: LightDevice) {
  const colors: string[] = lightState?.colors ?? []
  const brightness = (lightState?.brightness ?? 0) / 100
  swatch.style.background = !lightState || brightness === 0 ? '' : colors.length === 0
    ? 'linear-gradient(90deg, hsl(0 90% 60%), hsl(120 90% 60%), hsl(240 90% 60%), hsl(300 90% 60%))'
    : colors.length > 1 ? `linear-gradient(90deg, ${colors.join(', ')})` : colors[0]
  swatch.style.opacity = lightState ? String(0.3 + 0.7 * brightness) : ''
  setEffectPreview(swatch, lightState, device)
}

function deviceCardHtml(id: string, device: LightDevice): string {
  return `<div class="card mt" data-dev="${id}">
    <h2>${deviceLabel(id)}<span class="spacer"></span><span class="swatch ${id === 'logo' ? 'dot' : 'bar'}" data-swatch></span></h2>
    <div class="setting"><div class="label"><b>${t('light.effect')}</b></div>
      <select data-effect>${device.effects.map(effect => `<option value="${effect}">${t('fx.' + effect)}</option>`).join('')}</select></div>
    <div class="setting" data-row="color"><div class="label"><b>${t('light.color')}</b><span data-colorhint></span></div><div class="colors" data-colors></div></div>
    <div class="setting" data-row="speed"><div class="label"><b>${t('light.speed')}</b></div>${Slider({ attr: 'data-speed', min: device.speed[0], max: device.speed[1], className: 'light-slider' })}</div>
    <div class="setting" data-row="direction"><div class="label"><b>${t('light.direction')}</b></div>
      ${SegmentedControl('data-dirs', device.directions.map(direction => ({ value: direction, label: t('light.dir.' + direction) })))}</div>
    <div class="setting"><div class="label"><b>${t('light.brightness')}</b></div>${Slider({ attr: 'data-bright', min: 0, max: 100, className: 'light-slider' })}</div>
    ${device.readback ? '' : `<p class="muted small" data-noreadback>${t('light.noreadback')}</p>`}
  </div>`
}

interface DeviceControls { directions: SegmentedControlHandle, speed: SliderControl, brightness: SliderControl }

export function lighting(): Page {
  const root = elementFrom(`<section>
    <div class="page-head"><div><h1>${t('light.title')}</h1><p data-sub></p></div></div>
    <div class="card" data-art>${Keyboard(false)}</div>
    <div class="card mt" data-single>
      <div class="setting"><div class="label"><b>${t('light.state')}</b><span>${t('light.state_hint')}</span></div><span class="badge" data-on></span></div>
      <div class="setting"><div class="label"><b>${t('light.timeout')}</b><span>${t('light.timeout_hint')}</span></div>${SegmentedControl('data-timeouts')}</div>
    </div>
    <div data-devs></div>
  </section>`)
  const artCard = find(root, '[data-art]')
  let keyboard = find<SVGElement>(artCard, '.keyboard')
  let hasBuiltNumpad = false
  const timeouts = bindSegmentedControl(find(root, '[data-timeouts]'), seconds => runAction(App.SetKeyboardTimeout(Number(seconds))))
  const deviceCards = find(root, '[data-devs]')
  let builtTimeouts = '', builtDevices = ''
  let devices: Record<string, LightDevice> = {}
  const deviceControls = new Map<string, DeviceControls>()
  const zoneColorMemory: Record<string, string[]> = {} // last per-zone colours, kept across effect changes

  const sendLight = (id: string, fields: Dict) => runAction(App.SetLight(id, fields))

  function buildDeviceCards() {
    deviceCards.innerHTML = Object.entries(devices).map(([id, device]) => deviceCardHtml(id, device)).join('')
    mountDropdowns(deviceCards)
    deviceControls.clear()
    for (const card of deviceCards.querySelectorAll<HTMLElement>('[data-dev]')) {
      const id = card.dataset.dev!, device = devices[id]
      find(card, '[data-effect]').addEventListener('change', e => {
        const effect = (e.target as HTMLSelectElement).value
        const fields: Dict = { effect }
        if (colorCount(device, effect) > 1 && zoneColorMemory[id]?.length === device.zones) fields.colors = zoneColorMemory[id]
        sendLight(id, fields)
      })
      find(card, '[data-colors]').addEventListener('change', () => {
        sendLight(id, { colors: [...card.querySelectorAll<HTMLInputElement>('[data-colors] input')].map(input => input.value) })
      })
      deviceControls.set(id, {
        directions: bindSegmentedControl(find(card, '[data-dirs]'), direction => sendLight(id, { direction })),
        speed: bindSlider(find<HTMLInputElement>(card, '[data-speed]'), '', speed => sendLight(id, { speed })),
        brightness: bindSlider(find<HTMLInputElement>(card, '[data-bright]'), ' %', brightness => sendLight(id, { brightness })),
      })
    }
  }

  function updateDeviceCard(card: HTMLElement, device: LightDevice, lightState: Dict | undefined) {
    const id = card.dataset.dev!
    const shownState = lightState ?? defaultLightState(device)
    if (shownState.effect === 'static' && device.zones > 0 && shownState.colors?.length === device.zones) zoneColorMemory[id] = shownState.colors
    const effectSelect = find<HTMLSelectElement>(card, '[data-effect]')
    if (!isDropdownFocused(effectSelect)) effectSelect.value = shownState.effect

    const colorsNeeded = colorCount(device, shownState.effect)
    setHidden(card, '[data-row=color]', colorsNeeded === 0)
    const colorBox = find(card, '[data-colors]')
    if (colorBox.children.length !== colorsNeeded) {
      colorBox.innerHTML = Array.from({ length: colorsNeeded }, (_, zone) =>
        `<label class="color"><input type="color">${colorsNeeded > 1 ? `<span>${t('light.zone', zone + 1)}</span>` : ''}</label>`).join('')
      mountColorPickers(colorBox)
    }
    find(card, '[data-colorhint]').textContent = colorsNeeded > 1 ? t('light.zones_hint', colorsNeeded) : ''
    colorBox.querySelectorAll<HTMLInputElement>('input').forEach((input, zone) => {
      if (!isColorPickerOpen(input)) input.value = shownState.colors?.[zone] ?? shownState.colors?.[0] ?? '#ffffff'
    })

    const controls = deviceControls.get(id)!
    setHidden(card, '[data-row=speed]', !device.with_speed.includes(shownState.effect))
    setHidden(card, '[data-row=direction]', !device.with_direction.includes(shownState.effect))
    controls.directions.select(shownState.direction)
    controls.speed.showValue(shownState.speed ?? device.speed[0])
    controls.brightness.showValue(shownState.brightness ?? 0)
    paintSwatch(find(card, '[data-swatch]'), lightState, device)
  }

  return {
    element: root,
    isLive: true, // the daemon refreshes the on/off state while someone watches the Monitor
    update(current) {
      const backlight = capabilities().kbd_backlight
      const lightingCapabilities: Record<string, LightDevice> = capabilities().lighting ?? {}
      find(root, '[data-sub]').textContent = Object.keys(lightingCapabilities).some(id => id !== 'keyboard') ? t('light.sub_rgb') : t('light.sub')
      artCard.classList.toggle('hidden', !backlight && !lightingCapabilities.keyboard)
      const hasNumpad = capabilities().numpad === true // absent when the model name gives no screen size
      if (hasNumpad !== hasBuiltNumpad) {
        hasBuiltNumpad = hasNumpad
        artCard.innerHTML = Keyboard(hasNumpad)
        keyboard = find<SVGElement>(artCard, '.keyboard')
      }
      setHidden(root, '[data-single]', !backlight)

      const timeoutChoices: number[] = backlight?.timeouts ?? []
      const timeoutsKey = JSON.stringify(timeoutChoices)
      if (timeoutsKey !== builtTimeouts) {
        builtTimeouts = timeoutsKey
        timeouts.setOptions(timeoutChoices.map(seconds => ({ value: seconds, label: seconds === 0 ? t('light.always') : t('light.after', seconds) })))
      }
      const keyboardState = current.lighting?.Keyboard ?? {}
      const onBadge = find(root, '[data-on]')
      onBadge.textContent = keyboardState.on ? t('light.on') : t('light.off')
      onBadge.className = 'badge ' + (keyboardState.on ? 'active' : '')
      timeouts.select(keyboardState.timeout_s)

      const devicesKey = JSON.stringify(lightingCapabilities)
      if (devicesKey !== builtDevices) { builtDevices = devicesKey; devices = lightingCapabilities; buildDeviceCards() }
      const deviceStates: Dict = current.lighting?.Devices ?? {}
      for (const card of deviceCards.querySelectorAll<HTMLElement>('[data-dev]')) {
        updateDeviceCard(card, devices[card.dataset.dev!], deviceStates[card.dataset.dev!])
      }
      if (lightingCapabilities.keyboard) paintKeyboard(keyboard, deviceStates.keyboard, lightingCapabilities.keyboard)
      else setKeyboardLit(keyboard, !!keyboardState.on)
    },
  }
}
