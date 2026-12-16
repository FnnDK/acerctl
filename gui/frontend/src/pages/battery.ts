import { App, batteryStatusLabel, capabilities, elementFrom, find, formatNumber, formatTemperature, latestSample, runAction, setHidden, setText, state, type Dict } from '../core'
import { askConfirmation } from '../components/Dialog'
import { ProgressBar, setProgress } from '../components/ProgressBar'
import { bindSwitch, Switch } from '../components/Switch'
import { t } from '../i18n'
import { icon } from '../icons'
import type { Page } from './page'

export function battery(): Page {
  const root = elementFrom(`<section>
    <div class="page-head"><div><h1>${t('batt.title')}</h1><p>${t('batt.sub')}</p></div></div>
    <div class="grid" style="grid-template-columns: minmax(0,1.1fr) minmax(0,1fr)">
      <div class="card">
        <div class="batt-big">
          <div class="batt-shape"><i data-fill style="width:0"></i></div>
          <div class="stack" style="gap:4px">
            <div class="batt-pct"><span data-pct>–</span><small>%</small></div>
            <div class="row" style="gap:8px"><span class="muted" data-status>–</span><span class="badge" data-src></span></div>
          </div>
        </div>
        <div class="grid g4 mt">
          <div class="stat"><span class="k">${t('batt.voltage')}</span><span class="v" data-volt>–</span></div>
          <div class="stat"><span class="k">${t('batt.current')}</span><span class="v" data-curr>–</span></div>
          <div class="stat"><span class="k">${t('batt.power')}</span><span class="v" data-pow>–</span></div>
          <div class="stat"><span class="k">${t('batt.temp')}</span><span class="v" data-temp>–</span></div>
        </div>
      </div>
      <div class="card">
        <div class="tile-head">${icon('heart')}<b>${t('batt.health')}</b><span class="badge" data-health-badge></span></div>
        ${ProgressBar('data-health-bar')}
        <div class="grid g2 mt">
          <div class="stat"><span class="k">${t('batt.capacity')}</span><span class="v" data-cap>–</span><span class="small faint" data-design></span></div>
          <div class="stat"><span class="k">${t('batt.cycles')}</span><span class="v" data-cycles>–</span></div>
        </div>
      </div>
    </div>
    <div class="card mt" data-care>
      <h2>${t('batt.care')}</h2>
      <div class="setting" data-limit-row><div class="label"><b>${t('batt.limit')}</b><span>${t('batt.limit_hint')}</span></div>${Switch('data-limit')}</div>
      <div class="setting" data-calib-row><div class="label"><b>${t('batt.calib')}</b><span>${t('batt.calib_hint')}</span><span class="small" style="display:block;color:var(--warn)" data-calib-ac></span></div>
        <button class="btn" data-calib></button></div>
    </div>
  </section>`)

  const chargeLimitCheckbox = find<HTMLInputElement>(root, '[data-limit]')
  bindSwitch(chargeLimitCheckbox, isOn => runAction(App.SetChargeLimit(isOn)))
  const calibrationButton = find<HTMLButtonElement>(root, '[data-calib]')
  calibrationButton.onclick = async () => {
    if (state.battery?.Calibrating) runAction(App.StopCalibration())
    else if (await askConfirmation(t('batt.calib_confirm'), t('batt.calib_start'))) runAction(App.StartCalibration())
  }

  // The live readings: from the Monitor sample, or the health data until one arrives.
  function showReadings(readings: Dict) {
    if (readings.voltage != null) setText(root, '[data-volt]', `${(readings.voltage / 1000).toFixed(2)} V`)
    if (readings.current != null) setText(root, '[data-curr]', `${readings.current} mA`)
    if (readings.voltage != null && readings.current != null) setText(root, '[data-pow]', `${(Math.abs(readings.voltage * readings.current) / 1e6).toFixed(1)} W`)
    if (readings.temp != null) setText(root, '[data-temp]', formatTemperature(readings.temp))
    if (readings.status) setText(root, '[data-status]', batteryStatusLabel(readings.status))
  }

  return {
    element: root,
    isLive: true,
    update(current) {
      const mode = current.mode ?? {}, batteryState = current.battery ?? {}, health: Dict = batteryState.Health ?? {}
      const percent = latestSample?.battery?.percent ?? mode.BatteryPercent
      setText(root, '[data-pct]', formatNumber(percent))
      const fill = find(root, '[data-fill]')
      fill.style.width = `${percent ?? 0}%`
      const status = latestSample?.battery?.status ?? health.status
      fill.className = status === 'Charging' ? 'charging' : percent != null && percent < 20 ? 'low' : ''
      const source = find(root, '[data-src]')
      source.innerHTML = `${mode.PowerSource === 'ac' ? t('power.ac') : t('power.battery')}`
      source.className = 'badge ' + (mode.PowerSource === 'ac' ? 'ok' : '')
      showReadings({ ...health, ...(latestSample?.battery ?? {}) })

      setText(root, '[data-health-badge]', health.health_pct != null ? `${health.health_pct} %` : '–')
      setProgress(find(root, '[data-health-bar]'), (health.health_pct ?? 0) / 100)
      setText(root, '[data-cap]', health.full ? `${(health.full / 1e6).toFixed(1)} Wh` : '–')
      setText(root, '[data-design]', health.design ? `${t('home.of')} ${(health.design / 1e6).toFixed(1)} Wh ${t('batt.design')}` : '')
      setText(root, '[data-cycles]', formatNumber(health.cycles))

      const batteryCapabilities = capabilities().battery ?? {}
      setHidden(root, '[data-limit-row]', !batteryCapabilities.charge_limit)
      setHidden(root, '[data-calib-row]', !batteryCapabilities.calibration)
      // nothing for the card to hold when the firmware offers neither
      setHidden(root, '[data-care]', !batteryCapabilities.charge_limit && !batteryCapabilities.calibration)
      chargeLimitCheckbox.checked = !!batteryState.ChargeLimit
      calibrationButton.innerHTML = batteryState.Calibrating ? `${icon('stop')}${t('batt.calib_stop')}` : `${icon('play')}${t('batt.calib_start')}`
      calibrationButton.classList.toggle('danger', !!batteryState.Calibrating)
      const needsAc = mode.PowerSource !== 'ac' && !batteryState.Calibrating
      calibrationButton.disabled = needsAc
      setText(root, '[data-calib-ac]', batteryState.Calibrating ? t('batt.calibrating') : needsAc ? t('batt.calib_needs_ac') : '')
    },
    showSample(sample) {
      if (!sample.battery) return
      showReadings(sample.battery)
      setText(root, '[data-pct]', formatNumber(sample.battery.percent))
    },
  }
}
