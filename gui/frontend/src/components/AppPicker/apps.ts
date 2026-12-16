// The applications App Sync can match, as the Go side (gui/internal/apps)
// scans them: each one maps to the process names App Sync looks for; a
// scenario stores only those names. Shared by the Apps field, the picker
// dialog and the pages that say which app applied the active scenario.
import { apps } from '../../../wailsjs/go/models'
import { App, elementFrom, escapeHtml } from '../../core'
import { lang, t } from '../../i18n'
import { icon } from '../../icons'
import './apps.css'

let installedScan: Promise<apps.Entry[]> | null = null
let installedScanLang = ''
let lastInstalled: apps.Entry[] = [] // the last scan, for synchronous lookups

/** The installed apps (one scan per language, or a new one with isFresh). */
export function loadInstalledApps(isFresh = false): Promise<apps.Entry[]> {
  if (!installedScan || isFresh || installedScanLang !== lang()) {
    installedScanLang = lang()
    installedScan = App.InstalledApps(lang()).catch(() => []).then(list => (lastInstalled = list))
  }
  return installedScan
}

// What the daemon stores (scenarios.NormalizeApp): the basename, lower case.
export const normalizeAppName = (name: string) => name.trim().replace(/^.*[/\\]/, '').toLowerCase()

export const isSameApp = (first: string, second: string) => first.replace(/\.exe$/, '') === second.replace(/\.exe$/, '')
export const findEntry = (list: apps.Entry[], name: string) => list.find(entry => entry.match.some(match => isSameApp(match, name)))
export const foldText = (text: string) => text.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase()
export const fallbackIconFor = (name: string) => (name.endsWith('.exe') ? 'game' : 'apps')

export function appIconHtml(src: string | undefined, fallbackIcon: string): string {
  return src
    ? `<img class="app-icon" src="${escapeHtml(src)}" alt="" loading="lazy" draggable="false" data-fallback="${fallbackIcon}">`
    : `<span class="app-icon placeholder">${icon(fallbackIcon)}</span>`
}

/** A broken icon file under root falls back to the placeholder. */
export function replaceBrokenIcons(root: HTMLElement) {
  root.addEventListener('error', e => {
    const image = e.target as HTMLImageElement
    if (image.tagName !== 'IMG') return
    image.replaceWith(elementFrom(`<span class="${image.className} placeholder">${icon(image.dataset.fallback ?? 'apps')}</span>`))
  }, true)
}

/** How the active scenario came to be: the app App Sync saw (its icon and name), or by hand. */
export function appSourceHtml(app: string, isShort = false): string {
  if (!app) return escapeHtml(t(isShort ? 'scn.by_hand_short' : 'scn.by_hand'))
  if (!installedScan) loadInstalledApps()
  const entry = findEntry(lastInstalled, normalizeAppName(app))
  return t(isShort ? 'scn.by_app_short' : 'scn.by_app', `${appIconHtml(entry?.icon, fallbackIconFor(app))}<b>${escapeHtml(entry?.name ?? app)}</b>`)
}
