// ChartLine: a card with a time-series line chart (uPlot) and, under it, a
// table of each line's value now (or at the cursor) and its min/avg/max over
// what the chart shows. A click on a row hides or shows its line (what
// uPlot's own legend did).
import uPlot from 'uplot'
import 'uplot/dist/uPlot.min.css'
import { elementFrom } from '../core'
import { lang, t } from '../i18n'
import './ChartLine.css'

export interface LineSeries { key: string, label: string, color: string }

/** What the latest sample says beyond a series' number: a text in place of it, or a note beside its name. */
export interface LiveNote { nowHtml?: string, sub?: string }

export interface ChartLineSpec {
  title: string
  unit: () => string
  max?: number // fixed top of the y scale (100 for percentages)
  digits?: number // decimals in the table
  liveNote?: (seriesKey: string) => LiveNote | undefined
}

export type LineValues = (number | null)[]
export type LineData = [number[], ...LineValues[]] // timestamps, then one value list per series

export interface ChartLine {
  element: HTMLElement
  /** Draws data (rebuilding the plot when the set of series changes); hides the card without series. */
  draw(series: LineSeries[], data: LineData): void
  /** Follows the card's new width. */
  resize(): void
}

const HEIGHT = 180
const AXIS = { stroke: '#9b94a2', grid: { stroke: '#2a252e', width: 1 }, ticks: { stroke: '#2a252e', width: 1 }, font: '11px system-ui, sans-serif' }

// Numbers in the app's language (uPlot's own axis labels follow the browser's).
const numberLocale = () => (lang() === 'pt' ? 'pt-BR' : 'en')
const formatValue = (value: number | null | undefined, digits: number) =>
  (value == null || !isFinite(value) ? '–' : value.toLocaleString(numberLocale(), { minimumFractionDigits: digits, maximumFractionDigits: digits }))
const formatTime = (seconds: number) => new Date(seconds * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })
// Axis labels: seconds only when the ticks are less than a minute apart.
const formatTicks = (ticks: number[]) => {
  const showSeconds = ticks.length > 1 && ticks[1] - ticks[0] < 60
  return ticks.map(seconds => new Date(seconds * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', ...(showSeconds ? { second: '2-digit' } : {}) }))
}

function summarize(values: LineValues): { min: number, avg: number, max: number } | null {
  let count = 0, sum = 0, min = Infinity, max = -Infinity
  for (const value of values) {
    if (value == null) continue
    count++; sum += value
    if (value < min) min = value
    if (value > max) max = value
  }
  return count ? { min, avg: sum / count, max } : null
}

function setCell(row: HTMLElement, selector: string, content: string, isHtml = false) {
  const cell = row.querySelector(selector)!
  if (isHtml) { if (cell.innerHTML !== content) cell.innerHTML = content } else if (cell.textContent !== content) cell.textContent = content
}

export function createChartLine(spec: ChartLineSpec): ChartLine {
  const statsHint = t('monitor.stats_hint')
  const element = elementFrom(`<div class="card chart-line">
    <h2>${spec.title}<span class="spacer"></span><span class="faint" data-unit></span></h2>
    <div class="chart-line-plot"></div>
    <table class="chart-line-readout"><thead><tr><th></th><th class="now" data-now></th>
      <th title="${statsHint}">${t('monitor.min')}</th><th title="${statsHint}">${t('monitor.avg')}</th><th title="${statsHint}">${t('monitor.max')}</th></tr></thead>
      <tbody data-rows></tbody></table>
  </div>`)
  const plotHost = element.querySelector('.chart-line-plot') as HTMLElement
  const nowHeader = element.querySelector('[data-now]') as HTMLElement
  const rows = element.querySelector('[data-rows]') as HTMLElement
  const digits = spec.digits ?? 0

  let plot: uPlot | null = null
  let builtSeries: LineSeries[] = [] // the series the plot was built with
  const hiddenKeys = new Set<string>() // series hidden from the chart by a click on their row

  rows.addEventListener('click', e => {
    const row = (e.target as HTMLElement).closest<HTMLElement>('tr[data-series]')
    if (!row) return
    const key = row.dataset.series!
    const index = builtSeries.findIndex(series => series.key === key)
    if (index < 0) return
    const isHidden = !hiddenKeys.has(key)
    if (isHidden) hiddenKeys.add(key)
    else hiddenKeys.delete(key)
    row.classList.toggle('off', isHidden)
    plot?.setSeries(index + 1, { show: !isHidden })
  })

  function build(series: LineSeries[], data: LineData) {
    const width = plotHost.clientWidth
    if (width < 50) return
    plotHost.innerHTML = ''
    builtSeries = series
    rows.innerHTML = series.map(line => `<tr data-series="${line.key}" class="${hiddenKeys.has(line.key) ? 'off' : ''}" title="${t('monitor.toggle')}">
      <td class="name"><i class="marker" style="background:${line.color}"></i>${line.label}<small data-sub></small></td>
      <td class="now" data-value="now"></td><td data-value="min"></td><td data-value="avg"></td><td data-value="max"></td></tr>`).join('')
    plot = new uPlot({
      width, height: HEIGHT,
      cursor: { drag: { x: false, y: false }, points: { size: 6 } },
      legend: { show: false },
      scales: { x: { time: true }, y: spec.max ? { range: [0, spec.max] } : { range: (_plot, _min, max) => [0, Math.max(10, Math.ceil((max * 1.15) / 10) * 10)] } },
      axes: [
        { ...AXIS, space: 70, size: 30, values: (_plot, ticks) => formatTicks(ticks) },
        { ...AXIS, size: 48, values: (_plot, ticks) => ticks.map(tick => tick.toLocaleString(numberLocale())) },
      ],
      series: [{}, ...series.map(line => ({
        label: line.label, stroke: line.color, width: 2, spanGaps: false, points: { show: false }, fill: line.color + '18', show: !hiddenKeys.has(line.key),
      }))],
      hooks: { setCursor: [renderReadout] },
    }, data as uPlot.AlignedData, plotHost)
    renderReadout()
  }

  // The table: the latest sample (or the one under the cursor) and
  // min/avg/max over what the chart shows.
  function renderReadout() {
    if (!plot) return
    const data = plot.data
    const cursorIndex = plot.cursor.idx
    const isLive = cursorIndex == null
    const shownIndex = isLive ? data[0].length - 1 : cursorIndex
    const headerText = isLive ? t('monitor.now') : formatTime(data[0][shownIndex] as number)
    if (nowHeader.textContent !== headerText) nowHeader.textContent = headerText
    nowHeader.title = isLive ? '' : t('monitor.at_hint')
    builtSeries.forEach((line, index) => {
      const row = rows.querySelector<HTMLElement>(`tr[data-series="${line.key}"]`)
      if (!row) return
      const values = data[index + 1] as LineValues
      const value = shownIndex >= 0 ? values[shownIndex] : null
      const note = isLive ? spec.liveNote?.(line.key) : undefined
      const nowHtml = note?.nowHtml ?? (value == null ? '–' : `${formatValue(value, digits)}<small>${spec.unit()}</small>`)
      const stats = summarize(values)
      setCell(row, '[data-value="now"]', nowHtml, true)
      setCell(row, '[data-sub]', note?.sub ?? '')
      setCell(row, '[data-value="min"]', formatValue(stats?.min, digits))
      setCell(row, '[data-value="avg"]', formatValue(stats?.avg, digits))
      setCell(row, '[data-value="max"]', formatValue(stats?.max, digits))
    })
  }

  return {
    element,
    draw(series, data) {
      element.classList.toggle('hidden', !series.length)
      if (!series.length) return
      ;(element.querySelector('[data-unit]') as HTMLElement).textContent = spec.unit()
      const isSameSeries = builtSeries.map(line => line.key).join() === series.map(line => line.key).join()
      if (plot && !isSameSeries) { plot.destroy(); plot = null }
      if (!plot) build(series, data)
      else { plot.setData(data as uPlot.AlignedData); renderReadout() }
    },
    resize() {
      if (plot && plotHost.clientWidth > 50) plot.setSize({ width: plotHost.clientWidth, height: HEIGHT })
    },
  }
}
