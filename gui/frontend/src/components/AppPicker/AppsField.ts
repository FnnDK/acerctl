// AppsField: the scenario editor's app list. Chips for the apps App Sync
// looks for (one per application, its process names together), a field for
// names typed by hand (games: Steam/Proton exe names) and a button that opens
// the picker dialog.
import { apps } from '../../../wailsjs/go/models'
import { elementFrom, escapeHtml } from '../../core'
import { t } from '../../i18n'
import { icon } from '../../icons'
import { pickApps } from './AppPicker'
import { appIconHtml, fallbackIconFor, findEntry, loadInstalledApps, normalizeAppName, replaceBrokenIcons } from './apps'
import './AppsField.css'

const splitTyped = (text: string) => text.split(/[\n,]/).map(name => name.trim()).filter(Boolean)

export interface AppsField {
  element: HTMLElement
  /** The chosen names, with a name still in the input. */
  readNames(): string[]
}

/** onNamesChange gets the chosen names whenever the chips change. */
export function createAppsField(initialNames: string[], onNamesChange?: (names: string[]) => void): AppsField {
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
    onNamesChange?.(names)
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
