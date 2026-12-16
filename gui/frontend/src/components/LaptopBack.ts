// LaptopBack: a laptop seen from behind at an angle (SVG), as a parallel
// drawing: the base, tapering towards the front, with its rear corners cut,
// vent slots and ports on its rear face, vent slots on its side and the keys
// and touchpad that show left of the lid, and the open lid. The strip of the
// base behind the lid is the light bar, edge to edge round the cut corners;
// the lid carries a logo of our own (six rounded bars of one length at
// staggered heights). The light bar and the logo are drawn only when the
// model has them, and light from their RGB device's state as the keys of the
// Keyboard do.
import type { Dict } from '../core'
import { colorAt, litPartAttributes, setEffectPreview, type LightDevice } from '../lightDevice'
import './LaptopBack.css'

type Point = [number, number]
const add = (...points: Point[]): Point => points.reduce(([x, y], [dx, dy]) => [x + dx, y + dy], [0, 0])
const scaled = ([x, y]: Point, factor: number): Point => [x * factor, y * factor]
const length = ([x, y]: Point) => Math.hypot(x, y)
const unit = (point: Point): Point => scaled(point, 1 / length(point))
const path = (points: Point[]) => 'M' + points.map(([x, y]) => `${x.toFixed(1)} ${y.toFixed(1)}`).join('L') + 'Z'
const coordinates = ([x, y]: Point) => `${x.toFixed(2)} ${y.toFixed(2)}`
// A closed polygon with its corners rounded by radius (less on short edges).
function roundedPath(points: Point[], radius: number): string {
  const corners = points.map((corner, i) => {
    const previous = points[(i + points.length - 1) % points.length], next = points[(i + 1) % points.length]
    const toPrevious = add(previous, scaled(corner, -1)), toNext = add(next, scaled(corner, -1))
    const cut = Math.min(radius, length(toPrevious) / 2, length(toNext) / 2)
    return { corner, from: add(corner, scaled(unit(toPrevious), cut)), to: add(corner, scaled(unit(toNext), cut)) }
  })
  return 'M' + corners.map(({ corner, from, to }) => `${coordinates(from)}Q${coordinates(corner)} ${coordinates(to)}`).join('L') + 'Z'
}

// The outline of each piece (the base, the lid) is rounded by EDGE_RADIUS, in
// one curve where two of its faces meet; the light bar's corners by
// LIGHT_BAR_RADIUS on the base's top.
const EDGE_RADIUS = 3, LIGHT_BAR_RADIUS = 2.5
// The base: REAR_LEFT is its top rear-left corner; WIDTH runs along the rear
// edge and DEPTH towards the front. It is REAR_THICKNESS thick at the back and
// tapers to FRONT_THICKNESS at the front.
const REAR_LEFT: Point = [150, 252], WIDTH: Point = [280, -56], DEPTH: Point = [-140, -64]
const REAR_THICKNESS: Point = [0, 20], FRONT_THICKNESS: Point = [0, 7]
// Its rear corners are cut at 45 degrees, CORNER units along each edge.
const CORNER = 22
// The lid stands HINGE_SETBACK of the depth in front of the rear edge, which
// leaves a strip of the base's top behind it. LID_RISE is the lid's side, open
// at 105 degrees: mostly up and a little towards the back, so on screen it
// leans slightly right (a lid leaning left would be closing over the
// keyboard). Its screen side lies LID_THICKNESS in front of the back that
// faces us, so its thickness shows along its left and top edges.
const HINGE_SETBACK = 0.18, LID_RISE: Point = [33, -178], LID_THICKNESS: Point = [-3, -2.6]
// The hinge covers at the foot of the lid, over these spans of the width,
// HINGE_COVER_RISE of the lid up.
const HINGE_SPANS = [[0.05, 0.12], [0.88, 0.95]], HINGE_COVER_RISE = 0.06
// The vents: rows of slots VENT_SLOT units wide and VENT_GAP apart, starting
// VENT_FROM_CORNER units from a cut corner and VENT_PADDING from the face's top
// and bottom edges: REAR_VENT_SLOTS by each corner on the rear face, and
// SIDE_VENT_SLOTS on the side, getting shorter as it narrows towards the front.
const VENT_SLOT = 6.5, VENT_GAP = 2, VENT_FROM_CORNER = 3, VENT_PADDING = 3.5
const REAR_VENT_SLOTS = 4, SIDE_VENT_SLOTS = 6
// The ports in the middle of the rear face: [centre along the width, width, height, radius].
const PORTS = [[0.44, 6, 6, 3], [0.5, 10, 4.5, 1], [0.56, 6.5, 2.6, 1.3], [0.6, 6.5, 2.6, 1.3]]
// The deck, seen only where the base's top shows left of the lid: a grid of
// keys over KEYS_SPAN of the width and KEYS_DEPTH of the depth, and in front
// of it, the palm rest with the touchpad over TOUCHPAD_SPAN and TOUCHPAD_DEPTH.
const KEYS_SPAN = [0.06, 0.94], KEYS_DEPTH = [0.24, 0.6], KEY_COLUMNS = 15, KEY_ROWS = 6, KEY_GAP = 1.6
const TOUCHPAD_SPAN = [0.36, 0.64], TOUCHPAD_DEPTH = [0.66, 0.94]
const VIEW_WIDTH = 445, VIEW_HEIGHT = 278, PIXELS_PER_UNIT = 0.95
// The light bar fills the strip behind the lid, LIGHT_BAR_MARGIN inside its
// edges as seen on screen: from the rear edge to the lid, its ends following
// the cut corners. It lights in LIGHT_BAR_SEGMENTS slices across it, and
// glows beyond its edges.
const LIGHT_BAR_SEGMENTS = 48, LIGHT_BAR_MARGIN = 3.2
// The logo, drawn in LOGO_SIZE units and placed on the lid at LOGO_SCALE,
// LOGO_HEIGHT of the way up, upright on the lid's plane.
const LOGO_SIZE = 160, LOGO_SCALE = 0.42, LOGO_CENTER = LOGO_SIZE / 2, LOGO_HEIGHT = 0.52
// Its bars: BAR_COUNT bars, BAR_PITCH apart, in rings from the middle pair
// out. All have one length; each ring starts at its own height.
const BAR_COUNT = 6, BAR_WIDTH = 9, BAR_PITCH = 22, BAR_LENGTH = 100
const BAR_TOPS = [36, 55, 11] // per ring: the middle pair, the next pair down, the outer pair up

const HINGE_LEFT = add(REAR_LEFT, scaled(DEPTH, HINGE_SETBACK))
const FRONT_LEFT = add(REAR_LEFT, DEPTH)
const STRIP_DEPTH = length(DEPTH) * HINGE_SETBACK // the strip behind the lid, in its own units

export type LaptopPart = 'logo' | 'lightbar' // the ids of the lighting devices drawn

// How the lights glow: each of the logo's bars round itself (in the logo's
// units, drawn at LOGO_SCALE; on each bar, as WebKitGTK repaints a changed
// part only within its own filter region), the light bar's blurred copy beyond
// its edges. SVG filters, as WebKitGTK does not apply CSS filter functions
// (drop-shadow(), blur()) to SVG elements.
const GLOW_FILTERS = '<filter id="laptop-back-glow" x="-150%" y="-15%" width="400%" height="130%" color-interpolation-filters="sRGB">'
  + '<feGaussianBlur in="SourceGraphic" stdDeviation="3.5"/>'
  + '<feComponentTransfer><feFuncA type="linear" slope="0.7"/></feComponentTransfer><feMerge><feMergeNode/><feMergeNode in="SourceGraphic"/></feMerge></filter>'
  + '<filter id="laptop-back-blur" x="-10%" y="-50%" width="120%" height="200%" color-interpolation-filters="sRGB"><feGaussianBlur stdDeviation="2.5"/></filter>'

/** A transform that lays shapes drawn flat (x along xAxis, y along yAxis, in units of scale) on a plane through origin. */
function onPlane(origin: Point, xAxis: Point, yAxis: Point, scale = 1): string {
  const [a, b] = scaled(unit(xAxis), scale), [c, d] = scaled(unit(yAxis), scale)
  return `matrix(${[a, b, c, d, ...origin].map(value => value.toFixed(3)).join(' ')})`
}

const subtract = (a: Point, b: Point) => add(a, scaled(b, -1))
const cross = ([ax, ay]: Point, [bx, by]: Point) => ax * by - ay * bx
const dot = ([ax, ay]: Point, [bx, by]: Point) => ax * bx + ay * by
// Where a vector on the base's top (x along WIDTH, y along DEPTH, in their
// units) lands on screen.
const onTop = ([x, y]: Point): Point => add(scaled(unit(WIDTH), x), scaled(unit(DEPTH), y))

// A polygon on the base's top (counterclockwise in x, y) with each edge moved
// inwards by margin as seen on screen: the drawing foreshortens each
// direction differently, so each edge moves by its own amount. An edge that
// the others overtake is dropped.
function insetOnScreen(points: Point[], margin: number): Point[] {
  let edges = points.map((from, i): [Point, Point] => [from, points[(i + 1) % points.length]])
  for (;;) {
    const lines = edges.map(([from, to]) => {
      const direction = unit(subtract(to, from)), inwards: Point = [-direction[1], direction[0]]
      const shift = margin / Math.abs(cross(unit(onTop(direction)), onTop(inwards)))
      return { through: add(from, scaled(inwards, shift)), direction }
    })
    const corners = lines.map((line, i) => {
      const previous = lines[(i + lines.length - 1) % lines.length]
      const along = cross(subtract(line.through, previous.through), line.direction) / cross(previous.direction, line.direction)
      return add(previous.through, scaled(previous.direction, along))
    })
    const overtaken = edges.findIndex(([from, to], i) => dot(subtract(corners[(i + 1) % corners.length], corners[i]), subtract(to, from)) <= 0)
    if (overtaken < 0) return corners
    edges = edges.filter((_, i) => i !== overtaken)
  }
}

// The light bar's outline on the base's top, from the rear edge (x along the
// width, y towards the front): the strip behind the lid, inset.
function lightBarOutline(): Point[] {
  const width = length(WIDTH)
  return insetOnScreen([[0, CORNER], [CORNER, 0], [width - CORNER, 0], [width, CORNER], [width, STRIP_DEPTH], [0, STRIP_DEPTH]], LIGHT_BAR_MARGIN)
}

// A lit part of a strip at across (0-1): the light bar and the logo light
// in one row, so their parts have no height and lie as far from the middle
// as they are across from it.
const stripPart = (across: number) => litPartAttributes({ x: across, y: 0.5, distance: Math.abs(across - 0.5) * 2 })

// The light bar's slices across it, to be cut to its outline.
function lightBarSlices(): string {
  const width = length(WIDTH), xs = lightBarOutline().map(([x]) => x), left = Math.min(...xs)
  const sliceWidth = (Math.max(...xs) - left) / LIGHT_BAR_SEGMENTS
  return Array.from({ length: LIGHT_BAR_SEGMENTS }, (_, i) => {
    const x = left + i * sliceWidth
    return `<rect class="light" ${stripPart((x + sliceWidth / 2) / width)} x="${x.toFixed(2)}" y="0" `
      + `width="${(sliceWidth + 0.3).toFixed(2)}" height="${STRIP_DEPTH}"/>` // a little overlap hides the seams
  }).join('')
}

// The strip behind the lid, drawn on the base's top from the rear edge: the
// light bar, if the model has one.
function strip(hasLightBar: boolean): string {
  if (!hasLightBar) return ''
  const outline = roundedPath(lightBarOutline(), LIGHT_BAR_RADIUS), clipped = `<g clip-path="url(#laptop-back-light-bar)">${lightBarSlices()}</g>`
  return `<g transform="${onPlane(REAR_LEFT, WIDTH, DEPTH)}"><clipPath id="laptop-back-light-bar"><path d="${outline}"/></clipPath>`
    + `<path class="channel" d="${outline}"/><g data-part="lightbar"><g class="glow">${clipped}</g>${clipped}</g></g>`
}

function logo(): string {
  const bars = Array.from({ length: BAR_COUNT }, (_, i) => {
    const offset = i - (BAR_COUNT - 1) / 2
    const left = LOGO_CENTER + offset * BAR_PITCH - BAR_WIDTH / 2, top = BAR_TOPS[Math.floor(Math.abs(offset))]
    return `<rect class="light" ${stripPart((i + 0.5) / BAR_COUNT)} x="${left}" y="${top}" width="${BAR_WIDTH}" height="${BAR_LENGTH}" rx="${BAR_WIDTH / 2}"/>`
  })
  // the logo's x runs along the hinge and its y down the lid, centred on its spot
  const down = scaled(LID_RISE, -1)
  const center = add(HINGE_LEFT, scaled(WIDTH, 0.5), scaled(LID_RISE, LOGO_HEIGHT))
  const origin = add(center, scaled(unit(WIDTH), -LOGO_CENTER * LOGO_SCALE), scaled(unit(down), -LOGO_CENTER * LOGO_SCALE))
  return `<g class="logo" data-part="logo" transform="${onPlane(origin, WIDTH, down, LOGO_SCALE)}">${bars.join('')}</g>`
}

// A row of count vent slots from left, VENT_PADDING down, each as tall as
// the face's thicknessAt its middle allows with VENT_PADDING below too.
function ventSlots(left: number, count: number, thicknessAt: (middle: number) => number): string {
  return Array.from({ length: count }, (_, i) => {
    const x = left + i * (VENT_SLOT + VENT_GAP), height = thicknessAt(x + VENT_SLOT / 2) - 2 * VENT_PADDING
    return `<rect class="vent" x="${x.toFixed(1)}" y="${VENT_PADDING}" width="${VENT_SLOT}" height="${height.toFixed(1)}" rx="1"/>`
  }).join('')
}

// The rear face's vents by the cut corners and its ports, and the side's vent.
function ventsAndPorts(): string {
  const width = length(WIDTH), thickness = length(REAR_THICKNESS), fromCorner = CORNER + VENT_FROM_CORNER
  const rearRowLength = REAR_VENT_SLOTS * (VENT_SLOT + VENT_GAP) - VENT_GAP, rearThickness = () => thickness
  const rearVents = ventSlots(fromCorner, REAR_VENT_SLOTS, rearThickness) + ventSlots(width - fromCorner - rearRowLength, REAR_VENT_SLOTS, rearThickness)
  // the side's thickness tapers from the rear to the front
  const sideThickness = (along: number) => thickness + (length(FRONT_THICKNESS) - thickness) * along / length(DEPTH)
  const ports = PORTS.map(([along, portWidth, portHeight, radius]) =>
    `<rect class="port" x="${(along * width - portWidth / 2).toFixed(1)}" y="${(thickness - portHeight) / 2}" width="${portWidth}" height="${portHeight}" rx="${radius}"/>`).join('')
  return `<g transform="${onPlane(REAR_LEFT, WIDTH, REAR_THICKNESS)}">${rearVents}${ports}</g>`
    + `<g transform="${onPlane(REAR_LEFT, DEPTH, REAR_THICKNESS)}">${ventSlots(fromCorner, SIDE_VENT_SLOTS, sideThickness)}</g>`
}

function deck(): string {
  const width = length(WIDTH) * (KEYS_SPAN[1] - KEYS_SPAN[0]), depth = length(DEPTH) * (KEYS_DEPTH[1] - KEYS_DEPTH[0])
  const keyWidth = (width - KEY_GAP * (KEY_COLUMNS - 1)) / KEY_COLUMNS, keyDepth = (depth - KEY_GAP * (KEY_ROWS - 1)) / KEY_ROWS
  const caps = Array.from({ length: KEY_ROWS * KEY_COLUMNS }, (_, i) => {
    const column = i % KEY_COLUMNS, row = Math.floor(i / KEY_COLUMNS)
    return `<rect class="key" x="${(column * (keyWidth + KEY_GAP)).toFixed(1)}" y="${(row * (keyDepth + KEY_GAP)).toFixed(1)}" `
      + `width="${keyWidth.toFixed(1)}" height="${keyDepth.toFixed(1)}" rx="1.2"/>`
  })
  const origin = add(REAR_LEFT, scaled(WIDTH, KEYS_SPAN[0]), scaled(DEPTH, KEYS_DEPTH[0]))
  const touchpadOrigin = add(REAR_LEFT, scaled(WIDTH, TOUCHPAD_SPAN[0]), scaled(DEPTH, TOUCHPAD_DEPTH[0]))
  const touchpad = `<rect class="touchpad" x="0" y="0" width="${(length(WIDTH) * (TOUCHPAD_SPAN[1] - TOUCHPAD_SPAN[0])).toFixed(1)}" `
    + `height="${(length(DEPTH) * (TOUCHPAD_DEPTH[1] - TOUCHPAD_DEPTH[0])).toFixed(1)}" rx="3"/>`
  return `<g clip-path="url(#laptop-back-deck)"><g transform="${onPlane(origin, WIDTH, DEPTH)}">${caps.join('')}</g>`
    + `<g transform="${onPlane(touchpadOrigin, WIDTH, DEPTH)}">${touchpad}</g></g>`
}

// The hinge covers on the lid, from the hinge up: square where they meet the
// hinge, rounded at the top.
function hingeCovers(): string {
  const width = length(WIDTH), rise = length(LID_RISE) * HINGE_COVER_RISE, radius = 2
  const covers = HINGE_SPANS.map(([start, end]) => {
    const left = start * width, right = end * width
    return `<path class="hinge" d="M${left} 0H${right}V${rise - radius}A${radius} ${radius} 0 0 1 ${right - radius} ${rise}`
      + `H${left + radius}A${radius} ${radius} 0 0 1 ${left} ${rise - radius}Z"/>`
  })
  return `<g transform="${onPlane(HINGE_LEFT, WIDTH, LID_RISE)}">${covers.join('')}</g>`
}

// Where the lid's left edge crosses the base's front edge: the base's top is
// seen from the hinge up to there, left of the lid.
function lidOverFrontEdge(): Point {
  // FRONT_LEFT + s * WIDTH = HINGE_LEFT + u * LID_RISE, solved for u
  const [toHingeX, toHingeY] = add(HINGE_LEFT, scaled(FRONT_LEFT, -1))
  const determinant = LID_RISE[0] * WIDTH[1] - WIDTH[0] * LID_RISE[1]
  const u = (WIDTH[0] * toHingeY - WIDTH[1] * toHingeX) / determinant
  return add(HINGE_LEFT, scaled(LID_RISE, u))
}

// A linear gradient between two points, its stops as [offset, class].
function gradient(id: string, [fromX, fromY]: Point, [toX, toY]: Point, stops: [number, string][]): string {
  return `<linearGradient id="${id}" gradientUnits="userSpaceOnUse" x1="${fromX}" y1="${fromY}" x2="${toX}" y2="${toY}">`
    + stops.map(([offset, stopClass]) => `<stop offset="${offset}" class="${stopClass}"/>`).join('') + '</linearGradient>'
}

export function LaptopBack(attr: string, parts: { hasLogo: boolean, hasLightBar: boolean }): string {
  const rearRight = add(REAR_LEFT, WIDTH), hingeRight = add(HINGE_LEFT, WIDTH), crossing = lidOverFrontEdge()
  const lidTopLeft = add(HINGE_LEFT, LID_RISE), lidTopRight = add(hingeRight, LID_RISE)
  // the cut corners: where they meet the side (sideCorner*) and the rear edge (rearCorner*)
  const alongWidth = scaled(unit(WIDTH), CORNER), alongDepth = scaled(unit(DEPTH), CORNER)
  const sideCornerLeft = add(REAR_LEFT, alongDepth), rearCornerLeft = add(REAR_LEFT, alongWidth)
  const sideCornerRight = add(rearRight, alongDepth), rearCornerRight = add(rearRight, scaled(alongWidth, -1))
  const cornerThickness = add(REAR_THICKNESS, scaled(add(FRONT_THICKNESS, scaled(REAR_THICKNESS, -1)), CORNER / length(DEPTH)))
  const down = (point: Point, thickness: Point = REAR_THICKNESS) => add(point, thickness)
  // the faces meet square; each piece is then cut to its rounded outline,
  // which is drawn over them
  const side = path([sideCornerLeft, FRONT_LEFT, down(FRONT_LEFT, FRONT_THICKNESS), down(sideCornerLeft, cornerThickness)])
  const leftCorner = path([rearCornerLeft, sideCornerLeft, down(sideCornerLeft, cornerThickness), down(rearCornerLeft)])
  const rightCorner = path([rearCornerRight, sideCornerRight, down(sideCornerRight, cornerThickness), down(rearCornerRight)])
  const rear = path([rearCornerLeft, rearCornerRight, down(rearCornerRight), down(rearCornerLeft)])
  const top = path([sideCornerLeft, rearCornerLeft, rearCornerRight, sideCornerRight, hingeRight, HINGE_LEFT, crossing, FRONT_LEFT])
  const baseOutline = roundedPath([FRONT_LEFT, down(FRONT_LEFT, FRONT_THICKNESS), down(sideCornerLeft, cornerThickness), down(rearCornerLeft),
    down(rearCornerRight), down(sideCornerRight, cornerThickness), sideCornerRight, add(rearRight, DEPTH)], EDGE_RADIUS)
  const lid = path([HINGE_LEFT, hingeRight, lidTopRight, lidTopLeft])
  // the lid's thickness: along its left edge and its top edge
  const lidEdges = path([HINGE_LEFT, lidTopLeft, lidTopRight, add(lidTopRight, LID_THICKNESS), add(lidTopLeft, LID_THICKNESS), add(HINGE_LEFT, LID_THICKNESS)])
  const lidOutline = roundedPath([add(HINGE_LEFT, LID_THICKNESS), add(lidTopLeft, LID_THICKNESS), add(lidTopRight, LID_THICKNESS), lidTopRight, hingeRight, HINGE_LEFT], EDGE_RADIUS)
  // shading as lit from above: the base's top lightest, its side darkest, and
  // the lid a little lighter towards its top
  const shade = (id: string, stopClass: string, from: Point, to: Point) => gradient(id, from, to, [[0, stopClass + '-start'], [1, stopClass + '-end']])
  return `<svg class="laptop-back" ${attr} viewBox="0 0 ${VIEW_WIDTH} ${VIEW_HEIGHT}" style="max-width:${Math.round(VIEW_WIDTH * PIXELS_PER_UNIT)}px"><defs>`
    + shade('laptop-back-top', 'top', REAR_LEFT, FRONT_LEFT) + shade('laptop-back-side', 'side', REAR_LEFT, FRONT_LEFT)
    + shade('laptop-back-lid', 'lid', add(HINGE_LEFT, scaled(WIDTH, 0.5)), add(lidTopLeft, scaled(WIDTH, 0.5)))
    + `<clipPath id="laptop-back-deck"><path d="${path([sideCornerLeft, HINGE_LEFT, crossing, FRONT_LEFT])}"/></clipPath>`
    + `<clipPath id="laptop-back-base-outline"><path d="${baseOutline}"/></clipPath>`
    + `<clipPath id="laptop-back-lid-outline"><path d="${lidOutline}"/></clipPath>${GLOW_FILTERS}</defs>`
    + `<g clip-path="url(#laptop-back-base-outline)"><path class="base" d="${side}" fill="url(#laptop-back-side)"/><path class="base corner" d="${leftCorner}"/>`
    + `<path class="base corner" d="${rightCorner}"/><path class="base rear" d="${rear}"/>${ventsAndPorts()}`
    + `<path class="base" d="${top}" fill="url(#laptop-back-top)"/>${deck()}</g><path class="outline" d="${baseOutline}"/>${strip(parts.hasLightBar)}`
    + `<g clip-path="url(#laptop-back-lid-outline)"><path class="lid-edges" d="${lidEdges}"/><path class="lid" d="${lid}" fill="url(#laptop-back-lid)"/></g>`
    + `<path class="outline" d="${lidOutline}"/>${hingeCovers()}${parts.hasLogo ? logo() : ''}</svg>`
}

/** Paints one part in the colour of its zones (or the rainbow), dimmed by the brightness; unlit while off. */
export function paintLaptopBack(back: SVGElement, part: LaptopPart, lightState: Dict | undefined, device: LightDevice) {
  const group = back.querySelector<SVGGElement>(`[data-part=${part}]`)
  if (!group) return
  const brightness = (lightState?.brightness ?? 0) / 100
  setEffectPreview(group, lightState, device)
  group.querySelectorAll<SVGElement>('.light').forEach(light => {
    const color = colorAt(Number(light.dataset.x), lightState)
    // a lit LED: the colour itself, dimmed towards the unlit part (its glow
    // follows: GLOW_FILTERS)
    const fill = color ? `color-mix(in srgb, ${color} ${Math.round(40 + 60 * brightness)}%, #26212b)` : ''
    light.style.fill = fill
    light.style.stroke = fill
  })
}
