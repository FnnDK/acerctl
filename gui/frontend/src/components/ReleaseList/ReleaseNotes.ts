// ReleaseNotes: a dialog with one release's notes, rendered from their
// Markdown. Its links and "Open on GitHub" go to the browser.
import { escapeHtml } from '../../core'
import { t } from '../../i18n'
import { openDialog } from '../Dialog'
import { markdownToHtml } from './markdown'
import './ReleaseNotes.css'

/** release: one entry of App.UpdateReleases() (Version, URL, Notes, …) */
export function openReleaseNotes(release: Record<string, any>, openUrl: (url: string) => void): void {
  const dialog = openDialog({
    className: 'release-notes',
    style: 'width:min(640px,92vw)',
    html: `<h2>${escapeHtml(t('upd.notes_title', release.Version))}</h2>
      <div class="release-notes-body" data-notes-body>${release.Notes
        ? markdownToHtml(release.Notes)
        : `<p class="muted">${t('upd.notes_empty')}</p>`}</div>
      <div class="foot">
        ${release.URL ? `<button class="btn ghost" data-github>${t('upd.notes_github')}</button>` : ''}
        <button class="btn" data-close>${t('close')}</button>
      </div>`,
  })
  dialog.find('[data-close]').onclick = () => dialog.close()
  const githubButton = dialog.panel.querySelector<HTMLElement>('[data-github]')
  if (githubButton) githubButton.onclick = () => openUrl(release.URL)
  dialog.find('[data-notes-body]').addEventListener('click', e => {
    const link = (e.target as HTMLElement).closest<HTMLElement>('[data-link]')
    if (!link) return
    e.preventDefault()
    openUrl(link.dataset.link!)
  })
}
