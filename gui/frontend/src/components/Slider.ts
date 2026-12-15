// Slider: a range input with its value beside it, filled up to the value
// with the flavor gradient. While the user drags it, values from the daemon
// leave it alone; the chosen value goes out once, on release.
import './Slider.css'

interface SliderOptions {
  attr?: string // marks the range input, e.g. 'data-speed'
  min: number
  max: number
  className?: string // a page's own modifier
}

export function Slider({ attr = '', min, max, className = '' }: SliderOptions): string {
  return `<div class="slider ${className}"><input type="range" ${attr} min="${min}" max="${max}" step="1" value="${min}"><output class="num">–</output></div>`
}

export interface SliderControl {
  /** Shows a value from the daemon, unless the user is dragging. */
  showValue(value: number): void
}

/** Wires a Slider's range input: unit follows the number beside it, commit gets the value on release. */
export function bindSlider(range: HTMLInputElement, unit: string, commit: (value: number) => void): SliderControl {
  const output = range.nextElementSibling as HTMLOutputElement
  let isDragging = false
  const showCurrentValue = () => {
    output.textContent = range.value + unit
    paintFill(range)
  }
  range.addEventListener('pointerdown', () => { isDragging = true })
  range.addEventListener('input', showCurrentValue)
  range.addEventListener('change', () => {
    isDragging = false
    commit(Number(range.value))
  })
  return {
    showValue(value) {
      if (isDragging) return
      range.value = String(value)
      showCurrentValue()
    },
  }
}

function paintFill(range: HTMLInputElement) {
  const min = Number(range.min), max = Number(range.max)
  const percent = max > min ? ((Number(range.value) - min) * 100) / (max - min) : 0
  range.style.background = `linear-gradient(90deg, var(--g1), var(--g3) ${percent}%, var(--surface-3) ${percent}%)`
}
