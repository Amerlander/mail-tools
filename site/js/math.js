// The little bit of vector maths the film needs. Matrices are column-major, as WebGL wants them; quaternions are [x, y, z, w].

export const clamp = (v, a = 0, b = 1) => Math.min(b, Math.max(a, v))
export const lerp = (a, b, t) => a + (b - a) * t
export const span = (v, a, b) => clamp((v - a) / (b - a))
export const smooth = (v, a = 0, b = 1) => { const t = span(v, a, b); return t * t * (3 - 2 * t) }
export const inOut = t => t < .5 ? 4 * t * t * t : 1 - (-2 * t + 2) ** 3 / 2
export const out = t => 1 - (1 - t) ** 4
// overshoots a little and settles
export const settle = t => t <= 0 ? 0 : t >= 1 ? 1 : 1 + 2 ** (-9 * t) * Math.sin((t * 9 - .75) * (2 * Math.PI) / 3.4) * (1 - t)

export const mix3 = (a, b, t) => [lerp(a[0], b[0], t), lerp(a[1], b[1], t), lerp(a[2], b[2], t)]
export const sub = (a, b) => [a[0] - b[0], a[1] - b[1], a[2] - b[2]]
export const add = (a, b) => [a[0] + b[0], a[1] + b[1], a[2] + b[2]]
export const mul = (a, s) => [a[0] * s, a[1] * s, a[2] * s]
export const dot = (a, b) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2]
export const cross = (a, b) => [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]]
export const len = a => Math.hypot(...a)
export const norm = a => mul(a, 1 / (len(a) || 1))

export function random(seed) {
  return () => {
    seed = seed + 0x6D2B79F5 | 0
    let t = Math.imul(seed ^ seed >>> 15, 1 | seed)
    t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t
    return ((t ^ t >>> 14) >>> 0) / 4294967296
  }
}

export function perspective(fovY, aspect, near, far, shiftX = 0, shiftY = 0) {
  const f = 1 / Math.tan(fovY / 2), d = 1 / (near - far)
  // the shift moves the picture across the frame like a shift lens, so the subject can stand beside the text undistorted
  return [f / aspect, 0, 0, 0, 0, f, 0, 0, -shiftX, -shiftY, (far + near) * d, -1, 0, 0, 2 * far * near * d, 0]
}
export function ortho(r, near, far) {
  const d = 1 / (near - far)
  return [1 / r, 0, 0, 0, 0, 1 / r, 0, 0, 0, 0, 2 * d, 0, 0, 0, (far + near) * d, 1]
}
export function lookAt(eye, at, up = [0, 1, 0]) {
  const z = norm(sub(eye, at)), x = norm(cross(up, z)), y = cross(z, x)
  return [x[0], y[0], z[0], 0, x[1], y[1], z[1], 0, x[2], y[2], z[2], 0, -dot(x, eye), -dot(y, eye), -dot(z, eye), 1]
}
export function mat(a, b) {
  const o = new Array(16)
  for (let c = 0; c < 4; c++) for (let r = 0; r < 4; r++)
    o[c * 4 + r] = a[r] * b[c * 4] + a[4 + r] * b[c * 4 + 1] + a[8 + r] * b[c * 4 + 2] + a[12 + r] * b[c * 4 + 3]
  return o
}
export function project(m, p) {
  const w = m[3] * p[0] + m[7] * p[1] + m[11] * p[2] + m[15]
  return [(m[0] * p[0] + m[4] * p[1] + m[8] * p[2] + m[12]) / w, (m[1] * p[0] + m[5] * p[1] + m[9] * p[2] + m[13]) / w, w]
}

export const qmul = (a, b) => [
  a[3] * b[0] + a[0] * b[3] + a[1] * b[2] - a[2] * b[1],
  a[3] * b[1] - a[0] * b[2] + a[1] * b[3] + a[2] * b[0],
  a[3] * b[2] + a[0] * b[1] - a[1] * b[0] + a[2] * b[3],
  a[3] * b[3] - a[0] * b[0] - a[1] * b[1] - a[2] * b[2],
]
export const turn = (axis, a) => { const s = Math.sin(a / 2), n = norm(axis); return [n[0] * s, n[1] * s, n[2] * s, Math.cos(a / 2)] }
// yaw, then pitch, then roll
export const euler = (x, y, z) => qmul(qmul(turn([0, 1, 0], y), turn([1, 0, 0], x)), turn([0, 0, 1], z))
export function slerp(a, b, t) {
  let d = a[0] * b[0] + a[1] * b[1] + a[2] * b[2] + a[3] * b[3], s = 1
  if (d < 0) { d = -d; s = -1 }
  let u = 1 - t, v = t
  if (d < .9995) { const w = Math.acos(d), n = Math.sin(w); u = Math.sin(u * w) / n; v = Math.sin(v * w) / n }
  const q = a.map((x, i) => x * u + s * b[i] * v), l = Math.hypot(...q)
  return q.map(x => x / l)
}
export const rotate = (q, v) => {
  const u = [q[0], q[1], q[2]], t = mul(cross(u, v), 2)
  return add(add(v, mul(t, q[3])), cross(u, t))
}
// position, quaternion and scale as a matrix
export function place(p, q, s = 1) {
  const x = rotate(q, [s, 0, 0]), y = rotate(q, [0, s, 0]), z = rotate(q, [0, 0, s])
  return [...x, 0, ...y, 0, ...z, 0, ...p, 1]
}

// sRGB hex to linear light
export const light = hex => [16, 8, 0].map(s => {
  const c = (parseInt(hex.slice(1), 16) >> s & 255) / 255
  return c <= .04045 ? c / 12.92 : ((c + .055) / 1.055) ** 2.4
})
