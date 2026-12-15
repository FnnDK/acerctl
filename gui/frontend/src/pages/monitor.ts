import uPlot from 'uplot'
import 'uplot/dist/uPlot.min.css'
import { caps, el, fanIds, hist, sample, statusName, tempUnit, useF } from '../core'
import { cssColor } from '../flavor'
import { lang, t } from '../i18n'
import type { Page } from '../widgets'

// series colours of the flavor (style.css --c-*; hex: uPlot draws on a canvas)
const CPU = cssColor('--c-cpu', '#ff6a0c'), GPU = cssColor('--c-gpu', '#4aa8ff'), BAT = cssColor('--c-bat', '#3ecf8e'), CPU2 = cssColor('--c-cpu2', '#ffa000')

// Axis labels: seconds only when the ticks are less than a minute apart.
const fmtTicks = (ticks: number[]) => {
  const secs = ticks.length > 1 && ticks[1] - ticks[0] < 60
  return ticks.map(s => new Date(s * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', ...(secs ? { second: '2-digit' } : {}) }))
}
const fmtTime = (s: number) => new Date(s * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })
// Numbers in the app's language (uPlot's own axis labels follow the browser's).
const loc = () => (lang() === 'pt' ? 'pt-BR' : 'en')
const fmtNum = (v: number | null | undefined, digits: number) =>
  (v == null || !isFinite(v) ? '–' : v.toLocaleString(loc(), { minimumFractionDigits: digits, maximumFractionDigits: digits }))

type Key = Exclude<keyof typeof hist, 'ts'>
// when: the backend exists; a series with data is shown anyway (read-only fans)
interface Series { key: Key, label: string, color: string, when?: () => boolean }
interface Chart { title: string, unit: () => string, series: Series[], conv?: (v: number) => number, max?: number, digits?: number }
type Values = (number | null)[]

const gpu = () => !!caps().gpu?.nvml
const visible = (c: Chart) => c.series.filter(s => !s.when || s.when() || hist[s.key].some(v => v != null))

function stats(a: Values): { min: number, avg: number, max: number } | null {
  let n = 0, sum = 0, min = Infinity, max = -Infinity
  for (const v of a) {
    if (v == null) continue
    n++; sum += v
    if (v < min) min = v
    if (v > max) max = v
  }
  return n ? { min, avg: sum / n, max } : null
}

export function monitor(): Page {
  const charts: Chart[] = [
    {
      title: t('monitor.temps'), unit: tempUnit, conv: v => (useF() ? v * 9 / 5 + 32 : v),
      series: [{ key: 'cpuTemp', label: 'CPU', color: CPU }, { key: 'gpuTemp', label: 'GPU', color: GPU, when: gpu }, { key: 'batTemp', label: t('monitor.batt'), color: BAT, when: () => !!caps().battery?.sensors }],
    },
    { title: t('monitor.usage'), unit: () => '%', max: 100, series: [{ key: 'cpuUse', label: 'CPU', color: CPU }, { key: 'gpuUse', label: 'GPU', color: GPU, when: gpu }] },
    { title: t('monitor.fans'), unit: () => 'RPM', series: [{ key: 'fanCpu', label: 'CPU', color: CPU2, when: () => fanIds().includes('cpu') }, { key: 'fanGpu', label: 'GPU', color: GPU, when: () => fanIds().includes('gpu') }] },
    {
      title: t('monitor.power'), unit: () => 'W', digits: 1,
      series: [{ key: 'cpuPow', label: 'CPU', color: CPU }, { key: 'gpuPow', label: 'GPU', color: GPU, when: gpu }, { key: 'batPow', label: t('monitor.batt'), color: BAT }],
    },
  ]
  // Under each chart, its values: now (or at the cursor) and min/avg/max over the window.
  const root = el(`<section>
    <div class="page-head"><div><h1>${t('monitor.title')}</h1><p>${t('monitor.sub')}</p></div>
      <div class="row"><span class="muted small">${t('monitor.window')}</span>
        <div class="seg" data-win><button data-w="120">2 min</button><button data-w="300" class="on">5 min</button><button data-w="600">10 min</button></div></div>
    </div>
    <div class="grid g2">${charts.map((c, i) => `<div class="card chart-card" data-card="${i}">
      <h2>${c.title}<span class="spacer"></span><span class="faint" data-unit="${i}"></span></h2>
      <div class="chart-host" data-c="${i}"></div>
      <table class="readout"><thead><tr><th></th><th class="now" data-now="${i}"></th>
        <th title="${t('monitor.stats_hint')}">${t('monitor.min')}</th><th title="${t('monitor.stats_hint')}">${t('monitor.avg')}</th><th title="${t('monitor.stats_hint')}">${t('monitor.max')}</th></tr></thead>
        <tbody data-rows="${i}"></tbody></table>
    </div>`).join('')}</div>
  </section>`)

  let win = 300
  const plots: (uPlot | null)[] = charts.map(() => null)
  const built: Series[][] = charts.map(() => []) // series each plot was built with
  const off: Set<Key>[] = charts.map(() => new Set()) // series hidden from the chart by a click on their row

  root.querySelector('[data-win]')!.addEventListener('click', e => {
    const b = (e.target as HTMLElement).closest('button') as HTMLButtonElement | null
    if (!b) return
    root.querySelectorAll('[data-win] button').forEach(x => x.classList.toggle('on', x === b))
    win = Number(b.dataset.w)
    draw()
  })

  // A click on a row shows or hides its line (what uPlot's own legend did).
  root.addEventListener('click', e => {
    const tr = (e.target as HTMLElement).closest('tr[data-k]') as HTMLElement | null
    if (!tr) return
    const i = Number(tr.dataset.i), k = tr.dataset.k as Key
    const n = built[i].findIndex(s => s.key === k)
    if (n < 0) return
    const hide = !off[i].has(k)
    hide ? off[i].add(k) : off[i].delete(k)
    tr.classList.toggle('off', hide)
    plots[i]?.setSeries(n + 1, { show: !hide })
  })

  const axis = { stroke: '#9b94a2', grid: { stroke: '#2a252e', width: 1 }, ticks: { stroke: '#2a252e', width: 1 }, font: '11px system-ui, sans-serif' }

  function build(i: number, vis: Series[]) {
    const host = root.querySelector(`[data-c="${i}"]`) as HTMLElement
    const c = charts[i]
    const width = host.clientWidth
    if (width < 50) return
    host.innerHTML = ''
    built[i] = vis
    root.querySelector(`[data-rows="${i}"]`)!.innerHTML = vis.map(s => `<tr data-i="${i}" data-k="${s.key}" class="${off[i].has(s.key) ? 'off' : ''}" title="${t('monitor.toggle')}">
      <td class="name"><i class="mk" style="background:${s.color}"></i>${s.label}<small data-sub></small></td>
      <td class="now" data-v="now"></td><td data-v="min"></td><td data-v="avg"></td><td data-v="max"></td></tr>`).join('')
    plots[i] = new uPlot({
      width, height: 180,
      cursor: { drag: { x: false, y: false }, points: { size: 6 } },
      legend: { show: false },
      scales: { x: { time: true }, y: c.max ? { range: [0, c.max] } : { range: (_u, _min, max) => [0, Math.max(10, Math.ceil((max * 1.15) / 10) * 10)] } },
      axes: [{ ...axis, space: 70, size: 30, values: (_u, ticks) => fmtTicks(ticks) }, { ...axis, size: 48, values: (_u, ticks) => ticks.map(v => v.toLocaleString(loc())) }],
      series: [{}, ...vis.map(s => ({
        label: s.label, stroke: s.color, width: 2, spanGaps: false, points: { show: false }, fill: s.color + '18', show: !off[i].has(s.key),
      }))],
      hooks: { setCursor: [() => readout(i)] },
    }, data(i, vis), host)
    readout(i)
  }

  function data(i: number, vis: Series[]): uPlot.AlignedData {
    const c = charts[i]
    const n = hist.ts.length
    const from = Math.max(0, n - win)
    const ts = hist.ts.slice(from)
    return [ts, ...vis.map(s => hist[s.key].slice(from).map(v => (v == null ? null : c.conv ? c.conv(v) : v)))] as uPlot.AlignedData
  }

  // The table under chart i: the latest sample (or the one under the cursor)
  // and min/avg/max over what the chart shows.
  function readout(i: number) {
    const p = plots[i]
    if (!p) return
    const c = charts[i], d = p.data, digits = c.digits ?? 0
    const n = d[0].length
    const idx = p.cursor.idx
    const live = idx == null
    const at = live ? n - 1 : idx
    const head = root.querySelector(`[data-now="${i}"]`) as HTMLElement
    const headText = live ? t('monitor.now') : fmtTime(d[0][at] as number)
    if (head.textContent !== headText) head.textContent = headText
    head.title = live ? '' : t('monitor.at_hint')
    built[i].forEach((s, k) => {
      const tr = root.querySelector(`[data-rows="${i}"] tr[data-k="${s.key}"]`) as HTMLElement | null
      if (!tr) return
      const vals = d[k + 1] as Values
      const v = at >= 0 ? vals[at] : null
      let now = v == null ? '–' : `${fmtNum(v, digits)}<small>${c.unit()}</small>`
      let sub = ''
      if (live && s.key.startsWith('gpu') && sample?.gpu?.active === false) now = `<small>${t('home.gpu_sleep')}</small>`
      if (live && s.key === 'batPow' && sample?.battery?.status) sub = statusName(sample.battery.status)
      const st = stats(vals)
      set(tr, '[data-v="now"]', now, true)
      set(tr, '[data-sub]', sub)
      set(tr, '[data-v="min"]', fmtNum(st?.min, digits))
      set(tr, '[data-v="avg"]', fmtNum(st?.avg, digits))
      set(tr, '[data-v="max"]', fmtNum(st?.max, digits))
    })
  }

  function set(row: HTMLElement, sel: string, text: string, html = false) {
    const cell = row.querySelector(sel)!
    if (html) { if (cell.innerHTML !== text) cell.innerHTML = text } else if (cell.textContent !== text) cell.textContent = text
  }

  function draw() {
    charts.forEach((c, i) => {
      const vis = visible(c)
      root.querySelector(`[data-card="${i}"]`)!.classList.toggle('hidden', !vis.length)
      if (!vis.length) return
      root.querySelector(`[data-unit="${i}"]`)!.textContent = c.unit()
      if (plots[i] && built[i].map(s => s.key).join() !== vis.map(s => s.key).join()) { plots[i]!.destroy(); plots[i] = null }
      if (!plots[i]) build(i, vis)
      else { plots[i]!.setData(data(i, vis)); readout(i) }
    })
  }

  new ResizeObserver(() => {
    plots.forEach((p, i) => {
      const host = root.querySelector(`[data-c="${i}"]`) as HTMLElement
      if (p && host.clientWidth > 50) p.setSize({ width: host.clientWidth, height: 180 })
    })
  }).observe(root)

  return {
    el: root,
    live: true,
    update() {},
    sample() { if (root.isConnected) draw() },
    shown() { requestAnimationFrame(draw) },
  }
}
