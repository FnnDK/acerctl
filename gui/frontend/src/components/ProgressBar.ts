// ProgressBar: a thin bar filled to a fraction with the flavor gradient.
import './ProgressBar.css'

/** The bar's markup; attr marks it, e.g. 'data-ram-bar'. */
export function ProgressBar(attr: string): string {
  return `<div class="progress-bar" ${attr}><i></i></div>`
}

/** Fills bar to fraction (0-1); null or NaN empties it. */
export function setProgress(bar: HTMLElement, fraction: number | null | undefined) {
  const clamped = fraction == null || !isFinite(fraction) ? 0 : Math.max(0, Math.min(1, fraction))
  ;(bar.firstElementChild as HTMLElement).style.width = `${clamped * 100}%`
}
