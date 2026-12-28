import { App, capabilities, elementFrom, escapeHtml, find, isFahrenheit, runAction, setHidden, setText, state, type State } from '../core'
import { bindSegmentedControl, SegmentedControl } from '../components/SegmentedControl'
import { openReleaseList, openReleaseNotes } from '../components/ReleaseList'
import { bindSwitch, Switch } from '../components/Switch'
import { bindDeviceTestCard, DeviceTestCard } from '../deviceTest'
import { openSetup, setupItems, isSetupPending } from '../setup'
import { lang, savedLang, setLang, t, type Lang } from '../i18n'
// App icon, same file the installer puts in the icon theme.
import iconNitro from '../../../../assets/logo/n-icon-cut.svg'
import iconAcer from '../../../../assets/logo/a-icon-cut.svg'
import iconPredator from '../../../../assets/logo/p-icon-cut.svg'
import { appName, flavor } from '../flavor'
import { BrowserOpenURL } from '../../wailsjs/runtime/runtime'
import type { Page } from './page'

const appIcon = { nitro: iconNitro, predator: iconPredator, acer: iconAcer }[flavor]

// Settings the firmware only turns on or off (System.LcdOverdrive, System.BootSound):
// a switch row each, hidden where the firmware has none.
const FIRMWARE_SWITCHES = [
  { attr: 'data-overdrive', capability: 'lcd_overdrive', property: 'LcdOverdrive', text: 'set.overdrive', set: App.SetLcdOverdrive },
  { attr: 'data-boot', capability: 'boot_sound', property: 'BootSound', text: 'set.boot', set: App.SetBootSound },
]

export function settings(): Page {
  const root = elementFrom(`<section>
    <div class="page-head"><div><h1>${t('set.title')}</h1><p>${t('set.sub')}</p></div></div>
    <div class="card" data-machine>
      <h2>${t('set.machine')}</h2>
      <div class="setting" data-usb-row><div class="label"><b>${t('set.usb')}</b><span>${t('set.usb_hint')}</span></div>${SegmentedControl('data-usb')}</div>
      ${FIRMWARE_SWITCHES.map(setting => `<div class="setting" ${setting.attr}-row><div class="label"><b>${t(setting.text)}</b><span>${t(setting.text + '_hint')}</span></div>${Switch(setting.attr)}</div>`).join('')}
      <div class="setting" data-key-row><div class="label"><b>${t('set.key')}</b><span>${t('set.key_hint')}</span></div>
        ${SegmentedControl('data-key', [{ value: 'app', label: t('set.key_app') }, { value: 'cycle', label: t('set.key_cycle') }])}</div>
      <div class="setting" data-turbo-key-row><div class="label"><b>${t('set.turbo_key')}</b><span>${t('set.turbo_key_hint')}</span></div>
        ${SegmentedControl('data-turbo-key', [{ value: 'turbo', label: t('set.turbo_key_turbo') }, { value: 'cycle', label: t('set.turbo_key_cycle') }])}</div>
      <div class="setting"><div class="label"><b>${t('set.reload')}</b><span>${t('set.reload_hint')}</span></div><button class="btn" data-reload>${t('set.reload')}</button></div>
      <div class="setting hidden" data-setup-row><div class="label"><b>${t('set.setup')}</b><span data-setup-hint></span></div><button class="btn" data-setup>${t('set.setup_open')}</button></div>
    </div>
    ${DeviceTestCard('data-test')}
    <div class="card mt">
      <h2>${t('set.app')}</h2>
      <div class="setting"><div class="label"><b>${t('set.units')}</b></div>${SegmentedControl('data-units', [{ value: 'C', label: '°C' }, { value: 'F', label: '°F' }])}</div>
      <div class="setting"><div class="label"><b>${t('set.lang')}</b></div>
        ${SegmentedControl('data-lang', [{ value: '', label: t('set.lang_auto') }, { value: 'pt', label: 'Português' }, { value: 'en', label: 'English' }])}</div>
      <div class="setting"><div class="label"><b>${t('set.tray')}</b><span>${t('set.tray_hint')}</span></div>${Switch('data-tray')}</div>
      <div class="setting"><div class="label"><b>${t('set.autostart')}</b><span>${t('set.autostart_hint')}</span></div>${Switch('data-autostart')}</div>
    </div>
    <div class="card mt hidden" data-upd-card>
      <h2>${t('set.updates')}</h2>
      <div class="setting"><div class="label"><b data-upd-title></b><span data-upd-hint style="white-space:pre-wrap"></span>
          <button class="link-button" type="button" data-upd-versions>${t('upd.versions')}</button></div>
        <div class="row" style="gap:8px;flex:none">
          <button class="btn ghost hidden" data-upd-notes>${t('upd.notes')}</button>
          <button class="btn hidden" data-upd-check>${t('upd.check')}</button>
          <button class="btn primary hidden" data-upd-apply>${t('upd.apply')}</button>
          <button class="btn primary hidden" data-upd-relaunch>${t('upd.relaunch')}</button>
          <button class="btn primary hidden" data-upd-reboot>${t('upd.reboot_now')}</button>
        </div></div>
      <div class="setting"><div class="label"><b>${t('upd.auto')}</b><span>${t('upd.auto_hint')}</span></div>${Switch('data-upd-auto', true)}</div>
    </div>
    <div class="card mt">
      <h2>${t('set.about')}</h2>
      <div class="row" style="gap:16px;align-items:flex-start">
        <img src="${appIcon}" alt="" style="width:56px;height:56px;flex:none">
        <div class="stack" style="gap:6px">
          <div><b style="font-size:16px">${appName}</b> <span class="faint small" data-version></span></div>
          <table class="small" style="border-spacing:14px 3px;margin-left:-14px"><tbody data-about></tbody></table>
          <p class="small faint" style="margin:6px 0 0;max-width:640px">${t('set.disclaimer')}</p>
        </div>
      </div>
    </div>
  </section>`)

  // ---- this machine ----
  const usbCharging = bindSegmentedControl(find(root, '[data-usb]'), value => runAction(App.SetUsbCharging(Number(value))))
  let builtUsbLevels = ''
  const firmwareSwitches = FIRMWARE_SWITCHES.map(setting => {
    const checkbox = find<HTMLInputElement>(root, `[${setting.attr}]`)
    bindSwitch(checkbox, isOn => runAction(setting.set(isOn)))
    return { ...setting, checkbox }
  })
  const senseKey = bindSegmentedControl(find(root, '[data-key]'), value => runAction(App.SetSenseKey(value)))
  const turboKey = bindSegmentedControl(find(root, '[data-turbo-key]'), value => runAction(App.SetTurboKey(value)))
  find(root, '[data-reload]').onclick = () => runAction(App.Reload(), t('done'))
  const testCard = bindDeviceTestCard(find(root, '[data-test]'))
  find(root, '[data-setup]').onclick = () => openSetup()

  // ---- this app ----
  const units = bindSegmentedControl(find(root, '[data-units]'), value => {
    try { localStorage.setItem('units', value) } catch { /* no storage */ }
    units.select(value)
  })
  units.select(isFahrenheit() ? 'F' : 'C')
  const language = bindSegmentedControl(find(root, '[data-lang]'), value => {
    // settings.json carries it to the tray; localStorage is the startup cache
    App.SetLang(value).catch(() => {}).finally(() => { setLang(value as Lang | ''); location.reload() })
  })
  language.select(savedLang())

  const trayCheckbox = find<HTMLInputElement>(root, '[data-tray]')
  App.TrayShown().then(isShown => { trayCheckbox.checked = isShown })
  bindSwitch(trayCheckbox, isOn => runAction(App.SetTrayShown(isOn)))
  const autostartCheckbox = find<HTMLInputElement>(root, '[data-autostart]')
  App.Autostart().then(isEnabled => { autostartCheckbox.checked = isEnabled })
  bindSwitch(autostartCheckbox, isOn => runAction(App.SetAutostart(isOn)))

  // ---- updates ----
  const updateButton = (name: string) => find(root, `[data-upd-${name}]`)
  updateButton('check').onclick = () => runAction(App.CheckUpdate())
  updateButton('apply').onclick = () => runAction(App.ApplyUpdate())
  updateButton('relaunch').onclick = () => runAction(App.Relaunch())
  updateButton('reboot').onclick = () => runAction(App.Reboot())
  // the newest release's notes in a dialog; its page on GitHub when they cannot be read
  updateButton('notes').onclick = async () => {
    const latest = state.update?.Latest
    const release = await App.UpdateReleases().then(list => list.find(candidate => candidate.Version === latest), () => undefined)
    if (release) openReleaseNotes(release, BrowserOpenURL)
    else if (state.update?.URL) BrowserOpenURL(state.update.URL)
  }
  updateButton('versions').onclick = () => {
    const installed = state.system?.Version ?? ''
    openReleaseList({
      installedVersion: installed,
      canInstall: !!state.update?.Manager,
      cannotInstallNote: t('upd.script_hint', installed),
      loadReleases: () => App.UpdateReleases(),
      install: version => runAction(App.ApplyUpdateVersion(version)),
      openUrl: BrowserOpenURL,
      installOption: '--' + flavor,
    })
  }
  const autoCheckCheckbox = find<HTMLInputElement>(root, '[data-upd-auto]')
  bindSwitch(autoCheckCheckbox, isOn => runAction(App.SetUpdateAutoCheck(isOn)))

  // The Updates card from Update (docs/api-dbus.md); hidden with an older daemon.
  function renderUpdateCard(current: State) {
    const update = current.update
    setHidden(root, '[data-upd-card]', !update)
    if (!update) return
    const installed = current.system?.Version ?? ''
    const checkedAt = update.LastCheck ? new Date(update.LastCheck * 1000).toLocaleString(lang() === 'pt' ? 'pt-BR' : 'en', { dateStyle: 'short', timeStyle: 'short' }) : ''
    let title: string, hint = ''
    const shownButtons = { notes: false, check: false, apply: false, relaunch: false, reboot: false }
    switch (update.State) {
      case 'checking': title = t('upd.checking'); break
      case 'downloading': title = t('upd.downloading', update.Target || update.Latest, update.Detail); break
      case 'installing': title = t('upd.installing', update.Detail); hint = t('upd.installing_hint'); break
      case 'done': title = t('upd.done', update.Detail); hint = t('upd.done_hint'); shownButtons.relaunch = true; break
      case 'reboot': title = t('upd.reboot', update.Detail); hint = t('upd.reboot_hint'); shownButtons.reboot = true; break
      case 'failed':
        title = t('upd.failed'); hint = update.Detail
        shownButtons.apply = update.Available && !!update.Manager; shownButtons.check = !shownButtons.apply; break
      default:
        if (update.Available) {
          title = t('upd.available', update.Latest)
          hint = update.Manager ? t('upd.available_hint', installed, update.Manager) : t('upd.script_hint', installed)
          shownButtons.apply = !!update.Manager; shownButtons.notes = !!update.URL
        } else {
          title = t('upd.uptodate')
          hint = checkedAt ? t('upd.uptodate_hint', installed, checkedAt) : t('upd.never', installed)
        }
        shownButtons.check = !shownButtons.apply
    }
    setText(root, '[data-upd-title]', title)
    setText(root, '[data-upd-hint]', hint)
    for (const [name, isShown] of Object.entries(shownButtons)) updateButton(name).classList.toggle('hidden', !isShown)
    setHidden(root, '[data-upd-versions]', ['checking', 'downloading', 'installing'].includes(update.State))
    autoCheckCheckbox.checked = !!update.AutoCheck
  }

  // The About card: model, firmware, kernel, modules and the power-profiles daemon.
  function renderAbout(current: State) {
    const system = current.system ?? {}, model = system.Model ?? {}
    setText(root, '[data-version]', system.Version ? `acerd ${system.Version}` : '')
    // acerd reports "absent", "loaded" or the module's version (loaded too)
    const moduleState = (version: string) => version === 'absent'
      ? `<span class="badge">${t('set.absent')}</span>`
      : `<span class="badge ok">${t('set.loaded')}</span>${version === 'loaded' ? '' : `<span class="faint num">${escapeHtml(version)}</span>`}`
    const modules = `<div class="mods">${Object.entries<string>(model.modules ?? {}).map(([name, version]) => `<span>${escapeHtml(name)} ${moduleState(version)}</span>`).join('')}</div>`
    const rows: [string, string][] = [
      [t('set.model'), escapeHtml([model.vendor, model.product].filter(Boolean).join(' '))],
      [t('set.bios'), escapeHtml(model.bios ?? '')],
      [t('set.kernel'), escapeHtml(model.kernel ?? '')],
      [t('set.modules'), modules],
    ]
    // the PPD only matters with firmware modes; older daemons lack Mode.PPD
    const mode = current.mode ?? {}
    if (capabilities().profiles?.length && 'PPD' in mode) {
      const ppd = mode.PPD
        ? `<span class="badge ok">${t('set.ppd_on')}</span><span class="faint">${escapeHtml(mode.PPD)}</span>`
        : `<span class="badge warn">${t('set.ppd_off')}</span><span class="faint">${t('set.ppd_none')}</span>`
      rows.push([t('set.ppd'), `<div class="mods"><span>${ppd}</span></div>`])
    }
    const html = rows.map(([label, value]) => `<tr><td class="muted">${label}</td><td>${value || '–'}</td></tr>`).join('')
    const table = find(root, '[data-about]')
    if (table.innerHTML !== html) table.innerHTML = html
  }

  return {
    element: root,
    isLive: false,
    onShown: () => { testCard.refresh() },
    update(current) {
      renderUpdateCard(current)
      const usbLevels: number[] = capabilities().usb_charging ?? []
      setHidden(root, '[data-usb-row]', !usbLevels.length)
      const usbKey = JSON.stringify(usbLevels)
      if (usbKey !== builtUsbLevels) {
        builtUsbLevels = usbKey
        usbCharging.setOptions(usbLevels.map(level => ({ value: level, label: level === 0 ? t('set.usb_off') : t('set.usb_until', level) })))
      }
      usbCharging.select(current.battery?.UsbCharging)

      for (const setting of firmwareSwitches) {
        setHidden(root, `[${setting.attr}-row]`, !capabilities()[setting.capability])
        setting.checkbox.checked = !!current.system?.[setting.property]
      }

      setHidden(root, '[data-setup-row]', !setupItems().length)
      setText(root, '[data-setup-hint]', isSetupPending() ? t('set.setup_pending') : t('set.setup_reboot'))

      setHidden(root, '[data-key-row]', !capabilities().sense_key)
      // without thermal profiles the key can only open the app
      senseKey.setOptionHidden('cycle', !capabilities().profiles?.length)
      senseKey.select(current.system?.SenseKey)

      // shown once acerd has seen the key; without Turbo in the firmware it can only cycle
      setHidden(root, '[data-turbo-key-row]', !capabilities().turbo_key || !capabilities().profiles?.includes('performance'))
      turboKey.select(current.system?.TurboKey)

      renderAbout(current)
    },
  }
}
