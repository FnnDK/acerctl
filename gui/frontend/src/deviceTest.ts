// The laptop test in Settings. The card shows the last result, or that the
// laptop was not tested, and offers the report for GitHub. The dialog lists
// the checks, marked as they go by, and asks what only the owner can see. The
// checks run in Go (gui/devicetest.go), the same as `acerctl test`; the dialog
// draws the state each "devicetest" event carries.

import { App, describeError, escapeHtml, find, formatTemperature, profileLabel, runAction, setHidden, setHtml, setText, state } from './core'
import { openDialog } from './components/Dialog'
import { lang, t } from './i18n'
import { icon } from './icons'
import type { devicetest } from '../wailsjs/go/models'
import { ClipboardSetText, EventsOn } from '../wailsjs/runtime/runtime'
import './deviceTest.css'

type Check = devicetest.Check

// DeviceTestState in gui/devicetest.go; the bindings only cover what methods return
interface TestState {
  checks: Check[]
  question: { kind: string, subject: string, args: string[], answers: string[] } | null
  isRunning: boolean
  error: string
  result: devicetest.Result | null // null when it was stopped
}

const MARK_ICONS: Record<string, string> = { passed: 'check', failed: 'x', unconfirmed: 'question', skipped: 'minus' }
const CELSIUS_DETAILS = ['temperature', 'battery_reading', 'too_hot'] // their first argument
const SETTING_LIST_DETAILS = ['not_restored', 'restored_white'] // every argument is a setting

/** What a check or a question is about: a mode, a fan or a lighting device. */
function subjectName(kind: string, subject: string): string {
  if (kind === 'mode') return profileLabel(subject)
  if (kind === 'fan') return t('fan.' + subject)
  return subject && t('light.dev.' + subject)
}

function detailText({ detail, args }: Check): string {
  if (!detail) return ''
  if (SETTING_LIST_DETAILS.includes(detail)) return t('test.detail.' + detail, args.map(name => t('test.setting.' + name)).join(', '))
  if (detail === 'mode_lost') return t('test.detail.mode_lost', profileLabel(args[0]))
  if (CELSIUS_DETAILS.includes(detail)) return t('test.detail.' + detail, formatTemperature(Number(args[0])), ...args.slice(1))
  return t('test.detail.' + detail, ...args)
}

const checkName = (check: Check) => t('test.check.' + check.kind, subjectName(check.kind, check.subject))

function checkHtml(check: Check): string {
  const mark = MARK_ICONS[check.status]
  return `<div class="check ${check.status}" data-status="${check.status}"><span class="mark">${mark ? icon(mark) : ''}</span>
    <span>${escapeHtml(checkName(check))}</span>
    <span class="detail">${escapeHtml(detailText(check))}</span></div>`
}

/** A finished test's counts, without the line about the settings going back. */
function countsHtml(checks: Check[]): string {
  return ['passed', 'failed', 'unconfirmed', 'skipped'].map(status => {
    const count = checks.filter(check => check.status === status && check.kind !== 'restore').length
    return `<span class="count ${status}"><span class="mark">${icon(MARK_ICONS[status])}</span>${t('test.count.' + status, count)}</span>`
  }).join('')
}

/** What the yellow note says while the last check waits for the owner to shut the laptop down. */
const powerOffNote = () => `${icon('info')}<span><b>${t('test.power_off_left')}.</b> ${t('test.power_off_steps')}</span>`

// ---- the card ----

/** The markup of the Settings card; bindDeviceTestCard fills it. */
export function DeviceTestCard(attr: string): string {
  return `<div class="card mt device-test-card" ${attr}>
    <h2>${t('test.card')} <span class="badge" data-test-badge></span></h2>
    <div class="setting"><div class="label"><b data-test-title></b><div class="counts hidden" data-test-counts></div><span data-test-hint></span>
        <button class="link-button hidden" type="button" data-test-list>${t('test.show_list')}</button></div>
      <button class="btn" data-test-open></button></div>
    <div class="note warn hidden" data-test-off-note>${powerOffNote()}<button class="btn sm" data-test-off="skip">${t('test.skip')}</button></div>
    <div class="setting hidden" data-test-off-row><div class="label"><b>${t('test.ask.powered_off')}</b></div>
      <div class="answers"><button class="btn ghost" data-test-off="skip">${t('test.skip')}</button><button class="btn" data-test-off="no">${t('test.no')}</button><button class="btn primary" data-test-off="yes">${t('test.yes')}</button></div></div>
    <div class="setting hidden" data-test-send-row><div class="label"><b>${t('test.send_title')}</b><span data-test-send-hint></span></div>
      <button class="btn" data-test-send></button></div>
  </div>`
}

export interface DeviceTestCardHandle {
  /** Reads the last result; for each visit, as a test may have run in the terminal. */
  refresh(): Promise<void>
}

export function bindDeviceTestCard(card: HTMLElement): DeviceTestCardHandle {
  let result: devicetest.Result | null = null
  const testButton = find(card, '[data-test-open]')
  const sendButton = find(card, '[data-test-send]')

  async function refresh() {
    // disconnected: the page is covered, and the next visit reads it
    result = await App.DeviceTestResult().catch(() => null)
    const failed = result?.checks.filter(check => check.status === 'failed') ?? []
    const badge = find(card, '[data-test-badge]')
    badge.className = `badge ${!result || failed.length ? 'warn' : 'ok'}`
    badge.textContent = t(result ? 'test.done' : 'test.never')
    setText(card, '[data-test-title]', result ? t('test.last', new Date(result.finishedAt * 1000).toLocaleString(lang() === 'pt' ? 'pt-BR' : 'en', { dateStyle: 'short', timeStyle: 'short' }), result.version) : t('test.title'))
    setHtml(card, '[data-test-counts]', result ? countsHtml(result.checks) : '')
    setHidden(card, '[data-test-counts]', !result)
    setText(card, '[data-test-hint]', !result ? t('test.never_hint') : failed.length ? t('test.failed_list', failed.map(checkName).join(', ')) : '')
    setHidden(card, '[data-test-list]', !result)
    testButton.textContent = t(result ? 'test.again' : 'test.open')
    testButton.classList.toggle('primary', !result)
    const powerOff = result?.powerOff
    setHidden(card, '[data-test-off-note]', !powerOff || powerOff.isDone)
    setHidden(card, '[data-test-off-row]', !powerOff?.isDone)
    setHidden(card, '[data-test-send-row]', !result)
    setText(card, '[data-test-send-hint]', t(result?.isReported ? 'test.sent_hint' : 'test.send_hint'))
    sendButton.textContent = t(result?.isReported ? 'test.send_again' : 'test.send')
    sendButton.classList.toggle('primary', !!result && !result.isReported && !powerOff)
  }

  testButton.onclick = () => openDeviceTest(null, refresh)
  find(card, '[data-test-list]').onclick = () => openDeviceTest(result, refresh)
  card.querySelectorAll<HTMLButtonElement>('[data-test-off]').forEach(button => {
    button.onclick = async () => { if (await runAction(App.AnswerDeviceTestPowerOff(button.dataset.testOff!))) await refresh() }
  })
  sendButton.onclick = async () => { if (await runAction(App.OpenDeviceTestIssue())) await refresh() }
  return { refresh }
}

// ---- the dialog ----

/** Opens on a new test, or on the list of a finished one. */
function openDeviceTest(finished: devicetest.Result | null, onClose: () => void) {
  let isRunning = false
  let report = ''
  const dialog = openDialog({
    className: 'device-test',
    style: 'width:min(760px,92vw)',
    html: `<h2>${t('test.title')}</h2>
      <p class="muted" data-intro style="margin:0">${t('test.intro')}</p>
      <div class="note warn mt hidden" data-blocked>${icon('info')}<span data-blocked-text></span><button class="btn sm" data-leave>${t('test.leave_scenario')}</button></div>
      <div class="note warn mt hidden" data-off-note>${powerOffNote()}</div>
      <div class="checks hidden" data-checks></div>
      <div class="question hidden" data-question><p data-question-text></p><div class="answers">
        <button class="btn ghost" data-answer="skip">${t('test.skip')}</button><button class="btn" data-answer="no">${t('test.no')}</button><button class="btn primary" data-answer="yes">${t('test.yes')}</button></div></div>
      <div class="hidden" data-result><div class="counts" data-summary></div><p class="muted small" style="margin:8px 0 0" data-send-hint>${t('test.send_hint')}</p></div>
      <div class="foot"><button class="btn" data-close>${t('close')}</button><button class="btn hidden" data-stop>${t('test.stop')}</button>
        <button class="btn hidden" data-copy>${t('test.copy')}</button><button class="btn primary hidden" data-send>${t('test.send')}</button>
        <button class="btn primary" data-start disabled>${t('test.start')}</button></div>`,
    canDismiss: () => !isRunning, // leaving it needs the Stop button
    onClose: () => { stopListening(); onClose() },
  })
  const { panel } = dialog
  const list = dialog.find('[data-checks]')
  const startButton = dialog.find<HTMLButtonElement>('[data-start]')
  const stopButton = dialog.find<HTMLButtonElement>('[data-stop]')

  function renderChecks(checks: Check[]) {
    setHidden(panel, '[data-checks]', !checks.length)
    setHtml(panel, '[data-checks]', checks.map(checkHtml).join(''))
    list.querySelector('[data-status="running"]')?.scrollIntoView({ block: 'center' })
  }

  function render(test: TestState) {
    isRunning = test.isRunning
    renderChecks(test.checks)
    setHidden(panel, '[data-question]', !test.question)
    if (test.question) {
      const { kind, subject, args, answers } = test.question
      setText(panel, '[data-question-text]', t('test.ask.' + kind, subjectName('', subject), ...args))
      for (const answer of ['yes', 'no']) setHidden(panel, `[data-answer="${answer}"]`, !answers.includes(answer))
      dialog.find('[data-answer="yes"]').textContent = t(kind === 'power_off' ? 'test.will_do' : 'test.yes')
    }
    report = test.result?.report ?? ''
    setHidden(panel, '[data-close]', isRunning)
    setHidden(panel, '[data-stop]', !isRunning)
    setHidden(panel, '[data-intro]', true)
    setHidden(panel, '[data-result]', isRunning)
    for (const part of ['copy', 'send']) setHidden(panel, `[data-${part}]`, !test.result)
    setHidden(panel, '[data-send-hint]', !test.result || !!test.result.powerOff)
    setHidden(panel, '[data-off-note]', !test.result?.powerOff || test.result.powerOff.isDone)
    dialog.find('[data-send]').classList.toggle('primary', !test.result?.powerOff)
    // stopped before the end: there is nothing to send, only to start again
    const canStart = !isRunning && !test.result
    setHidden(panel, '[data-start]', !canStart)
    startButton.disabled = !canStart
    startButton.textContent = t('test.again')
    stopButton.disabled = false
    stopButton.textContent = t('test.stop')
    if (isRunning) return
    setHtml(panel, '[data-summary]', test.error ? escapeHtml(test.error) : countsHtml(test.checks))
    list.scrollTop = 0
  }
  const stopListening = EventsOn('devicetest', render)

  // the list before the start, or what keeps the test from starting
  async function loadPlan() {
    let blockedText = ''
    try {
      renderChecks(await App.PlanDeviceTest())
    } catch (error) {
      if (state.scenarios?.Active) blockedText = t('test.scenario', state.scenarios.Active)
      else if (state.battery?.Calibrating) blockedText = t('test.calibrating')
      else blockedText = describeError(error).message
    }
    setHidden(panel, '[data-blocked]', !blockedText)
    setText(panel, '[data-blocked-text]', blockedText)
    setHidden(panel, '[data-leave]', !state.scenarios?.Active)
    startButton.disabled = !!blockedText
  }

  dialog.find('[data-leave]').onclick = async () => { if (await runAction(App.DeactivateScenario())) await loadPlan() }
  startButton.onclick = async () => {
    startButton.disabled = true
    if (!await runAction(App.StartDeviceTest())) startButton.disabled = false
  }
  stopButton.onclick = () => {
    stopButton.disabled = true
    stopButton.textContent = t('test.stopping')
    App.StopDeviceTest()
  }
  panel.querySelectorAll<HTMLButtonElement>('[data-answer]').forEach(button => {
    button.onclick = () => App.AnswerDeviceTest(button.dataset.answer!)
  })
  dialog.find('[data-close]').onclick = () => dialog.close()
  dialog.find('[data-copy]').onclick = () => runAction(ClipboardSetText(report), t('test.copied'))
  dialog.find('[data-send]').onclick = () => runAction(App.OpenDeviceTestIssue())
  if (finished) render({ checks: finished.checks, question: null, isRunning: false, error: '', result: finished })
  else loadPlan()
}
