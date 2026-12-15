import type { Dict, State } from '../core'

// What main.ts needs from a page: its element, built once, and the hooks it
// calls as the daemon's state and samples arrive.
export interface Page {
  element: HTMLElement
  isLive: boolean // wants Monitor samples while shown
  update(state: State): void
  showSample?(sample: Dict): void
  onShown?(): void
}
