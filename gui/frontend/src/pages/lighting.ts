import { BrowserOpenURL } from '../../wailsjs/runtime/runtime'
import { App, capabilities, elementFrom, find, runAction, setHidden, showToast, type Dict, type State } from '../core'
import { isColorPickerOpen, mountColorPickers } from '../components/ColorPicker'
import { isDropdownFocused, mountDropdowns } from '../components/Dropdown'
import { Keyboard, paintKeyboard, setKeyboardLit } from '../components/Keyboard'
import { LaptopBack, paintLaptopBack, type LaptopPart } from '../components/LaptopBack'
import { bindSegmentedControl, SegmentedControl, type SegmentedControlHandle } from '../components/SegmentedControl'
import { bindSlider, Slider, type SliderControl } from '../components/Slider'
import { colorAt, colorCount, defaultLightState, setEffectPreview, type LightDevice } from '../lightDevice'
import { t } from '../i18n'
import { icon } from '../icons'
import type { Page } from './page'

// how to run the lighting test that turns lighting changes on (acerd's lighting_locked)
const lightingTestURL = 'https://github.com/FnnDK/acerctl/blob/main/docs/hardware-reports.md#lighting-test'

const deviceLabel = (id: string) => (t('light.dev.' + id) === 'light.dev.' + id ? id : t('light.dev.' + id))

function paintSwatch(swatch: HTMLElement, lightState: Dict | undefined, device: LightDevice) {
  const colors: string[] = lightState?.colors ?? []
  const brightness = (lightState?.brightness ?? 0) / 100
  swatch.style.background = !lightState || brightness === 0 ? '' : colors.length === 0
    ? `linear-gradient(90deg, ${[0, 0.4, 0.8, 1].map(position => colorAt(position, lightState)).join(', ')})` // turns with the effect
    : colors.length > 1 ? `linear-gradient(90deg, ${colors.join(', ')})` : colors[0]
  swatch.style.opacity = lightState ? String(0.3 + 0.7 * brightness) : ''
  setEffectPreview(swatch, lightState, device)
}

function deviceSectionHtml(id: string, device: LightDevice): string {
  return `<div class="light-section" data-dev="${id}">
    <h2>${deviceLabel(id)}<span class="spacer"></span><span class="swatch ${id === 'logo' ? 'dot' : 'bar'}" data-swatch></span></h2>
    <div class="setting"><div class="label"><b>${t('light.effect')}</b></div>
      <select data-effect>${device.effects.map(effect => `<option value="${effect}">${t('fx.' + effect)}</option>`).join('')}</select></div>
    <div class="setting" data-row="color"><div class="label"><b>${t('light.color')}</b><span data-colorhint></span></div><div class="colors" data-colors></div></div>
    <div class="setting" data-row="speed"><div class="label"><b>${t('light.speed')}</b></div>${Slider({ attr: 'data-speed', min: device.speed[0], max: device.speed[1], className: 'light-slider' })}</div>
    <div class="setting" data-row="direction"><div class="label"><b>${t('light.direction')}</b></div>
      ${SegmentedControl('data-dirs', device.directions.map(direction => ({ value: direction, label: t('light.dir.' + direction) })))}</div>
    <div class="setting"><div class="label"><b>${t('light.brightness')}</b></div>${Slider({ attr: 'data-bright', min: 0, max: 100, className: 'light-slider' })}</div>
    ${device.readback ? '' : `<p class="muted small" data-noreadback></p>`}
  </div>`
}

interface DeviceControls { directions: SegmentedControlHandle, speed: SliderControl, brightness: SliderControl }

export function lighting(): Page {
  const root = elementFrom(`<section>
    <div class="page-head"><div><h1>${t('light.title')}</h1><p data-sub></p></div></div>
    <div class="note warn light-locked hidden" data-locked>${icon('info')}<span><b>${t('light.locked_title')}.</b> ${t('light.locked_note')}</span>
      <button class="btn sm" type="button" data-locked-guide>${t('light.locked_guide')}</button></div>
    <div class="light-group" data-keyboard-group>
      <div class="light-art" data-art>${Keyboard(false)}</div>
      <div class="card light-card">
        <div class="light-section" data-single>
          <div class="setting"><div class="label"><b>${t('light.state')}</b><span>${t('light.state_hint')}</span></div><span class="badge" data-on></span></div>
          <div class="setting"><div class="label"><b>${t('light.timeout')}</b><span>${t('light.timeout_hint')}</span></div>${SegmentedControl('data-timeouts')}</div>
        </div>
        <div data-devs="keyboard"></div>
      </div>
    </div>
    <div class="light-group hidden" data-chassis-group>
      <div class="light-art" data-back></div>
      <div data-devs="chassis"></div>
    </div>
  </section>`)
  const keyboardGroup = find(root, '[data-keyboard-group]'), keyboardArt = find(root, '[data-art]')
  const chassisGroup = find(root, '[data-chassis-group]'), laptopArt = find(root, '[data-back]')
  let laptopBack: SVGElement | null = null
  const backParts: LaptopPart[] = ['logo', 'lightbar']
  let keyboard = find<SVGElement>(keyboardArt, '.keyboard')
  let hasBuiltNumpad = false
  const timeouts = bindSegmentedControl(find(root, '[data-timeouts]'), seconds => runAction(App.SetKeyboardTimeout(Number(seconds))))
  // each drawing over the settings of what it shows: the keyboard's card, then
  // a card per other device (logo, light bar) under the laptop seen from behind
  const keyboardSections = find(root, '[data-devs=keyboard]'), chassisSections = find(root, '[data-devs=chassis]')
  let builtTimeouts = '', builtDevices = ''
  let devices: Record<string, LightDevice> = {}
  const deviceControls = new Map<string, DeviceControls>()
  const zoneColorMemory: Record<string, string[]> = {} // last per-zone colours, kept across effect changes

  find(root, '[data-locked-guide]').addEventListener('click', () => BrowserOpenURL(lightingTestURL))
  let isLocked = false, shownState: State | undefined
  // While locked, acerd refuses changes (NotAllowed); the page says why in the
  // user's language and puts the controls back on what the lighting shows.
  const sendLight = (id: string, fields: Dict) => {
    if (!isLocked) {
      runAction(App.SetLight(id, fields))
      return
    }
    showToast(t('light.locked_title'), t('light.locked_toast'), 'error')
    const focused = document.activeElement as HTMLElement | null
    focused?.blur() // a focused dropdown keeps its choice otherwise
    if (shownState) page.update(shownState)
  }

  function buildDeviceSections() {
    keyboardSections.innerHTML = devices.keyboard ? deviceSectionHtml('keyboard', devices.keyboard) : ''
    // the other devices get a card each, the logo first
    const chassisIds = Object.keys(devices).filter(id => id !== 'keyboard')
      .sort((a, b) => Number(b === 'logo') - Number(a === 'logo'))
    chassisSections.innerHTML = chassisIds.map(id => `<div class="card light-card">${deviceSectionHtml(id, devices[id])}</div>`).join('')
    mountDropdowns(keyboardSections)
    mountDropdowns(chassisSections)
    deviceControls.clear()
    for (const section of root.querySelectorAll<HTMLElement>('[data-dev]')) {
      const id = section.dataset.dev!, device = devices[id]
      find(section, '[data-effect]').addEventListener('change', e => {
        const effect = (e.target as HTMLSelectElement).value
        const fields: Dict = { effect }
        if (colorCount(device, effect) > 1 && zoneColorMemory[id]?.length === device.zones) fields.colors = zoneColorMemory[id]
        sendLight(id, fields)
      })
      find(section, '[data-colors]').addEventListener('change', () => {
        sendLight(id, { colors: [...section.querySelectorAll<HTMLInputElement>('[data-colors] input')].map(input => input.value) })
      })
      deviceControls.set(id, {
        directions: bindSegmentedControl(find(section, '[data-dirs]'), direction => sendLight(id, { direction })),
        speed: bindSlider(find<HTMLInputElement>(section, '[data-speed]'), '', speed => sendLight(id, { speed })),
        brightness: bindSlider(find<HTMLInputElement>(section, '[data-bright]'), ' %', brightness => sendLight(id, { brightness })),
      })
    }
  }

  function updateDeviceSection(section: HTMLElement, device: LightDevice, lightState: Dict | undefined) {
    const id = section.dataset.dev!
    const shownState = lightState ?? defaultLightState(device)
    if (shownState.effect === 'static' && device.zones > 0 && shownState.colors?.length === device.zones) zoneColorMemory[id] = shownState.colors
    const effectSelect = find<HTMLSelectElement>(section, '[data-effect]')
    if (!isDropdownFocused(effectSelect)) effectSelect.value = shownState.effect

    const colorsNeeded = colorCount(device, shownState.effect)
    setHidden(section, '[data-row=color]', colorsNeeded === 0)
    const colorBox = find(section, '[data-colors]')
    if (colorBox.children.length !== colorsNeeded) {
      colorBox.innerHTML = Array.from({ length: colorsNeeded }, (_, zone) =>
        `<label class="color"><input type="color">${colorsNeeded > 1 ? `<span>${t('light.zone', zone + 1)}</span>` : ''}</label>`).join('')
      mountColorPickers(colorBox)
    }
    find(section, '[data-colorhint]').textContent = colorsNeeded > 1 ? t('light.zones_hint', colorsNeeded) : ''
    colorBox.querySelectorAll<HTMLInputElement>('input').forEach((input, zone) => {
      if (!isColorPickerOpen(input)) input.value = shownState.colors?.[zone] ?? shownState.colors?.[0] ?? '#ffffff'
    })

    const controls = deviceControls.get(id)!
    setHidden(section, '[data-row=speed]', !device.with_speed.includes(shownState.effect))
    setHidden(section, '[data-row=direction]', !device.with_direction.includes(shownState.effect))
    controls.directions.select(shownState.direction)
    controls.speed.showValue(shownState.speed ?? device.speed[0])
    controls.brightness.showValue(shownState.brightness ?? 0)
    paintSwatch(find(section, '[data-swatch]'), lightState, device)
    const noReadbackNote = section.querySelector('[data-noreadback]')
    if (noReadbackNote) noReadbackNote.textContent = lightState ? t('light.noreadback') : t('light.noreadback_unknown')
  }

  const page: Page = {
    element: root,
    isLive: true, // the daemon refreshes the on/off state while someone watches the Monitor
    update(current) {
      shownState = current
      isLocked = capabilities().lighting_locked === true
      setHidden(root, '[data-locked]', !isLocked)
      const backlight = capabilities().kbd_backlight
      const lightingCapabilities: Record<string, LightDevice> = capabilities().lighting ?? {}
      find(root, '[data-sub]').textContent = Object.keys(lightingCapabilities).some(id => id !== 'keyboard') ? t('light.sub_rgb') : t('light.sub')
      keyboardGroup.classList.toggle('hidden', !backlight && !lightingCapabilities.keyboard)
      const hasNumpad = capabilities().numpad === true // absent when the model name gives no screen size
      if (hasNumpad !== hasBuiltNumpad) {
        hasBuiltNumpad = hasNumpad
        keyboardArt.innerHTML = Keyboard(hasNumpad)
        keyboard = find<SVGElement>(keyboardArt, '.keyboard')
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
      if (devicesKey !== builtDevices) {
        builtDevices = devicesKey
        devices = lightingCapabilities
        buildDeviceSections()
        const hasLogo = !!devices.logo, hasLightBar = !!devices.lightbar
        laptopArt.innerHTML = hasLogo || hasLightBar ? LaptopBack('data-laptop-back', { hasLogo, hasLightBar }) : ''
        laptopBack = laptopArt.querySelector<SVGElement>('[data-laptop-back]')
        chassisGroup.classList.toggle('hidden', chassisSections.children.length === 0)
      }
      const deviceStates: Dict = current.lighting?.Devices ?? {}
      for (const section of root.querySelectorAll<HTMLElement>('[data-dev]')) {
        updateDeviceSection(section, devices[section.dataset.dev!], deviceStates[section.dataset.dev!])
      }
      if (lightingCapabilities.keyboard) paintKeyboard(keyboard, deviceStates.keyboard, lightingCapabilities.keyboard)
      else setKeyboardLit(keyboard, !!keyboardState.on)
      for (const part of backParts) {
        if (laptopBack && devices[part]) paintLaptopBack(laptopBack, part, deviceStates[part], devices[part])
      }
    },
  }
  return page
}
