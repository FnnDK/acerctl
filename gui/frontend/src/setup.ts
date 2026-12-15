// System setup dialog: what acerd reports in System.Setup (the acer_wmi option,
// the Secure Boot key, missing modules), applied with one password and one
// restart. An "ask" item (acer_wmi blacklisted by another tool) has a button of
// its own and is never part of the main one. Opens by itself once per start
// while something is to do, and from Settings.

import { App, describeError, escapeHtml, showToast, state, type Dict } from './core'
import { openDialog, type Dialog } from './components/Dialog'
import { t } from './i18n'
import { icon } from './icons'

export const setupItems = (): Dict[] => state.system?.Setup ?? []
// something the user has to do now (not only waiting for a restart)
export const isSetupPending = () => setupItems().some(item => item.state === 'needed' || item.state === 'ask' || item.state === 'manual')

let openSetupDialog: Dialog | null = null

function itemText(item: Dict): string {
  const keys = [`setup.${item.id}.${item.state}.${item.detail}`, `setup.${item.id}.${item.state}`]
  for (const key of keys) if (t(key) !== key) return t(key, escapeHtml(item.detail ?? ''))
  return escapeHtml(`${item.state} ${item.detail ?? ''}`)
}

function itemsHtml(items: Dict[]): string {
  return items.map(item => {
    const stateIcon = item.state === 'reboot' ? icon('check') : icon('info')
    const ownButton = item.state === 'ask' ? `<button class="btn sm" data-apply="${escapeHtml(item.id)}">${t('setup.' + item.id + '.action')}</button>` : ''
    return `<div class="setup-item ${item.state}" data-id="${escapeHtml(item.id)}">${stateIcon}<div><b>${t('setup.' + item.id)}</b><p>${itemText(item)}</p>${ownButton}</div></div>`
  }).join('')
}

const toastError = (error: unknown) => { const { title, message } = describeError(error); showToast(title, message, 'error') }

export function openSetup() {
  if (openSetupDialog) return
  const dialog = openDialog({
    className: 'setup',
    html: `<h2>${t('setup.title')}</h2>
    <div data-body></div>
    <div class="foot"><button class="btn" data-cancel></button><button class="btn hidden" data-alt></button><button class="btn primary hidden" data-go></button></div>`,
    onClose: () => { openSetupDialog = null },
  })
  openSetupDialog = dialog
  const body = dialog.find('[data-body]')
  const cancelButton = dialog.find<HTMLButtonElement>('[data-cancel]')
  const altButton = dialog.find<HTMLButtonElement>('[data-alt]')
  const goButton = dialog.find<HTMLButtonElement>('[data-go]')
  cancelButton.onclick = () => dialog.close()

  const reboot = async () => {
    try { await App.Reboot() } catch (error) { toastError(error) }
  }

  // after ApplySetup: the code for the firmware's screen, and the restart
  const showDone = (code: string) => {
    body.innerHTML = `<p class="muted">${t('setup.done')}</p>` + (code ? `
      <div class="setup-code"><span>${t('setup.code')}</span><b class="num">${escapeHtml(code)}</b></div>
      <ol class="setup-steps"><li>${t('setup.step1')}</li><li>${t('setup.step2')}</li><li>${t('setup.step3')}</li></ol>` : '')
    cancelButton.textContent = t('setup.later')
    altButton.classList.add('hidden')
    goButton.textContent = t('setup.reboot_now')
    goButton.classList.remove('hidden')
    goButton.onclick = reboot
  }

  const apply = async (ids: string[], afterApply = showDone) => {
    const itemButtons = [...body.querySelectorAll<HTMLButtonElement>('[data-apply]')]
    const setBusy = (isBusy: boolean) => {
      goButton.disabled = altButton.disabled = isBusy
      itemButtons.forEach(button => { button.disabled = isBusy })
    }
    setBusy(true)
    try {
      afterApply(await App.ApplySetup(ids))
    } catch (error) {
      toastError(error)
    } finally {
      setBusy(false)
    }
  }

  const items = setupItems()
  const neededIds = items.filter(item => item.state === 'needed').map(item => item.id)
  const signingKey = items.find(item => item.id === 'signing_key')
  body.innerHTML = `<p class="muted">${items.length ? t('setup.sub') : t('setup.nothing')}</p>
    <div class="setup-items">${itemsHtml(items)}</div>
    ${neededIds.length ? `<div class="note mt">${icon('info')}<span>${neededIds.includes('signing_key') ? t('setup.note_key') : t('setup.note_reboot')}</span></div>` : ''}`
  // with other steps still to do the dialog stays, and the item shows its restart state
  body.querySelectorAll<HTMLButtonElement>('[data-apply]').forEach(itemButton => {
    const id = itemButton.dataset.apply!
    const row = itemButton.closest('.setup-item') as HTMLElement
    itemButton.onclick = () => apply([id], neededIds.length ? () => { row.outerHTML = itemsHtml([{ id, state: 'reboot' }]) } : showDone)
  })
  cancelButton.textContent = neededIds.length || items.some(item => item.state === 'ask') ? t('setup.later') : t('setup.close')
  if (neededIds.length) {
    goButton.textContent = t('setup.apply')
    goButton.classList.remove('hidden')
    goButton.onclick = () => apply(neededIds)
  } else if (items.some(item => item.state === 'reboot')) {
    goButton.textContent = t('setup.reboot_now')
    goButton.classList.remove('hidden')
    goButton.onclick = reboot
  }
  // the code is shown once; a lost code needs a new enrollment request
  if (signingKey?.state === 'reboot' && !neededIds.length) {
    altButton.textContent = t('setup.newcode')
    altButton.classList.remove('hidden')
    altButton.onclick = () => apply(['signing_key'])
  }
}
