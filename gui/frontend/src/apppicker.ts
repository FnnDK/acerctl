import { apps } from '../wailsjs/go/models'
import { App, el, esc, toast } from './core'
import { lang, t } from './i18n'
import { icon } from './icons'

// The scenario editor's app list: chips for the apps App Sync looks for, a
// field for names typed by hand (games: Steam/Proton exe names) and a picker
// of the installed applications and the processes running now. The Go side
// (gui/internal/apps) maps each application to the process names App Sync
// matches; a scenario stores only those names.

let installed: Promise<apps.Entry[]> | null = null
let installedLang = ''
let known: apps.Entry[] = [] // the last scan, for synchronous lookups

/** The installed apps (one scan per language, or a fresh one). */
export function loadInstalled(fresh = false): Promise<apps.Entry[]> {
  if (!installed || fresh || installedLang !== lang()) {
    installedLang = lang()
    installed = App.InstalledApps(lang()).catch(() => []).then(l => (known = l))
  }
  return installed
}

// What the daemon stores (scenarios.NormalizeApp): the basename, lower case.
export const normalizeApp = (s: string) => s.trim().replace(/^.*[/\\]/, '').toLowerCase()

const sameApp = (a: string, b: string) => a.replace(/\.exe$/, '') === b.replace(/\.exe$/, '')
const entryFor = (list: apps.Entry[], name: string) => list.find(e => e.match.some(m => sameApp(m, name)))
const fold = (s: string) => s.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase()

/** How the active scenario came to be: the app App Sync saw (its icon and name), or by hand. */
export function activeSourceHtml(app: string, short = false): string {
  if (!app) return esc(t(short ? 'scn.by_hand_short' : 'scn.by_hand'))
  if (!installed) loadInstalled()
  const e = entryFor(known, normalizeApp(app))
  return t(short ? 'scn.by_app_short' : 'scn.by_app', `${appIcon(e?.icon, fallbackFor(app))}<b>${esc(e?.name ?? app)}</b>`)
}

function appIcon(src: string | undefined, fallback: string, cls = 'ai'): string {
  return src
    ? `<img class="${cls}" src="${esc(src)}" alt="" loading="lazy" draggable="false" data-fb="${fallback}">`
    : `<span class="${cls} ph">${icon(fallback)}</span>`
}
const fallbackFor = (name: string) => (name.endsWith('.exe') ? 'game' : 'apps')

// A broken icon file falls back to the placeholder.
function iconFallback(root: HTMLElement) {
  root.addEventListener('error', e => {
    const img = e.target as HTMLImageElement
    if (img.tagName !== 'IMG') return
    img.replaceWith(el(`<span class="${img.className} ph">${icon(img.dataset.fb ?? 'apps')}</span>`))
  }, true)
}

/** The Apps field of the scenario editor; values() includes a name still in the input. */
export function appsField(initial: string[]): { el: HTMLElement, values: () => string[] } {
  let names = [...new Set(initial.map(normalizeApp).filter(Boolean))]
  let list: apps.Entry[] = []
  const root = el(`<div class="field apps-field"><span>${t('scn.apps')} — <span class="faint">${t('scn.apps_hint')}</span></span>
    <div class="app-chips" data-chips></div>
    <div class="app-add">
      <input type="text" data-in placeholder="${esc(t('scn.app_manual'))}" spellcheck="false">
      <button class="btn" type="button" data-add>${icon('plus')}${t('scn.app_add')}</button>
      <button class="btn" type="button" data-pick>${icon('apps')}${t('scn.app_pick')}</button>
    </div>
  </div>`)
  const chips = root.querySelector('[data-chips]') as HTMLElement
  const input = root.querySelector('[data-in]') as HTMLInputElement
  iconFallback(chips)

  const render = () => {
    // One chip per application (its names together), one per other name.
    const groups: { key: string, label: string, icon?: string, raw: boolean, names: string[] }[] = []
    for (const n of names) {
      const e = entryFor(list, n)
      const key = e ? e.id : 'n:' + n
      const g = groups.find(x => x.key === key)
      if (g) g.names.push(n)
      else groups.push({ key, label: e?.name ?? n, icon: e?.icon, raw: !e, names: [n] })
    }
    chips.innerHTML = groups.length
      ? groups.map((g, i) => `<span class="app-chip ${g.raw ? 'raw' : ''}" title="${esc(g.names.join(', '))}">
          ${appIcon(g.icon, fallbackFor(g.names[0]))}<span>${esc(g.label)}</span>
          <button type="button" data-rm="${i}" title="${esc(t('scn.app_remove'))}">${icon('x')}</button></span>`).join('')
      : `<span class="small faint">${t('scn.apps_none')}</span>`
    chips.querySelectorAll<HTMLElement>('[data-rm]').forEach(b => {
      b.onclick = () => { const g = groups[Number(b.dataset.rm)]; names = names.filter(n => !g.names.includes(n)); render() }
    })
  }
  const add = (more: string[]) => {
    for (const n of more.map(normalizeApp)) if (n && !names.includes(n)) names.push(n)
    render()
  }
  const addTyped = () => {
    const v = input.value.split(/[\n,]/).map(s => s.trim()).filter(Boolean)
    if (!v.length) return
    add(v)
    input.value = ''
    input.focus()
  }
  ;(root.querySelector('[data-add]') as HTMLElement).onclick = addTyped
  input.onkeydown = e => { if (e.key === 'Enter') { e.preventDefault(); addTyped() } }
  ;(root.querySelector('[data-pick]') as HTMLElement).onclick = async () => {
    const picked = await pickApps(names)
    list = await loadInstalled() // the picker scanned again
    add(picked)
  }

  render()
  loadInstalled().then(l => { list = l; render() })
  return {
    el: root,
    values: () => {
      const typed = input.value.split(/[\n,]/).map(normalizeApp).filter(Boolean)
      return [...new Set([...names, ...typed])]
    },
  }
}

type Tab = 'installed' | 'running'

/** Opens the picker; resolves with the names of the apps chosen (none when cancelled). */
export function pickApps(have: string[]): Promise<string[]> {
  return new Promise(resolve => {
    const b = el(`<div class="backdrop"><div class="dialog picker">
      <div class="pk-head"><h2>${t('pick.title')}</h2>
        <div class="seg" data-tabs><button class="on" data-tab="installed">${t('pick.installed')}</button><button data-tab="running">${t('pick.running')}</button></div>
      </div>
      <label class="pk-search">${icon('search')}<input type="text" data-q placeholder="${esc(t('pick.search'))}" spellcheck="false"></label>
      <div class="pk-body" data-body></div>
      <div class="foot"><span class="pk-sum" data-sum></span><button class="btn" data-x>${t('scn.cancel')}</button><button class="btn primary" data-ok disabled>${icon('plus')}<span data-oklabel>${t('pick.add')}</span></button></div>
    </div></div>`)
    const q = <T extends HTMLElement>(s: string) => b.querySelector(s) as T
    const body = q<HTMLElement>('[data-body]')
    const search = q<HTMLInputElement>('[data-q]')
    iconFallback(body)

    let tab: Tab = 'installed'
    let inst: apps.Entry[] | null = null
    let run: apps.Process[] | null = null
    const chosen = new Map<string, { label: string, names: string[] }>() // key → names to add
    const has = (names: string[]) => names.length > 0 && names.every(n => have.some(h => sameApp(h, n)))

    const summary = () => {
      const names = [...new Set([...chosen.values()].flatMap(c => c.names))]
      q<HTMLElement>('[data-sum]').textContent = names.length ? t('pick.adds', names.join(', ')) : ''
      q<HTMLElement>('[data-oklabel]').textContent = chosen.size ? `${t('pick.add')} (${chosen.size})` : t('pick.add')
      q<HTMLButtonElement>('[data-ok]').disabled = !chosen.size
    }

    const viaHint = (e: apps.Entry) => (e.via_kind === 'interpreter' ? t('pick.interp', e.via ?? '') : t('pick.via', e.via ?? ''))

    const renderInstalled = (f: string) => {
      if (!inst) { body.innerHTML = `<div class="empty">${t('pick.loading')}</div>`; return }
      const shown = inst.filter(e => !f || fold([e.name, e.generic ?? '', e.comment ?? '', e.id, ...(e.keywords ?? []), ...e.match].join(' ')).includes(f))
      body.innerHTML = shown.length
        ? `<div class="app-grid">${shown.map(e => {
          const added = has(e.match), off = !e.match.length
          const tip = off ? viaHint(e) : added ? t('pick.added') : e.match.join(', ')
          return `<button type="button" class="app-tile ${added ? 'have' : ''} ${off ? 'off' : ''} ${chosen.has(e.id) ? 'sel' : ''}" data-id="${esc(e.id)}" title="${esc(tip)}">
            ${appIcon(e.icon, 'apps')}<span class="nm">${esc(e.name)}</span><span class="ck">${icon('check')}</span></button>`
        }).join('')}</div>`
        : `<div class="empty">${t('pick.none')}</div>`
    }

    const renderRunning = (f: string) => {
      if (!run) { body.innerHTML = `<div class="empty">${t('pick.loading')}</div>`; return }
      const shown = run.filter(p => !f || fold(p.name + ' ' + p.match).includes(f))
      const section = (kind: string, title: string) => {
        const rows = shown.filter(p => p.kind === kind)
        return rows.length ? `<div class="pk-sec">${title}</div><div class="proc-list">${rows.map(p => {
          const added = has([p.match])
          return `<button type="button" class="proc ${added ? 'have' : ''} ${chosen.has('p:' + p.match) ? 'sel' : ''}" data-p="${esc(p.match)}" title="${esc(added ? t('pick.added') : p.match)}">
            ${appIcon(p.icon, kind === 'windows' ? 'game' : kind === 'app' ? 'apps' : 'cpu')}
            <span class="nm">${esc(p.name)}${p.count > 1 ? ` <span class="faint">×${p.count}</span>` : ''}</span><code>${esc(p.match)}</code><span class="ck">${icon('check')}</span></button>`
        }).join('')}</div>` : ''
      }
      const html = section('app', t('pick.apps')) + section('windows', t('pick.windows')) + section('other', t('pick.other'))
      body.innerHTML = `<div class="pk-hint small muted"><span>${t('pick.running_hint')}</span><button type="button" class="btn sm ghost" data-refresh>${icon('refresh')}${t('pick.refresh')}</button></div>`
        + (html || `<div class="empty">${t('pick.none')}</div>`)
    }

    const render = () => {
      const f = fold(search.value.trim())
      if (tab === 'installed') renderInstalled(f)
      else renderRunning(f)
      summary()
    }

    const loadRunning = () => {
      run = null
      render()
      App.RunningApps(lang()).then(l => { run = l; render() }).catch(e => { run = []; render(); toast(String(e), '', 'error') })
    }

    const close = (out: string[]) => { document.removeEventListener('keydown', onKey); b.remove(); resolve(out) }
    const finish = () => close([...new Set([...chosen.values()].flatMap(c => c.names))])
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') { e.stopPropagation(); close([]) } }
    document.addEventListener('keydown', onKey)

    const toggle = (key: string, label: string, names: string[]) => {
      if (chosen.has(key)) chosen.delete(key)
      else chosen.set(key, { label, names })
    }
    body.onclick = e => {
      const target = e.target as HTMLElement
      if (target.closest('[data-refresh]')) { loadRunning(); return }
      const tile = target.closest<HTMLElement>('[data-id]')
      if (tile && inst) {
        const a = inst.find(x => x.id === tile.dataset.id)!
        if (!a.match.length) { toast(a.name, viaHint(a)); return }
        if (has(a.match)) return
        toggle(a.id, a.name, a.match)
        tile.classList.toggle('sel', chosen.has(a.id))
        summary()
        return
      }
      const row = target.closest<HTMLElement>('[data-p]')
      if (row && run) {
        const m = row.dataset.p!
        if (has([m])) return
        toggle('p:' + m, m, [m])
        row.classList.toggle('sel', chosen.has('p:' + m))
        summary()
      }
    }
    body.ondblclick = e => {
      const hit = (e.target as HTMLElement).closest<HTMLElement>('[data-id],[data-p]')
      if (hit?.classList.contains('sel')) finish()
    }
    q<HTMLElement>('[data-tabs]').onclick = e => {
      const btn = (e.target as HTMLElement).closest<HTMLButtonElement>('[data-tab]')
      if (!btn || btn.dataset.tab === tab) return
      tab = btn.dataset.tab as Tab
      b.querySelectorAll('[data-tab]').forEach(x => x.classList.toggle('on', x === btn))
      if (tab === 'running' && !run) loadRunning()
      else render()
      search.focus()
    }
    search.oninput = render
    q<HTMLElement>('[data-x]').onclick = () => close([])
    q<HTMLElement>('[data-ok]').onclick = finish
    b.onclick = e => { if (e.target === b) close([]) }

    document.body.append(b)
    render()
    search.focus()
    loadInstalled(true).then(l => { inst = l; render() })
  })
}
