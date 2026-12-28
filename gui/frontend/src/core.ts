// Shared state, daemon calls, formatting and small DOM helpers.

import { EventsOn } from '../wailsjs/runtime/runtime'
import * as App from '../wailsjs/go/main/App'
import { t } from './i18n'

export type Dict = Record<string, any>

export interface State {
  connected: boolean
  error?: string
  system?: Dict
  mode?: Dict
  fans?: Dict
  lighting?: Dict
  battery?: Dict
  scenarios?: Dict
  update?: Dict // absent with a daemon older than the Update interface
}

export let state: State = { connected: false }
export let latestSample: Dict | null = null

type Listener<T> = (value: T) => void
const stateListeners: Listener<State>[] = []
const sampleListeners: Listener<Dict>[] = []
export const onStateChange = (listener: Listener<State>) => stateListeners.push(listener)
export const onSample = (listener: Listener<Dict>) => sampleListeners.push(listener)

// ---- sample history (Monitor page) ----
export const HISTORY_LENGTH = 600
export const sampleHistory = {
  timestamps: [] as number[],
  cpuTemp: [] as (number | null)[], gpuTemp: [] as (number | null)[], batTemp: [] as (number | null)[],
  cpuUse: [] as (number | null)[], gpuUse: [] as (number | null)[],
  fanCpu: [] as (number | null)[], fanGpu: [] as (number | null)[],
  cpuPow: [] as (number | null)[], gpuPow: [] as (number | null)[], batPow: [] as (number | null)[],
}
export type HistoryKey = Exclude<keyof typeof sampleHistory, 'timestamps'>
const historyKeys = Object.keys(sampleHistory) as (keyof typeof sampleHistory)[]

function recordSample(sample: Dict) {
  const now = Date.now() / 1000
  const lastTimestamp = sampleHistory.timestamps[sampleHistory.timestamps.length - 1]
  const append = (values: Partial<Record<HistoryKey, number | null>>, timestamp: number) => {
    sampleHistory.timestamps.push(timestamp)
    for (const key of historyKeys) {
      if (key !== 'timestamps') sampleHistory[key].push(values[key] ?? null)
    }
  }
  // A gap (window hidden, other page) becomes a break in the lines.
  if (lastTimestamp && now - lastTimestamp > 4) append({}, lastTimestamp + 1)
  const isGpuActive = sample.gpu?.active !== false
  const battery = sample.battery
  append({
    cpuTemp: sample.cpu?.temp ?? null,
    gpuTemp: isGpuActive ? sample.gpu?.temp ?? null : null,
    batTemp: battery?.temp ?? null,
    cpuUse: sample.cpu?.usage ?? null,
    gpuUse: isGpuActive ? sample.gpu?.usage ?? null : null,
    fanCpu: sample.fans?.cpu ?? null,
    fanGpu: sample.fans?.gpu ?? null,
    cpuPow: sample.cpu?.power ?? null,
    gpuPow: isGpuActive ? sample.gpu?.power ?? null : null,
    batPow: battery?.voltage != null && battery?.current != null ? Math.abs(battery.voltage * battery.current) / 1e6 : null,
  }, now)
  const overflow = sampleHistory.timestamps.length - HISTORY_LENGTH
  if (overflow > 0) for (const key of historyKeys) sampleHistory[key].splice(0, overflow)
}

/** Follows the daemon: state changes and Monitor samples. */
export function startStateSync() {
  EventsOn('state', (next: State) => { state = next; stateListeners.forEach(listener => listener(next)) })
  EventsOn('sample', (sample: Dict) => { latestSample = sample; recordSample(sample); sampleListeners.forEach(listener => listener(sample)) })
  App.State().then(first => { state = first as State; stateListeners.forEach(listener => listener(state)) })
}

// ---- capabilities ----
export const capabilities = (): Dict => state.system?.Capabilities ?? {}
export const profiles = (): string[] => capabilities().profiles ?? []
/** The modes are the AMD processor's: no fans behind them, none of Acer's rules by power source. */
export const hasProcessorProfiles = (): boolean => !!capabilities().processor_profiles
export const fanIds = (): string[] => capabilities().fans?.ids ?? []

// ---- calls ----
export function describeError(error: unknown): { title: string, message: string } {
  // Wails rejects with the Go error text (a string; an Error in the browser dev server).
  let kind = 'Other', message = error instanceof Error ? error.message : String(error)
  try { const parsed = JSON.parse(message); kind = parsed.kind; message = parsed.msg } catch { /* plain text */ }
  return { title: t('err.' + kind) === 'err.' + kind ? kind : t('err.' + kind), message }
}

/** Waits for a daemon call; toasts its error (or successMessage) and says whether it worked. */
export async function runAction(call: Promise<unknown>, successMessage?: string): Promise<boolean> {
  try {
    await call
    if (successMessage) showToast(successMessage, '', 'ok')
    return true
  } catch (error) {
    const { title, message } = describeError(error)
    showToast(title, message, 'error')
    return false
  }
}

export { App }

// ---- formatting ----
export function isFahrenheit(): boolean {
  try { return localStorage.getItem('units') === 'F' } catch { return false }
}
export function formatTemperatureValue(celsius: number | null | undefined): string {
  if (celsius == null || !isFinite(celsius)) return '–'
  return String(Math.round(isFahrenheit() ? celsius * 9 / 5 + 32 : celsius))
}
export const temperatureUnit = () => (isFahrenheit() ? '°F' : '°C')
export const formatTemperature = (celsius: number | null | undefined) => (celsius == null ? '–' : `${formatTemperatureValue(celsius)} ${temperatureUnit()}`)

export function formatRate(bytesPerSecond: number | undefined): string {
  if (bytesPerSecond == null) return '–'
  const units = ['B/s', 'KB/s', 'MB/s', 'GB/s']
  let unitIndex = 0, value = bytesPerSecond
  while (value >= 1000 && unitIndex < units.length - 1) { value /= 1000; unitIndex++ }
  return `${value < 10 && unitIndex > 0 ? value.toFixed(1) : Math.round(value)} ${units[unitIndex]}`
}
export const formatGiB = (bytes: number | undefined) => (bytes == null ? '–' : (bytes / 2 ** 30).toFixed(1))
export const formatNumber = (value: number | undefined | null, digits = 0) => (value == null || !isFinite(value) ? '–' : value.toFixed(digits))

// ---- DOM ----
export function elementFrom<T extends HTMLElement = HTMLElement>(html: string): T {
  const template = document.createElement('template')
  template.innerHTML = html.trim()
  return template.content.firstElementChild as T
}
/** The element under root that matches selector (pages know it is there). */
export const find = <T extends Element = HTMLElement>(root: ParentNode, selector: string) => root.querySelector(selector) as T
export function setText(root: ParentNode, selector: string, text: string) {
  const node = root.querySelector(selector)
  if (node && node.textContent !== text) node.textContent = text
}
export function setHtml(root: ParentNode, selector: string, html: string) {
  const node = root.querySelector(selector)
  if (node && node.innerHTML !== html) node.innerHTML = html
}
export function setHidden(root: ParentNode, selector: string, isHidden: boolean) {
  root.querySelector(selector)?.classList.toggle('hidden', isHidden)
}
export const escapeHtml = (text: string) => text.replace(/[&<>"']/g, char => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[char]!))

let toastHost: HTMLElement | null = null
export function showToast(title: string, message = '', kind: 'error' | 'ok' | 'info' = 'info') {
  if (!toastHost) { toastHost = elementFrom('<div class="toasts"></div>'); document.body.append(toastHost) }
  const toast = elementFrom(`<div class="toast ${kind}"><b>${escapeHtml(title)}</b>${message ? `<span>${escapeHtml(message)}</span>` : ''}</div>`)
  toastHost.append(toast)
  setTimeout(() => toast.remove(), kind === 'error' ? 6500 : 3000)
}

// Why a profile is not allowed now: only a hint; the daemon has the rules
// and its refusal message is what the user sees on click.
export function profileBlockedReason(profile: string): string {
  const mode = state.mode ?? {}
  if (profile === 'low-power' && mode.PowerSource === 'ac') return t('why.battery_only')
  if ((profile === 'quiet' || profile === 'performance') && mode.PowerSource === 'battery') return t('why.ac_only')
  return t('why.charge')
}

export function profileLabel(profile: string) { return t('profile.' + profile) }

export function batteryStatusLabel(status: string) {
  const key = 'batt.status.' + status
  return t(key) === key ? status : t(key)
}
