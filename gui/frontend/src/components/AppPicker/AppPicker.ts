// AppPicker: the dialog that lists the installed applications and the
// processes running now; resolves with the process names of the ones chosen.
import { apps } from '../../../wailsjs/go/models'
import { App, escapeHtml, showToast } from '../../core'
import { lang, t } from '../../i18n'
import { icon } from '../../icons'
import { openDialog } from '../Dialog'
import { bindSegmentedControl, SegmentedControl } from '../SegmentedControl'
import { appIconHtml, foldText, isSameApp, loadInstalledApps, replaceBrokenIcons } from './apps'
import './AppPicker.css'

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
