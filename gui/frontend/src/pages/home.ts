import { App, capabilities, elementFrom, escapeHtml, fanIds, find, formatGiB, formatNumber, formatRate, formatTemperatureValue, hasProcessorProfiles, profileBlockedReason, profileLabel, profiles, runAction, setHidden, setHtml, setText, state, temperatureUnit, type Dict } from '../core'
import { appSourceHtml, loadInstalledApps } from '../components/AppPicker'
import { ChartGauge, setChartGauge } from '../components/ChartGauge'
import { ProgressBar, setProgress } from '../components/ProgressBar'
import { t } from '../i18n'
import { icon, profileIcon } from '../icons'
import type { Page } from './page'

// RPM scale of the fan gauges: grows with the highest reading seen.
let rpmScaleMax = 5500

function modesHtml(): string {
  const mode = state.mode ?? {}
  const allowed: string[] = mode.Allowed ?? []
  const extras: string[] = mode.Extras ?? []
  return profiles().map(profile => {
    const isAllowed = allowed.includes(profile)
    const isCurrent = mode.Current === profile
    const isExtra = extras.includes(profile)
    return `<button class="mode ${isCurrent ? 'on' : ''}" data-mode="${profile}" ${isAllowed ? '' : 'disabled'} title="${isExtra ? escapeHtml(t('extra.hint')) : ''}">
      ${isExtra ? `<span class="badge extra">${t('extra')}</span>` : ''}
      ${icon(profileIcon[profile] ?? 'gauge')}
      <b>${profileLabel(profile)}</b>
      <small>${isAllowed ? t('profile.desc.' + profile) : profileBlockedReason(profile)}</small>
    </button>`
  }).join('')
}

// A number and its unit, or a dash alone.
const valueWithUnit = (value: string, unit: string) => (value === '–' ? value : `${value}<small>${unit}</small>`)

export function home(): Page {
  const root = elementFrom(`<section>
    <div class="page-head"><div><h1>${t('home.title')}</h1><p data-model></p></div>
      <div class="scn-now hidden" data-scn>${icon('scenarios')}<b data-scn-name></b><span class="sep">·</span><span class="src" data-scn-src></span>
        <button class="btn sm" data-scn-off title="${t('scn.deactivate_hint')}">${icon('undo')}${t('scn.deactivate')}</button></div>
    </div>
    <div class="card" data-mode-card><h2>${t('home.mode')}</h2><div class="modes" data-modes></div>
      <div class="note mt hidden" data-processor-note>${icon('info')}<span>${t('home.mode_processor')}</span></div></div>
    <div class="card mt" data-gauge-card><div class="grid g4" data-gauge-grid>
      ${ChartGauge('cpuT', t('home.cpu_temp'))}${ChartGauge('gpuT', t('home.gpu_temp'))}
      ${ChartGauge('cpuF', t('home.cpu_fan'))}${ChartGauge('gpuF', t('home.gpu_fan'))}
    </div></div>
    <div class="grid tiles mt" data-tiles>
      <div class="card"><div class="tile-head">${icon('cpu')}<b>CPU</b></div>
        <div class="stats">
          <div class="stat"><span class="k">${t('home.usage')}</span><span class="v" data-cpu-use>–</span></div>
          <div class="stat"><span class="k">${t('home.freq')}</span><span class="v" data-cpu-freq>–</span></div>
          <div class="stat"><span class="k">${t('home.power')}</span><span class="v" data-cpu-pow>–</span></div>
        </div></div>
      <div class="card" data-gpu-tile><div class="tile-head">${icon('gpu')}<b>GPU</b><span class="badge hidden" data-gpu-sleep>${t('home.gpu_sleep')}</span></div>
        <div class="stats" data-gpu-stats>
          <div class="stat"><span class="k">${t('home.usage')}</span><span class="v" data-gpu-use>–</span></div>
          <div class="stat"><span class="k">${t('home.clock')}</span><span class="v" data-gpu-clk>–</span></div>
          <div class="stat"><span class="k">${t('home.power')}</span><span class="v" data-gpu-pow>–</span></div>
        </div>
        <p class="small muted hidden" data-gpu-hint style="margin:0">${t('home.gpu_sleep_hint')}</p></div>
      <div class="card"><div class="tile-head">${icon('ram')}<b>${t('home.ram')}</b></div>
        <div class="stat"><span class="v" data-ram>–</span></div>
        <div style="margin-top:10px">${ProgressBar('data-ram-bar')}</div></div>
      <div class="card"><div class="tile-head">${icon('net')}<b>${t('home.net')}</b></div>
        <div class="stats">
          <div class="stat"><span class="k">${t('home.down')}</span><span class="v" data-rx>–</span></div>
          <div class="stat"><span class="k">${t('home.up')}</span><span class="v" data-tx>–</span></div>
        </div></div>
    </div>
  </section>`)

  const modeButtons = find(root, '[data-modes]')
  modeButtons.onclick = e => {
    const button = (e.target as HTMLElement).closest<HTMLButtonElement>('[data-mode]')
    if (button && !button.disabled && !button.classList.contains('on')) runAction(App.SetMode(button.dataset.mode!))
  }
  let builtModesKey = ''

  // The active scenario and what applied it (an app App Sync saw, or by hand).
  const scenarioBox = find(root, '[data-scn]')
  find(root, '[data-scn-off]').onclick = () => runAction(App.DeactivateScenario(), t('scn.deactivated'))
  let shownScenarioKey = ''
  let isAppListLoaded = false
  const renderActiveScenario = () => {
    const scenarios = state.scenarios ?? {}
    const key = JSON.stringify([scenarios.Active, scenarios.ActiveApp, document.documentElement.lang, isAppListLoaded])
    if (key === shownScenarioKey) return
    shownScenarioKey = key
    scenarioBox.classList.toggle('hidden', !scenarios.Active)
    if (!scenarios.Active) return
    setText(scenarioBox, '[data-scn-name]', scenarios.Active)
    find(scenarioBox, '[data-scn-src]').innerHTML = appSourceHtml(scenarios.ActiveApp ?? '', true)
    scenarioBox.title = `${t('home.scenario')}: ${scenarios.Active} — ${scenarios.ActiveApp ? t('scn.by_app', scenarios.ActiveApp) : t('scn.by_hand')}`
  }
  loadInstalledApps().then(() => { isAppListLoaded = true; renderActiveScenario() })

  // Only what the machine has: no mode card without firmware profiles, no dGPU
  // gauge/tile without a GPU backend, fan gauges for controllable fans or fans
  // that report RPM (models whose fans are read-only).
  const fansSeen = new Set<string>()
  const arrangeLayout = () => {
    const hasModes = profiles().length > 0, hasGpu = !!capabilities().gpu?.nvml
    setHidden(root, '[data-mode-card]', !hasModes)
    setHidden(root, '[data-processor-note]', !hasProcessorProfiles())
    find(root, '[data-gauge-card]').classList.toggle('mt', hasModes)
    setHidden(root, '[data-gpu-tile]', !hasGpu)
    find(root, '[data-tiles]').classList.toggle('three', !hasGpu)
    const shownGauges: Record<string, boolean> = {
      cpuT: true,
      gpuT: hasGpu,
      cpuF: fanIds().includes('cpu') || fansSeen.has('cpu'),
      gpuF: fanIds().includes('gpu') || fansSeen.has('gpu'),
    }
    let shownCount = 0
    for (const [key, isShown] of Object.entries(shownGauges)) {
      setHidden(root, `[data-gauge="${key}"]`, !isShown)
      if (isShown) shownCount++
    }
    find(root, '[data-gauge-grid]').className = `grid g${shownCount}`
  }

  return {
    element: root,
    isLive: true,
    update(current) {
      const model = current.system?.Model ?? {}
      setText(root, '[data-model]', [model.vendor, model.product].filter(Boolean).join(' '))
      const modesKey = JSON.stringify([current.mode, profiles(), document.documentElement.lang])
      if (modesKey !== builtModesKey) { builtModesKey = modesKey; modeButtons.innerHTML = modesHtml() }
      renderActiveScenario()
      arrangeLayout()
    },
    showSample(sample: Dict) {
      const cpu = sample.cpu ?? {}, gpu = sample.gpu ?? {}, fans = sample.fans ?? {}
      const isGpuActive = gpu.active !== false
      const hasNewFan = ['cpu', 'gpu'].some(id => fans[id] !== undefined && !fansSeen.has(id))
      for (const id of ['cpu', 'gpu']) if (fans[id] !== undefined) fansSeen.add(id)
      if (hasNewFan) arrangeLayout()
      setChartGauge(root, 'cpuT', { fraction: (cpu.temp ?? 0) / 100, text: formatTemperatureValue(cpu.temp), unit: temperatureUnit(), isHot: cpu.temp >= 90 })
      setChartGauge(root, 'gpuT', {
        fraction: isGpuActive ? (gpu.temp ?? 0) / 100 : 0,
        text: isGpuActive ? formatTemperatureValue(gpu.temp) : '–',
        unit: isGpuActive ? temperatureUnit() : t('home.gpu_sleep'),
        isHot: gpu.temp >= 87,
      })
      rpmScaleMax = Math.max(rpmScaleMax, fans.cpu ?? 0, fans.gpu ?? 0)
      setChartGauge(root, 'cpuF', { fraction: (fans.cpu ?? 0) / rpmScaleMax, text: formatNumber(fans.cpu), unit: 'RPM' })
      setChartGauge(root, 'gpuF', { fraction: (fans.gpu ?? 0) / rpmScaleMax, text: formatNumber(fans.gpu), unit: 'RPM' })

      setHtml(root, '[data-cpu-use]', valueWithUnit(formatNumber(cpu.usage), '%'))
      setHtml(root, '[data-cpu-freq]', valueWithUnit(cpu.freq ? (cpu.freq / 1000).toFixed(2) : '–', 'GHz'))
      setHtml(root, '[data-cpu-pow]', valueWithUnit(formatNumber(cpu.power, 1), 'W'))
      setHidden(root, '[data-gpu-sleep]', isGpuActive)
      setHidden(root, '[data-gpu-stats]', !isGpuActive)
      setHidden(root, '[data-gpu-hint]', isGpuActive)
      setHtml(root, '[data-gpu-use]', valueWithUnit(formatNumber(gpu.usage), '%'))
      setHtml(root, '[data-gpu-clk]', valueWithUnit(formatNumber(gpu.clock), 'MHz'))
      setHtml(root, '[data-gpu-pow]', valueWithUnit(formatNumber(gpu.power, 1), 'W'))

      const ram = sample.ram ?? {}
      setHtml(root, '[data-ram]', `${formatGiB(ram.used)}<small>/ ${formatGiB(ram.total)} GiB</small>`)
      setProgress(find(root, '[data-ram-bar]'), ram.total ? ram.used / ram.total : 0)
      setText(root, '[data-rx]', formatRate(sample.net?.rx))
      setText(root, '[data-tx]', formatRate(sample.net?.tx))
    },
  }
}
