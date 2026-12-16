// Dropdown: WebKitGTK opens a <select> as a GTK popup menu that CSS cannot
// reach, so the open list never matched the theme. mountDropdowns() hides
// each native select and puts a button and a themed listbox in its place.
// The select stays the source of truth: pages build its options, read and
// set .value, and get the usual input/change events. Keyboard as in the ARIA
// select-only combobox: arrows, Home/End, PageUp/PageDown, Enter/Space, Esc,
// Tab, Alt+arrows and type-ahead.
import { icon } from '../icons'
import { hookAssignments, nativeAccessor } from './nativeInput'
import { createPopover, verticalRoom, windowBounds, WINDOW_PADDING } from './popover'
import './Dropdown.css'

const valueAccessor = nativeAccessor(HTMLSelectElement.prototype, 'value')
const indexAccessor = nativeAccessor(HTMLSelectElement.prototype, 'selectedIndex')
const TYPEAHEAD_MS = 700 // letters typed within this time form one prefix
const LIST_GAP = 4
let dropdownCount = 0

/** Replaces every select under root that has no dropdown yet. */
export function mountDropdowns(root: ParentNode) {
  root.querySelectorAll('select').forEach(select => { if (!select.dataset.dropdown) mountDropdown(select) })
}

/** Whether the user is on the dropdown that stands in for select (its button has the focus, never the hidden select). */
export function isDropdownFocused(select: HTMLSelectElement): boolean {
  const focused = document.activeElement
  return focused === select || (!!focused && focused === select.nextElementSibling && focused.classList.contains('dropdown'))
}

const foldText = (text: string) => text.normalize('NFD').replace(/[̀-ͯ]/g, '').toLowerCase().trim()

function mountDropdown(select: HTMLSelectElement) {
  const listId = `dropdown${++dropdownCount}`
  const button = document.createElement('button')
  button.type = 'button'
  button.className = 'dropdown'
  button.setAttribute('role', 'combobox')
  button.setAttribute('aria-haspopup', 'listbox')
  button.setAttribute('aria-expanded', 'false')
  button.setAttribute('aria-controls', listId)
  const name = select.getAttribute('aria-label') ?? select.previousElementSibling?.textContent?.trim()
  if (name) button.setAttribute('aria-label', name)
  button.innerHTML = `<span class="dropdown-value"></span>${icon('chevron')}`
  const valueLabel = button.firstElementChild as HTMLElement
  const list = document.createElement('div')
  list.className = 'popover dropdown-list'
  list.id = listId
  list.setAttribute('role', 'listbox')

  select.dataset.dropdown = listId
  select.tabIndex = -1
  select.setAttribute('aria-hidden', 'true')
  select.after(button)

  let activeIndex = -1 // option under the keyboard or the pointer while open
  let typedText = '', typedAt = 0

  const popover = createPopover({
    anchor: button,
    panel: list,
    beforeOpen: renderOptions,
    place: placeList,
    afterClose() {
      button.removeAttribute('aria-activedescendant')
      typedText = ''
    },
  })
  const isOptionEnabled = (index: number) => {
    const option = select.options[index]
    return !!option && !option.disabled && !(option.parentElement as HTMLOptGroupElement | null)?.disabled
  }

  // Shows the select's state on the button and in the open list.
  function showSelection() {
    valueLabel.textContent = select.selectedOptions[0]?.textContent ?? ''
    button.disabled = select.disabled
    if (!popover.isOpen()) return
    if (select.disabled) { popover.close(); return }
    list.querySelectorAll<HTMLElement>('[data-index]').forEach(option => option.setAttribute('aria-selected', String(Number(option.dataset.index) === select.selectedIndex)))
  }
  // Pages set .value or .selectedIndex directly: keep the button in step...
  hookAssignments(select, 'value', valueAccessor, showSelection)
  hookAssignments(select, 'selectedIndex', indexAccessor, showSelection)
  // ... and new options, labels, disabled flags or selected attributes.
  new MutationObserver(() => { if (popover.isOpen()) renderOptions(); showSelection() })
    .observe(select, { childList: true, subtree: true, characterData: true, attributes: true })
  // A click on the select's <label> lands on the hidden select: focus the button.
  select.addEventListener('click', () => button.focus())
  select.addEventListener('focus', () => button.focus())

  function renderOptions() {
    list.innerHTML = Array.from(select.options).map((_, index) => `<div class="dropdown-option" role="option" id="${listId}-${index}" data-index="${index}"
      aria-selected="${index === select.selectedIndex}"${isOptionEnabled(index) ? '' : ' aria-disabled="true"'}><span></span>${icon('check')}</div>`).join('')
    list.querySelectorAll<HTMLElement>('[data-index] > span').forEach((label, index) => { label.textContent = select.options[index].textContent })
    if (activeIndex >= select.options.length) activeIndex = -1
    if (activeIndex >= 0) setActive(activeIndex)
  }

  function setActive(index: number, shouldScroll = true) {
    list.querySelector('.dropdown-option.active')?.classList.remove('active')
    activeIndex = index
    const option = list.querySelector<HTMLElement>(`[data-index="${index}"]`)
    if (!option) { button.removeAttribute('aria-activedescendant'); return }
    option.classList.add('active')
    button.setAttribute('aria-activedescendant', option.id)
    if (!shouldScroll) return
    // by hand: scrollIntoView could also scroll the page behind the list
    if (option.offsetTop < list.scrollTop) list.scrollTop = option.offsetTop - 4
    else if (option.offsetTop + option.offsetHeight > list.scrollTop + list.clientHeight) list.scrollTop = option.offsetTop + option.offsetHeight - list.clientHeight + 4
  }

  // Moves the active option by count enabled options, stopping at the ends.
  function moveActive(count: number) {
    const direction = Math.sign(count)
    let index = activeIndex, remaining = Math.abs(count)
    for (let next = activeIndex + direction; next >= 0 && next < select.options.length && remaining > 0; next += direction) {
      if (isOptionEnabled(next)) { index = next; remaining-- }
    }
    if (index === -1) index = edgeOption(direction > 0 ? 1 : -1)
    if (index >= 0) setActive(index)
  }
  // The first (1) or last (-1) enabled option.
  function edgeOption(from: 1 | -1): number {
    const count = select.options.length
    for (let step = 0; step < count; step++) {
      const index = from > 0 ? step : count - 1 - step
      if (isOptionEnabled(index)) return index
    }
    return -1
  }

  function choose(index: number) {
    if (!isOptionEnabled(index) || index === select.selectedIndex) return
    indexAccessor.set!.call(select, index)
    showSelection()
    select.dispatchEvent(new Event('input', { bubbles: true }))
    select.dispatchEvent(new Event('change', { bubbles: true }))
  }

  // Type-ahead: letters typed within TYPEAHEAD_MS form one prefix; the same
  // letter again cycles through the options that start with it.
  function typeahead(char: string) {
    const now = Date.now()
    typedText = now - typedAt > TYPEAHEAD_MS ? char : typedText + char
    typedAt = now
    const query = foldText(typedText)
    if (!query) return
    const isCycling = [...query].every(letter => letter === query[0])
    const prefix = isCycling ? query[0] : query
    const count = select.options.length
    const start = isCycling || activeIndex < 0 ? activeIndex + 1 : activeIndex
    for (let step = 0; step < count; step++) {
      const index = (start + step + count) % count
      if (isOptionEnabled(index) && foldText(select.options[index].textContent ?? '').startsWith(prefix)) { setActive(index); return }
    }
  }

  // Puts the list under the button, or above it when the window has more
  // room there, kept inside the window.
  function placeList() {
    const anchorRect = button.getBoundingClientRect()
    list.style.minWidth = `${anchorRect.width}px`
    list.style.maxWidth = `${windowBounds().width - 2 * WINDOW_PADDING}px`
    list.style.maxHeight = 'none'
    const wantedHeight = Math.min(list.offsetHeight, 320)
    const { bounds, below, above, isAbove } = verticalRoom(anchorRect, wantedHeight, LIST_GAP)
    list.style.maxHeight = `${Math.max(Math.min(wantedHeight, isAbove ? above : below), 40)}px`
    list.style.top = isAbove ? 'auto' : `${anchorRect.bottom + LIST_GAP}px`
    list.style.bottom = isAbove ? `${innerHeight - anchorRect.top + LIST_GAP}px` : 'auto'
    list.style.left = `${Math.max(bounds.left + WINDOW_PADDING, Math.min(anchorRect.left, bounds.right - WINDOW_PADDING - list.offsetWidth))}px`
    list.classList.toggle('up', isAbove)
  }

  function open(activeAt?: number) {
    if (popover.isOpen() || select.disabled) return
    popover.open()
    setActive(activeAt ?? (isOptionEnabled(select.selectedIndex) ? select.selectedIndex : edgeOption(1)))
  }

  button.addEventListener('click', () => { if (popover.isOpen()) popover.close(); else open() })
  button.addEventListener('keydown', e => {
    const key = e.key
    if (e.ctrlKey || e.metaKey) return
    let isHandled = true
    if (!popover.isOpen()) {
      if (key === 'ArrowDown' || key === 'ArrowUp' || key === 'Enter' || key === ' ' || key === 'F4') open()
      else if (key === 'Home') open(edgeOption(1))
      else if (key === 'End') open(edgeOption(-1))
      else if (key.length === 1 && !e.altKey) { open(); typeahead(key) }
      else isHandled = false
    } else if (e.altKey && (key === 'ArrowUp' || key === 'ArrowDown')) {
      if (key === 'ArrowUp') choose(activeIndex)
      popover.close()
    } else if (key === 'ArrowDown') moveActive(1)
    else if (key === 'ArrowUp') moveActive(-1)
    else if (key === 'Home') setActive(edgeOption(1))
    else if (key === 'End') setActive(edgeOption(-1))
    else if (key === 'PageDown' || key === 'PageUp') {
      const optionHeight = list.querySelector<HTMLElement>('.dropdown-option')?.offsetHeight || 32
      moveActive((key === 'PageDown' ? 1 : -1) * Math.max(1, Math.floor(list.clientHeight / optionHeight) - 1))
    } else if (key === 'Enter' || (key === ' ' && !(typedText && Date.now() - typedAt < TYPEAHEAD_MS))) { choose(activeIndex); popover.close() }
    else if (key === 'Escape') { popover.close(); e.stopPropagation() }
    else if (key === 'Tab') { choose(activeIndex); popover.close(); isHandled = false } // focus moves on as usual
    else if (key.length === 1 && !e.altKey) typeahead(key)
    else isHandled = false
    if (isHandled) e.preventDefault()
  })

  list.addEventListener('mousedown', e => e.preventDefault()) // keep the focus on the button
  list.addEventListener('pointermove', e => {
    const option = (e.target as HTMLElement).closest<HTMLElement>('[data-index]')
    const index = Number(option?.dataset.index)
    if (option && index !== activeIndex && isOptionEnabled(index)) setActive(index, false)
  })
  list.addEventListener('click', e => {
    const option = (e.target as HTMLElement).closest<HTMLElement>('[data-index]')
    if (!option || !isOptionEnabled(Number(option.dataset.index))) return
    choose(Number(option.dataset.index))
    popover.close()
    button.focus()
  })

  showSelection()
}
