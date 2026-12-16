// The themed controls (Dropdown, ColorPicker) hide a native input and stand
// in for it. The input stays the source of truth: pages build it, read and
// assign its value and get its usual events. Pages assign .value (or
// .selectedIndex) directly, so the stand-in hooks those setters to follow.

/** The prototype's own accessor for property, which bypasses the hook. */
export function nativeAccessor(prototype: object, property: string): PropertyDescriptor {
  return Object.getOwnPropertyDescriptor(prototype, property)!
}

/** Runs afterAssign after each assignment to input[property]. */
export function hookAssignments(input: HTMLElement, property: string, accessor: PropertyDescriptor, afterAssign: () => void) {
  Object.defineProperty(input, property, {
    configurable: true,
    get: () => accessor.get!.call(input),
    set: value => { accessor.set!.call(input, value); afterAssign() },
  })
}
