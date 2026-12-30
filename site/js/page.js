// The page around the film: words, scrolling, and what one can press.
import { World } from './world.js'
import { Film, END, REPLY, PART } from './film.js'
import { clamp, lerp, span, smooth, inOut, light } from './math.js'
import { FOLDERS, MAILS, NINA, TOTAL, YEARS, LETTER, REPLY as ANSWER, search, marked } from './mails.js'
import { DE, SAY, PICKS, GOES } from './words.js'

const $ = s => document.querySelector(s), $$ = s => [...document.querySelectorAll(s)], root = document.documentElement
const calm = matchMedia('(prefers-reduced-motion: reduce)')
const store = { get: k => { try { return localStorage.getItem(k) } catch { return null } }, set: (k, v) => { try { localStorage.setItem(k, v) } catch { /* private window */ } } }

// --- words

const english = { title: document.title }
$$('[data-w]').forEach(e => { english[e.dataset.w] ??= e.textContent.trim() })
$$('[data-w-label]').forEach(e => { english[e.dataset.wLabel] ??= e.getAttribute('aria-label') })
let lang = root.lang // chosen in the head of index.html
let say = SAY[lang]

function speak() {
  say = SAY[lang]
  const words = lang === 'de' ? DE : english
  root.lang = lang; document.title = words.title
  for (const e of $$('[data-w]')) {
    const text = words[e.dataset.w] ?? english[e.dataset.w]
    if (e.closest('.beat') && e.matches('h1, h2')) headline(e, text)
    else e.textContent = text
  }
  for (const e of $$('[data-w-label]')) e.setAttribute('aria-label', words[e.dataset.wLabel])
  const other = $('#lang')
  other.textContent = lang === 'de' ? 'EN' : 'DE'; other.lang = lang === 'de' ? 'en' : 'de'
  other.setAttribute('aria-label', lang === 'de' ? 'Page in English' : 'Seite auf Deutsch')
  $$('[data-try]').forEach(b => { b.textContent = say.tries[b.dataset.try] })
  $$('[data-download]').forEach(a => { a.textContent = system === 'mac' ? say.forMac : system === 'windows' ? say.forWindows : words.dl })
  stillButton()
  picks()
}
// every word on its own, so that a line can rise word by word; the text stays one for readers and search engines
function headline(e, text) {
  e.replaceChildren()
  let i = 0
  text.split('\n').forEach((line, n) => {
    if (n) e.append(document.createElement('br'))
    line.trim().split(' ').forEach((word, k) => {
      if (k) e.append(' ')
      const outer = document.createElement('span'), inner = document.createElement('span')
      outer.className = 'word'; inner.textContent = word; inner.style.setProperty('--i', i++); outer.append(inner); e.append(outer)
    })
  })
}

const agent = navigator.userAgent
const system = /iPhone|iPad|Android/.test(agent) ? '' : /Mac/.test(agent) ? 'mac' : /Windows/.test(agent) ? 'windows' : ''
const FILES = { mac: 'Mail-Tools-Mac.zip', windows: 'Mail-Tools.zip' }
if (system) $$('[data-download]').forEach(a => { a.href = `https://github.com/Amerlander/mail-tools/releases/latest/download/${FILES[system]}` })

// --- which rule takes a mail

// the signs of the folders, as in the program (packages/ui/public/symbole.js)
const SIGNS = {
  orders: 'M4 8l8-4 8 4v8.5l-8 4-8-4zM4 8l8 4 8-4M12 12v8.5',
  read: 'M12 6.5C10 5 7 4.5 3.5 4.5v13.5c3.5 0 6.5.5 8.5 2 2-1.5 5-2 8.5-2V4.5C17 4.5 14 5 12 6.5zM12 6.5V20',
  spam: 'M12 3.5a8.5 8.5 0 1 0 0 17 8.5 8.5 0 0 0 0-17zM6 6l12 12',
  own: 'M3.5 18.5v-13h6l2 2.5h9v10.5z',
  stays: 'M4 13l2.5-8h11L20 13v6H4zM4 13h4.5l1.2 2.5h4.6L15.5 13H20',
}
let picked = 0
const tried = new Set([0]) // these mails keep the sign of their folder
const node = (tag, name, ...inside) => { const e = document.createElement(tag); if (name) e.className = name; e.append(...inside); return e }
const signed = text => text.split(/[[\]]/).map((part, i) => i % 2 ? node('mark', '', part) : part)
function sign(to) {
  const ns = 'http://www.w3.org/2000/svg', svg = document.createElementNS(ns, 'svg'), path = document.createElementNS(ns, 'path')
  svg.setAttribute('viewBox', '0 0 24 24'); svg.setAttribute('aria-hidden', 'true'); path.setAttribute('d', SIGNS[to]); svg.append(path)
  svg.style.color = FOLDERS.find(f => f.key === to)?.color ?? ''
  return svg
}
function picks() {
  $('#mails').replaceChildren(...PICKS.map((m, i) => {
    const [from, subject] = m[lang], b = node('button', '', node('b', '', ...signed(from)), node('span', '', ...signed(subject)), sign(m.to))
    b.type = 'button'; b.addEventListener('click', () => { picked = i; tried.add(i); verdict() })
    return node('li', '', b)
  }))
  verdict()
}
function verdict() {
  const m = PICKS[picked], [, , rule, aside] = m[lang], says = GOES[lang], stays = m.to === 'stays'
  $$('#mails button').forEach((b, i) => { b.setAttribute('aria-pressed', i === picked); b.classList.toggle('tried', tried.has(i)) })
  const where = stays ? [says.stays] : [`${says.to} `, node('b', '', m.name?.[lang] ?? FOLDERS.find(f => f.key === m.to)[lang])]
  $('#verdict').replaceChildren(
    node('p', 'whose', m.to === 'own' ? says.yours : picked === PICKS.length - 1 ? says.none : says.ours),
    node('p', 'rule', ...signed(rule)), node('p', 'goes', sign(m.to), node('span', '', ...where)), node('p', 'aside', aside))
}

// --- places

const shots = $$('[data-shot]') /* each in both languages */, stops = $$('.stops li'), glass = $('.glass'), frame = $('.window')
const canvas = $('#film'), chapters = $$('.chapter'), beats = $$('.beat').map(el => {
  const chapter = chapters.indexOf(el.closest('.chapter'))
  return { el, chapter, from: chapter + +(el.dataset.in ?? -1), to: chapter + +(el.dataset.out ?? 1) }
})
let tops = [], view = [1, 1], paperTop = 0
function measure() {
  view = [canvas.clientWidth, canvas.clientHeight]
  tops = chapters.map(c => [c.offsetTop, c.offsetHeight])
  paperTop = $('.paper').offsetTop
  frame.style.setProperty('--half', frame.offsetHeight / 2 + 'px')
}
function place() {
  const y = scrollY
  const [endTop, endHeight] = tops[END]
  if (y + innerHeight > endTop) return END + clamp((y + innerHeight - endTop) / endHeight, 0, .999)
  for (let i = REPLY; i >= 0; i--) if (y >= tops[i][0]) return Math.min(i + (y - tops[i][0]) / tops[i][1], REPLY + .99)
  return 0
}
const scrollFor = T => { const i = Math.floor(T), [top, h] = tops[i]; return i === END ? top + h * (T - i) - innerHeight : top + h * (T - i) }
// takes the reader there slowly enough to watch, until they scroll themselves
let trip = 0
function go(T, ms) {
  const from = scrollY, by = scrollFor(T) - from, start = performance.now(), mine = ++trip
  if (still) return scrollTo(0, from + by)
  const step = now => {
    if (mine !== trip) return
    const u = clamp((now - start) / ms)
    scrollTo(0, from + by * inOut(u))
    if (u < 1) requestAnimationFrame(step)
  }
  requestAnimationFrame(step)
}
for (const kind of ['wheel', 'touchstart', 'keydown', 'pointerdown']) addEventListener(kind, () => { trip++ }, { passive: true })

// --- motion on or off

let still = calm.matches || store.get('mt-still') === '1'
function stillButton() {
  const b = $('#still')
  b.setAttribute('aria-pressed', still); b.setAttribute('aria-label', say.still); root.classList.toggle('still', still)
}
$('#still').addEventListener('click', () => { still = !still; store.set('mt-still', still ? '1' : '0'); stillButton(); stop = null; T = place() })
const hold = () => { still = true; stop = null; stillButton() }
// a picture that the processor has to draw alone is far too slow to move
const drawn = document.createElement('canvas').getContext('webgl2', { failIfMajorPerformanceCaveat: true })
const drawer = drawn && drawn.getParameter(drawn.getExtension('WEBGL_debug_renderer_info')?.UNMASKED_RENDERER_WEBGL ?? drawn.RENDERER)
if (!drawn || /swiftshader|llvmpipe|softpipe|basic render/i.test(drawer)) still = true
drawn?.getExtension('WEBGL_lose_context')?.loseContext()
calm.addEventListener('change', () => { still = calm.matches; stillButton(); stop = null })
// the pictures that stand for the film when nothing may move, and from where on
const STOPS = [[0, 0], [1, 1.55], [2, 2.98], [3, 3.5], [4, 4.8], [5, 5.5], [6, 6.72], [7, 7.31], [7.38, 7.52], [7.64, 7.735], [8, 8.99]]
const stopAt = y => STOPS.findLast(s => y >= s[0])[1]
let stop = null

// --- the film

let world, film, T = 0, before = 0, slow = 0, strain = 0, frames = 0, level = 0, ready = false, dirty = true
const LEVELS = [{ scale: 1, ao: 1, blur: 1, samples: 4 }, { scale: .9, ao: 1, blur: 1, samples: 2 }, { scale: .8, ao: 0, blur: 1, samples: 2 }, { scale: .64, ao: 0, blur: 0, samples: 2 }]
const density = () => Math.min(devicePixelRatio || 1, view[0] < 700 ? 2 : 1.5)
const titles = $$('[data-gl]')
// ?level=0 to 3 keeps one quality instead of adapting it
const fixed = new URLSearchParams(location.search).get('level')
if (fixed) level = clamp(+fixed, 0, 3)

function fit() {
  measure()
  if (!world) return
  world.resize(view[0], view[1], density())
  for (const t of titles) world.title(t, density())
  // the wall of letters leaves room for the text in its middle
  const text = $('.hole').getBoundingClientRect(), zoom = Math.max(1, 1.15 / (view[0] / view[1])), unit = view[1] / (2 * Math.tan(18 * Math.PI / 180) * zoom * 24)
  // from above the yellow letter to below the text
  const top = zoom > 1.5 ? 6.6 : 5.4, low = -(text.bottom - view[1] / 2) / unit
  film.hole = [0, (top + low) / 2, Math.max(text.width / 2 / unit, 2.6) + .5, (top - low) / 2 + .45]
  film.boxes = [0, 1, 2, 3, 4, 5, 6].map(i => {
    const r = chapters[i].querySelector('.beat').getBoundingClientRect(), pad = 10
    return [(r.left + r.width / 2) / view[0], 1 - (r.top + r.height / 2) / view[1], (r.width / 2 + pad) / view[0], (r.height / 2 + pad) / view[1]]
  })
  dirty = true
}

const PALE = light('#f4f7f4')
function tick(now) {
  requestAnimationFrame(tick)
  const dt = Math.min((now - before) / 1000, .05), raw = now - before
  before = now
  const goal = place()
  if (still) {
    if (stopAt(goal) !== stop) {
      const first = stop === null
      stop = stopAt(goal)
      if (first) dirty = true
      else { canvas.classList.add('change'); setTimeout(() => { dirty = true }, 180) }
    }
    T = goal
  } else if ((goal >= END) !== (T >= END)) T = goal
  else T = lerp(T, goal, 1 - Math.exp(-dt * 7.5))
  follow(goal)
  if (!ready) return
  const covered = paperTop <= scrollY && goal < END
  if (covered || document.hidden) { slow = frames = 0; count(1); return }
  if (still) { if (!dirty) return; dirty = false; film.intro = 1 } else film.intro = clamp(film.intro + dt / 2.6)
  const at = still ? stop : T, state = film.frame(at, dt, view, still)
  for (const el of titles) {
    const end = el.tagName === 'H2'
    if (end ? at < END : at > .7) continue
    const r = el.getBoundingClientRect(), p = end ? span(at - END, .42, .72) : smooth(film.intro, .12, .9), leave = end ? 0 : at
    state.titles.push({ el, at: [r.left, r.top - leave * view[1] * .3], z: +el.dataset.gl, ink: PALE.map(v => v ** .4545), show: p, gone: end ? 0 : smooth(at, .34, .56) })
  }
  world.render(state)
  if (still) canvas.classList.remove('change')
  counter()
  // a slower computer gets a simpler picture, not a slower one, and stills where even that is too much
  if (!still && raw < 1000 && film.intro >= 1) {
    slow += raw; frames++
    if (frames === 60 || slow > 2500) {
      // twice in a row, because another program may just have been busy
      strain = slow / frames > 27 ? strain + 1 : 0
      if (strain === 2 && !fixed) {
        strain = 0
        if (slow / frames > (level > 1 ? 120 : 250)) hold()
        else if (level < LEVELS.length - 1) { level = slow / frames > 60 ? 3 : level + 1; world.q = LEVELS[level]; fit() }
      }
      slow = frames = 0
    }
  }
}

let shown = -1
function counter() {
  count(TOTAL + 1 - (T < END ? film.sorted : TOTAL))
  if (undoing) undoing()
}
function count(left) {
  if (left === shown) return
  shown = left; $('#count').textContent = say.number(left)
}

// what the text does while the film goes on
let tone = '', askedBy = false
function follow(goal) {
  const at = still ? goal : T
  for (const b of beats) {
    const on = still ? stopBeat(b) : at >= b.from && at <= b.to
    if (b.on !== on) { b.on = on; b.el.classList.toggle('on', on); b.el.classList.toggle('past', !on && at > b.to) }
  }
  // the bar takes the colour of what lies under it
  const inPaper = paperTop - 40 <= scrollY && (tops[END]?.[0] ?? 1e9) - 40 > scrollY
  const now = inPaper ? 'paper' : at < 2.34 ? 'night' : at < 4.12 ? 'day' : at < 6.95 ? 'vault' : at < END ? 'gold' : 'fir'
  if (now !== tone) { tone = now; document.body.dataset.tone = now }
  if (film) { typing(at); approval(at); if (at > 3.9 || at < 2.9) reset() }
  tour()
}
const stopBeat = b => { const t = stopAt(place()); return t >= b.from && t <= b.to }

// whoever gets into a text with the keyboard that is not on the picture yet is taken there
for (const b of beats) b.el.addEventListener('focusin', () => { if (!b.on) scrollTo({ top: scrollFor(lerp(Math.max(b.from, b.chapter), Math.min(b.to, b.chapter + .98), .5)) }) })

// --- taking a run back

const undoButton = $('#undo-run'), undoState = $('#undo-state')
let undoing = null
undoButton.addEventListener('click', () => {
  const back = film.undoTo = film.undoTo ? 0 : 1
  undoButton.textContent = back ? say.redo : say.undo
  undoState.textContent = back ? say.undone(say.number(TOTAL)) : ''
  undoing = () => {
    if (back && film.sorted === 0) { undoState.textContent = say.back; undoing = null }
    if (!back && film.sorted === TOTAL) { undoState.textContent = say.sorted(say.number(TOTAL)); undoing = null }
  }
  dirty = true
})
function reset() {
  if (!film.undoTo) return
  film.undoTo = 0; undoing = null; undoButton.textContent = say.undo; undoState.textContent = ''
}

// --- the search, over the letters one sees

const field = $('#q')
let last = null
function look(query) {
  if (query === last) return
  last = query
  const start = performance.now(), kinds = search(query, lang), took = performance.now() - start
  const n = film.found(kinds), list = $('#list')
  dirty = true
  list.replaceChildren()
  $('#hits').textContent = !kinds ? '' : n ? say.hits(say.number(n), say.number(film.world.copies.length), took < .1 ? say.under : took.toLocaleString(lang, { maximumFractionDigits: 1, minimumFractionDigits: 1 })) : say.none
  if (!n) return
  const rows = []
  kinds.forEach((years, k) => years.forEach((hit, y) => { if (hit && (k !== NINA || y === 17)) rows.push([k, y]) }))
  rows.sort((a, b) => (b[0] === NINA) - (a[0] === NINA) || b[1] - a[1] || a[0] - b[0])
  for (const [k, y] of rows.slice(0, 4)) {
    const m = MAILS[k], li = document.createElement('li'), [from, subject] = m[lang]
    const text = (tag, s) => { const e = document.createElement(tag); for (const [part, hit] of marked(s, query)) { if (hit) { const x = document.createElement('mark'); x.textContent = part; e.append(x) } else e.append(part) } return e }
    const where = document.createElement('small'), folder = FOLDERS[m.folder]
    where.textContent = `${folder ? folder[lang] : say.folder}, ${YEARS[y]}`
    li.append(text('b', from), text('span', subject), where); list.append(li)
  }
}
field.addEventListener('input', () => { askedBy = true; look(field.value) })
$$('[data-try]').forEach(b => b.addEventListener('click', () => { askedBy = true; field.value = b.textContent; look(field.value); field.focus({ preventScroll: true }) }))
// until somebody types, the page does
function typing(at) {
  if (at < 5.6 || at > 7.2) { if (askedBy) { askedBy = false; field.value = '' } if (last && at < 5.6) { field.value = ''; look('') } return }
  if (askedBy) return
  const n = still ? say.query.length : Math.round(span(at, 6.16, 6.36) * say.query.length), text = say.query.slice(0, n)
  if (field.value !== text) field.value = text
  look(text)
}

// --- the passkey

let approved = false
function approval(at) {
  const yes = still ? at >= 7.64 : at > REPLY + .675 * PART
  if (yes !== approved) { approved = yes; $('#ask').classList.toggle('yes', yes) }
}
$('#approve').addEventListener('click', () => film ? go(REPLY + .885 * PART, 5200) : $('#ask').classList.add('yes'))

// --- the program itself

// what of the picture each stop is about: middle in parts of the width and height, and how close
const LOOKS = [[.5, .5, 1], [.581, .4, 1.24], [.581, .4, 1.24], [.581, .6, 1.24], [.581, .4, 1.24], [.581, .5, 1.24], [.581, .4, 1.24]]
let shot = -1
function tour() {
  const box = frame.getBoundingClientRect()
  if (box.bottom < -200 || box.top > innerHeight + 200) return
  frame.style.setProperty('--tilt', still ? 0 : (1 - inOut(span(box.top, innerHeight, innerHeight * .28))).toFixed(3))
  let now = 0
  stops.forEach((li, i) => { if (li.getBoundingClientRect().top < innerHeight * .62) now = i })
  if (now === shot) return
  shot = now
  const [x, y, s] = LOOKS[now]
  glass.style.transform = `scale(${s}) translate(${clamp(.5 - x, .5 / s - .5, .5 - .5 / s) * 100}%, ${clamp(.5 - y, .5 / s - .5, .5 - .5 / s) * 100}%)`
  shots.forEach(e => e.classList.toggle('on', +e.dataset.shot === now)); stops.forEach((e, i) => e.classList.toggle('on', i === now))
}

// --- pointer and beginning

let px = 0, py = 0
addEventListener('pointermove', e => {
  if (!film || e.pointerType === 'touch') return
  const x = e.clientX / innerWidth * 2 - 1, y = 1 - e.clientY / innerHeight * 2
  film.wind = Math.min(1, film.wind + Math.hypot(x - px, y - py) * 1.6); px = x; py = y
  film.pointer = [x, y]
}, { passive: true })

$('#lang').addEventListener('click', () => {
  lang = lang === 'de' ? 'en' : 'de'; store.set('mt-lang', lang)
  speak(); shown = -1; last = null; askedBy = false; field.value = ''
  if (world) { world.print(lang, LETTER[lang], ANSWER[lang]); fit() }
  stop = null
})

speak()
measure()
const seen = new IntersectionObserver(list => list.forEach(e => { if (e.isIntersecting) { e.target.classList.add('seen'); seen.unobserve(e.target) } }), { rootMargin: '0px 0px -12% 0px' })
$$('.paper h2, .paper .intro, .sides li, .pick, details').forEach(e => seen.observe(e))

try {
  world = new World(canvas); film = new Film(world); world.q = LEVELS[level]
  if (fixed) window.stage = { world, film }
  await Promise.all([document.fonts.load('600 40px "Atkinson Next"', 'Aä€'), document.fonts.load('400 40px "Atkinson Next"', 'Aä€')])
  world.print(lang, LETTER[lang], ANSWER[lang])
  fit()
  T = place()
  if (T > .5) film.intro = 1
  // the first picture compiles the shaders; only then does the page give its headline to the film
  world.render(Object.assign(film.frame(still ? 0 : T, 0, view, still)))
  root.classList.add('film'); ready = true
  let wait
  new ResizeObserver(() => { clearTimeout(wait); wait = setTimeout(fit, 120) }).observe(canvas)
  new ResizeObserver(measure).observe(document.body)
  canvas.addEventListener('webglcontextlost', () => { ready = false; root.classList.remove('film'); root.classList.add('flat') })
} catch (e) {
  // without WebGL2 pictures stand for the film, and the page is an ordinary one
  console.info('Mail-Tools: pictures instead of the film.', e.message)
  film = null; root.classList.add('flat'); measure()
}
before = performance.now()
requestAnimationFrame(tick)
