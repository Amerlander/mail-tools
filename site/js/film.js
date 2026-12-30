// The film: one shot without a cut. T is the place in it: the whole part is the chapter, the rest how far the page has been
// scrolled through it. Everything follows from T, so scrolling back plays the film backwards; only falling and floating follow the clock.
import { clamp, lerp, span, smooth, inOut, out, settle, mix3, add, sub, mul, dot, norm, euler, slerp, turn, qmul, light, len } from './math.js'
import { PLINTH, SLOT } from './world.js'
import { NINA, TOTAL } from './mails.js'

export const END = 8

// The film in six steps, one for each swipe. SCRIPT says at which second it is where (T); STEPS are the seconds it stops at.
// Between two stops it runs at its own pace, never on the finger.
const SCRIPT = [[0, 0], [2.7, 1.75], [3, 2.02], [6.2, 2.98], [7.2, 3.6], [10.2, 4.5], [10.9, 4.75], [13.3, 6.2], [14.6, 6.72], [15.2, 6.98], [18, 7.335]]
export const STEPS = [0, 2.7, 6.2, 10.2, 14.6, 18]
export const FLOOD = 0, TRY = 1, TIDY = 2, HOME = 3, FIND = 4, FILE = 5
export const placeAt = second => {
  const i = Math.max(0, Math.min(SCRIPT.findLastIndex(k => second >= k[0]), SCRIPT.length - 2))
  return lerp(SCRIPT[i][1], SCRIPT[i + 1][1], span(second, SCRIPT[i][0], SCRIPT[i + 1][0]))
}
const PART = .82

const rad = d => d * Math.PI / 180
const YELLOW = light('#f7c81f'), PAPER = [.90, .895, .87], FIR = light('#205b43')

// T, camera, what it looks at, angle, shift of the picture (wide, tall screens), aperture
const SHOTS = [
  [0, [0, 9, 38], [0, 9.8, 10], 36, [0, 0], [0, 0], .055],
  [.85, [0, 10.6, 37], [0, 11.6, 12], 36, [0, 0], [0, 0], .05],
  [1.3, [0, 12, 36.4], [0, 12, 13], 36, [0, 0], [0, 0], .012],
  [1.9, [0, 12, 35], [0, 12, 12], 36, [0, 0], [0, 0], .012],
  [2.2, [-3, 11, 33], [0, 8, 6], 36, [.1, 0], [0, -.1], .02],
  [2.55, [-10, 8, 27], [0, 3.8, 1], 34, [.3, 0], [0, -.3], .025],
  [2.95, [-4.8, 7.4, 24.6], [0, 2.75, 0], 30.5, [.33, 0], [0, -.32], .026],
  [3.1, [-4.2, 7.6, 24.8], [0, 2.75, 0], 30.5, [.31, 0], [0, -.32], .024],
  [4.3, [0, 21, 34], [0, 1.4, -4], 36, [0, -.22], [0, -.24], .006],
  [4.5, [0, 21.3, 33.6], [0, 1.4, -4.4], 36, [0, -.22], [0, -.24], .006],
  [4.75, [0, 13, 2], [0, 1.5, -26], 42, [0, -.3], [0, -.42], .015],
  [5.05, [0, 6.4, -26], [0, 2, -52], 46, [0, -.26], [0, -.4], .02],
  [5.8, [0, 5.4, -122], [0, 1.6, -150], 46, [0, -.24], [0, -.4], .02],
  [6.2, [0, 9.6, -166], [0, .6, -196], 42, [.08, -.12], [0, -.3], .02],
  [6.85, [0, 9.2, -169], [0, 1.6, -197], 40, [.1, -.1], [0, -.3], .02],
  [7.08, [0, 10, -173], [0, 9.9, -190], 34, [.3, 0], [0, -.07], .03],
  [7.99, [0, 10, -173], [0, 10, -190], 34, [.3, 0], [0, -.07], .03],
  [8, [0, 9, 38], [0, 9, 10], 32, [.46, 0], [0, .4], .03],
  [9, [0, 9, 37.4], [0, 9, 10], 32, [.46, 0], [0, .4], .03],
]
// The finish of the picture bends colours a little; the backgrounds are bent the other way first, so that they are what they say.
function straight(c) {
  const bend = v => {
    const x = Math.min(...v), off = x < .08 ? x - 6.25 * x * x : .04, w = v.map(a => a - off), p = Math.max(...w)
    if (p < .76) return w
    const n = 1 - .0576 / (p - .52), g = 1 - 1 / (.15 * (p - n) + 1)
    return w.map(a => a * n / p * (1 - g) + n * g)
  }
  let v = [...c]
  for (let i = 0; i < 60; i++) { const b = bend(v); v = v.map((a, k) => clamp(a + (c[k] - b[k]) * .7, 0, 3)) }
  return v
}
const C = (bg, floor, sun, sunCol, sky, ground, fog, cookie, exposure, vignette, soft) =>
  ({ bg: straight(light(bg)), floor: light(floor), sun: norm(sun), sunCol, sky, ground, fog, cookie, exposure, vignette, soft })
const NIGHT = C('#04291c', '#0f3325', [-.45, .8, .75], [1.5, 1.52, 1.42], [.17, .27, .24], [.04, .10, .08], .021, 0, 1, .7, 2.4)
const WALL = C('#053c29', '#174634', [-.35, .6, .95], [1.25, 1.25, 1.15], [.42, .52, .48], [.2, .3, .26], .017, 0, 1, .7, 2.4)
const DAY = C('#e4eae6', '#dde4df', [-.72, .72, .95], [2.35, 2.12, 1.76], [.46, .54, .58], [.34, .35, .33], .0115, 1, 1, .3, 1.6)
const VAULT = C('#02130d', '#12251d', [-.4, .85, .55], [1.7, 1.7, 1.55], [.13, .2, .18], [.05, .08, .07], .0165, 0, 1, .7, 1.6)
const DAWN = C('#83ba9c', '#86b59b', [-.5, .68, .95], [1.7, 1.6, 1.4], [.5, .6, .58], [.3, .4, .35], .0135, .3, 1, .5, 2)
const DUSK = C('#1f6a4d', '#3b7a5f', [-.6, .8, .75], [2, 1.85, 1.6], [.3, .42, .38], [.15, .24, .2], .0135, .5, 1, .5, 1.6)
const GOLD = C('#fbdf77', '#fbdf77', [-.5, .75, .8], [1.45, 1.38, 1.25], [.7, .68, .6], [.6, .48, .2], .05, 0, 1, .12, 2.6)
const LAST = C('#0b5239', '#205b43', [-.5, .75, .7], [1.75, 1.7, 1.55], [.42, .52, .48], [.12, .22, .17], .012, 0, 1, .5, 2.6)
// the shelf stands in the light while the archive behind it lies in the dark
const EVENING = C('#04241a', '#1c4434', [-.45, .8, .75], [2.1, 2, 1.75], [.26, .36, .32], [.1, .16, .14], .0112, 0, 1, .55, 1.6)
const LIGHTS = [[0, NIGHT], [.6, NIGHT], [1.25, WALL], [2.05, WALL], [2.3, DAWN], [2.62, DAY], [3.05, DAY], [3.45, DUSK], [3.95, EVENING], [4.55, EVENING], [5, VAULT], [6.86, VAULT], [7.05, GOLD], [7.99, GOLD], [8, LAST], [9, LAST]]

function between(keys, t) {
  let i = 0
  while (i < keys.length - 2 && t >= keys[i + 1][0]) i++
  return [i, span(t, keys[i][0], keys[i + 1][0])]
}
// a curve through all points, with the speed of the neighbours, so that the camera never stops at one
function curve(keys, col, i, u) {
  const k = j => keys[clamp(j, 0, keys.length - 1)], a = k(i), b = k(i + 1), h = b[0] - a[0]
  const slope = j => {
    const p = k(j - 1), n = k(j + 1), c = k(j)
    if (n[0] - p[0] === 0 || Math.abs(c[0] - 8) < .02) return c[col].map(() => 0)
    return c[col].map((_, x) => {
      const l = c[0] > p[0] ? (c[col][x] - p[col][x]) / (c[0] - p[0]) : 0, r = n[0] > c[0] ? (n[col][x] - c[col][x]) / (n[0] - c[0]) : 0
      return l * r <= 0 ? 0 : 2 * l * r / (l + r) // never beyond a key
    })
  }
  const ma = slope(i), mb = slope(i + 1), u2 = u * u, u3 = u2 * u
  return a[col].map((v, x) => (2 * u3 - 3 * u2 + 1) * v + (u3 - 2 * u2 + u) * h * ma[x] + (3 * u2 - 2 * u3) * b[col][x] + (u3 - u2) * h * mb[x])
}

export class Film {
  constructor(world) {
    this.world = world
    this.clock = 0; this.fall = 0; this.undo = 0; this.undoTo = 0
    this.pointer = [0, 0]; this.sway = [0, 0]; this.wind = 0
    this.nina = 0; this.ninaTo = 0; this.asked = 0; this.askedTo = 0
    this.riseTo = new Float32Array(world.risen.length)
    this.intro = 0
    this.sorted = 0
    this.stream = 0 // how much further the copies have come while the film stands at them
  }

  // which letters of the archive the search has found; null while nothing is asked
  found(kinds) {
    this.askedTo = kinds ? 1 : 0
    let n = 0
    this.world.copies.forEach(([kind, year], i) => { const hit = kinds?.[kind][year] ? 1 : 0; this.riseTo[i] = hit; n += hit })
    this.ninaTo = kinds?.[NINA][17] ? 1 : 0
    this.stirred = true
    return n
  }

  frame(T, dt, view, still = false) {
    const w = this.world, ease = r => still ? 1 : 1 - Math.exp(-dt * r), tall = clamp((1.15 - view[0] / view[1]) / .5)
    if (!still) this.clock += dt
    const t = this.clock, wide = (a, b) => mix3(a, b, tall)

    // camera
    const [i, u] = between(SHOTS, T)
    let eye = curve(SHOTS, 1, i, u), at = curve(SHOTS, 2, i, u)
    const lens = curve(SHOTS.map(s => [s[0], [s[3], ...s[4], ...s[5], s[6]]]), 1, i, u)
    const shift = [lerp(lens[1], lens[3], tall), lerp(lens[2], lens[4], tall)]
    // beside the shelf stands text, so it needs more of the width
    const room = lerp(1.15, 1.6, smooth(T, 2.3, 2.55) * (1 - smooth(T, 3.9, 4.15)) * (1 - tall)) - .37 * tall * smooth(T, 3.3, 4.2) * (1 - smooth(T, 4.5, 5)), zoom = Math.max(1, room / (view[0] / view[1])), fov = 2 * Math.atan(Math.tan(rad(lens[0]) / 2) * zoom)
    this.sway = this.sway.map((s, k) => lerp(s, this.pointer[k], ease(2.5)))
    const far = Math.min(1, len(sub(at, eye)) / 24)
    eye = add(eye, [this.sway[0] * .9 * far + Math.sin(t * .31) * .1, -this.sway[1] * .5 * far + Math.sin(t * .23) * .08, (1 - out(this.intro)) * 7])

    // light
    const [li, lu] = between(LIGHTS, T), A = LIGHTS[li][1], B = LIGHTS[li + 1][1], m = lu * lu * (3 - 2 * lu), light = {}
    for (const k in A) light[k] = Array.isArray(A[k]) ? mix3(A[k], B[k], m) : lerp(A[k], B[k], m)

    // letters
    this.undo = still ? this.undoTo : this.undo + Math.sign(this.undoTo - this.undo) * Math.min(Math.abs(this.undoTo - this.undo), dt / 3.2)
    const sort = clamp((T - 2.06) / .84) * (1 - inOut(this.undo))
    const settleDown = smooth(T, .5, 1.25)
    if (!still) this.fall += dt * lerp(1.15, 0, settleDown) + (1 - out(this.intro)) * dt * 14
    this.wind = lerp(this.wind, 0, ease(1.6))
    this.sorted = w.count(sort)

    // Nina's copy comes off first, alone; then the others come year by year, and go on coming while one looks
    this.stream = still ? 70 : T < 3.5 ? 0 : T > 4.3 && T < 4.7 ? Math.min(this.stream + dt * 11, 230) : this.stream
    const fill = (T < 4.5 ? lerp(8, -45, span(T, 4.12, 4.5)) : lerp(-45, -290, span(T, 4.5, 5.7))) - this.stream * smooth(T, 4.12, 4.35)

    // risen letters of the archive
    if (this.stirred) {
      let moving = false
      const r = w.risen, k = ease(5)
      for (let n = 0; n < r.length; n++) { const d = this.riseTo[n] - r[n]; if (Math.abs(d) > .002) { r[n] += d * k * (.55 + (n * 7 % 13) / 14); moving = true } else r[n] = this.riseTo[n] }
      w.rise(r); this.stirred = moving
    }
    this.nina = lerp(this.nina, this.ninaTo, ease(4)); this.asked = lerp(this.asked, this.askedTo, ease(4))

    // the pointer as a ray into the scene
    const f = norm(sub(at, eye)), right = norm([-f[2], 0, f[0]]), up = [right[1] * f[2] - right[2] * f[1], right[2] * f[0] - right[0] * f[2], right[0] * f[1] - right[1] * f[0]]
    const ty = Math.tan(fov / 2), ray = norm(add(f, add(mul(right, (this.pointer[0] - shift[0]) * ty * view[0] / view[1]), mul(up, (this.pointer[1] - shift[1]) * ty))))

    const papers = this.papers(T, t, eye, tall, wide)
    const tile = T >= 8 ? this.end(T - 8, t, tall, papers) : null
    const hero = papers[0], focus = this.focus(T, eye, hero, at)

    let shadow
    if (T < 2.3 || T >= 8) shadow = [0, eye[1], T >= 8 ? 28 : 19, T >= 8 ? 6 : 21]
    else if (T < 4.8) shadow = [0, 3.6, lerp(3, -8, smooth(T, 3.1, 4)), lerp(lerp(21, 11, smooth(T, 2.3, 2.9)), 24, smooth(T, 3.1, 4))]
    else if (T < 6.95) shadow = [0, 2, eye[2] - 22, 25]
    else shadow = [0, 10, -179, 5]

    return {
      eye, at, fov, shift, view, time: t, focus, aperture: still ? 0 : lens[5], ...light, band: [0, 0, 0],
      wave: 999, mark: YELLOW, wall: smooth(T, .55, 1.2), bar: T < 3.2 ? Math.max(1 - smooth(T, 2.7, 2.95), smooth(this.undo, 0, .3)) : T >= 8 ? 0 : smooth(T, 3.6, 4) * (1 - smooth(T, 6.8, 6.95)), scan: smooth(T, 1.12, 1.62), sort, fall: this.fall,
      hole: this.hole ?? [0, 0, 6, 4], ray, push: this.wind * (1 - smooth(T, .5, .9)),
      fill, dim: this.asked * smooth(T, 6, 6.15) * .8,
      floorOn: T >= 8 ? 0 : smooth(T, 2.2, 2.62) * (1 - smooth(T, 6.9, 7.02)), labels: 1, shadow,
      show: { storm: T < 4.8, shelf: T > 2.12 && T < 5, archive: T > 3.45 && T < 7.12 },
      papers, tile, titles: [], ...this.clearing(T),
    }
  }

  // Letters give way where text stands. boxes: from the page, middle and half size in parts of the picture.
  clearing(T) {
    const b = this.boxes ?? [], none = { clear: [0, 0, 0, 0], clearHow: [0, 0, .1] }
    if (T < .8) return b[0] ? { clear: b[0], clearHow: [.9 * (1 - smooth(T, .4, .75)), 17, .2] } : none
    if (T < 2) return b[1] ? { clear: b[1], clearHow: [.97 * smooth(T, 1.05, 1.3), 24.6, .1] } : none
    if (T < 3.3) return b[2] ? { clear: b[2], clearHow: [.93 * smooth(T, 2.2, 2.36) * (1 - smooth(T, 3.05, 3.3)), 0, .16] } : none
    if (T < 4.9) return b[3] ? { clear: b[3], clearHow: [.94 * smooth(T, 3.5, 3.9) * (1 - smooth(T, 4.6, 4.9)), 0, .13] } : none
    if (T < 6.95) return b[4] ? { clear: b[4], clearHow: [.94 * smooth(T, 5.7, 6) * (1 - smooth(T, 6.75, 6.9)), 0, .13] } : none
    return none
  }

  // sharp is what the chapter is about
  focus(T, eye, hero, at) {
    const near = Math.max(1, len(sub(hero.p, eye))), dist = len(sub(at, eye))
    if (T < 1) return lerp(near + 2, 23, smooth(T, .6, 1))
    if (T < 2) return 23
    if (T < 4.5) return dist - 1
    if (T < 6.9) return lerp(dist - 1, 17, smooth(T, 4.5, 4.9))
    return near
  }

  // the letter from Nina, its copy, the sheets and the reply
  papers(T, t, eye, tall, wide) {
    const list = [], base = { paper: YELLOW, lining: FIR, cell: NINA }
    const drift = add([0, Math.sin(t * .8) * .09, 0], [Math.sin(t * .5) * .06, 0, 0])
    if (T < 5) {
      const storm = add(wide([2.75, 10.7, 27.6], [1.1, 13.4, 27]), drift), air = add(wide([0, 13.55, 26], [0, 14.6, 24]), mul(drift, .5))
      const rest = [PLINTH[0], PLINTH[1] + .66, PLINTH[2] - .02]
      const a = inOut(span(T, .55, 1.15)), b = inOut(span(T, 2.12, 2.8))
      let p = mix3(storm, air, a); p = mix3(p, rest, b); p[1] += Math.sin(b * Math.PI) * 1.2; p[2] += Math.sin(b * Math.PI) * 3
      const enter = 1 - out(clamp(this.intro * 1.1 - .1)); p = add(p, [enter * 5, enter * 7, enter * 6])
      const q0 = euler(-.12 + Math.sin(t * .6) * .07 + enter * 3, -.42 + Math.sin(t * .43) * .16 + enter * 2, .16 + Math.sin(t * .52) * .06), q1 = euler(Math.sin(t * .7) * .04, Math.sin(t * .5) * .1, 0), q2 = euler(-.2, .08, 0)
      list.push({ ...base, p, q: slerp(slerp(q0, q1, a), q2, b), s: lerp(lerp(1.3, 1.22, a), 1.16, b), glow: lerp(.06, 0, b) })
    }
    if (T > 3.5 && T < 8) {
      const from = [PLINTH[0], PLINTH[1] + .66, PLINTH[2]], slot = SLOT
      // the copy comes off, waits in the air above the original, and then flies ahead into the archive
      const above = add(wide([3.4, 8.9, 6], [2.2, 9.6, 6]), mul(drift, 2)), beside = add(eye, add(wide([1.9, -2.6, -9.5], [.2, -3, -9]), drift))
      const w0 = inOut(span(T, 3.68, 4.16)), w1 = inOut(span(T, 4.5, 4.95)), w2 = inOut(span(T, 5.72, 6.08)), up = this.rose(T)
      let p = mix3(from, above, w0); p[2] += Math.sin(w0 * Math.PI) * 2.5; p = mix3(p, beside, w1)
      p = mix3(p, slot, w2); p = add(p, [0, up * 1.9, up * .6])
      let q = slerp(euler(-.2, .08, 0), euler(-.38 + Math.sin(t * .7) * .08, -.12 + Math.sin(t * .5) * .12, .1), w0)
      q = slerp(q, euler(-.5 + Math.sin(t * .7) * .08, -.25 + Math.sin(t * .5) * .12, .12), w1)
      q = slerp(q, euler(-.24 * (1 - up), up * Math.sin(t * .9) * .08, 0), w2)
      const env = { ...base, p, q, s: lerp(lerp(lerp(1.16, 1.5, w0), 1.1, w1), 1 + up * .25, w2), glow: .05 + up * .12 + .1 * w0 * (1 - w1) }
      this.copyAt = p
      if (T > 6.86) this.letter(T < 7 ? T - 7 : (T - 7) / PART, t, env, tall, list); else list.push(env)
    }
    return list
  }
  rose(T) { return Math.max(this.nina * smooth(T, 6.1, 6.2), smooth(T, 6.8, 6.88)) }

  // It opens, is read, gets its reply, and the reply goes out.
  letter(p, t, env, tall, list) {
    const E = [0, 10, -173], D = tall * -.9, at = (x, y, z) => [E[0] + x, E[1] + y, E[2] - z - D], air = [0, Math.sin(t * .9) * .025, 0]
    const back = euler(0, Math.PI, 0), k = (a, b) => inOut(span(p, a, b))

    // the yellow envelope comes, turns, opens and sinks out of the way
    const come = k(-.14, .07), sink = k(.2, .29), gone = k(.72, .82)
    let q = slerp(env.q, qmul(euler(.06, 0, -.03), back), k(-.08, .09))
    const front = add(at(0, -.25, 6), air)
    let pos = mix3(env.p, front, come)
    pos = mix3(pos, at(-.12, -1.52, 6.7), sink); pos = add(pos, [0, -gone * 3.2, 0])
    q = slerp(q, qmul(euler(-.25, 0, .07), back), sink)
    const e = { ...env, p: pos, q, s: lerp(env.s, 1.12, come), flap: settle(span(p, .09, .15)), glow: lerp(env.glow, 0, come) }
    list.push(e)

    // Nina's letter
    if (p > .08) {
      const slide = k(.13, .2), open = k(.18, .27), aside = k(.45, .54), leave = k(.72, .82)
      let s = add(pos, mul([0, 1, 0], slide * 1.15 - .06)); s = mix3(s, add(at(0, .06, 5.75), air), open)
      s = mix3(s, at(lerp(-.95, -.45, tall), .42, 7.1), aside); s = add(s, [0, -leave * 4.5, 0])
      let r = slerp(euler(.06, 0, .03), euler(-.03, -.05 + Math.sin(t * .6) * .02, .012), open); r = slerp(r, euler(-.05, .3, .07), aside)
      list.push({ sheet: 1, p: s, q: r, s: 1.05, fold: 1 - k(.19, .28), curl: .1, thin: lerp(.14, 1, k(.17, .22)), mark: out(span(p, .3, .36)) })
    }
    // the reply: written, approved, folded, in the envelope
    if (p > .44) {
      const enter = k(.45, .54), fold = k(.75, .815), into = k(.8, .855), fly = span(p, .905, 1), go = fly * fly * (3 - 2 * fly)
      const send = add(add(at(.02, -.3, 5.9), air), [go * 1.6, go * go * 5.5, -go * 9])
      const count = this.world.written[1].count
      const eq = qmul(euler(.05 - go * .9, 0, -.03 - go * .5), back), rise = k(.74, .8)
      if (p > .73) list.push({ paper: PAPER, lining: FIR, p: add(send, [0, -(1 - rise) * 3.4, 0]), q: eq, s: 1.12, flap: 1 - k(.855, .9) })
      if (p < .87) {
        let s = mix3(at(.7, -3.6, 5), add(at(.06, .02, 5.6), air), enter)
        const over = add(send, [0, 1.15, .02]); s = mix3(s, over, fold); s = mix3(s, add(send, [0, -.05, 0]), into)
        const r = slerp(euler(-.5, -.3, -.2), euler(-.03, -.07 + Math.sin(t * .55) * .02, -.01), enter)
        list.push({ sheet: 2, p: s, q: slerp(r, euler(.05, 0, .03), fold), s: 1.05, fold, curl: .07 * (1 - fold), thin: lerp(1, .14, k(.79, .825)), lines: this.typed(span(p, .53, .67), count), caret: p > .52 && p < .7 && (t * 1.6 % 1 < .6 || p < .67) ? 1 : 0 })
      }
    }
    if (p < 0) list.length = 1
  }
  // so far has the reply been written: whole lines, and how much of the next one
  typed(u, count) {
    const widths = this.world.written[1].widths, total = widths.reduce((a, b) => a + b + .04, 0)
    let left = u * total
    for (let i = 0; i < count; i++) { if (left <= widths[i]) return i + clamp(left, 0, .999); left -= widths[i] + .04 }
    return count - 1 + Math.min(widths[count - 1], .999)
  }

  // The reply lands on the tile and is the icon of the program; Nina's letter waits for its answer.
  end(p, t, tall, list) {
    const c = [0, 9, 28.4], bob = Math.sin(t * .8) * .05, rise = out(span(p, .2, .5)), dock = inOut(span(p, .46, .78))
    const q = euler(-.08 + Math.sin(t * .5) * .05 - this.sway[1] * .12, .26 + Math.sin(t * .37) * .08 + this.sway[0] * .25, .03), centre = add(c, [0, bob - (1 - rise) * 6, 0])
    const seat = place3(centre, q, [0, 0, .035]), from = add(c, [3.5, 6, 5])
    let e = mix3(from, seat, dock)
    list.push({ paper: PAPER, lining: FIR, p: e, q: slerp(euler(1.2, Math.PI + 1.6, .8), qmul(q, turn([0, 1, 0], Math.PI)), dock), s: .96, flap: 0, icon: smooth(dock, .86, 1) })
    const n = out(span(p, .56, .86))
    list.unshift({ paper: YELLOW, lining: FIR, cell: NINA, p: add(c, [lerp(.86, .95, tall) + (1 - n) * 5 * tall, lerp(-1.42, -.86, tall) + Math.sin(t * .7 + 1) * .05 - (1 - n) * 5 * (1 - tall), 1.5]), q: euler(-.18, -.3 + Math.sin(t * .45) * .06, .1), s: lerp(.82, .62, tall) })
    return { p: centre, q, s: 1 }
  }
}
import { rotate } from './math.js'
const place3 = (p, q, o) => add(p, rotate(q, o))
export { TOTAL }
