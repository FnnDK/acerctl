import './style.css'
import { App, caps, el, esc, onSample, onState, profileName, profiles, start, state, type State } from './core'
import { lang, savedLang, setLang, t, type Lang } from './i18n'
import { icon, mark } from './icons'
import type { Page } from './widgets'
import { titlebar } from './titlebar'
import { openSetup, setupPending } from './setup'
import { appName, brand } from './flavor'
import { home } from './pages/home'
import { monitor } from './pages/monitor'
import { fans } from './pages/fans'
import { lighting } from './pages/lighting'
import { battery } from './pages/battery'
import { scenarios } from './pages/scenarios'
import { settings } from './pages/settings'

setLang((() => { try { return (localStorage.getItem('lang') ?? '') as never } catch { return '' as never } })())
// The language lives in ~/.config/acerctl/settings.json, shared with the tray;
// localStorage only avoids a flash at startup. A choice saved only in
// localStorage (before it moved to settings.json) is carried over.
App.Lang().then(cfg => {
  const local = savedLang()
  if (!cfg && local) App.SetLang(local).catch(() => {})
  else if (cfg !== local) { setLang(cfg as Lang | ''); location.reload() }
}).catch(() => {})

const NAV: { id: string, icon: string, make: () => Page, show?: () => boolean }[] = [
  { id: 'home', icon: 'home', make: home },
  { id: 'monitor', icon: 'monitor', make: monitor },
  { id: 'fans', icon: 'fan', make: fans, show: () => !!state.system?.Capabilities?.fans },
  { id: 'lighting', icon: 'light', make: lighting, show: () => !!caps().kbd_backlight || !!caps().lighting },
  { id: 'battery', icon: 'battery', make: battery },
  // a scenario combines mode, fans and keyboard: nothing to save without them
  { id: 'scenarios', icon: 'scenarios', make: scenarios, show: () => profiles().length > 0 || !!caps().fans || !!caps().kbd_backlight },
  { id: 'settings', icon: 'settings', make: settings },
]

const app = document.getElementById('app')!
app.append(el(`<nav class="sidebar">
  ${NAV.map(n => `<button class="nav-item" data-nav="${n.id}">${icon(n.icon)}<span>${t('nav.' + n.id)}</span></button>`).join('')}
  <div class="sidebar-foot">
    <div class="pill" data-mode-pill></div>
    <div class="pill" data-power-pill></div>
    <button class="pill upd hidden" data-update-pill></button>
  </div>
</nav>`))
const main = el('<main></main>')
app.append(main)
document.title = appName
titlebar(app, `<div class="brand">${mark}<div><b>${brand}</b><span>${t('app.tagline')}</span></div></div>`)

const pages = new Map<string, Page>()
NAV.forEach(n => pages.set(n.id, n.make()))
let current = ''

function go(id: string) {
  if (!pages.has(id)) id = 'home'
  current = id
  try { localStorage.setItem('page', id) } catch { /* no storage */ }
  document.querySelectorAll<HTMLElement>('[data-nav]').forEach(b => b.classList.toggle('active', b.dataset.nav === id))
  main.replaceChildren(pages.get(id)!.el)
  main.scrollTop = 0
  pages.get(id)!.update(state)
  pages.get(id)!.shown?.()
  monitorPolicy()
}

document.querySelector('.sidebar')!.addEventListener('click', e => {
  const b = (e.target as HTMLElement).closest('[data-nav]') as HTMLElement | null
  if (b) go(b.dataset.nav!)
})

// Samples only while a live page is on screen: without subscribers the
// daemon does not sample at all.
let monWant = -1
function monitorPolicy() {
  const want = state.connected && !document.hidden && pages.get(current)?.live ? 1000 : 0
  if (want !== monWant) { monWant = want; App.Monitor(want) }
}
document.addEventListener('visibilitychange', monitorPolicy)

// ---- connection overlay ----
const overlay = el(`<div class="overlay hidden"><div class="box">
  ${mark}
  <h2 style="margin:6px 0 0">${t('conn.title')}</h2>
  <p class="muted" style="margin:0">${t('conn.hint')} <code>systemctl status acerd</code></p>
  <p class="small faint" data-err style="margin:0"></p>
  <p class="small muted" style="margin:0">${t('conn.retry')}</p>
</div></div>`)
document.body.append(overlay)

function chrome(s: State) {
  overlay.classList.toggle('hidden', s.connected)
  overlay.querySelector('[data-err]')!.textContent = s.error ?? ''
  for (const n of NAV) {
    const b = document.querySelector(`[data-nav="${n.id}"]`) as HTMLElement
    b.classList.toggle('hidden', !!n.show && !n.show())
  }
  const m = s.mode ?? {}
  const mp = document.querySelector('[data-mode-pill]') as HTMLElement
  mp.innerHTML = m.Current ? `${icon('gauge')}<b>${esc(profileName(m.Current))}</b>${s.scenarios?.Active ? `<span>· ${esc(s.scenarios.Active)}</span>` : ''}` : ''
  mp.classList.toggle('hidden', !m.Current)
  const pp = document.querySelector('[data-power-pill]') as HTMLElement
  pp.innerHTML = m.PowerSource ? `${icon(m.PowerSource === 'ac' ? 'plug' : 'battery')}<b class="num">${m.BatteryPercent ?? '–'} %</b><span>${m.PowerSource === 'ac' ? t('power.ac') : t('power.battery')}</span>` : ''
  pp.classList.toggle('hidden', !m.PowerSource)
  // a new release, an update in progress or waiting for a restart
  const u = s.update ?? {}
  const up = document.querySelector('[data-update-pill]') as HTMLElement
  const txt = u.State === 'downloading' || u.State === 'installing' ? t('upd.pill_busy')
    : u.State === 'reboot' ? t('upd.pill_reboot')
    : u.State === 'done' ? t('upd.pill_done')
    : u.Available ? t('upd.pill', u.Latest) : ''
  up.innerHTML = txt ? `${icon('refresh')}<b>${esc(txt)}</b>` : ''
  up.classList.toggle('hidden', !txt)
}
document.querySelector('[data-update-pill]')!.addEventListener('click', () => go('settings'))

let setupShown = false
onState(s => {
  chrome(s)
  // once per start, while acerd reports something to do
  if (s.connected && !setupShown && setupPending()) { setupShown = true; openSetup() }
  if (current) {
    const nav = NAV.find(n => n.id === current)
    if (nav?.show && !nav.show()) go('home')
    else pages.get(current)!.update(s)
  }
  monitorPolicy()
})
onSample(x => { pages.get(current)?.sample?.(x) })

document.documentElement.lang = lang() === 'pt' ? 'pt-BR' : 'en'
start()
// #page in the URL opens that page (and follows later changes).
window.addEventListener('hashchange', () => go(location.hash.slice(1)))
go(location.hash.slice(1) || (() => { try { return localStorage.getItem('page') ?? 'home' } catch { return 'home' } })())
