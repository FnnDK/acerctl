// AppPicker: the scenario editor's app list. Chips for the apps App Sync
// looks for, a field for names typed by hand (games: Steam/Proton exe names)
// and a picker dialog of the installed applications and the processes
// running now. The Go side (gui/internal/apps) maps each application to the
// process names App Sync matches; a scenario stores only those names.
import { apps } from '../../wailsjs/go/models'
import { App, elementFrom, escapeHtml, showToast } from '../core'
import { lang, t } from '../i18n'
import { icon } from '../icons'
import { openDialog } from './Dialog'
import { bindSegmentedControl, SegmentedControl } from './SegmentedControl'
import './AppPicker.css'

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

const isSameApp = (first: string, second: string) => first.replace(/\.exe$/, '') === second.replace(/\.exe$/, '')
const findEntry = (list: apps.Entry[], name: string) => list.find(entry => entry.match.some(match => isSameApp(match, name)))
const foldText = (text: string) => text.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase()
const fallbackIconFor = (name: string) => (name.endsWith('.exe') ? 'game' : 'apps')

/** How the active scenario came to be: the app App Sync saw (its icon and name), or by hand. */
export function appSourceHtml(app: string, isShort = false): string {
  if (!app) return escapeHtml(t(isShort ? 'scn.by_hand_short' : 'scn.by_hand'))
  if (!installedScan) loadInstalledApps()
  const entry = findEntry(lastInstalled, normalizeAppName(app))
  return t(isShort ? 'scn.by_app_short' : 'scn.by_app', `${appIconHtml(entry?.icon, fallbackIconFor(app))}<b>${escapeHtml(entry?.name ?? app)}</b>`)
}

function appIconHtml(src: string | undefined, fallbackIcon: string): string {
  return src
    ? `<img class="app-icon" src="${escapeHtml(src)}" alt="" loading="lazy" draggable="false" data-fallback="${fallbackIcon}">`
    : `<span class="app-icon placeholder">${icon(fallbackIcon)}</span>`
}

// A broken icon file falls back to the placeholder.
function replaceBrokenIcons(root: HTMLElement) {
  root.addEventListener('error', e => {
    const image = e.target as HTMLImageElement
    if (image.tagName !== 'IMG') return
    image.replaceWith(elementFrom(`<span class="${image.className} placeholder">${icon(image.dataset.fallback ?? 'apps')}</span>`))
  }, true)
}

const splitTyped = (text: string) => text.split(/[\n,]/).map(name => name.trim()).filter(Boolean)

export interface AppsField {
  element: HTMLElement
  /** The chosen names, with a name still in the input. */
  readNames(): string[]
}

/** The Apps field of the scenario editor. */
export function createAppsField(initialNames: string[]): AppsField {
  let names = [...new Set(initialNames.map(normalizeAppName).filter(Boolean))]
  let installed: apps.Entry[] = []
  const element = elementFrom(`<div class="field apps-field"><span>${t('scn.apps')} — <span class="faint">${t('scn.apps_hint')}</span></span>
    <div class="app-chips" data-chips></div>
    <div class="app-add">
      <input type="text" data-typed placeholder="${escapeHtml(t('scn.app_manual'))}" spellcheck="false">
      <button class="btn" type="button" data-add>${icon('plus')}${t('scn.app_add')}</button>
      <button class="btn" type="button" data-pick>${icon('apps')}${t('scn.app_pick')}</button>
    </div>
  </div>`)
  const chips = element.querySelector('[data-chips]') as HTMLElement
  const typedInput = element.querySelector('[data-typed]') as HTMLInputElement
  replaceBrokenIcons(chips)

  const renderChips = () => {
    // One chip per application (its names together), one per other name.
    const groups: { key: string, label: string, icon?: string, isRaw: boolean, names: string[] }[] = []
    for (const name of names) {
      const entry = findEntry(installed, name)
      const key = entry ? entry.id : 'n:' + name
      const group = groups.find(existing => existing.key === key)
      if (group) group.names.push(name)
      else groups.push({ key, label: entry?.name ?? name, icon: entry?.icon, isRaw: !entry, names: [name] })
    }
    chips.innerHTML = groups.length
      ? groups.map((group, index) => `<span class="app-chip ${group.isRaw ? 'raw' : ''}" title="${escapeHtml(group.names.join(', '))}">
          ${appIconHtml(group.icon, fallbackIconFor(group.names[0]))}<span>${escapeHtml(group.label)}</span>
          <button type="button" data-remove="${index}" title="${escapeHtml(t('scn.app_remove'))}">${icon('x')}</button></span>`).join('')
      : `<span class="small faint">${t('scn.apps_none')}</span>`
    chips.querySelectorAll<HTMLElement>('[data-remove]').forEach(removeButton => {
      removeButton.onclick = () => {
        const group = groups[Number(removeButton.dataset.remove)]
        names = names.filter(name => !group.names.includes(name))
        renderChips()
      }
    })
  }
  const addNames = (more: string[]) => {
    for (const name of more.map(normalizeAppName)) if (name && !names.includes(name)) names.push(name)
    renderChips()
  }
  const addTypedNames = () => {
    const typed = splitTyped(typedInput.value)
    if (!typed.length) return
    addNames(typed)
    typedInput.value = ''
    typedInput.focus()
  }
  ;(element.querySelector('[data-add]') as HTMLElement).onclick = addTypedNames
  typedInput.onkeydown = e => { if (e.key === 'Enter') { e.preventDefault(); addTypedNames() } }
  ;(element.querySelector('[data-pick]') as HTMLElement).onclick = async () => {
    const picked = await pickApps(names)
    installed = await loadInstalledApps() // the picker scanned again
    addNames(picked)
  }

  renderChips()
  loadInstalledApps().then(list => { installed = list; renderChips() })
  return {
    element,
    readNames: () => [...new Set([...names, ...splitTyped(typedInput.value).map(normalizeAppName).filter(Boolean)])],
  }
}

type Tab = 'installed' | 'running'

/** Opens the picker; resolves with the names of the apps chosen (none when cancelled). */
export function pickApps(existingNames: string[]): Promise<string[]> {
  return new Promise(resolve => {
    let pickedNames: string[] = []
    const dialog = openDialog({
      className: 'picker',
      html: `<div class="picker-head"><h2>${t('pick.title')}</h2>
          ${SegmentedControl('data-tabs', [{ value: 'installed', label: t('pick.installed') }, { value: 'running', label: t('pick.running') }])}
        </div>
        <label class="picker-search">${icon('search')}<input type="text" data-search placeholder="${escapeHtml(t('pick.search'))}" spellcheck="false"></label>
        <div class="picker-body" data-body></div>
        <div class="foot"><span class="picker-summary" data-summary></span><button class="btn" data-cancel>${t('scn.cancel')}</button><button class="btn primary" data-confirm disabled>${icon('plus')}<span data-confirm-label>${t('pick.add')}</span></button></div>`,
      onClose: () => resolve(pickedNames),
    })
    const body = dialog.find('[data-body]')
    const searchInput = dialog.find<HTMLInputElement>('[data-search]')
    replaceBrokenIcons(body)

    let tab: Tab = 'installed'
    let installed: apps.Entry[] | null = null
    let running: apps.Process[] | null = null
    const chosen = new Map<string, { label: string, names: string[] }>() // key → names to add
    const isAlreadyAdded = (names: string[]) => names.length > 0 && names.every(name => existingNames.some(existing => isSameApp(existing, name)))
    const chosenNames = () => [...new Set([...chosen.values()].flatMap(choice => choice.names))]

    const renderSummary = () => {
      const names = chosenNames()
      dialog.find('[data-summary]').textContent = names.length ? t('pick.adds', names.join(', ')) : ''
      dialog.find('[data-confirm-label]').textContent = chosen.size ? `${t('pick.add')} (${chosen.size})` : t('pick.add')
      dialog.find<HTMLButtonElement>('[data-confirm]').disabled = !chosen.size
    }

    const viaHint = (entry: apps.Entry) => (entry.via_kind === 'interpreter' ? t('pick.interp', entry.via ?? '') : t('pick.via', entry.via ?? ''))
    const loadingHtml = `<div class="empty">${t('pick.loading')}</div>`

    const renderInstalled = (filter: string) => {
      if (!installed) { body.innerHTML = loadingHtml; return }
      const shown = installed.filter(entry => !filter || foldText([entry.name, entry.generic ?? '', entry.comment ?? '', entry.id, ...(entry.keywords ?? []), ...entry.match].join(' ')).includes(filter))
      body.innerHTML = shown.length
        ? `<div class="app-grid">${shown.map(entry => {
          const isAdded = isAlreadyAdded(entry.match), isUnmatchable = !entry.match.length
          const tooltip = isUnmatchable ? viaHint(entry) : isAdded ? t('pick.added') : entry.match.join(', ')
          return `<button type="button" class="app-tile ${isAdded ? 'have' : ''} ${isUnmatchable ? 'off' : ''} ${chosen.has(entry.id) ? 'sel' : ''}" data-id="${escapeHtml(entry.id)}" title="${escapeHtml(tooltip)}">
            ${appIconHtml(entry.icon, 'apps')}<span class="name">${escapeHtml(entry.name)}</span><span class="check">${icon('check')}</span></button>`
        }).join('')}</div>`
        : `<div class="empty">${t('pick.none')}</div>`
    }

    const renderRunning = (filter: string) => {
      if (!running) { body.innerHTML = loadingHtml; return }
      const shown = running.filter(process => !filter || foldText(process.name + ' ' + process.match).includes(filter))
      const sectionHtml = (kind: string, title: string) => {
        const rows = shown.filter(process => process.kind === kind)
        return rows.length ? `<div class="picker-section">${title}</div><div class="process-list">${rows.map(process => {
          const isAdded = isAlreadyAdded([process.match])
          return `<button type="button" class="process ${isAdded ? 'have' : ''} ${chosen.has('p:' + process.match) ? 'sel' : ''}" data-process="${escapeHtml(process.match)}" title="${escapeHtml(isAdded ? t('pick.added') : process.match)}">
            ${appIconHtml(process.icon, kind === 'windows' ? 'game' : kind === 'app' ? 'apps' : 'cpu')}
            <span class="name">${escapeHtml(process.name)}${process.count > 1 ? ` <span class="faint">×${process.count}</span>` : ''}</span><code>${escapeHtml(process.match)}</code><span class="check">${icon('check')}</span></button>`
        }).join('')}</div>` : ''
      }
      const sections = sectionHtml('app', t('pick.apps')) + sectionHtml('windows', t('pick.windows')) + sectionHtml('other', t('pick.other'))
      body.innerHTML = `<div class="picker-hint small muted"><span>${t('pick.running_hint')}</span><button type="button" class="btn sm ghost" data-refresh>${icon('refresh')}${t('pick.refresh')}</button></div>`
        + (sections || `<div class="empty">${t('pick.none')}</div>`)
    }

    const render = () => {
      const filter = foldText(searchInput.value.trim())
      if (tab === 'installed') renderInstalled(filter)
      else renderRunning(filter)
      renderSummary()
    }

    const loadRunning = () => {
      running = null
      render()
      App.RunningApps(lang())
        .then(list => { running = list; render() })
        .catch(error => { running = []; render(); showToast(String(error), '', 'error') })
    }

    const confirm = () => { pickedNames = chosenNames(); dialog.close() }
    const toggleChoice = (key: string, label: string, names: string[]) => {
      if (chosen.has(key)) chosen.delete(key)
      else chosen.set(key, { label, names })
    }
    body.onclick = e => {
      const target = e.target as HTMLElement
      if (target.closest('[data-refresh]')) { loadRunning(); return }
      const tile = target.closest<HTMLElement>('[data-id]')
      if (tile && installed) {
        const entry = installed.find(candidate => candidate.id === tile.dataset.id)!
        if (!entry.match.length) { showToast(entry.name, viaHint(entry)); return }
        if (isAlreadyAdded(entry.match)) return
        toggleChoice(entry.id, entry.name, entry.match)
        tile.classList.toggle('sel', chosen.has(entry.id))
        renderSummary()
        return
      }
      const row = target.closest<HTMLElement>('[data-process]')
      if (row && running) {
        const match = row.dataset.process!
        if (isAlreadyAdded([match])) return
        toggleChoice('p:' + match, match, [match])
        row.classList.toggle('sel', chosen.has('p:' + match))
        renderSummary()
      }
    }
    body.ondblclick = e => {
      const item = (e.target as HTMLElement).closest<HTMLElement>('[data-id],[data-process]')
      if (item?.classList.contains('sel')) confirm()
    }
    const tabs = bindSegmentedControl(dialog.find('[data-tabs]'), value => {
      tab = value as Tab
      tabs.select(tab)
      if (tab === 'running' && !running) loadRunning()
      else render()
      searchInput.focus()
    })
    tabs.select(tab)
    searchInput.oninput = render
    dialog.find('[data-cancel]').onclick = () => dialog.close()
    dialog.find('[data-confirm]').onclick = confirm

    render()
    searchInput.focus()
    loadInstalledApps(true).then(list => { installed = list; render() })
  })
}
