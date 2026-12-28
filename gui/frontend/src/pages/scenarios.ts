import { main } from '../../wailsjs/go/models'
import { App, capabilities, elementFrom, escapeHtml, fanIds, find, hasProcessorProfiles, profileLabel, profiles, runAction, setHidden, showToast, state, type Dict, type State } from '../core'
import { appSourceHtml, createAppsField, loadInstalledApps } from '../components/AppPicker'
import { askConfirmation, openDialog } from '../components/Dialog'
import { mountDropdowns } from '../components/Dropdown'
import { bindSwitch, Switch } from '../components/Switch'
import { t } from '../i18n'
import { icon } from '../icons'
import type { Page } from './page'

// Profiles that can ever apply on each source (the daemon has the full rules).
const acProfiles = () => profiles().filter(profile => profile !== 'low-power' || hasProcessorProfiles())
const batteryProfiles = () => profiles().filter(profile => profile !== 'quiet' && profile !== 'performance')

function fanSettingText(fan: Dict): string {
  return fan.mode === 'manual' ? `${fan.speed ?? 0} %` : t('fan.' + fan.mode)
}
function timeoutText(seconds: number): string { return seconds === 0 ? t('light.always') : t('light.after', seconds) }
const smallIcon = (name: string, size: number) => icon(name).replace('<svg', `<svg style="width:${size}px;height:${size}px;vertical-align:-2px"`)

function scenarioCardHtml(scenario: Dict, isActive: boolean, activeApp: string): string {
  const chips: string[] = []
  if (scenario.mode_ac) chips.push(`<span class="chip">${smallIcon('plug', 12)} ${t('scn.ac')}: <b>${profileLabel(scenario.mode_ac)}</b></span>`)
  if (scenario.mode_battery) chips.push(`<span class="chip">${t('scn.battery')}: <b>${profileLabel(scenario.mode_battery)}</b></span>`)
  for (const [id, fan] of Object.entries<Dict>(scenario.fans ?? {})) chips.push(`<span class="chip">${id.toUpperCase()}: <b>${fanSettingText(fan)}</b></span>`)
  if (scenario.kbd_timeout_s != null) chips.push(`<span class="chip">${t('scn.kbd')}: <b>${timeoutText(scenario.kbd_timeout_s)}</b></span>`)
  const apps: string[] = scenario.apps ?? []
  return `<div class="card scn ${isActive ? 'on' : ''}" data-name="${escapeHtml(scenario.name)}">
    <div class="row between"><h3>${escapeHtml(scenario.name)}</h3>${isActive ? `<span class="badge active">${t('scn.active')}</span>` : ''}</div>
    <div class="chips">${chips.join('')}</div>
    ${isActive ? `<div class="src">${appSourceHtml(activeApp)}</div>` : ''}
    ${apps.length ? `<div class="small muted">${smallIcon('apps', 13)} ${apps.map(escapeHtml).join(', ')}</div>` : ''}
    <div class="actions">
      ${isActive
        ? `<button class="btn sm" data-action="deactivate" title="${t('scn.deactivate_hint')}">${icon('undo')}${t('scn.deactivate')}</button>`
        : `<button class="btn sm primary" data-action="apply">${icon('check')}${t('scn.apply')}</button>`}
      <button class="btn sm" data-action="edit">${icon('edit')}${t('scn.edit')}</button>
      <button class="btn sm ghost danger" data-action="delete" style="margin-left:auto">${icon('trash')}</button>
    </div>
  </div>`
}

// A select's options: "keep as is" first, then values, the current one selected.
function optionsHtml(values: string[], current: string | undefined, label: (value: string) => string): string {
  return `<option value="">${t('scn.keep')}</option>` + values.map(value => `<option value="${value}" ${value === current ? 'selected' : ''}>${label(value)}</option>`).join('')
}

function openEditor(scenario: Dict | null, title: string) {
  const fans: Dict = scenario?.fans ?? {}
  const timeouts: number[] = capabilities().kbd_backlight?.timeouts ?? []
  const fanModes: string[] = capabilities().fans?.modes ?? []
  const dialog = openDialog({
    html: `<h2>${escapeHtml(title)}</h2>
    <label class="field"><span>${t('scn.name')}</span><input type="text" data-field="name" value="${escapeHtml(scenario?.name ?? '')}" maxlength="60"></label>
    <div class="grid g2">
      <label class="field"><span>${t('scn.mode_ac')}</span><select data-field="mode_ac">${optionsHtml(acProfiles(), scenario?.mode_ac, profileLabel)}</select></label>
      <label class="field"><span>${t('scn.mode_battery')}</span><select data-field="mode_battery">${optionsHtml(batteryProfiles(), scenario?.mode_battery, profileLabel)}</select></label>
    </div>
    ${fanIds().length ? `<div class="grid g2">${fanIds().map(id => `
      <label class="field" data-fan="${id}"><span>${t('fan.' + id)}</span>
        <div class="fan-edit"><select>${optionsHtml(fanModes, fans[id]?.mode, mode => t('fan.' + mode))}</select>
          <span class="input-append" data-speed><input type="number" min="0" max="100" value="${fans[id]?.speed ?? 50}"><span>%</span></span></div>
      </label>`).join('')}</div>` : ''}
    ${timeouts.length ? `<label class="field"><span>${t('scn.kbd_timeout')}</span><select data-field="kbd">${optionsHtml(timeouts.map(String), scenario?.kbd_timeout_s != null ? String(scenario.kbd_timeout_s) : undefined, seconds => timeoutText(Number(seconds)))}</select></label>` : ''}
    <div data-apps></div>
    ${state.scenarios?.AppSync ? '' : `<div class="note warn hidden" data-appsync-off>${icon('info')}<span>${t('scn.appsync_off')}</span><button class="btn sm" type="button" data-appsync-on>${t('scn.appsync_turn_on')}</button></div>`}
    <div class="foot"><button class="btn" data-cancel>${t('scn.cancel')}</button><button class="btn primary" data-save>${icon('save')}${t('scn.save')}</button></div>`,
  })
  mountDropdowns(dialog.panel)
  // App Sync off: apps chosen here would never apply the scenario
  const appsField = createAppsField(scenario?.apps ?? [], names => setHidden(dialog.panel, '[data-appsync-off]', !names.length))
  dialog.find('[data-apps]').replaceWith(appsField.element)
  const appSyncOffNote = dialog.panel.querySelector<HTMLElement>('[data-appsync-off]')
  if (appSyncOffNote) find(appSyncOffNote, '[data-appsync-on]').onclick = async () => {
    if (await runAction(App.SetAppSync(true))) appSyncOffNote.remove()
  }
  const fanRows = () => dialog.panel.querySelectorAll<HTMLElement>('[data-fan]')
  // the speed field only for a fan set to manual
  const showSpeedFields = () => fanRows().forEach(row => {
    setHidden(row, '[data-speed]', find<HTMLSelectElement>(row, 'select').value !== 'manual')
  })
  dialog.panel.addEventListener('change', showSpeedFields)
  showSpeedFields()
  dialog.find('[data-cancel]').onclick = () => dialog.close()
  dialog.find('[data-save]').onclick = async () => {
    const name = dialog.find<HTMLInputElement>('[data-field=name]').value.trim()
    if (!name) { showToast(t('scn.name_needed'), '', 'error'); return }
    const saved = new main.Scenario({ name })
    saved.mode_ac = dialog.find<HTMLSelectElement>('[data-field=mode_ac]').value || undefined
    saved.mode_battery = dialog.find<HTMLSelectElement>('[data-field=mode_battery]').value || undefined
    const fanSettings: Record<string, main.FanSetting> = {}
    fanRows().forEach(row => {
      const mode = find<HTMLSelectElement>(row, 'select').value
      if (mode) fanSettings[row.dataset.fan!] = new main.FanSetting({ mode, speed: Number(find<HTMLInputElement>(row, 'input').value) })
    })
    if (Object.keys(fanSettings).length) saved.fans = fanSettings
    const timeoutSelect = dialog.panel.querySelector<HTMLSelectElement>('[data-field=kbd]')
    if (timeoutSelect?.value) saved.kbd_timeout_s = Number(timeoutSelect.value)
    const apps = appsField.readNames()
    if (apps.length) saved.apps = apps
    if (!(await runAction(App.SaveScenario(saved), t('scn.saved')))) return
    if (scenario?.name && scenario.name !== name) await runAction(App.DeleteScenario(scenario.name))
    dialog.close()
  }
  dialog.find<HTMLInputElement>('[data-field=name]').focus()
}

// The current state as a scenario draft (mode for the current source).
function scenarioFromCurrentState(): Dict {
  const mode = state.mode ?? {}
  const draft: Dict = { name: '' }
  draft[mode.PowerSource === 'battery' ? 'mode_battery' : 'mode_ac'] = mode.Current
  const fans: Dict = {}
  for (const [id, fan] of Object.entries<Dict>(state.fans?.State ?? {})) fans[id] = { mode: fan.mode, speed: fan.speed }
  draft.fans = fans
  const keyboard = state.lighting?.Keyboard
  if (keyboard?.timeout_s != null) draft.kbd_timeout_s = keyboard.timeout_s
  return draft
}

export function scenarios(): Page {
  const root = elementFrom(`<section>
    <div class="page-head"><div><h1>${t('scn.title')}</h1><p>${t('scn.sub')}</p></div>
      <div class="row"><button class="btn" data-current>${icon('save')}${t('scn.from_current')}</button><button class="btn primary" data-new>${icon('plus')}${t('scn.new')}</button></div>
    </div>
    <div class="card"><div class="setting"><div class="label"><b>${t('scn.appsync')}</b><span>${t('scn.appsync_hint')}</span></div>${Switch('data-appsync')}</div></div>
    <div class="scn-grid mt" data-list></div>
  </section>`)
  const list = find(root, '[data-list]')
  const appSyncCheckbox = find<HTMLInputElement>(root, '[data-appsync]')
  let renderedKey = ''
  let isAppListLoaded = false // the app names and icons arrive after the first render
  let lastState: State | null = null
  loadInstalledApps().then(() => { isAppListLoaded = true; if (lastState) page.update(lastState) })

  bindSwitch(appSyncCheckbox, isOn => runAction(App.SetAppSync(isOn)))
  find(root, '[data-new]').onclick = () => openEditor(null, t('scn.new'))
  find(root, '[data-current]').onclick = () => openEditor(scenarioFromCurrentState(), t('scn.from_current'))
  list.onclick = async e => {
    const button = (e.target as HTMLElement).closest<HTMLButtonElement>('[data-action]')
    if (!button) return
    const name = button.closest<HTMLElement>('[data-name]')!.dataset.name!
    const scenario = (state.scenarios?.List ?? []).find((candidate: Dict) => candidate.name === name)
    if (button.dataset.action === 'apply') runAction(App.ApplyScenario(name), t('scn.applied'))
    if (button.dataset.action === 'deactivate') runAction(App.DeactivateScenario(), t('scn.deactivated'))
    if (button.dataset.action === 'edit') openEditor(scenario, t('scn.edit'))
    if (button.dataset.action === 'delete' && (await askConfirmation(t('scn.delete_confirm', name), t('scn.delete'), true))) runAction(App.DeleteScenario(name))
  }

  const page: Page = {
    element: root,
    isLive: false,
    update(current) {
      lastState = current
      const scenarioState = current.scenarios ?? {}
      appSyncCheckbox.checked = !!scenarioState.AppSync
      const key = JSON.stringify([scenarioState.List, scenarioState.Active, scenarioState.ActiveApp, document.documentElement.lang, isAppListLoaded])
      if (key === renderedKey) return
      renderedKey = key
      const items: Dict[] = scenarioState.List ?? []
      list.innerHTML = items.length
        ? items.map(scenario => scenarioCardHtml(scenario, scenario.name === scenarioState.Active, scenarioState.ActiveApp ?? '')).join('')
        : `<div class="card empty" style="grid-column:1/-1">${icon('scenarios')}<p>${t('scn.empty')}</p></div>`
    },
  }
  return page
}
