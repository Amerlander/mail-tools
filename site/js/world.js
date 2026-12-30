// The stage: WebGL2 without a library. Builds the letters, the shelf and the archive once, then draws the state film.js asks for.
import { random, light, norm, perspective, ortho, lookAt, mat, place, clamp } from './math.js'
import { FOLDERS, MAILS, NINA, TOTAL, YEARS } from './mails.js'
import * as S from './shaders.js'

export const W = 1.7, H = 1.12
const THICK = .022, COLS = 58, ROWS_WALL = 29
const COLORS = FOLDERS.map(f => light(f.color))
const CELL = [384, 256]
export const SHELF = { w: 3.9, h: 2.62, board: .42, side: .16, front: 1.35, x: [-4.06, 0, 4.06], y: [3.46, .42] }
export const BLOCK = 11.7, BLOCK0 = -12
export const SLOT = [2.45 + 1.9, .66, BLOCK0 - 17 * BLOCK - 3 * .34] // where the copy of Nina's letter stands
export const PLINTH = [0, .5, 8.4]

// the icons of the folders, as in the program (packages/ui/public/symbole.js)
const ICONS = [
  'M12 6.5C10 5 7 4.5 3.5 4.5v13.5c3.5 0 6.5.5 8.5 2 2-1.5 5-2 8.5-2V4.5C17 4.5 14 5 12 6.5zM12 6.5V20',
  'M4 8l8-4 8 4v8.5l-8 4-8-4zM4 8l8 4 8-4M12 12v8.5',
  'M18.5 6.5A7.5 7.5 0 1 0 18.5 17.5M3.5 10.5h9M3.5 13.5h8',
  'M6 16.5v-6a6 6 0 0 1 12 0v6l1.5 1.5h-15zM10 20.5h4M12 4.5V3',
  'M12 3.5l7.5 2.5v5.5c0 4.5-3 7.5-7.5 9-4.5-1.5-7.5-4.5-7.5-9V6zM12 8.5v4M12 15.5h.01',
  'M12 3.5a8.5 8.5 0 1 0 0 17 8.5 8.5 0 0 0 0-17zM6 6l12 12',
]
const FONT = '"Atkinson Next", "Segoe UI", system-ui, sans-serif'

export class World {
  constructor(canvas) {
    const gl = this.gl = canvas.getContext('webgl2', { antialias: false, alpha: false, depth: false, powerPreference: 'high-performance' })
    if (!gl || !gl.getExtension('EXT_color_buffer_float')) throw new Error('no WebGL2')
    gl.getExtension('OES_texture_float_linear')
    this.canvas = canvas
    this.aniso = gl.getExtension('EXT_texture_filter_anisotropic')
    this.small = Math.min(screen.width, screen.height) < 700
    this.q = { scale: 1, ao: 1, blur: 1, samples: 4 }
    this.unit = 0
    this.programs()
    this.letters()
    this.archive()
    this.solids()
    this.envelope()
    this.shadowMap()
    this.quad = gl.createVertexArray()
    this.sheets = [this.texture(), this.texture()]
    this.titles = new Map()
  }

  // --- small helpers

  program(vs, fs) {
    const gl = this.gl, p = gl.createProgram()
    for (const [t, src] of [[gl.VERTEX_SHADER, vs], [gl.FRAGMENT_SHADER, fs]]) {
      const s = gl.createShader(t); gl.shaderSource(s, src); gl.compileShader(s); gl.attachShader(p, s); p.log = (p.log ?? []); p.log.push(s)
    }
    gl.linkProgram(p)
    return p
  }
  ready(p) {
    if (p.u) return
    const gl = this.gl
    if (!gl.getProgramParameter(p, gl.LINK_STATUS)) throw new Error(p.log.map(s => gl.getShaderInfoLog(s)).join('\n') + gl.getProgramInfoLog(p))
    gl.useProgram(p); p.u = {}
    let unit = 0
    for (let i = 0; i < gl.getProgramParameter(p, gl.ACTIVE_UNIFORMS); i++) {
      const a = gl.getActiveUniform(p, i), name = a.name.replace('[0]', '')
      const sampler = a.type === gl.SAMPLER_2D || a.type === gl.SAMPLER_2D_SHADOW
      p.u[name] = { at: gl.getUniformLocation(p, a.name), type: a.type, unit }
      if (sampler) gl.uniform1i(p.u[name].at, unit++) // each its own unit, or a shadow and a colour texture meet in one
    }
  }
  use(p, ...sets) {
    const gl = this.gl
    this.ready(p)
    gl.useProgram(p)
    for (const set of sets) for (const k in set) {
      const u = p.u[k], v = set[k]
      if (!u) continue
      switch (u.type) {
        case gl.FLOAT: gl.uniform1f(u.at, v); break
        case gl.INT: gl.uniform1i(u.at, v); break
        case gl.FLOAT_VEC2: gl.uniform2fv(u.at, v); break
        case gl.FLOAT_VEC3: gl.uniform3fv(u.at, v); break
        case gl.FLOAT_VEC4: gl.uniform4fv(u.at, v); break
        case gl.FLOAT_MAT4: gl.uniformMatrix4fv(u.at, false, v); break
        default: gl.activeTexture(gl.TEXTURE0 + u.unit); gl.bindTexture(gl.TEXTURE_2D, v)
      }
    }
  }
  programs() {
    const letter = S.LETTER_FS(false), copy = S.LETTER_FS(true)
    this.p = {
      storm: this.program(S.STORM_VS, letter), stormD: this.program(S.STORM_VS, S.DEPTH_FS),
      archive: this.program(S.ARCHIVE_VS, copy), archiveD: this.program(S.ARCHIVE_VS, S.DEPTH_FS),
      solid: this.program(S.SOLID_VS, S.SOLID_FS), solidD: this.program(S.SOLID_VS, S.DEPTH_FS),
      paper: this.program(S.PAPER_VS, S.PAPER_FS), paperD: this.program(S.PAPER_VS, S.DEPTH_FS),
      label: this.program(S.LABEL_VS, S.LABEL_FS),
      ao: this.program(S.SCREEN_VS, S.AO_FS), aoBlur: this.program(S.SCREEN_VS, S.AO_BLUR_FS), half: this.program(S.SCREEN_VS, S.HALF_FS), blur: this.program(S.SCREEN_VS, S.BLUR_FS),
      finish: this.program(S.SCREEN_VS, S.FINISH_FS), title: this.program(S.TITLE_VS, S.TITLE_FS),
    }
  }
  buffer(data, use = this.gl.STATIC_DRAW) {
    const gl = this.gl, b = gl.createBuffer()
    gl.bindBuffer(gl.ARRAY_BUFFER, b); gl.bufferData(gl.ARRAY_BUFFER, data, use)
    return b
  }
  // attributes: [location, size, offset in floats]
  attach(buffer, stride, list, divisor = 0) {
    const gl = this.gl
    gl.bindBuffer(gl.ARRAY_BUFFER, buffer)
    for (const [at, size, off] of list) {
      gl.enableVertexAttribArray(at); gl.vertexAttribPointer(at, size, gl.FLOAT, false, stride * 4, off * 4); gl.vertexAttribDivisor(at, divisor)
    }
  }
  texture() {
    const gl = this.gl, t = gl.createTexture()
    gl.bindTexture(gl.TEXTURE_2D, t)
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.R8, 1, 1, 0, gl.RED, gl.UNSIGNED_BYTE, new Uint8Array([0]))
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE); gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE)
    return t
  }
  upload(t, canvas, mips = true) {
    const gl = this.gl
    gl.bindTexture(gl.TEXTURE_2D, t)
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.R8, gl.RED, gl.UNSIGNED_BYTE, canvas)
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR)
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, mips ? gl.LINEAR_MIPMAP_LINEAR : gl.LINEAR)
    if (mips) { gl.generateMipmap(gl.TEXTURE_2D); if (this.aniso) gl.texParameterf(gl.TEXTURE_2D, this.aniso.TEXTURE_MAX_ANISOTROPY_EXT, 8) }
    gl.bindTexture(gl.TEXTURE_2D, null)
  }

  // --- geometry

  // a letter: sides in nx by ny pieces, so that it can bend
  letterMesh(nx, ny) {
    const v = [], x = W / 2, y = H / 2, z = THICK / 2
    const face = (p, n, f, a, b, c, d) => { for (const [px, py, u, w] of [a, b, c, a, c, d]) v.push(...p(px, py), ...n, u, w, f) }
    for (const s of [1, -1]) for (let i = 0; i < nx; i++) for (let j = 0; j < ny; j++) {
      const at = (i, j) => [(-x + W * i / nx), (-y + H * j / ny), s > 0 ? i / nx : 1 - i / nx, j / ny]
      const q = [at(i, j), at(i + 1, j), at(i + 1, j + 1), at(i, j + 1)]
      face((a, b) => [a, b, s * z], [0, 0, s], s > 0 ? 0 : 1, ...(s > 0 ? q : q.reverse()))
    }
    const edge = (n, pts) => { for (const i of [0, 1, 2, 0, 2, 3]) v.push(...pts[i], ...n, .5, .5, 2) }
    for (let i = 0; i < nx; i++) { // long edges in pieces too
      const a = -x + W * i / nx, b = -x + W * (i + 1) / nx
      edge([0, 1, 0], [[a, y, z], [b, y, z], [b, y, -z], [a, y, -z]]); edge([0, -1, 0], [[a, -y, -z], [b, -y, -z], [b, -y, z], [a, -y, z]])
    }
    edge([1, 0, 0], [[x, -y, z], [x, -y, -z], [x, y, -z], [x, y, z]]); edge([-1, 0, 0], [[-x, -y, -z], [-x, -y, z], [-x, y, z], [-x, y, -z]])
    return new Float32Array(v)
  }
  instanced(mesh, data, stride, list) {
    const gl = this.gl, vao = gl.createVertexArray()
    gl.bindVertexArray(vao)
    this.attach(this.buffer(mesh), 9, [[0, 3, 0], [1, 3, 3], [2, 2, 6], [3, 1, 8]])
    this.attach(this.buffer(data), stride, list, 1)
    gl.bindVertexArray(null)
    return { vao, n: mesh.length / 9, count: data.length / stride }
  }
  letters() {
    const rnd = random(7), kinds = FOLDERS.map((_, f) => MAILS.flatMap((m, i) => m.folder === f ? Array(m.weight).fill(i) : []))
    const slots = Array.from({ length: COLS * ROWS_WALL }, (_, i) => i)
    for (let i = slots.length - 1; i > 0; i--) { const j = Math.floor(rnd() * (i + 1)); [slots[i], slots[j]] = [slots[j], slots[i]] }
    const list = []
    FOLDERS.forEach((folder, f) => {
      const x = SHELF.x[f % 3], y = SHELF.y[Math.floor(f / 3)]
      for (let i = 0; i < folder.n; i++) {
        const stack = i % 4, k = Math.floor(i / 4), high = k / 110
        list.push({
          f, cell: kinds[f][Math.floor(rnd() * kinds[f].length)],
          to: [x + (stack % 2 ? .93 : -.93) + (rnd() - .5) * .09, y + .013 + k * .0225, (stack < 2 ? .64 : -.6) + (rnd() - .5) * .12], yaw: (rnd() - .5) * .09,
          wait: clamp(high * .62 + f * .045 + rnd() * .15),
        })
      }
    })
    const data = new Float32Array(TOTAL * 18)
    list.forEach((l, i) => {
      const slot = slots[i], c = slot % COLS, r = Math.floor(slot / COLS), wx = (c - (COLS - 1) / 2) * 1.95, wy = (r - (ROWS_WALL - 1) / 2) * 1.34
      let x, z
      // some come close to the camera, on the right, where they cover at most the end of the headline
      do { x = (rnd() - .5) * 60; z = 3 + rnd() * 32 } while (z > 20 && (x < (z > 25 ? (38 - z) * .3 + 1.9 : (38 - z) * .2) || rnd() < .45))
      const axis = norm([rnd() - .5, rnd() - .5, rnd() - .5])
      data.set([x, rnd() * 34, z, rnd(), ...axis, .15 + rnd() * .7, wx / 23, wy, Math.hypot(wx, wy), l.f, ...l.to, l.yaw, l.wait, l.cell], i * 18)
    })
    // for the counters: when each one has arrived
    this.arrivals = FOLDERS.map((_, f) => list.filter(l => l.f === f).map(l => l.wait * .72 + .26).sort((a, b) => a - b))
    this.storm = this.instanced(this.letterMesh(6, 1), data, 18, [[4, 4, 0], [5, 4, 4], [6, 4, 8], [7, 4, 12], [8, 2, 16]])
  }
  archive() {
    const rnd = random(23), bag = MAILS.flatMap((m, i) => Array(m.folder < 0 ? m.weight : m.weight * 7).fill(i))
    const rows = [], who = this.copies = []
    for (let y = 0; y < YEARS.length; y++) for (let r = 0; r < 28; r++) for (const side of [-1, 1]) for (let c = 0; c < 6; c++) {
      const p = [side * (2.45 + c * 1.9), .66, BLOCK0 - y * BLOCK - r * .34]
      const nina = side > 0 && c === 1 && y === 17 && r === 3
      const kind = nina ? NINA : bag[Math.floor(rnd() * bag.length)]
      who.push([kind, y])
      rows.push(p[0] + (rnd() - .5) * .07, nina ? -50 : p[1] + (rnd() - .5) * .07, p[2] + (rnd() - .5) * .05, rnd(), -.2 - rnd() * .09, MAILS[kind].folder, kind, rnd())
    }
    this.copy = this.instanced(this.letterMesh(1, 1), new Float32Array(rows), 8, [[4, 4, 0], [5, 4, 4]])
    this.risen = new Float32Array(who.length)
    const gl = this.gl
    gl.bindVertexArray(this.copy.vao)
    this.risenBuffer = this.buffer(this.risen, gl.DYNAMIC_DRAW)
    this.attach(this.risenBuffer, 1, [[6, 1, 0]], 1)
    gl.bindVertexArray(null)
  }
  rise(values) {
    const gl = this.gl
    gl.bindBuffer(gl.ARRAY_BUFFER, this.risenBuffer); gl.bufferSubData(gl.ARRAY_BUFFER, 0, values)
  }

  solids() {
    const make = () => {
      const v = []
      const quad = (pts, n, c, kind = 0, aos = [1, 1, 1, 1]) => { for (const i of [0, 1, 2, 0, 2, 3]) v.push(...pts[i], ...n, ...c, aos[i], kind) }
      const box = (a, b, c, kind = 0, skip = '') => {
        const [x0, y0, z0] = a, [x1, y1, z1] = b
        if (!skip.includes('f')) quad([[x0, y0, z1], [x1, y0, z1], [x1, y1, z1], [x0, y1, z1]], [0, 0, 1], c, kind)
        if (!skip.includes('b')) quad([[x1, y0, z0], [x0, y0, z0], [x0, y1, z0], [x1, y1, z0]], [0, 0, -1], c, kind)
        quad([[x0, y1, z1], [x1, y1, z1], [x1, y1, z0], [x0, y1, z0]], [0, 1, 0], c, kind)
        quad([[x0, y0, z0], [x1, y0, z0], [x1, y0, z1], [x0, y0, z1]], [0, -1, 0], c, kind)
        quad([[x1, y0, z1], [x1, y0, z0], [x1, y1, z0], [x1, y1, z1]], [1, 0, 0], c, kind)
        quad([[x0, y0, z0], [x0, y0, z1], [x0, y1, z1], [x0, y1, z0]], [-1, 0, 0], c, kind)
      }
      return { v, quad, box }
    }
    const seal = m => {
      const gl = this.gl, vao = gl.createVertexArray()
      gl.bindVertexArray(vao); this.attach(this.buffer(new Float32Array(m.v)), 11, [[0, 3, 0], [1, 3, 3], [2, 4, 6], [3, 1, 10]]); gl.bindVertexArray(null)
      return { vao, n: m.v.length / 11 }
    }
    const G = 260, floor = make()
    floor.quad([[-G, 0, 60], [G, 0, 60], [G, 0, -420], [-G, 0, -420]], [0, 1, 0], [1, 1, 1], 1)
    this.floor = seal(floor)

    // the shelf: white outside, every compartment in the colour of its folder
    const shelf = make(), paper = light('#eceee9'), s = SHELF, half = s.w / 2, d = s.front
    const left = s.x[0] - half - s.side, right = s.x[2] + half + s.side, top = s.y[0] + s.h + s.side
    for (const x of [left, s.x[0] + half, s.x[1] + half, s.x[2] + half]) shelf.box([x, 0, -d], [x + s.side, top, d], paper)
    for (const [y, h] of [[0, s.board], [s.y[0] - s.board, s.board], [s.y[0] + s.h, s.side]]) shelf.box([left, y, -d], [right, y + h, d], paper)
    shelf.box([left, 0, -d - .05], [right, top, -d], paper)
    COLORS.forEach((c, f) => {
      const x0 = s.x[f % 3] - half + .004, x1 = s.x[f % 3] + half - .004, y0 = s.y[Math.floor(f / 3)] + .004, y1 = y0 + s.h - .008, z0 = -d + .01, z1 = d - .02
      shelf.quad([[x0, y0, z0], [x1, y0, z0], [x1, y1, z0], [x0, y1, z0]], [0, 0, 1], c, 0, [.5, .5, .4, .4])
      shelf.quad([[x0, y0, z1], [x1, y0, z1], [x1, y0, z0], [x0, y0, z0]], [0, 1, 0], c, 0, [1, 1, .45, .45])
      shelf.quad([[x0, y1, z0], [x1, y1, z0], [x1, y1, z1], [x0, y1, z1]], [0, -1, 0], c, 0, [.4, .4, .9, .9])
      shelf.quad([[x0, y0, z1], [x0, y0, z0], [x0, y1, z0], [x0, y1, z1]], [1, 0, 0], c, 0, [1, .45, .4, .9])
      shelf.quad([[x1, y0, z0], [x1, y0, z1], [x1, y1, z1], [x1, y1, z0]], [-1, 0, 0], c, 0, [.45, 1, .9, .4])
    })
    shelf.box([PLINTH[0] - 1.45, 0, PLINTH[2] - .75], [PLINTH[0] + 1.45, PLINTH[1], PLINTH[2] + .75], paper)
    this.shelf = seal(shelf)

    const trays = make(), wood = light('#31473e')
    for (let y = 0; y < YEARS.length; y++) for (const side of [-1, 1]) {
      const a = side > 0 ? 1.45 : -12.95, b = a + 11.5, z1 = BLOCK0 - y * BLOCK + .45, z0 = z1 - 28 * .34 - .55
      trays.box([a, 0, z1 - .1], [b, .5, z1], wood); trays.box([a, 0, z0], [b, .5, z0 + .1], wood)
      trays.box([a, 0, z0 + .1], [a + .1, .5, z1 - .1], wood); trays.box([b - .1, 0, z0 + .1], [b, .5, z1 - .1], wood)
    }
    this.trays = seal(trays)

    // the tile of the program's icon: rounded corners, rounded edges
    const tile = make(), ink = light('#1b1c1d'), rings = [], N = 14
    for (let k = 0; k <= 8; k++) { // from the front edge over the bevel to the back
      const a = Math.min(k, 7) / 7 * Math.PI / 2, inset = k === 8 ? 0 : .09 * (1 - Math.sin(a)), z = k === 8 ? -.32 : .09 * Math.cos(a) - .09
      const ring = []
      for (let c = 0; c < 4; c++) for (let i = 0; i <= N; i++) {
        const t = (c + i / N) * Math.PI / 2, r = .5, cx = [1, -1, -1, 1][c] * .7, cy = [1, 1, -1, -1][c] * .7
        ring.push([[cx + Math.cos(t) * (r - inset), cy + Math.sin(t) * (r - inset), z], [Math.cos(t) * Math.sin(a), Math.sin(t) * Math.sin(a), k === 8 ? 0 : Math.cos(a)]])
      }
      rings.push(ring)
    }
    const tri = pts => { for (const [p, n] of pts) tile.v.push(...p, ...norm(n), ...ink, 1, 2) }
    for (let k = 0; k < 8; k++) rings[k].forEach((p, i, r) => { const j = (i + 1) % r.length, q = rings[k + 1]; tri([p, q[i], q[j]]); tri([p, q[j], r[j]]) })
    rings[0].forEach((p, i, r) => tri([[[0, 0, 0], [0, 0, 1]], [p[0], [0, 0, 1]], [r[(i + 1) % r.length][0], [0, 0, 1]]]))
    rings[8].forEach((p, i, r) => tri([[[0, 0, -.32], [0, 0, -1]], [r[(i + 1) % r.length][0], [0, 0, -1]], [p[0], [0, 0, -1]]]))
    this.tile = seal(tile)
  }

  // Back panel with the address, pocket and flap; the sheet is bent on the processor, because it folds
  envelope() {
    const gl = this.gl, x = W / 2, y = H / 2, t = .014
    const part = tris => {
      const v = []
      for (const [p, n] of tris) v.push(...p, ...n, p[0] / W + .5, p[1] / H + .5)
      const vao = gl.createVertexArray()
      gl.bindVertexArray(vao); this.attach(this.buffer(new Float32Array(v)), 8, [[0, 3, 0], [1, 3, 3], [2, 2, 6]]); gl.bindVertexArray(null)
      return { vao, n: v.length / 8 }
    }
    const flat = (z, pts, n) => pts.map(([a, b]) => [[a, b, z], n])
    // the address side looks along +z, as on the other letters
    this.back = part(flat(t, [[-x, -y], [x, -y], [x, y], [-x, -y], [x, y], [-x, y]], [0, 0, 1]))
    const m = -.03 * H
    this.pocket = part(flat(-t, [[x, -y], [-x, -y], [0, m], [-x, -y], [-x, y], [0, m], [x, y], [x, -y], [0, m]], [0, 0, -1]))
    // the tip is rounded; the hinge is the top edge, so the flap has its origin there
    const tip = [], fy = -.62 * H
    for (let i = 0; i <= 10; i++) { const a = i / 10, k = .14; tip.push([(1 - 2 * a) * -k * x, fy + k * -fy * (.35 + 1.3 * (a - .5) ** 2)]) }
    const outline = [[-x, 0], ...tip, [x, 0]], tris = []
    for (let i = 1; i < outline.length - 1; i++) tris.push(outline[0], outline[i + 1], outline[i])
    this.flap = part(flat(0, tris, [0, 0, -1]).map(([p, n]) => [p, n]))

    this.sheetData = new Float32Array(48 * 6 * 8)
    this.sheetVao = gl.createVertexArray()
    gl.bindVertexArray(this.sheetVao)
    this.sheetBuffer = this.buffer(this.sheetData, gl.DYNAMIC_DRAW)
    this.attach(this.sheetBuffer, 8, [[0, 3, 0], [1, 3, 3], [2, 2, 6]])
    gl.bindVertexArray(null)
  }
  // fold: 0 lies open, 1 is folded in three; curl bends the whole sheet a little
  bendSheet(fold, curl) {
    const n = 48, w = SHEET[0] / 2, h = SHEET[1], pts = [], step = h / n, f1 = 1 / 3, f2 = 2 / 3, soft = .028
    // walk from the middle panel up and down, turning at the folds
    const walk = dir => {
      let y = 0, z = 0, a = 0; const list = [[0, 0, 0]]
      for (let i = 1; i <= n / 2; i++) {
        const s = i / n, at = f1 / 2, turnAt = clamp((s - (at - soft)) / (2 * soft))
        a = turnAt * fold * Math.PI * (dir > 0 ? .985 : .97) + curl * s * 2
        y += Math.cos(a) * step; z += Math.sin(a) * step; list.push([y * dir, z, a * dir])
      }
      return list
    }
    const up = walk(1), down = walk(-1)
    // the lower panel lies nearer, so the two do not cross
    for (let i = n / 2; i > 0; i--) pts.push([up[i][0], up[i][1] + fold * .012, up[i][2]])
    pts.push([0, 0, 0])
    for (let i = 1; i <= n / 2; i++) pts.push([down[i][0], down[i][1] + fold * .02, down[i][2]])
    const d = this.sheetData; let k = 0
    for (let i = 0; i < n; i++) {
      const a = pts[i], b = pts[i + 1], va = 1 - i / n, vb = 1 - (i + 1) / n
      for (const [p, x, u, v] of [[a, -w, 0, va], [b, -w, 0, vb], [b, w, 1, vb], [a, -w, 0, va], [b, w, 1, vb], [a, w, 1, va]]) {
        d.set([x, p[0], p[1], 0, -Math.sin(p[2]), Math.cos(p[2]), u, v], k); k += 8
      }
    }
    const gl = this.gl
    gl.bindBuffer(gl.ARRAY_BUFFER, this.sheetBuffer); gl.bufferSubData(gl.ARRAY_BUFFER, 0, d)
  }

  // --- what is printed

  print(lang, letter, reply) {
    const c = document.createElement('canvas'), k = this.small ? .75 : 1, [w, h] = CELL
    c.width = w * 8 * k; c.height = h * 9 * k
    const g = c.getContext('2d', { willReadFrequently: false })
    g.scale(k, k); g.fillStyle = '#000'; g.fillRect(0, 0, w * 8, h * 9); g.fillStyle = g.strokeStyle = '#fff'
    const fit = (text, size, weight, max) => { do { g.font = `${weight} ${size}px ${FONT}`; size -= 1 } while (g.measureText(text).width > max && size > 14) }
    MAILS.forEach((m, i) => {
      const x = i % 8 * w, y = Math.floor(i / 8) * h, [from, subject] = m[lang]
      fit(from, 40, 650, w - 64); g.fillText(from, x + 30, y + 168)
      fit(subject, 27, 420, w - 60); g.globalAlpha = .82; g.fillText(subject, x + 30, y + 208); g.globalAlpha = 1
    })
    g.lineWidth = 2; g.lineCap = g.lineJoin = 'round'
    ICONS.forEach((d, i) => { g.save(); g.translate(i * w, 8 * h); g.scale(h / 24, h / 24); g.stroke(new Path2D(d)); g.restore() })
    this.atlas ??= this.texture(); this.upload(this.atlas, c)
    this.lang = lang
    this.written = [this.write(0, letter), this.write(1, reply)]
    this.labels()
  }
  // a sheet of paper; says where its lines are, so that the shader can write them one by one
  write(i, { from, subject, text, mark }) {
    const c = document.createElement('canvas'), w = c.width = 1024, h = c.height = Math.round(1024 * SHEET[1] / SHEET[0]), g = c.getContext('2d')
    g.fillStyle = '#000'; g.fillRect(0, 0, w, h); g.fillStyle = '#fff'
    g.font = `650 40px ${FONT}`; g.fillText(from, 92, 128)
    g.font = `420 33px ${FONT}`; g.globalAlpha = .8; g.fillText(subject, 92, 178); g.globalAlpha = .3; g.fillRect(92, 222, w - 184, 2); g.globalAlpha = 1
    const y0 = 276, lh = 63, size = 42
    g.font = `400 ${size}px ${FONT}`
    let box = [0, 0, 0, 0]
    text.forEach((t, n) => {
      g.fillText(t, 92, y0 + n * lh + 46)
      const at = mark ? t.indexOf(mark) : -1
      if (at >= 0) { const x = 92 + g.measureText(t.slice(0, at)).width; box = [(x - 7) / w, (y0 + n * lh + 6) / h, (g.measureText(mark).width + 14) / w, 54 / h] }
    })
    this.upload(this.sheets[i], c)
    return { lines: [y0 / h, lh / h, 92 / w, (w - 92) / w], count: text.length, box, widths: text.map(t => g.measureText(t).width / (w - 184)) }
  }

  labels() {
    const gl = this.gl, c = this.labelCanvas ??= document.createElement('canvas'), w = c.width = 2048, h = c.height = 1024, g = c.getContext('2d')
    g.fillStyle = '#000'; g.fillRect(0, 0, w, h); g.fillStyle = '#fff'
    // shelf boards 1024 x 110, two in a row; the inbox; the years 340 x 150
    FOLDERS.forEach((f, i) => this.board(g, i, f[this.lang], 0))
    g.font = `600 74px ${FONT}`; g.textAlign = 'center'; g.fillText(this.lang === 'de' ? 'Posteingang' : 'Inbox', 512, 330 + 80); g.textAlign = 'left'
    g.font = `650 140px ${FONT}`; g.textAlign = 'center'
    YEARS.forEach((y, i) => g.fillText(y, i % 6 * 340 + 170, 450 + Math.floor(i / 6) * 150 + 118)); g.textAlign = 'left'
    this.labelTexture ??= this.texture(); this.upload(this.labelTexture, c)
    this.counts = FOLDERS.map(() => 0)
    if (this.labelMesh) return
    const v = []
    const quad = (o, x, y, [u0, v0, u1, v1], color, alpha = 1) => {
      const at = (a, b) => [o[0] + x[0] * a + y[0] * b, o[1] + x[1] * a + y[1] * b, o[2] + x[2] * a + y[2] * b]
      for (const [a, b] of [[0, 0], [1, 0], [1, 1], [0, 0], [1, 1], [0, 1]]) v.push(...at(a, b), (u0 + (u1 - u0) * a) / w, (v1 + (v0 - v1) * b) / h, ...color, alpha)
    }
    const ink = [.02, .022, .024], pale = light('#9fc4b4')
    FOLDERS.forEach((_, i) => {
      const x = SHELF.x[i % 3] - SHELF.w / 2, y = SHELF.y[Math.floor(i / 3)] - SHELF.board
      quad([x, y, SHELF.front + .006], [SHELF.w, 0, 0], [0, SHELF.board, 0], [i % 2 * 1024, Math.floor(i / 2) * 110, i % 2 * 1024 + 1024, Math.floor(i / 2) * 110 + 110], ink)
    })
    quad([PLINTH[0] - 1.45, 0, PLINTH[2] + .756], [2.9, 0, 0], [0, PLINTH[1], 0], [192, 330, 832, 440], ink)
    this.shelfLabels = v.length / 9
    YEARS.forEach((_, i) => quad([-1.25, .02, BLOCK0 - i * BLOCK - .1], [2.5, 0, 0], [0, 0, -1.103], [i % 6 * 340, 450 + Math.floor(i / 6) * 150, i % 6 * 340 + 340, 600 + Math.floor(i / 6) * 150], pale))
    const vao = gl.createVertexArray()
    gl.bindVertexArray(vao); this.attach(this.buffer(new Float32Array(v)), 9, [[0, 3, 0], [1, 2, 3], [2, 4, 5]]); gl.bindVertexArray(null)
    this.labelMesh = { vao, n: v.length / 9 }
  }
  board(g, i, name, n) {
    const x = i % 2 * 1024, y = Math.floor(i / 2) * 110
    g.fillStyle = '#000'; g.fillRect(x, y, 1024, 110); g.fillStyle = '#fff'
    g.font = `600 62px ${FONT}`; g.fillText(name, x + 34, y + 76)
    g.font = `450 62px ${FONT}`; g.textAlign = 'right'; g.fillText(String(n), x + 990, y + 76); g.textAlign = 'left'
  }
  // how many letters lie in each compartment at this moment, written on its board
  count(sort) {
    const now = this.arrivals.map(a => { let lo = 0, hi = a.length; while (lo < hi) { const m = lo + hi >> 1; a[m] <= sort ? lo = m + 1 : hi = m } return lo })
    if (now.some((n, i) => n !== this.counts[i])) {
      const g = this.labelCanvas.getContext('2d')
      now.forEach((n, i) => this.board(g, i, FOLDERS[i][this.lang], n))
      this.counts = now
      this.upload(this.labelTexture, this.labelCanvas)
    }
    return now.reduce((a, b) => a + b, 0)
  }

  // --- targets

  shadowMap() {
    const gl = this.gl, n = this.shadowSize = this.small ? 1024 : 2048, t = this.shadow = gl.createTexture()
    gl.bindTexture(gl.TEXTURE_2D, t)
    gl.texStorage2D(gl.TEXTURE_2D, 1, gl.DEPTH_COMPONENT24, n, n)
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_COMPARE_MODE, gl.COMPARE_REF_TO_TEXTURE); gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_COMPARE_FUNC, gl.LEQUAL)
    for (const k of [gl.TEXTURE_MIN_FILTER, gl.TEXTURE_MAG_FILTER]) gl.texParameteri(gl.TEXTURE_2D, k, gl.LINEAR)
    for (const k of [gl.TEXTURE_WRAP_S, gl.TEXTURE_WRAP_T]) gl.texParameteri(gl.TEXTURE_2D, k, gl.CLAMP_TO_EDGE)
    this.shadowFbo = gl.createFramebuffer()
    gl.bindFramebuffer(gl.FRAMEBUFFER, this.shadowFbo)
    gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.DEPTH_ATTACHMENT, gl.TEXTURE_2D, t, 0)
    gl.drawBuffers([gl.NONE]); gl.readBuffer(gl.NONE)
  }
  resize(cssW, cssH, dpr) {
    const w = Math.max(2, Math.round(cssW * dpr * this.q.scale)), h = Math.max(2, Math.round(cssH * dpr * this.q.scale)), key = `${w} ${h} ${this.q.samples}`
    if (this.size === key) return
    this.size = key; this.w = w; this.h = h
    this.canvas.width = w; this.canvas.height = h
    const gl = this.gl
    for (const t of this.targets ?? []) t()
    this.targets = []
    const tex = (iw, ih, f, filter = gl.LINEAR) => {
      const t = gl.createTexture(); gl.bindTexture(gl.TEXTURE_2D, t); gl.texStorage2D(gl.TEXTURE_2D, 1, f, iw, ih)
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, filter); gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, filter)
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE); gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE)
      this.targets.push(() => gl.deleteTexture(t)); return t
    }
    const fbo = (color, depth) => {
      const f = gl.createFramebuffer(); gl.bindFramebuffer(gl.FRAMEBUFFER, f)
      if (color) gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, color, 0)
      if (depth) gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.DEPTH_ATTACHMENT, gl.TEXTURE_2D, depth, 0)
      this.targets.push(() => gl.deleteFramebuffer(f)); return f
    }
    const F = gl.R11F_G11F_B10F
    this.color = tex(w, h, F); this.depth = tex(w, h, gl.DEPTH_COMPONENT24, gl.NEAREST); this.flatFbo = fbo(this.color, this.depth)
    this.msFbo = gl.createFramebuffer(); gl.bindFramebuffer(gl.FRAMEBUFFER, this.msFbo)
    const samples = Math.min(this.q.samples, gl.getParameter(gl.MAX_SAMPLES))
    for (const [f, at] of [[F, gl.COLOR_ATTACHMENT0], [gl.DEPTH_COMPONENT24, gl.DEPTH_ATTACHMENT]]) {
      const r = gl.createRenderbuffer(); gl.bindRenderbuffer(gl.RENDERBUFFER, r); gl.renderbufferStorageMultisample(gl.RENDERBUFFER, samples, f, w, h)
      gl.framebufferRenderbuffer(gl.FRAMEBUFFER, at, gl.RENDERBUFFER, r); this.targets.push(() => gl.deleteRenderbuffer(r))
    }
    const ms = this.msFbo; this.targets.push(() => gl.deleteFramebuffer(ms))
    this.hw = w >> 1; this.hh = h >> 1
    this.halfT = tex(this.hw, this.hh, gl.RGBA16F); this.halfFbo = fbo(this.halfT)
    this.blurT = tex(this.hw, this.hh, gl.RGBA16F); this.blurFbo = fbo(this.blurT)
    this.aoT = tex(this.hw, this.hh, gl.R8); this.aoFbo = fbo(this.aoT); this.aoRaw = tex(this.hw, this.hh, gl.R8); this.aoRawFbo = fbo(this.aoRaw)
  }

  // --- headlines

  // draws the characters where the page has laid them out
  title(el, dpr) {
    const box = el.getBoundingClientRect(), css = getComputedStyle(el), scale = dpr * this.q.scale
    const c = document.createElement('canvas'), lh = parseFloat(css.lineHeight), pad = 8
    c.width = Math.ceil((box.width + 2 * pad) * scale); c.height = Math.ceil(box.height * scale)
    if (c.width < 2 || c.height < 2) return
    const g = c.getContext('2d')
    g.fillStyle = '#000'; g.fillRect(0, 0, c.width, c.height); g.fillStyle = '#fff'; g.scale(scale, scale)
    g.font = `${css.fontWeight} ${css.fontSize} ${css.fontFamily}`
    const m = g.measureText('Hxg'), size = m.fontBoundingBoxAscent + m.fontBoundingBoxDescent
    const range = document.createRange(), walk = document.createTreeWalker(el, NodeFilter.SHOW_TEXT)
    for (let n; (n = walk.nextNode());) for (let i = 0; i < n.length; i++) {
      if (!n.data[i].trim()) continue
      range.setStart(n, i); range.setEnd(n, i + 1)
      const r = range.getBoundingClientRect()
      g.fillText(n.data[i], r.left - box.left + pad, r.top - box.top + (r.height - size) / 2 + m.fontBoundingBoxAscent)
    }
    const t = this.titles.get(el)?.t ?? this.texture()
    this.upload(t, c, false)
    this.titles.set(el, { t, w: box.width, h: box.height, pad, lines: Math.max(1, Math.round(box.height / lh)) })
  }

  // --- one frame

  render(f) {
    const gl = this.gl, { w, h } = this, aspect = w / h
    const P = perspective(f.fov, aspect, .3, 420, f.shift[0], f.shift[1]), V = lookAt(f.eye, f.at, f.up), VP = mat(P, V)
    this.vp = VP
    const sun = norm(f.sun), r = f.shadow[3], centre = f.shadow.slice(0, 3)
    // the shadow map moves in whole texels, otherwise its edges crawl
    let L = lookAt([centre[0] + sun[0] * r * 2, centre[1] + sun[1] * r * 2, centre[2] + sun[2] * r * 2], centre)
    const texel = 2 * r / this.shadowSize
    L[12] = Math.round(L[12] / texel) * texel; L[13] = Math.round(L[13] / texel) * texel
    const LVP = mat(ortho(r, .1, r * 4.5), L)

    const common = {
      uEye: f.eye, uSun: sun, uSunCol: f.sunCol, uSky: f.sky, uGround: f.ground, uFogCol: f.bg, uFog: f.fog, uCookie: f.cookie, uShadowM: LVP, uShadow: this.shadow,
      uBias: texel * 1.6, uSoft: f.soft / r * .02, uBand: f.band, uBandZ: f.wave, uColors: COLORS.flat(), uAtlas: this.atlas, uMark: f.mark, uTime: f.time,
      uClear: f.clear, uClearHow: f.clearHow, uRes: [w, h], uBar: f.bar,
    }
    const storm = { uWall: f.wall, uScan: f.scan, uSort: f.sort, uFall: f.fall, uCentre: [0, 12, 36], uHole: f.hole, uRayO: f.eye, uRayD: f.ray, uPush: f.push, uCast: 0 }
    const copies = { uFill: f.fill, uWave: f.wave, uDim: f.dim, uFrom: ORIGINALS }

    const geometry = (depth) => {
      const vp = { uVP: depth ? LVP : VP }, p = k => this.p[depth ? k + 'D' : k]
      if (f.show.storm) { this.use(p('storm'), depth ? {} : common, storm, vp, { uTime: f.time, uCast: depth ? 1 : 0 }); gl.bindVertexArray(this.storm.vao); gl.drawArraysInstanced(gl.TRIANGLES, 0, this.storm.n, this.storm.count) }
      if (f.show.archive) { this.use(p('archive'), depth ? {} : common, copies, vp, { uTime: f.time }); gl.bindVertexArray(this.copy.vao); gl.drawArraysInstanced(gl.TRIANGLES, 0, this.copy.n, this.copy.count) }
      this.use(p('solid'), depth ? {} : common, vp, { uModel: ONE, uFloor: f.floor, uFloorOn: f.floorOn })
      const solid = (m, model) => { if (model) this.use(p('solid'), { uModel: model }); gl.bindVertexArray(m.vao); gl.drawArrays(gl.TRIANGLES, 0, m.n) }
      if (f.show.shelf) solid(this.shelf)
      if (f.show.archive) solid(this.trays)
      if (f.tile) solid(this.tile, place(f.tile.p, f.tile.q, f.tile.s))
      if (!depth && f.floorOn > .01) solid(this.floor, ONE)
      if (f.papers.length) {
        this.use(p('paper'), depth ? {} : common, vp)
        gl.disable(gl.CULL_FACE)
        for (const o of f.papers) this.paper(o, p('paper'))
        gl.enable(gl.CULL_FACE)
      }
    }

    gl.enable(gl.DEPTH_TEST); gl.enable(gl.CULL_FACE); gl.disable(gl.BLEND); gl.depthMask(true)
    gl.bindFramebuffer(gl.FRAMEBUFFER, this.shadowFbo); gl.viewport(0, 0, this.shadowSize, this.shadowSize); gl.clear(gl.DEPTH_BUFFER_BIT)
    gl.enable(gl.POLYGON_OFFSET_FILL); gl.polygonOffset(1.5, 2); geometry(true); gl.disable(gl.POLYGON_OFFSET_FILL)

    gl.bindFramebuffer(gl.FRAMEBUFFER, this.msFbo); gl.viewport(0, 0, w, h)
    gl.clearColor(...f.bg, 1); gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT)
    geometry(false)
    if (f.show.shelf || f.show.archive) {
      gl.enable(gl.BLEND); gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA); gl.depthMask(false)
      this.use(this.p.label, common, { uVP: VP, uAtlas: this.labelTexture, uAlpha: f.labels })
      gl.bindVertexArray(this.labelMesh.vao)
      const a = f.show.shelf ? 0 : this.shelfLabels, b = f.show.archive ? this.labelMesh.n : this.shelfLabels
      gl.drawArrays(gl.TRIANGLES, a, b - a)
      gl.disable(gl.BLEND); gl.depthMask(true)
    }
    gl.bindFramebuffer(gl.READ_FRAMEBUFFER, this.msFbo); gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, this.flatFbo)
    gl.blitFramebuffer(0, 0, w, h, 0, 0, w, h, gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT, gl.NEAREST)
    gl.invalidateFramebuffer(gl.READ_FRAMEBUFFER, [gl.COLOR_ATTACHMENT0, gl.DEPTH_ATTACHMENT])

    // finish
    gl.disable(gl.DEPTH_TEST); gl.disable(gl.CULL_FACE); gl.bindVertexArray(this.quad)
    const pass = (fbo, p, set, pw, ph) => { gl.bindFramebuffer(gl.FRAMEBUFFER, fbo); gl.viewport(0, 0, pw, ph); this.use(p, set); gl.drawArrays(gl.TRIANGLES, 0, 3) }
    const { hw, hh } = this, blur = this.q.blur && f.aperture > 0
    if (this.q.ao) pass(this.aoRawFbo, this.p.ao, { uDepth: this.depth, uLens: [1 / P[0], 1 / P[5], f.shift[0], f.shift[1]], uPx: [1 / hw, 1 / hh] }, hw, hh)
    if (this.q.ao) pass(this.aoFbo, this.p.aoBlur, { uAo: this.aoRaw }, hw, hh)
    if (blur) {
      const max = Math.round(hh * .024)
      pass(this.halfFbo, this.p.half, { uDepth: this.depth, uColor: this.color, uFocus: [f.focus, f.aperture * hh, max] }, hw, hh)
      pass(this.blurFbo, this.p.blur, { uHalf: this.halfT, uPx: [1 / hw, 1 / hh], uMax: max }, hw, hh)
    }
    pass(null, this.p.finish, { uColor: this.color, uDepth: this.depth, uBlur: this.blurT, uAo: this.aoT, uUseAo: this.q.ao ? .8 : 0, uUseBlur: blur ? 1 : 0, uTime: f.time, uVignette: f.vignette, uExposure: f.exposure }, w, h)

    gl.enable(gl.BLEND); gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA)
    for (const t of f.titles) {
      const own = this.titles.get(t.el)
      if (!own) continue
      const [x, y] = t.at, nx = v => v / f.view[0] * 2 - 1, ny = v => 1 - v / f.view[1] * 2
      this.use(this.p.title, { uBox: [nx(x - own.pad), ny(y), nx(x + own.w + own.pad), ny(y + own.h)], uText: own.t, uDepth: this.depth, uInk: t.ink, uPx: [1 / w, 1 / h], uZ: t.z, uShow: t.show, uLines: own.lines, uGone: t.gone })
      gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4)
    }
    gl.disable(gl.BLEND); gl.bindVertexArray(null)
  }

  paper(o, program) {
    const gl = this.gl
    const draw = (part, n, vao, model, more) => { this.use(program, { uPart: part, uModel: model, uGlow: o.glow ?? 0 }, more); gl.bindVertexArray(vao); gl.drawArrays(gl.TRIANGLES, 0, n) }
    const M = place(o.p, o.q, o.s ?? 1)
    if (o.thin) for (const i of [8, 9, 10]) M[i] *= o.thin
    if (o.sheet) {
      this.bendSheet(o.fold, o.curl)
      const t = this.written[o.sheet - 1]
      draw(3, 48 * 6, this.sheetVao, M, { uSheet: this.sheets[o.sheet - 1], uLines: t.lines, uMarkBox: t.box, uType: [o.lines ?? 99, o.caret ?? 0, o.mark ?? 0] })
      return
    }
    const env = { uPaper: o.paper, uLining: o.lining, uCell: o.cell ?? -1, uSheet: this.sheets[0], uClosed: 1 - clamp((o.flap ?? 0) * 4), uIcon: o.icon ?? 0 }
    draw(0, this.back.n, this.back.vao, M, env)
    draw(1, this.pocket.n, this.pocket.vao, M, env)
    const a = (o.flap ?? 0) * 3.35
    draw(2, this.flap.n, this.flap.vao, mat(M, [1, 0, 0, 0, 0, Math.cos(a), Math.sin(a), 0, 0, -Math.sin(a), Math.cos(a), 0, 0, H / 2, -.016, 1]), env)
  }
}
// where the copies come off: the front of every compartment, last the inbox
const ORIGINALS = [...FOLDERS.flatMap((_, f) => [SHELF.x[f % 3], SHELF.y[Math.floor(f / 3)] + .5, SHELF.front - .1]), PLINTH[0], PLINTH[1] + .3, PLINTH[2]]
const ONE = [1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1]
export const SHEET = [W * .92, W * .92 * 1.36]
