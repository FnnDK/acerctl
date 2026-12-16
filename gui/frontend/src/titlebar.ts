// Title bar of the frameless window: drag to move, double click to maximize,
// window buttons in the desktop's order with the icon theme's own symbolic
// icons (both come from titlebar.go); own icons only as a fallback. Where the
// compositor decorates the window (bar.client false: KDE, LXQt) the row only
// holds the brand and the shell drops its margin, corners and shadow.

import { EventsOn, WindowSetTitle } from '../wailsjs/runtime/runtime'
import { appName } from './flavor'
import * as App from '../wailsjs/go/main/App'
import { elementFrom, escapeHtml } from './core'
import { t } from './i18n'

type Bar = { client: boolean, left: string[], right: string[], icons: Record<string, string> }

const fallback: Record<string, string> = {
  'window-minimize': '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><rect x="4" y="10" width="8" height="2" rx="1"/></svg>',
  'window-maximize': '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><path d="M4 3h8a1 1 0 0 1 1 1v8a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1zm1 2v6h6V5z"/></svg>',
  'window-restore': '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><path d="M5 5h6v6H5z" fill="none" stroke="#000" stroke-width="2"/></svg>',
  'window-close': '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><path d="m4 4 8 8m0-8-8 8" stroke="#000" stroke-width="2" stroke-linecap="round"/></svg>',
}

let bar: Bar = { client: true, left: [], right: ['minimize', 'maximize', 'close'], icons: {} }
let isMaximized = false
const WIN_MARGIN = 18 // --win-margin in style.css, winMargin in main.go

// The icon is used as a mask so it takes the button's text color, whatever
// fills the theme's SVG uses.
function iconMask(name: string): string {
  const svg = bar.icons[name] ?? fallback[name]
  return `url("data:image/svg+xml;utf8,${encodeURIComponent(svg)}")`
}

function buttonsHtml(names: string[] | null): string {
  return (names ?? []).map(name => {
    const icon = name === 'maximize' && isMaximized ? 'window-restore' : 'window-' + name
    return `<button class="tb-btn" data-win="${name}" title="${escapeHtml(t('win.' + name))}"><i style='-webkit-mask-image:${iconMask(icon)};mask-image:${iconMask(icon)}'></i></button>`
  }).join('')
}

export function titlebar(app: HTMLElement, brand: string) {
  const sideBar = elementFrom(`<div class="tb tb-side"><div class="tb-btns" data-left></div>${brand}</div>`)
  const mainBar = elementFrom(`<div class="tb tb-main"><div class="tb-btns" data-right></div></div>`)
  app.prepend(sideBar, mainBar)

  const renderButtons = () => {
    sideBar.querySelector('[data-left]')!.innerHTML = buttonsHtml(bar.left)
    mainBar.querySelector('[data-right]')!.innerHTML = buttonsHtml(bar.right)
  }
  const pressWindowButton = (e: MouseEvent) => {
    const button = (e.target as HTMLElement).closest<HTMLElement>('[data-win]')
    if (!button) return
    if (button.dataset.win === 'minimize') App.Minimise()
    if (button.dataset.win === 'maximize') App.ToggleMaximise()
    if (button.dataset.win === 'close') App.Close()
  }
  const toggleMaximizeOnDoubleClick = (e: MouseEvent) => { if (bar.client && !(e.target as HTMLElement).closest('button')) App.ToggleMaximise() }
  for (const titleBar of [sideBar, mainBar]) {
    titleBar.addEventListener('click', pressWindowButton)
    titleBar.addEventListener('dblclick', toggleMaximizeOnDoubleClick)
  }

  const syncMaximized = async () => {
    try { isMaximized = await App.IsMaximised() } catch { isMaximized = false }
    document.documentElement.classList.toggle('maximized', isMaximized)
    // Resize handles over the whole shadow plus a few pixels of the window.
    const wails = (window as any).wails
    if (wails?.flags) wails.flags.borderThickness = isMaximized ? 0 : WIN_MARGIN + 4
    renderButtons()
  }
  const drawOwnDecorations = () => {
    window.addEventListener('blur', () => document.documentElement.classList.add('unfocused'))
    window.addEventListener('focus', () => document.documentElement.classList.remove('unfocused'))
    let pendingSync = 0
    window.addEventListener('resize', () => { clearTimeout(pendingSync); pendingSync = window.setTimeout(syncMaximized, 120) })
    EventsOn('titlebar', (next: Bar) => { bar = next; renderButtons() })
    syncMaximized()
  }
  const useSystemDecorations = () => {
    document.documentElement.classList.add('ssd')
    const wails = (window as any).wails
    if (wails?.flags) wails.flags.borderThickness = 0
  }

  App.Titlebar().then(next => { bar = next as Bar; bar.client ? drawOwnDecorations() : useSystemDecorations() }).catch(drawOwnDecorations)
  WindowSetTitle(appName)
}
