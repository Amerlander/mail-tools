// The opening film of a new installation, "one letter"; auftakt.js plays it. The stage (letters, shelf, light, paper) is that of the product
// page (site/js, served as welt/, embed.go); the cut is its own and follows the clock: letters fall, everything holds its breath, the light
// goes on, it is quiet, and a blank sheet becomes the first form. Every picture depends only on the time t, so any moment can be drawn by itself.
import { random, clamp, lerp, span, smooth, inOut, mix3, add, sub, mul, dot, norm, cross, euler, slerp, light, len, place } from './welt/math.js'
import { FOLDERS, MAILS, NINA, TOTAL, LETTER, REPLY } from './welt/mails.js'
import { World, SHELF, PLINTH } from './welt/world.js'
import * as S from './welt/shaders.js'

const LANG = document.documentElement.lang // 'de' or 'en'

PLINTH[2] = 13 // nearer than on the product page: the one letter stands in front

// --- the times of the film, in seconds
const HALT = 5.35 // everything hangs still from here on
export const LICHT = 7.5 // the light goes on
const RUHE = 10.1 // all of it is in the shelf
export const SATZ = 10.2 // the sentence
export const BLATT = 12.9 // the blank sheet rises
export const FORM = 14.5 // sheet and form lie on each other
export const ENDE = 15.5

const YELLOW = light('#f7c81f'), GREY = [.62, .64, .61], FIR = light('#205b43')
const N0 = [.45, 10.05, 26] // where Nina's letter hangs
const NINA_V = 4.4

// a curve through keys [time, value], with the speed of the neighbours, never beyond a key
function keys(list) {
  const val = v => Array.isArray(v) ? v : [v], single = !Array.isArray(list[0][1])
  return t => {
    let i = 0
    while (i < list.length - 2 && t >= list[i + 1][0]) i++
    const k = j => list[clamp(j, 0, list.length - 1)], a = k(i), b = k(i + 1), h = b[0] - a[0], u = clamp((t - a[0]) / h), u2 = u * u, u3 = u2 * u
    const slope = (j, x) => {
      const p = k(j - 1), c = k(j), n = k(j + 1)
      if (p === c || n === c) return 0
      const l = (val(c[1])[x] - val(p[1])[x]) / (c[0] - p[0]), r = (val(n[1])[x] - val(c[1])[x]) / (n[0] - c[0])
      return l * r <= 0 ? 0 : 2 * l * r / (l + r)
    }
    const o = val(a[1]).map((v, x) => (2 * u3 - 3 * u2 + 1) * v + (u3 - 2 * u2 + u) * h * slope(i, x) + (3 * u2 - 2 * u3) * val(b[1])[x] + (u3 - u2) * h * slope(i + 1, x))
    return single ? o[0] : o
  }
}

// how fast the letters fall: slowly, then more and more, then a stop with a small breath backwards
const RATE = keys([[0, .8], [1.4, .8], [2.6, 1.15], [4.1, 2], [4.62, 2.05], [4.98, -.1], [HALT, 0], [20, 0]])
const STEP = 1 / 120, FALLEN = [0]
for (let i = 1; i * STEP <= HALT; i++) FALLEN.push(FALLEN[i - 1] + RATE((i - .5) * STEP) * STEP)
const TF = FALLEN.at(-1)
const fallen = t => { const x = clamp(t / STEP, 0, FALLEN.length - 1), i = Math.floor(x); return lerp(FALLEN[i], FALLEN[Math.min(i + 1, FALLEN.length - 1)], x - i) }

const EYE = keys([
  [0, [0, 10, 36]], [2.4, [0, 10, 35.7]], [4.6, [.15, 10, 34.7]], [5, [.15, 10, 34.5]], [LICHT, [.3, 10.06, 31.4]], [8.4, [.2, 9.3, 33.2]],
  [RUHE, [0, 4.5, 30.8]], [BLATT, [0, 4.3, 29.6]], [FORM, [0, 3.35, 18.9]], [20, [0, 3.35, 18.9]],
])
const AT = keys([
  [0, [0, 10.6, 26]], [1.2, [0, 9.9, 26]], [4.6, [.2, 10, 26]], [5, [.3, 10, 26]], [LICHT, [.45, 10.02, 26]], [8.4, [.3, 8.4, 22]],
  [RUHE, [0, 3.95, 0]], [BLATT, [0, 3.9, 0]], [FORM, [0, 3.35, 0]], [20, [0, 3.35, 0]],
])
const FOV = keys([[0, 34], [2, 35], [4.6, 47], [5, 46], [LICHT, 34], [8.4, 38], [RUHE, 31], [FORM, 30], [20, 30]])
const APERTURE = keys([[0, .05], [4.6, .03], [5.2, .05], [LICHT, .07], [8.4, .03], [RUHE, .02], [BLATT, .022], [FORM, .05], [20, .05]])

// The finish of the picture bends colours a little; what has to match the page is bent the other way first (as in site/js/film.js)
function straight(c) {
  const bend = v => {
    const x = Math.min(...v), off = x < .08 ? x - 6.25 * x * x : .04, w = v.map(a => a - off), p = Math.max(...w)
    if (p < .76) return w
    const n = 1 - .0576 / (p - .52), g = 1 - 1 / (.15 * (p - n) + 1)
    return w.map(a => a * n / p * (1 - g) + n * g)
  }
  let v = [...c]
  for (let i = 0; i < 90; i++) { const b = bend(v); v = v.map((a, k) => clamp(a + (c[k] - b[k]) * .7, 0, 6)) }
  return v
}
const L = (bg, floor, sun, sunCol, sky, ground, fog, cookie, exposure, vignette, soft) =>
  ({ bg: straight(light(bg)), floor: light(floor), sun: norm(sun), sunCol, sky, ground, fog, cookie, exposure, vignette, soft })
const FIRST = L('#020b08', '#0f3325', [-.35, .9, .7], [2.1, 2.15, 2.05], [.06, .10, .09], [.01, .03, .025], .05, 0, 1, 1.1, 2.2)
const STORM = L('#03130d', '#0f3325', [-.35, .85, .75], [1.7, 1.78, 1.7], [.12, .19, .17], [.02, .06, .05], .042, 0, 1, 1.1, 2.2)
const BREATH = L('#020c08', '#0f3325', [-.35, .85, .75], [.26, .34, .34], [.045, .085, .08], [.012, .03, .026], .05, 0, 1, 1.2, 2.2)
const DAY = L('#e6ebe6', '#dfe5df', [-.72, .72, .95], [2.4, 2.12, 1.7], [.46, .54, .58], [.34, .35, .33], .0105, 1, 1, .26, 1.6)
const DAWN = L('#dfc3a6', '#dfc7ab', [-.6, .6, .9], [2.8, 2, 1.25], [.42, .39, .36], [.3, .25, .2], .024, .2, 1.05, .6, 2)
const LIGHTS = [[0, FIRST], [1.6, FIRST], [3.6, STORM], [4.7, STORM], [5.7, BREATH], [LICHT - .1, BREATH], [LICHT + .5, DAWN], [LICHT + 1.6, DAY], [99, DAY]]

// The letters: each falls on a line that ends at its place in the frozen picture, comes in at the top only after its time has come
// (so they get more and more), and in the end flies into the shelf.
const TOP = 26, BOTTOM = -3
const FALL_VS = S.HEAD + `
layout(location=0) in vec3 aP; layout(location=1) in vec3 aN; layout(location=2) in vec2 aUV; layout(location=3) in float aFace;
layout(location=4) in vec4 i0; // place in the frozen picture, seed
layout(location=5) in vec4 i1; // axis of tumbling, speed of it
layout(location=6) in vec4 i2; // when it comes, how fast it falls, folder, wait
layout(location=7) in vec4 i3; // place in the shelf, yaw there
layout(location=8) in vec2 i4; // cell of the texture
uniform mat4 uVP; uniform float uTime, uSort, uCast, uTau, uTf; uniform vec3 uColors[6], uNina, uNow, uFrom;
out vec3 vN, vW, vCol; out vec2 vUV; flat out float vFace, vCell, vFolder; out float vTint, vStamp, vAo;
${S.QUAT}
void main() {
  float seed = i0.w, left = uTf - uTau, HH = ${(TOP - BOTTOM).toFixed(1)};
  vec3 a = i0.xyz;
  float rel = a.y + i2.y * left - (${BOTTOM.toFixed(1)}), y = rel - floor(rel / HH) * HH;
  bool there = uTau - (HH - y) / i2.y > i2.x;
  a.y = y + (${BOTTOM.toFixed(1)});
  a.x += (sin(left * 1.3 + seed * 40.) - sin(seed * 40.)) * .7; a.z += (cos(left * 1.1 + seed * 70.) - cos(seed * 70.)) * .4;
  a += vec3(sin(uTime * .5 + seed * 30.), sin(uTime * .7 + seed * 50.), 0.) * .035;
  vec4 qa = turn(i1.xyz, seed * 6.283 - left * i1.w + sin(uTime * .4 + seed * 20.) * .05);
  // into the shelf, all of them in one movement that begins at Nina's letter
  vec3 c = i3.xyz; vec4 qc = qmul(turn(vec3(0, 1, 0), i3.w), turn(vec3(1, 0, 0), -1.5708));
  float s = clamp((uSort - i2.w * .5) / .5, 0., 1.), e = s * s * s * (s * (s * 6. - 15.) + 10.);
  vec3 out1 = normalize(a - uNina + .001);
  vec3 c1 = a + out1 * (2.2 + seed * 1.6) + vec3(0, 1.4 + seed * 1.5, -3.);
  vec3 c2 = vec3(c.x * 1.04 + sin(seed * 90.) * .5, c.y + .3, 8. + seed * 4.);
  float u = 1. - e;
  vec3 p = u * u * u * a + 3. * u * u * e * c1 + 3. * u * e * e * c2 + e * e * e * c;
  float air = sin(e * 3.14159);
  // nobody flies between the camera and the yellow letter
  vec3 see = uNow - uFrom; float on = dot(p - uFrom, see) / dot(see, see); vec3 off = p - uFrom - see * on;
  p += normalize(off + .001) * max(0., .75 + 1.35 * clamp(on, 0., 1.) - length(off)) * smoothstep(1.12, .98, on) * step(0., on) * smoothstep(0., .06, e) * (1. - smoothstep(.9, 1., e));
  vec4 q = qmix(qa, qc, smoothstep(.2, .85, e));
  q = qmul(q, turn(normalize(i1.xyz + vec3(0, 0, .5)), air * (seed - .5) * 2.6));
  float loose = (1. - e) + air * .8;
  vec3 l = aP; float bend = (seed - .5) * .26 * loose; l.z += bend * l.x * l.x;
  vec3 n = aN; n.x -= 2. * bend * l.x * sign(aN.z) * abs(aN.z);
  vec3 wp = rot(q, l) + p;
  vN = rot(q, normalize(n)); vW = wp; vUV = aUV; vFace = aFace; vCell = i4.x; vFolder = i2.z; vCol = uColors[int(i2.z)];
  vStamp = smoothstep(.12, .4, e); vTint = smoothstep(.1, .6, e);
  vAo = mix(1., .55 + .45 * smoothstep(-1.4, 1.3, wp.z), e);
  gl_Position = uVP * vec4(wp, 1);
  if (!there || (uCast > .5 && p.z > 33.)) gl_Position = vec4(2, 2, 2, 1);
}`

// What this film adds to the shaders of the product page: [what stands there, what stands there instead]. TestOpeningFilm (embed_test.go)
// checks that all of it is still there; if not, there is no film rather than a wrong one.
function change(source, list) {
  for (const [from, to] of list) {
    if (!source.includes(from)) throw new Error(`the stage of the product page has changed: ${from}`)
    source = source.replace(from, () => to)
  }
  return source
}
// the yellow letter shines on what hangs around it, and what is right in front of the camera stays dark
const LAMP = [
  ['uniform vec3 uEye,', 'uniform vec3 uLamp, uLampCol; uniform float uNear; uniform vec3 uEye,'],
  ['return albedo * (uSunCol', `vec3 lv = uLamp - w; float l2 = dot(lv, lv), ld = dot(n, lv / sqrt(l2 + .0001));
  vec3 lampLight = uLampCol * (max(ld, 0.) + .55 * max(-ld, 0.) + .06) / (.8 + l2 * .75);
  albedo *= mix(1., .06 + .94 * smoothstep(.8, 5.5, distance(w, uEye)), uNear);
  return albedo * (lampLight + uSunCol`],
]
// paper can bend
const BEND = [
  ['uniform mat4 uVP', 'uniform float uBend; uniform mat4 uVP'],
  ['vec4 w = uModel * vec4(aP, 1)', 'vec3 l = aP; l.z += uBend * l.x * l.x; vec4 w = uModel * vec4(l, 1)'],
  ['mat3(uModel) * aN', 'mat3(uModel) * normalize(aN - vec3(2. * uBend * aP.x * aN.z, 0, 0))'],
]
// The front of Nina's letter has a texture of its own, sharp enough for being this near. Part 4 is the blank sheet, which turns into the colour of the form.
const BLANK = [
  ['uniform int uPart;', 'uniform int uPart; uniform vec4 uBlank;'],
  ['texture(uAtlas, (vec2(cx, row) + vec2(vUV.x, 1. - vUV.y)) / vec2(8, 9)).r', 'texture(uSheet, vec2(vUV.x, 1. - vUV.y)).r'],
  ['if (uPart == 0) {', 'if (uPart == 4) { col = vec3(.93, .925, .905) * (1. + (noise(vUV * vec2(420., 210.)) - .5) * .03); } else if (uPart == 0) {'],
  ['o = vec4(fogged(c + col * uGlow, vW), 1);', 'o = vec4(fogged(c + col * uGlow, vW), 1); if (uPart == 4) o.rgb = mix(o.rgb, uBlank.rgb, uBlank.a);'],
]

class Stage extends World {
  extra = { uLamp: [0, 0, 0], uLampCol: [0, 0, 0], uTau: 0, uTf: TF, uNina: N0, uNow: N0, uFrom: N0 }

  programs() { // only what this film needs
    const vs = change(S.PAPER_VS, BEND), fs = change(S.PAPER_FS, [...LAMP, ...BLANK])
    this.p = {
      storm: this.program(FALL_VS, change(S.LETTER_FS(false), LAMP)), stormD: this.program(FALL_VS, S.DEPTH_FS),
      solid: this.program(S.SOLID_VS, change(S.SOLID_FS, LAMP)), solidD: this.program(S.SOLID_VS, S.DEPTH_FS),
      paper: this.program(vs, fs), paperD: this.program(vs, S.DEPTH_FS), label: this.program(S.LABEL_VS, S.LABEL_FS),
      ao: this.program(S.SCREEN_VS, S.AO_FS), aoBlur: this.program(S.SCREEN_VS, S.AO_BLUR_FS), half: this.program(S.SCREEN_VS, S.HALF_FS), blur: this.program(S.SCREEN_VS, S.BLUR_FS),
      finish: this.program(S.SCREEN_VS, S.FINISH_FS),
    }
  }
  /** Until the shaders are ready, without holding up the page (where the browser can say so; otherwise the first picture waits for them) */
  async compiled() {
    const how = this.gl.getExtension('KHR_parallel_shader_compile')
    if (how) for (const p of Object.values(this.p)) while (!this.gl.isContextLost() && !this.gl.getProgramParameter(p, how.COMPLETION_STATUS_KHR)) await new Promise(r => setTimeout(r, 8))
  }
  use(p, ...sets) { super.use(p, ...sets, this.extra) }
  archive() {} // the film has none

  letters() {
    const rnd = random(11), kinds = FOLDERS.map((_, f) => MAILS.flatMap((m, i) => m.folder === f ? Array(m.weight).fill(i) : []))
    const goals = []
    FOLDERS.forEach((folder, f) => {
      const x = SHELF.x[f % 3], y = SHELF.y[Math.floor(f / 3)]
      for (let i = 0; i < folder.n; i++) {
        const stack = i % 4, k = Math.floor(i / 4)
        goals.push({ f, k: k * .35 + k / folder.n * 4 * 70 + rnd() * 12, // all compartments fill at the same time
          cell: kinds[f][Math.floor(rnd() * kinds[f].length)], yaw: (rnd() - .5) * .09,
          to: [x + (stack % 2 ? .93 : -.93) + (rnd() - .5) * .09, y + .013 + k * .0225, (stack < 2 ? .64 : -.6) + (rnd() - .5) * .12] })
      }
    })
    goals.sort((a, b) => a.k - b.k)
    const from = [], eye0 = [.15, 10, 34.8]
    // The first ones, one after the other in front of the camera: distance, side, when it passes the middle of the picture, fall
    for (const [d, x, when, v] of [[6.6, .1, 1.15, 3.1], [8.2, -2.5, 1.95, 4], [5.4, 1.75, 2.35, 4.4], [9.5, .4, 2.7, 4.6], [4.6, -1.35, 2.95, 5], [7, 3.1, 3.05, 4.8]]) {
      const tau = fallen(when), h = TOP - BOTTOM, z = 35.8 - d
      const y = ((10 - v * (TF - tau) - BOTTOM) % h + h) % h + BOTTOM
      from.push({ p: [x, y, z], v, birth: tau - (TOP - 10) / v - .05, spin: .75 + from.length * .13 })
    }
    while (from.length < TOTAL) {
      const d = 1.5 + 30 * rnd() ** 1.45, z = 35.6 - d, w = 2.4 + d * .7, p = [(rnd() - .5) * 2 * w, BOTTOM + rnd() * (TOP - BOTTOM), z], v = 3.6 + rnd() * 3
      // free sight of the yellow letter, and room for the camera on its way
      const line = sub(eye0, N0), u = clamp(dot(sub(p, N0), line) / dot(line, line)), off = len(sub(p, add(N0, mul(line, u))))
      if (off < lerp(2.15, 1.35, u)) continue
      if (d < 2.6 && Math.abs(p[0]) < 1.5) continue
      const birth = Math.min(-1.2 + (TF - 1.2) * (1 + Math.log(rnd() * .985 + .015) / 4.2), TF - (TOP - p[1]) / v - .01)
      from.push({ p, v, birth, spin: (.3 + rnd() * 1.3) * (rnd() < .5 ? -1 : 1) })
    }
    from.forEach(l => { l.far = len(sub(l.p, N0)) + rnd() * 5 })
    const near = from.map((_, i) => i).sort((a, b) => from[a].far - from[b].far), data = new Float32Array(TOTAL * 18)
    near.forEach((i, n) => {
      const l = from[i], g = goals[n], axis = i ? norm([rnd() - .5, rnd() - .5, rnd() - .5]) : norm([.9, .25, .3])
      data.set([...l.p, i ? rnd() : .02, ...axis, l.spin, l.birth, l.v, g.f, n / TOTAL, ...g.to, g.yaw, g.cell, 0], n * 18)
    })
    this.arrivals = FOLDERS.map(f => Array(f.n).fill(0))
    this.storm = this.instanced(this.letterMesh(6, 1), data, 18, [[4, 4, 0], [5, 4, 4], [6, 4, 8], [7, 4, 12], [8, 2, 16]])
  }

  // the blank sheet, one unit wide and high; its model makes it as large as the form
  envelope() {
    super.envelope()
    const gl = this.gl, v = [], n = 24
    for (let i = 0; i < n; i++) {
      const a = i / n - .5, b = (i + 1) / n - .5
      for (const [x, y] of [[a, -.5], [b, -.5], [b, .5], [a, -.5], [b, .5], [a, .5]]) v.push(x, y, 0, 0, 0, 1, x + .5, y + .5)
    }
    this.blank = { vao: gl.createVertexArray(), n: v.length / 8 }
    gl.bindVertexArray(this.blank.vao); this.attach(this.buffer(new Float32Array(v)), 8, [[0, 3, 0], [1, 3, 3], [2, 2, 6]]); gl.bindVertexArray(null)
  }
  paper(o, program) {
    if (!o.size) return super.paper(o, program)
    const gl = this.gl, M = place(o.p, o.q)
    for (let i = 0; i < 3; i++) { M[i] *= o.size[0]; M[4 + i] *= o.size[1] }
    this.use(program, { uPart: 4, uModel: M, uGlow: 0, uBlank: o.blank, uBend: o.bend })
    gl.bindVertexArray(this.blank.vao); gl.drawArrays(gl.TRIANGLES, 0, this.blank.n)
    this.use(program, { uBend: 0 })
  }
  print() {
    super.print(LANG, LETTER[LANG], REPLY[LANG])
    const c = document.createElement('canvas'), k = 4; c.width = 384 * k; c.height = 256 * k
    const g = c.getContext('2d'), [who, what] = MAILS[NINA][LANG]
    g.scale(k, k); g.fillStyle = '#000'; g.fillRect(0, 0, 384, 256); g.fillStyle = '#fff'
    g.font = '650 42px "Atkinson Next", "Segoe UI", sans-serif'; g.fillText(who, 30, 164)
    g.font = '430 28.5px "Atkinson Next", "Segoe UI", sans-serif'; g.fillText(what, 30, 206)
    this.upload(this.sheets[0], c)
    this.count(1) // the numbers on the boards, once
  }
}

// --- the film

const LEVELS = [{ scale: 1, ao: 1, blur: 1, samples: 4 }, { scale: .9, ao: 1, blur: 1, samples: 2 }, { scale: .8, ao: 0, blur: 1, samples: 2 }, { scale: .64, ao: 0, blur: 0, samples: 2 }]
const DARK = .1 // a page darker than this is the dark design

export class Film {
  /** Throws where the browser has no 3D, or only draws it on the processor. */
  constructor(canvas) {
    // the stage gets this same context, but would also take a slow one
    if (!canvas.getContext('webgl2', { antialias: false, alpha: false, depth: false, powerPreference: 'high-performance', failIfMajorPerformanceCaveat: true })) throw new Error('no 3D here')
    this.stage = new Stage(canvas)
    this.level = 0
  }

  /** What takes time before the first picture */
  async load() {
    await Promise.all([this.stage.compiled(), ...['650', '430'].map(w => document.fonts.load(`${w} 40px "Atkinson Next"`, 'Aä'))])
    this.stage.print()
  }

  resize(width, height) {
    this.view = [width, height]
    this.stage.q = LEVELS[this.level]
    this.stage.resize(width, height, Math.min(devicePixelRatio || 1, 1.5))
  }

  /** A plainer picture for a computer that does not keep up; false: there is none */
  plainer(steps = 1) {
    if (this.level === LEVELS.length - 1) return false
    this.level = Math.min(LEVELS.length - 1, this.level + steps)
    this.resize(...this.view)
    return true
  }

  /** The sheet of the page the blank one becomes: its place, and its colour and that of the page behind it, as computed styles */
  landOn(rect, sheet, page) {
    const colour = css => straight(css.match(/[\d.]+/g).slice(0, 3).map(v => { const c = v / 255; return c <= .04045 ? c / 12.92 : ((c + .055) / 1.055) ** 2.4 }))
    this.card = rect
    this.paperColour ??= colour(sheet)
    this.pageColour ??= colour(page)
  }

  /** Milliseconds one picture takes, with all of it really drawn (only reading from it waits for that) */
  cost(t) {
    const gl = this.stage.gl, from = performance.now()
    this.draw(t)
    gl.bindFramebuffer(gl.READ_FRAMEBUFFER, null)
    gl.readPixels(0, 0, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, new Uint8Array(4))
    return performance.now() - from
  }

  draw(t) { this.stage.render(this.frame(Math.min(t, FORM + .001), this.view)) }

  end() { this.stage.gl.getExtension('WEBGL_lose_context')?.loseContext() }

  frame(t, view) {
    const w = this.stage, tau = fallen(t), aspect = view[0] / view[1]
    let eye = EYE(t), at = AT(t)
    // it gets restless while they fall, and rests with them
    const unrest = smooth(t, 1.8, 4.4) * (1 - smooth(t, 4.6, 4.95)), calm = 1 - smooth(t, BLATT, FORM)
    eye = add(eye, [Math.sin(t * 3.1) * .1 * unrest + Math.sin(t * .4) * .06 * calm, Math.sin(t * 4.3 + 1) * .08 * unrest + Math.sin(t * .33) * .04 * calm, 0])
    const roll = (Math.sin(t * 1.7) * .035 + .03) * unrest + .035 * smooth(t, 3, 4.8) * (1 - smooth(t, 5, LICHT + 1))
    const zoom = Math.max(1, 1.36 / aspect), fov = 2 * Math.atan(Math.tan(FOV(t) * Math.PI / 360) * zoom), ty = Math.tan(fov / 2)
    const f = norm(sub(at, eye)), right = norm(cross(f, [0, 1, 0])), up = cross(right, f)

    // light
    let i = 0
    while (i < LIGHTS.length - 2 && t >= LIGHTS[i + 1][0]) i++
    const A = LIGHTS[i][1], B = LIGHTS[i + 1][1], m = smooth(t, LIGHTS[i][0], LIGHTS[i + 1][0]), l = {}
    for (const k in A) l[k] = Array.isArray(A[k]) ? mix3(A[k], B[k], m) : lerp(A[k], B[k], m)
    l.exposure *= smooth(t, 0, .7) * (1 + .3 * smooth(t, LICHT + .2, LICHT + .9) * (1 - smooth(t, LICHT + .9, RUHE)))
    const haze = smooth(t, BLATT + .65, FORM)
    l.fog = lerp(l.fog, .07, haze); if (this.pageColour) l.bg = mix3(l.bg, this.pageColour, haze)
    if (this.pageColour && Math.max(...this.pageColour) < DARK) for (const k of ['sunCol', 'sky', 'ground']) l[k] = mul(l[k], 1 - .96 * smooth(t, BLATT + .2, FORM - .1)) // evening for the dark design
    l.vignette *= 1 - smooth(t, BLATT, FORM)

    // Nina's letter
    const wake = smooth(t, 5.55, 6.35), rest = [PLINTH[0], PLINTH[1] + .66, PLINTH[2]], down = inOut(span(t, LICHT + .35, RUHE + .15))
    const left = TF - tau, still = smooth(t, 5, LICHT)
    let p = [N0[0] + Math.sin(left * 1.2) * .5, N0[1] + NINA_V * left + Math.sin(t * .9) * .04 * (1 - down), N0[2]]
    p = mix3(p, rest, down); p[1] += Math.sin(down * Math.PI) * .7; p[2] += Math.sin(down * Math.PI) * 1.6
    let q = euler(-.16 + left * .8, -.34 + left * .5, .2 + left * .35)
    q = slerp(q, euler(-.03, -.09, .055), still); q = slerp(q, euler(-.2, .07, 0), down)
    const papers = [{ paper: mix3(GREY, YELLOW, wake), lining: FIR, cell: NINA, p, q, s: lerp(1.3, 1.16, down), glow: wake * .1 * (1 - smooth(t, LICHT, LICHT + .9)) }]
    const shine = wake * (1 - smooth(t, LICHT + .1, LICHT + 1)) * (1 + Math.sin(t * 2.1) * .05)
    w.extra = { ...w.extra, uTau: tau, uNow: p, uFrom: eye, uNear: 1 - smooth(t, LICHT, LICHT + .8), uLamp: add(p, [0, 0, .9]), uLampCol: mul([1.5, 1.22, .72], shine) }

    // the blank sheet: rises behind the yellow letter, and the camera comes so near that it covers the form of the page
    if (t > BLATT - .1 && this.card) {
      const D = 6, c = this.card, wide = 2 * D * ty * aspect, high = 2 * D * ty, size = [c.width / view[0] * wide, c.height / view[1] * high]
      const E = EYE(FORM), end = add(E, [((c.left + c.width / 2) / view[0] - .5) * wide, (.5 - (c.top + c.height / 2) / view[1]) * high, -D])
      const go = inOut(span(t, BLATT, FORM - .12)), flat = smooth(t, FORM - .7, FORM - .1)
      const s = mix3([0, .5 - size[1] * .3, 12.2], end, go)
      papers.push({ size, p: s, q: slerp(euler(-.2, .1, .05), [0, 0, 0, 1], smooth(go, .2, 1)), bend: .05 * Math.sin(go * Math.PI), blank: [...this.paperColour, flat] })
    }

    const toNina = len(sub(p, eye)), day = smooth(t, LICHT + .3, RUHE - .6)
    const focus = t > BLATT ? lerp(lerp(toNina, 26, .25), 6, smooth(t, BLATT + .2, FORM - .3)) : lerp(lerp(t < 2.2 ? 7 : lerp(7, 11, smooth(t, 2.2, 3.6)), toNina, smooth(t, 5, 5.9)), lerp(toNina, 26, .25), day)
    const far = smooth(t, LICHT + .2, RUHE - .5)
    return {
      eye, at, up: norm(add([0, 1, 0], mul(right, roll))), fov, shift: [0, 0], view, time: t, focus, aperture: APERTURE(t), ...l,
      band: [0, 0, 0], wave: 999, mark: YELLOW, wall: 0, bar: 0, scan: 0, sort: span(t, LICHT + .05, RUHE + .1), fall: 0, hole: [0, 0, 6, 4], ray: [0, 0, -1], push: 0,
      fill: 0, dim: 0, clear: [0, 0, 0, 0], clearHow: [0, 0, .1], floorOn: smooth(t, LICHT + .3, LICHT + 1.5), labels: smooth(t, RUHE - .7, RUHE + .2),
      shadow: [...mix3([0, 10, 25], [0, 3.6, 6], far), lerp(14, 12.5, far)], show: { storm: true, shelf: t > LICHT, archive: false }, papers, tile: null, titles: [],
    }
  }
}

