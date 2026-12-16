import { App, capabilities, elementFrom, fanIds, find, formatNumber, runAction, setHidden, type Dict } from '../core'
import { bindSegmentedControl, SegmentedControl, type SegmentedControlHandle } from '../components/SegmentedControl'
import { bindSlider, Slider, type SliderControl } from '../components/Slider'
import { t } from '../i18n'
import { icon } from '../icons'
import type { Page } from './page'

const fanArt = `<svg viewBox="0 0 100 100">
  <circle cx="50" cy="50" r="47" fill="#141117" stroke="#2e2833" stroke-width="2"/>
  <circle cx="50" cy="50" r="42" fill="none" stroke="#221e26" stroke-width="1.2" stroke-dasharray="2 3"/>
  <g class="blades">${[0, 1, 2, 3, 4, 5, 6].map(blade =>
    `<path transform="rotate(${(blade * 360) / 7} 50 50)" d="M50 41 C 50 30, 55 17, 67 11 C 74 17, 72 31, 58 44 Z" fill="#2c2731" stroke="url(#ggrad)" stroke-width="1.4" stroke-linejoin="round"/>`).join('')}
    <circle cx="50" cy="50" r="11" fill="#1f1b23" stroke="url(#ggrad)" stroke-width="2"/>
    <circle cx="50" cy="50" r="3" style="fill:var(--g3)"/>
  </g>
</svg>`

const fanLabel = (id: string) => (t('fan.' + id) === 'fan.' + id ? id.toUpperCase() : t('fan.' + id))

interface FanControls { modes: SegmentedControlHandle, speed: SliderControl }

export function fans(): Page {
  const root = elementFrom(`<section>
    <div class="page-head"><div><h1>${t('fans.title')}</h1><p>${t('fans.sub')}</p></div>
      <div class="row"><span class="muted small">${t('fans.all')}</span>
        ${SegmentedControl('data-all', [{ value: 'auto', label: t('fan.auto') }, { value: 'max', label: t('fan.max') }])}</div>
    </div>
    <div class="grid fan-grid" data-cards></div>
    <div class="note mt hidden" data-nocurve>${icon('info')}<span>${t('fans.nocurve')} ${t('fans.floor')}</span></div>
  </section>`)
  const cards = find(root, '[data-cards]')
  let builtKey = ''
  const controls = new Map<string, FanControls>()
  const allFans = bindSegmentedControl(find(root, '[data-all]'), mode => runAction(App.SetFanMode('all', mode)))

  function buildCards() {
    const modes: string[] = capabilities().fans?.modes ?? []
    cards.innerHTML = fanIds().map(id => {
      const [min, max] = capabilities().fans?.range?.[id] ?? [0, 100]
      return `<div class="card fan-card" data-fan="${id}">
        <div class="fan-visual">${fanArt}</div>
        <div class="stack" style="gap:6px">
          <h3>${fanLabel(id)}</h3>
          <div class="fan-rpm"><span data-rpm>–</span> <small>RPM</small></div>
        </div>
        <div class="fan-controls stack">
          ${SegmentedControl('data-modes', modes.map(mode => ({ value: mode, label: t('fan.' + mode) })), true)}
          <div class="stack" data-manual style="gap:6px">
            <span class="muted small">${t('fan.speed')}</span>
            ${Slider({ min, max })}
          </div>
        </div>
      </div>`
    }).join('')
    controls.clear()
    for (const card of cards.querySelectorAll<HTMLElement>('[data-fan]')) {
      const id = card.dataset.fan!
      controls.set(id, {
        modes: bindSegmentedControl(find(card, '[data-modes]'), mode => runAction(App.SetFanMode(id, mode))), // manual keeps the current PWM
        speed: bindSlider(find<HTMLInputElement>(card, 'input[type=range]'), ' %', speed => runAction(App.SetFanSpeed(id, speed))),
      })
    }
  }

  function spinFan(id: string, rpm: number) {
    const blades = cards.querySelector(`[data-fan="${id}"] .blades`) as SVGGElement | null
    if (!blades) return
    if (!rpm) { blades.style.animationPlayState = 'paused'; return }
    blades.style.animationDuration = `${Math.max(0.18, 900 / rpm).toFixed(2)}s`
    blades.style.animationPlayState = 'running'
  }

  function showRpm(id: string, rpm: number) {
    const reading = cards.querySelector(`[data-fan="${id}"] [data-rpm]`)
    if (!reading) return
    reading.textContent = formatNumber(rpm)
    spinFan(id, rpm)
  }

  return {
    element: root,
    isLive: true,
    update(current) {
      const key = JSON.stringify([fanIds(), capabilities().fans])
      if (key !== builtKey) { builtKey = key; buildCards() }
      setHidden(root, '[data-nocurve]', !fanIds().length || capabilities().fans?.curve)
      const fanStates: Dict = current.fans?.State ?? {}
      for (const id of fanIds()) {
        const fanState = fanStates[id] ?? {}
        const card = find(cards, `[data-fan="${id}"]`)
        controls.get(id)?.modes.select(fanState.mode)
        setHidden(card, '[data-manual]', fanState.mode !== 'manual')
        if (fanState.mode === 'manual') controls.get(id)?.speed.showValue(fanState.speed ?? 0)
        if (fanState.rpm != null) showRpm(id, fanState.rpm)
      }
      const modes = fanIds().map(id => fanStates[id]?.mode)
      const isSameMode = modes.length > 0 && modes.every(mode => mode === modes[0])
      allFans.select(isSameMode ? modes[0] : null)
    },
    showSample(sample) {
      for (const [id, rpm] of Object.entries<number>(sample.fans ?? {})) showRpm(id, rpm)
    },
  }
}
