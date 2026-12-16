// Switch: an on/off toggle drawn over a hidden checkbox, which keeps the
// state, the change event and :disabled.
import './Switch.css'

/** The switch's markup; attr marks its checkbox, e.g. 'data-tray'. */
export function Switch(attr: string, isChecked = false): string {
  return `<label class="switch"><input type="checkbox" ${attr} ${isChecked ? 'checked' : ''}><span></span></label>`
}

/** Flips at once and asks apply to make it so; flips back when apply says it failed. */
export function bindSwitch(checkbox: HTMLInputElement, apply: (isOn: boolean) => Promise<boolean>) {
  checkbox.onchange = async () => {
    const isOn = checkbox.checked
    if (!(await apply(isOn))) checkbox.checked = !isOn
  }
}
