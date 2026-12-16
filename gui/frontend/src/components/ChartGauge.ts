// ChartGauge: a three-quarter ring filled to a fraction, with the value and
// its unit inside and a label under it. Hot readings turn the ring red.
import './ChartGauge.css'

const RADIUS = 62
const CIRCUMFERENCE = 2 * Math.PI * RADIUS
const ARC_LENGTH = 0.75 * CIRCUMFERENCE

/** The gauge's markup; key names it for setChartGauge. */
export function ChartGauge(key: string, label: string): string {
  return `<div class="chart-gauge" data-gauge="${key}">
    <svg viewBox="0 0 160 150">
      <g transform="rotate(135 80 80)">
        <circle class="track" cx="80" cy="80" r="${RADIUS}" fill="none" stroke-width="11" stroke-linecap="round" stroke-dasharray="${ARC_LENGTH} ${CIRCUMFERENCE}"/>
        <circle class="bar" cx="80" cy="80" r="${RADIUS}" fill="none" stroke="url(#ggrad)" stroke-width="11" stroke-linecap="round" stroke-dasharray="${ARC_LENGTH} ${CIRCUMFERENCE}" stroke-dashoffset="${ARC_LENGTH}"/>
      </g>
      <text class="value" x="80" y="86" text-anchor="middle">–</text>
      <text class="unit" x="80" y="108" text-anchor="middle"></text>
    </svg>
    <div class="label">${label}</div>
  </div>`
}

export interface GaugeReading {
  fraction: number | null // of the full ring, 0-1
  text: string
  unit: string
  isHot?: boolean
}

export function setChartGauge(root: ParentNode, key: string, { fraction, text, unit, isHot = false }: GaugeReading) {
  const gauge = root.querySelector(`[data-gauge="${key}"]`)
  if (!gauge) return
  const bar = gauge.querySelector('.bar') as SVGCircleElement
  const filled = fraction == null || !isFinite(fraction) ? 0 : Math.max(0, Math.min(1, fraction))
  bar.setAttribute('stroke-dashoffset', String(ARC_LENGTH * (1 - filled)))
  bar.setAttribute('stroke', isHot ? 'var(--danger)' : 'url(#ggrad)')
  gauge.querySelector('.value')!.textContent = text
  gauge.querySelector('.unit')!.textContent = unit
}
