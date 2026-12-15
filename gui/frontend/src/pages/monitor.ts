import { capabilities, elementFrom, fanIds, find, isFahrenheit, latestSample, sampleHistory, batteryStatusLabel, temperatureUnit, type HistoryKey } from '../core'
import { createChartLine, type ChartLine, type ChartLineSpec, type LineData, type LineSeries, type LiveNote } from '../components/ChartLine'
import { bindSegmentedControl, SegmentedControl } from '../components/SegmentedControl'
import { cssColor } from '../flavor'
import { t } from '../i18n'
import type { Page } from './page'

// series colours of the flavor (style.css --c-*; hex: uPlot draws on a canvas)
const CPU = cssColor('--c-cpu', '#ff6a0c'), GPU = cssColor('--c-gpu', '#4aa8ff'), BAT = cssColor('--c-bat', '#3ecf8e'), CPU2 = cssColor('--c-cpu2', '#ffa000')

// isAvailable: the backend exists; a series with data is shown anyway (read-only fans)
interface MonitorSeries extends LineSeries { key: HistoryKey, isAvailable?: () => boolean }
interface MonitorChart extends ChartLineSpec { series: MonitorSeries[], convert?: (value: number) => number }

const hasGpu = () => !!capabilities().gpu?.nvml
const shownSeries = (chart: MonitorChart) => chart.series.filter(series => !series.isAvailable || series.isAvailable() || sampleHistory[series.key].some(value => value != null))

// What the latest sample says beyond the numbers: the GPU asleep, the battery charging or not.
function liveNote(seriesKey: string): LiveNote | undefined {
  if (seriesKey.startsWith('gpu') && latestSample?.gpu?.active === false) return { nowHtml: `<small>${t('home.gpu_sleep')}</small>` }
  if (seriesKey === 'batPow' && latestSample?.battery?.status) return { sub: batteryStatusLabel(latestSample.battery.status) }
  return undefined
}

export function monitor(): Page {
  const charts: MonitorChart[] = [
    {
      title: t('monitor.temps'), unit: temperatureUnit, convert: celsius => (isFahrenheit() ? celsius * 9 / 5 + 32 : celsius),
      series: [{ key: 'cpuTemp', label: 'CPU', color: CPU }, { key: 'gpuTemp', label: 'GPU', color: GPU, isAvailable: hasGpu }, { key: 'batTemp', label: t('monitor.batt'), color: BAT, isAvailable: () => !!capabilities().battery?.sensors }],
    },
    { title: t('monitor.usage'), unit: () => '%', max: 100, series: [{ key: 'cpuUse', label: 'CPU', color: CPU }, { key: 'gpuUse', label: 'GPU', color: GPU, isAvailable: hasGpu }] },
    { title: t('monitor.fans'), unit: () => 'RPM', series: [{ key: 'fanCpu', label: 'CPU', color: CPU2, isAvailable: () => fanIds().includes('cpu') }, { key: 'fanGpu', label: 'GPU', color: GPU, isAvailable: () => fanIds().includes('gpu') }] },
    {
      title: t('monitor.power'), unit: () => 'W', digits: 1,
      series: [{ key: 'cpuPow', label: 'CPU', color: CPU }, { key: 'gpuPow', label: 'GPU', color: GPU, isAvailable: hasGpu }, { key: 'batPow', label: t('monitor.batt'), color: BAT }],
    },
  ]
  const root = elementFrom(`<section>
    <div class="page-head"><div><h1>${t('monitor.title')}</h1><p>${t('monitor.sub')}</p></div>
      <div class="row"><span class="muted small">${t('monitor.window')}</span>
        ${SegmentedControl('data-win', [{ value: 120, label: '2 min' }, { value: 300, label: '5 min' }, { value: 600, label: '10 min' }])}</div>
    </div>
    <div class="grid g2" data-charts></div>
  </section>`)
  const chartLines: ChartLine[] = charts.map(chart => createChartLine({ ...chart, liveNote }))
  find(root, '[data-charts]').append(...chartLines.map(chartLine => chartLine.element))

  let windowSeconds = 300
  const windowControl = bindSegmentedControl(find(root, '[data-win]'), value => {
    windowSeconds = Number(value)
    windowControl.select(windowSeconds)
    drawCharts()
  })
  windowControl.select(windowSeconds)

  // The last windowSeconds of history for these series, converted to the chart's unit.
  function windowData(chart: MonitorChart, series: MonitorSeries[]): LineData {
    const from = Math.max(0, sampleHistory.timestamps.length - windowSeconds)
    const convert = (value: number | null) => (value == null ? null : chart.convert ? chart.convert(value) : value)
    return [sampleHistory.timestamps.slice(from), ...series.map(line => sampleHistory[line.key].slice(from).map(convert))]
  }

  function drawCharts() {
    charts.forEach((chart, index) => {
      const series = shownSeries(chart)
      chartLines[index].draw(series, windowData(chart, series))
    })
  }

  new ResizeObserver(() => chartLines.forEach(chartLine => chartLine.resize())).observe(root)

  return {
    element: root,
    isLive: true,
    update() {},
    showSample() { if (root.isConnected) drawCharts() },
    onShown() { requestAnimationFrame(drawCharts) },
  }
}
