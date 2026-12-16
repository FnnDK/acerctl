// ReleaseList: the dialog behind Settings › Updates › "Install other
// versions": the newest releases on GitHub, pre-releases included, each with
// its notes (ReleaseNotes) and an Install button (older versions too). Releases without a
// signed SHA256SUMS cannot be installed from the app: they show the commands
// that run that release's own install.sh instead.
import { escapeHtml } from '../../core'
import { lang, t } from '../../i18n'
import { askConfirmation, openDialog } from '../Dialog'
import { openReleaseNotes } from './ReleaseNotes'
import './ReleaseList.css'

const REPO = 'FnnDK/acerctl'
const FIRST_INSTALL_SCRIPT = '0.1.5' // releases before it have no packaging/install.sh

export interface ReleaseListOptions {
  installedVersion: string
  /** acerctl came from the release packages, so acerd can install them */
  canInstall: boolean
  /** why canInstall is false, shown above the list */
  cannotInstallNote: string
  loadReleases(): Promise<Record<string, any>[]>
  /** starts installing version; true when it started */
  install(version: string): Promise<boolean>
  /** opens a link outside the app */
  openUrl(url: string): void
  /** install.sh's product line option: --nitro, --predator or --acer */
  installOption: string
}

// isOlder: X.Y.Z version is older than other.
function isOlder(version: string, other: string): boolean {
  const parts = (text: string) => text.replace(/^v/, '').split(/[-~+]/)[0].split('.').map(Number)
  const [a, b] = [parts(version), parts(other)]
  for (let i = 0; i < 3; i++) if (a[i] !== b[i]) return (a[i] ?? 0) < (b[i] ?? 0)
  return false
}

// A dialog over the list with the terminal commands that install an
// unsigned release with its own install.sh.
function openHowToInstall(version: string, installOption: string): void {
  const commands = `curl -fLO https://raw.githubusercontent.com/${REPO}/v${version}/packaging/install.sh\nsudo sh install.sh ${installOption}`
  const dialog = openDialog({
    className: 'release-howto',
    style: 'width:min(560px,92vw)',
    html: `<h2>${escapeHtml(t('upd.howto_title', version))}</h2>
      <p class="small muted">${t('upd.howto_hint')}</p>
      <pre>${escapeHtml(commands)}</pre>
      <p class="small faint">${t('upd.howto_older')}</p>
      <div class="foot"><button class="btn" data-close>${t('close')}</button></div>`,
  })
  dialog.find('[data-close]').onclick = () => dialog.close()
}

function releaseHtml(release: Record<string, any>, options: ReleaseListOptions): string {
  const version: string = release.Version
  const isInstalled = version === options.installedVersion.replace(/^v/, '') // a development build says v0.2.0-dirty
  const hasInstallScript = !isOlder(version, FIRST_INSTALL_SCRIPT)
  const date = release.Published ? new Date(release.Published).toLocaleDateString(lang() === 'pt' ? 'pt-BR' : 'en', { dateStyle: 'medium' }) : ''
  const action = isInstalled ? ''
    : release.Signed ? `<button class="btn sm" data-install="${escapeHtml(version)}" ${options.canInstall ? '' : 'disabled'}>${t('upd.install')}</button>`
      : hasInstallScript ? `<button class="btn sm" data-howto="${escapeHtml(version)}">${t('upd.howto')}</button>`
        : `<span class="small faint">${t('upd.no_installer')}</span>`
  return `<div class="release-row">
    <div class="release-name"><b>${escapeHtml(version)}</b>
      ${release.Prerelease ? `<span class="badge warn">${t('upd.prerelease')}</span>` : ''}
      ${isInstalled ? `<span class="badge active">${t('upd.installed')}</span>` : ''}
      <span class="small muted">${escapeHtml(date)}</span></div>
    <div class="release-actions">
      <button class="btn ghost sm" data-notes="${escapeHtml(version)}">${t('upd.notes')}</button>
      ${action}
    </div>
  </div>`
}

export function openReleaseList(options: ReleaseListOptions): void {
  const dialog = openDialog({
    className: 'release-list',
    style: 'width:min(560px,92vw)',
    html: `<h2>${t('upd.versions_title')}</h2>
      <p class="small muted">${t('upd.versions_hint')}</p>
      ${options.canInstall ? '' : `<div class="note">${escapeHtml(options.cannotInstallNote)}</div>`}
      <div class="release-rows" data-rows><p class="small muted">${t('upd.versions_loading')}</p></div>
      <div class="foot"><button class="btn" data-close>${t('close')}</button></div>`,
  })
  const rows = dialog.find('[data-rows]')
  let releases: Record<string, any>[] = []
  dialog.find('[data-close]').onclick = () => dialog.close()
  rows.onclick = async e => {
    const button = (e.target as HTMLElement).closest<HTMLButtonElement>('button')
    if (!button) return
    const noted = releases.find(release => release.Version === button.dataset.notes)
    if (noted) openReleaseNotes(noted, options.openUrl)
    if (button.dataset.howto) openHowToInstall(button.dataset.howto, options.installOption)
    const version = button.dataset.install
    if (!version) return
    const question = isOlder(version, options.installedVersion)
      ? t('upd.downgrade_confirm', version, options.installedVersion)
      : t('upd.install_confirm', version)
    if (!(await askConfirmation(question, t('upd.install')))) return
    if (await options.install(version)) dialog.close()
  }
  options.loadReleases().then(
    loaded => {
      releases = loaded
      rows.innerHTML = releases.map(release => releaseHtml(release, options)).join('')
    },
    error => { rows.innerHTML = `<p class="small muted">${escapeHtml(t('upd.versions_failed', String(error?.message ?? error)))}</p>` },
  )
}
