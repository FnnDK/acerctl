import './style.css'
import { App, capabilities, elementFrom, escapeHtml, find, onSample, onStateChange, profileLabel, profiles, startStateSync, state, type State } from './core'
import { lang, savedLang, setLang, t, type Lang } from './i18n'
import { icon, mark } from './icons'
import type { Page } from './pages/page'
import { titlebar } from './titlebar'
import { isSetupPending, openSetup } from './setup'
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

const NAV: { id: string, icon: string, create: () => Page, isShown?: () => boolean }[] = [
  { id: 'home', icon: 'home', create: home },
  { id: 'monitor', icon: 'monitor', create: monitor },
  { id: 'fans', icon: 'fan', create: fans, isShown: () => !!state.system?.Capabilities?.fans },
  { id: 'lighting', icon: 'light', create: lighting, isShown: () => !!capabilities().kbd_backlight || !!capabilities().lighting },
  { id: 'battery', icon: 'battery', create: battery },
  // a scenario combines mode, fans and keyboard: nothing to save without them
  { id: 'scenarios', icon: 'scenarios', create: scenarios, isShown: () => profiles().length > 0 || !!capabilities().fans || !!capabilities().kbd_backlight },
  { id: 'settings', icon: 'settings', create: settings },
]

const app = document.getElementById('app')!
app.append(elementFrom(`<nav class="sidebar">
  ${NAV.map(entry => `<button class="nav-item" data-nav="${entry.id}">${icon(entry.icon)}<span>${t('nav.' + entry.id)}</span></button>`).join('')}
  <div class="sidebar-foot">
    <div class="pill" data-mode-pill></div>
    <div class="pill" data-power-pill></div>
    <button class="pill upd hidden" data-update-pill></button>
  </div>
</nav>`))
const pageHost = elementFrom('<main></main>')
app.append(pageHost)
document.title = appName
titlebar(app, `<div class="brand">${mark}<div><b>${brand}</b><span>${t('app.tagline')}</span></div></div>`)

const pages = new Map<string, Page>()
NAV.forEach(entry => pages.set(entry.id, entry.create()))
let currentPageId = ''

function showPage(id: string) {
  if (!pages.has(id)) id = 'home'
  currentPageId = id
  try { localStorage.setItem('page', id) } catch { /* no storage */ }
  document.querySelectorAll<HTMLElement>('[data-nav]').forEach(navButton => navButton.classList.toggle('active', navButton.dataset.nav === id))
  const page = pages.get(id)!
  pageHost.replaceChildren(page.element)
  pageHost.scrollTop = 0
  page.update(state)
  page.onShown?.()
  updateSamplingRate()
}

find(document, '.sidebar').addEventListener('click', e => {
  const navButton = (e.target as HTMLElement).closest<HTMLElement>('[data-nav]')
  if (navButton) showPage(navButton.dataset.nav!)
})

// Samples only while a live page is on screen: without subscribers the
// daemon does not sample at all.
let samplingInterval = -1
function updateSamplingRate() {
  const wantedInterval = state.connected && !document.hidden && pages.get(currentPageId)?.isLive ? 1000 : 0
  if (wantedInterval !== samplingInterval) { samplingInterval = wantedInterval; App.Monitor(wantedInterval) }
}
document.addEventListener('visibilitychange', updateSamplingRate)

// ---- connection overlay ----
const overlay = elementFrom(`<div class="overlay hidden"><div class="box">
  ${mark}
  <h2 style="margin:6px 0 0">${t('conn.title')}</h2>
  <p class="muted" style="margin:0">${t('conn.hint')} <code>systemctl status acerd</code></p>
  <p class="small faint" data-err style="margin:0"></p>
  <p class="small muted" style="margin:0">${t('conn.retry')}</p>
</div></div>`)
document.body.append(overlay)

function renderChrome(current: State) {
  overlay.classList.toggle('hidden', current.connected)
  find(overlay, '[data-err]').textContent = current.error ?? ''
  for (const entry of NAV) find(document, `[data-nav="${entry.id}"]`).classList.toggle('hidden', !!entry.isShown && !entry.isShown())
  const mode = current.mode ?? {}
  const modePill = find(document, '[data-mode-pill]')
  modePill.innerHTML = mode.Current ? `${icon('gauge')}<b>${escapeHtml(profileLabel(mode.Current))}</b>${current.scenarios?.Active ? `<span>· ${escapeHtml(current.scenarios.Active)}</span>` : ''}` : ''
  modePill.classList.toggle('hidden', !mode.Current)
  const powerPill = find(document, '[data-power-pill]')
  powerPill.innerHTML = mode.PowerSource ? `${icon(mode.PowerSource === 'ac' ? 'plug' : 'battery')}<b class="num">${mode.BatteryPercent ?? '–'} %</b><span>${mode.PowerSource === 'ac' ? t('power.ac') : t('power.battery')}</span>` : ''
  powerPill.classList.toggle('hidden', !mode.PowerSource)
  // a new release, an update in progress or waiting for a restart
  const update = current.update ?? {}
  const updatePill = find(document, '[data-update-pill]')
  const updateText = update.State === 'downloading' || update.State === 'installing' ? t('upd.pill_busy')
    : update.State === 'reboot' ? t('upd.pill_reboot')
    : update.State === 'done' ? t('upd.pill_done')
    : update.Available ? t('upd.pill', update.Latest) : ''
  updatePill.innerHTML = updateText ? `${icon('refresh')}<b>${escapeHtml(updateText)}</b>` : ''
  updatePill.classList.toggle('hidden', !updateText)
}
find(document, '[data-update-pill]').addEventListener('click', () => showPage('settings'))

let hasShownSetup = false
onStateChange(current => {
  renderChrome(current)
  // once per start, while acerd reports something to do
  if (current.connected && !hasShownSetup && isSetupPending()) { hasShownSetup = true; openSetup() }
  if (currentPageId) {
    const entry = NAV.find(candidate => candidate.id === currentPageId)
    if (entry?.isShown && !entry.isShown()) showPage('home')
    else pages.get(currentPageId)!.update(current)
  }
  updateSamplingRate()
})
onSample(sample => { pages.get(currentPageId)?.showSample?.(sample) })

document.documentElement.lang = lang() === 'pt' ? 'pt-BR' : 'en'
startStateSync()
// #page in the URL opens that page (and follows later changes).
window.addEventListener('hashchange', () => showPage(location.hash.slice(1)))
showPage(location.hash.slice(1) || (() => { try { return localStorage.getItem('page') ?? 'home' } catch { return 'home' } })())
