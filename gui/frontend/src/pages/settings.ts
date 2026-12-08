import { App, act, caps, el, esc, setText, state, switchHtml, useF, type State } from '../core'
import { openSetup, setupItems, setupPending } from '../setup'
import { lang, savedLang, setLang, t, type Lang } from '../i18n'
// App icon, same file the installer puts in the icon theme.
import iconNitro from '../../../../assets/logo/n-icon-cut.svg'
import iconAcer from '../../../../assets/logo/a-icon-cut.svg'
import iconPredator from '../../../../assets/logo/p-icon-cut.svg'
import { appName, flavor } from '../flavor'
import { BrowserOpenURL } from '../../wailsjs/runtime/runtime'

const appIcon = { nitro: iconNitro, predator: iconPredator, acer: iconAcer }[flavor]
import type { Page } from '../widgets'

export function settings(): Page {
  const root = el(`<section>
    <div class="page-head"><div><h1>${t('set.title')}</h1><p>${t('set.sub')}</p></div></div>
    <div class="card" data-machine>
      <h2>${t('set.machine')}</h2>
      <div class="setting" data-usb-row><div class="label"><b>${t('set.usb')}</b><span>${t('set.usb_hint')}</span></div><div class="seg" data-usb></div></div>
      <div class="setting" data-key-row><div class="label"><b>${t('set.key')}</b><span>${t('set.key_hint')}</span></div>
        <div class="seg" data-key><button data-k="app">${t('set.key_app')}</button><button data-k="cycle">${t('set.key_cycle')}</button></div></div>
      <div class="setting"><div class="label"><b>${t('set.reload')}</b><span>${t('set.reload_hint')}</span></div><button class="btn" data-reload>${t('set.reload')}</button></div>
      <div class="setting hidden" data-setup-row><div class="label"><b>${t('set.setup')}</b><span data-setup-hint></span></div><button class="btn" data-setup>${t('set.setup_open')}</button></div>
    </div>
    <div class="card mt">
      <h2>${t('set.app')}</h2>
      <div class="setting"><div class="label"><b>${t('set.units')}</b></div><div class="seg" data-units><button data-u="C">°C</button><button data-u="F">°F</button></div></div>
      <div class="setting"><div class="label"><b>${t('set.lang')}</b></div><div class="seg" data-lang><button data-l="">${t('set.lang_auto')}</button><button data-l="pt">Português</button><button data-l="en">English</button></div></div>
      <div class="setting"><div class="label"><b>${t('set.tray')}</b><span>${t('set.tray_hint')}</span></div>${switchHtml('data-tray', false)}</div>
      <div class="setting"><div class="label"><b>${t('set.autostart')}</b><span>${t('set.autostart_hint')}</span></div>${switchHtml('data-autostart', false)}</div>
    </div>
    <div class="card mt hidden" data-upd-card>
      <h2>${t('set.updates')}</h2>
      <div class="setting"><div class="label"><b data-upd-title></b><span data-upd-hint style="white-space:pre-wrap"></span></div>
        <div class="row" style="gap:8px;flex:none">
          <button class="btn ghost hidden" data-upd-notes>${t('upd.notes')}</button>
          <button class="btn hidden" data-upd-check>${t('upd.check')}</button>
          <button class="btn primary hidden" data-upd-apply>${t('upd.apply')}</button>
          <button class="btn primary hidden" data-upd-relaunch>${t('upd.relaunch')}</button>
          <button class="btn primary hidden" data-upd-reboot>${t('upd.reboot_now')}</button>
        </div></div>
      <div class="setting"><div class="label"><b>${t('upd.auto')}</b><span>${t('upd.auto_hint')}</span></div>${switchHtml('data-upd-auto', true)}</div>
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

  const usb = root.querySelector('[data-usb]') as HTMLElement
  let usbKey = ''
  usb.onclick = e => {
    const b = (e.target as HTMLElement).closest('button') as HTMLButtonElement | null
    if (b && !b.classList.contains('on')) act(App.SetUsbCharging(Number(b.dataset.p)))
  }
  ;(root.querySelector('[data-reload]') as HTMLElement).onclick = () => act(App.Reload(), t('done'))
  ;(root.querySelector('[data-setup]') as HTMLElement).onclick = () => openSetup()

  const units = root.querySelector('[data-units]') as HTMLElement
  const markUnits = () => units.querySelectorAll<HTMLElement>('button').forEach(b => b.classList.toggle('on', (b.dataset.u === 'F') === useF()))
  units.onclick = e => {
    const b = (e.target as HTMLElement).closest('button') as HTMLButtonElement | null
    if (!b) return
    try { localStorage.setItem('units', b.dataset.u!) } catch { /* no storage */ }
    markUnits()
  }
  markUnits()

  const langSeg = root.querySelector('[data-lang]') as HTMLElement
  langSeg.querySelectorAll<HTMLElement>('button').forEach(b => b.classList.toggle('on', b.dataset.l === savedLang()))
  langSeg.onclick = e => {
    const b = (e.target as HTMLElement).closest('button') as HTMLButtonElement | null
    if (!b || b.dataset.l === savedLang()) return
    const l = b.dataset.l as Lang | ''
    // settings.json carries it to the tray; localStorage is the startup cache
    App.SetLang(l).catch(() => {}).finally(() => { setLang(l); location.reload() })
  }

  const key = root.querySelector('[data-key]') as HTMLElement
  key.onclick = e => {
    const b = (e.target as HTMLElement).closest('button') as HTMLButtonElement | null
    if (b && !b.classList.contains('on')) act(App.SetSenseKey(b.dataset.k!))
  }
  const tray = root.querySelector('[data-tray]') as HTMLInputElement
  App.TrayShown().then(v => { tray.checked = v })
  tray.onchange = async () => { const want = tray.checked; if (!(await act(App.SetTrayShown(want)))) tray.checked = !want }

  const auto = root.querySelector('[data-autostart]') as HTMLInputElement
  App.Autostart().then(v => { auto.checked = v })
  auto.onchange = async () => { const want = auto.checked; if (!(await act(App.SetAutostart(want)))) auto.checked = !want }

  const upd = (sel: string) => root.querySelector(sel) as HTMLElement
  upd('[data-upd-check]').onclick = () => act(App.CheckUpdate())
  upd('[data-upd-apply]').onclick = () => act(App.ApplyUpdate())
  upd('[data-upd-relaunch]').onclick = () => act(App.Relaunch())
  upd('[data-upd-reboot]').onclick = () => act(App.Reboot())
  upd('[data-upd-notes]').onclick = () => { const u = state.update?.URL; if (u) BrowserOpenURL(u) }
  const updAuto = upd('[data-upd-auto]') as HTMLInputElement
  updAuto.onchange = async () => { const want = updAuto.checked; if (!(await act(App.SetUpdateAutoCheck(want)))) updAuto.checked = !want }

  // the Updates card from Update (docs/api-dbus.md); hidden with an older daemon
  function updateCard(s: State) {
    const u = s.update
    upd('[data-upd-card]').classList.toggle('hidden', !u)
    if (!u) return
    const installed = s.system?.Version ?? ''
    const checked = u.LastCheck ? new Date(u.LastCheck * 1000).toLocaleString(lang() === 'pt' ? 'pt-BR' : 'en', { dateStyle: 'short', timeStyle: 'short' }) : ''
    let title: string, hint = ''
    const show = { notes: false, check: false, apply: false, relaunch: false, reboot: false }
    switch (u.State) {
      case 'checking': title = t('upd.checking'); break
      case 'downloading': title = t('upd.downloading', u.Latest, u.Detail); break
      case 'installing': title = t('upd.installing', u.Detail); hint = t('upd.installing_hint'); break
      case 'done': title = t('upd.done', u.Detail); hint = t('upd.done_hint'); show.relaunch = true; break
      case 'reboot': title = t('upd.reboot', u.Detail); hint = t('upd.reboot_hint'); show.reboot = true; break
      case 'failed':
        title = t('upd.failed'); hint = u.Detail
        show.apply = u.Available && !!u.Manager; show.check = !show.apply; break
      default:
        if (u.Available) {
          title = t('upd.available', u.Latest)
          hint = u.Manager ? t('upd.available_hint', installed, u.Manager) : t('upd.script_hint', installed)
          show.apply = !!u.Manager; show.notes = !!u.URL
        } else {
          title = t('upd.uptodate')
          hint = checked ? t('upd.uptodate_hint', installed, checked) : t('upd.never', installed)
        }
        show.check = !show.apply
    }
    setText(root, '[data-upd-title]', title)
    setText(root, '[data-upd-hint]', hint)
    for (const [k, on] of Object.entries(show)) upd(`[data-upd-${k}]`).classList.toggle('hidden', !on)
    updAuto.checked = !!u.AutoCheck
  }

  return {
    el: root,
    live: false,
    update(s) {
      updateCard(s)
      const vals: number[] = caps().usb_charging ?? []
      root.querySelector('[data-usb-row]')!.classList.toggle('hidden', !vals.length)
      const k = JSON.stringify(vals)
      if (k !== usbKey) {
        usbKey = k
        usb.innerHTML = vals.map(v => `<button data-p="${v}">${v === 0 ? t('set.usb_off') : t('set.usb_until', v)}</button>`).join('')
      }
      usb.querySelectorAll<HTMLElement>('button').forEach(b => b.classList.toggle('on', Number(b.dataset.p) === s.battery?.UsbCharging))

      root.querySelector('[data-setup-row]')!.classList.toggle('hidden', !setupItems().length)
      setText(root, '[data-setup-hint]', setupPending() ? t('set.setup_pending') : t('set.setup_reboot'))

      root.querySelector('[data-key-row]')!.classList.toggle('hidden', !caps().sense_key)
      // without thermal profiles the key can only open the app
      key.querySelector('[data-k="cycle"]')!.classList.toggle('hidden', !caps().profiles?.length)
      key.querySelectorAll<HTMLElement>('button').forEach(b => b.classList.toggle('on', b.dataset.k === s.system?.SenseKey))

      const sys = s.system ?? {}, md = sys.Model ?? {}
      setText(root, '[data-version]', sys.Version ? `acerd ${sys.Version}` : '')
      // acerd reports "absent", "loaded" or the module's version (loaded too)
      const modState = (v: string) => v === 'absent'
        ? `<span class="badge">${t('set.absent')}</span>`
        : `<span class="badge ok">${t('set.loaded')}</span>${v === 'loaded' ? '' : `<span class="faint num">${esc(v)}</span>`}`
      const mods = `<div class="mods">${Object.entries<string>(md.modules ?? {}).map(([n, v]) => `<span>${esc(n)} ${modState(v)}</span>`).join('')}</div>`
      const rows: [string, string][] = [
        [t('set.model'), esc([md.vendor, md.product].filter(Boolean).join(' '))],
        [t('set.bios'), esc(md.bios ?? '')],
        [t('set.kernel'), esc(md.kernel ?? '')],
        [t('set.modules'), mods],
      ]
      // the PPD only matters with firmware modes; older daemons lack Mode.PPD
      const mode = s.mode ?? {}
      if (caps().profiles?.length && 'PPD' in mode) {
        const ppd = mode.PPD
          ? `<span class="badge ok">${t('set.ppd_on')}</span><span class="faint">${esc(mode.PPD)}</span>`
          : `<span class="badge warn">${t('set.ppd_off')}</span><span class="faint">${t('set.ppd_none')}</span>`
        rows.push([t('set.ppd'), `<div class="mods"><span>${ppd}</span></div>`])
      }
      const html = rows.map(([k, v]) => `<tr><td class="muted">${k}</td><td>${v || '–'}</td></tr>`).join('')
      const tb = root.querySelector('[data-about]')!
      if (tb.innerHTML !== html) tb.innerHTML = html
    },
  }
}
