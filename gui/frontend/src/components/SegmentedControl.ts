// SegmentedControl: a row of buttons with one selected (.on). Each button
// carries its value in data-value. A press on another option calls onSelect;
// the page then marks the selection from its state with select().
import { escapeHtml } from '../core'
import './SegmentedControl.css'

export interface SegmentOption { value: string | number, label: string }

const optionsHtml = (options: SegmentOption[]) =>
  options.map(option => `<button type="button" data-value="${escapeHtml(String(option.value))}">${option.label}</button>`).join('')

/** The control's markup; attr marks it, isFill stretches it over its row. */
export function SegmentedControl(attr: string, options: SegmentOption[] = [], isFill = false): string {
  return `<div class="segmented${isFill ? ' fill' : ''}" ${attr}>${optionsHtml(options)}</div>`
}

export interface SegmentedControlHandle {
  /** Replaces the options (the firmware reported others); none is selected. */
  setOptions(options: SegmentOption[]): void
  /** Selects the option with this value; none when no option has it. */
  select(value: string | number | null | undefined): void
  setOptionHidden(value: string | number, isHidden: boolean): void
}

export function bindSegmentedControl(control: HTMLElement, onSelect: (value: string) => void): SegmentedControlHandle {
  control.addEventListener('click', e => {
    const option = (e.target as HTMLElement).closest<HTMLButtonElement>('button[data-value]')
    if (option && !option.classList.contains('on')) onSelect(option.dataset.value!)
  })
  return {
    setOptions(options) { control.innerHTML = optionsHtml(options) },
    select(value) {
      const wanted = value == null ? null : String(value)
      control.querySelectorAll<HTMLElement>('button[data-value]').forEach(option => option.classList.toggle('on', option.dataset.value === wanted))
    },
    setOptionHidden(value, isHidden) {
      control.querySelector(`button[data-value="${CSS.escape(String(value))}"]`)?.classList.toggle('hidden', isHidden)
    },
  }
}
