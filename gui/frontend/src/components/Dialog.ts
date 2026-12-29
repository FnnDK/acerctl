// Dialog: a modal panel over a dimmed backdrop. A press on the backdrop or
// Esc closes the topmost one (an open dropdown or colour picker takes Esc
// first and stops it).
import { elementFrom, escapeHtml } from '../core'
import { t } from '../i18n'
import './Dialog.css'

export interface Dialog {
  panel: HTMLElement
  /** The element under the dialog that matches selector. */
  find<T extends Element = HTMLElement>(selector: string): T
  close(): void
}

interface DialogOptions {
  html: string // the panel's content
  className?: string
  style?: string
  /** False keeps Esc and a press on the backdrop from closing it (work in progress). */
  canDismiss?(): boolean
  onClose?(): void
}

const openDialogs: (Dialog & { dismiss(): void })[] = []
document.addEventListener('keydown', e => {
  if (e.key !== 'Escape' || !openDialogs.length) return
  e.stopPropagation()
  openDialogs[openDialogs.length - 1].dismiss()
})

export function openDialog({ html, className = '', style = '', canDismiss = () => true, onClose }: DialogOptions): Dialog {
  const backdrop = elementFrom(`<div class="backdrop"><div class="dialog ${className}"${style ? ` style="${style}"` : ''}>${html}</div></div>`)
  const dialog = {
    panel: backdrop.firstElementChild as HTMLElement,
    find: <T extends Element>(selector: string) => backdrop.querySelector(selector) as T,
    dismiss() { if (canDismiss()) dialog.close() },
    close() {
      if (!backdrop.isConnected) return
      backdrop.remove()
      openDialogs.splice(openDialogs.indexOf(dialog), 1)
      onClose?.()
    },
  }
  backdrop.addEventListener('click', e => { if (e.target === backdrop) dialog.dismiss() })
  openDialogs.push(dialog)
  document.body.append(backdrop)
  return dialog
}

/** A yes/no question; isDanger paints the confirm button red (deleting). */
export function askConfirmation(question: string, confirmLabel = t('ok'), isDanger = false): Promise<boolean> {
  return new Promise(resolve => {
    let isConfirmed = false
    const dialog = openDialog({
      style: 'width:min(440px,92vw)',
      html: `<p style="margin:0 0 6px;font-size:15px">${escapeHtml(question)}</p>
        <div class="foot"><button class="btn" data-cancel>${t('cancel')}</button><button class="btn primary ${isDanger ? 'danger' : ''}" data-confirm>${escapeHtml(confirmLabel)}</button></div>`,
      onClose: () => resolve(isConfirmed),
    })
    dialog.find('[data-cancel]').onclick = () => dialog.close()
    dialog.find('[data-confirm]').onclick = () => { isConfirmed = true; dialog.close() }
  })
}
