// The page around the film: words, scrolling, and what one can press.
import { World } from './world.js'
import { Film, END, STEPS, placeAt, TIDY, HOME, FIND } from './film.js'
import { clamp, lerp, span, smooth, inOut, light, project, add } from './math.js'
import { PLINTH } from './world.js'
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
  picks(); method()
  dots.forEach((b, i) => b.setAttribute('aria-label', say.names[i]))
}
// what the third station does depends on the method of the mailbox
function method() {
  const [head, text, moves] = say.third[+$('.choice input:checked').value]
  $('#third h3').textContent = head; $('#third p').textContent = text; $('#moves').textContent = moves
}
$('.choice').addEventListener('change', () => { method(); $('#third').animate?.([{ opacity: 0, transform: 'translateY(10px)' }, { opacity: 1, transform: 'none' }], { duration: 420, easing: 'cubic-bezier(.16, 1, .3, 1)' }) })
const dots = STEPS.map((_, i) => {
  const b = document.createElement('button')
  b.type = 'button'; b.addEventListener('click', () => goStep(i)); $('#steps').append(b)
  return b
})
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

// --- places: six steps of one screen each, then the ordinary page

const shots = $$('[data-shot]') /* each in both languages */, stops = $$('.stops li'), glass = $('.glass'), frame = $('.window')
const canvas = $('#film'), chapters = $$('.chapter'), stages = chapters.map(c => c.querySelector('.stage')), LAST = STEPS.length - 1
const beats = $$('.beat').map(el => ({ el, chapter: chapters.indexOf(el.closest('.chapter')) }))
let tops = [], view = [1, 1], paperTop = 0
function measure() {
  view = [canvas.clientWidth, canvas.clientHeight]
  tops = chapters.map(c => [c.offsetTop, c.offsetHeight])
  paperTop = $('.rest').offsetTop
  frame.style.setProperty('--half', frame.offsetHeight / 2 + 'px')
}

// Which step the reader is at. The page comes to rest at steps only, not between them; below the film it leaves the scrolling alone.
let step = 0, second = 0, speed = 0, position = 0, lastY = 0, jump = null, jumpEnd = 0, movedAt = 0, touching = false
const EARLY = .14
function whereabouts() {
  const y = clamp(scrollY, 0, paperTop), size = paperTop / STEPS.length || 1, p = y / size, by = y - lastY
  position = finger && !finger.gone && !finger.edge ? p + finger.by / size : p
  if (jump !== null) { if (Math.abs(y - jump * size) < 2 || performance.now() > jumpEnd) jump = null; else { lastY = y; return } }
  if (by > .5) step = Math.max(step, Math.ceil(p - EARLY)); else if (by < -.5) step = Math.min(step, Math.floor(p + EARLY)); else if (Math.abs(p - Math.round(p)) < .01) step = Math.round(p)
  step = clamp(step, 0, LAST)
  const now = performance.now(), entered = lastY > paperTop - 1
  if (Math.abs(by) > .5) movedAt = now
  lastY = y
  // momentum from the page below ends at its upper edge; the next swipe leads into the film. Whoever drags the scrollbar is taken to a step
  if (film && !touching && y < paperTop - 1 && Math.abs(y - step * size) > 1.5 && (entered || now - movedAt > 110)) goStep(entered ? LAST + 1 : step)
}
const inFilm = () => film && scrollY < paperTop - 2
function goStep(i) {
  i = clamp(i, 0, LAST + 1); step = Math.min(i, LAST); jump = i; jumpEnd = performance.now() + 1500
  scrollTo({ top: i > LAST ? paperTop : tops[i][0], behavior: still ? 'auto' : 'smooth' })
}
// The next step counts only once the film has nearly arrived; turning back is possible at any time, and the dots lead anywhere.
function ask(by) {
  const way = still ? 0 : STEPS[step] - second, out = scrollY >= paperTop - 2
  if (jump !== null || (!out && way * by > 1.1)) return
  goStep((out ? LAST + 1 : step) + by)
}
// A swipe is one step, however far or fast it is, on every phone the same: inside the film the page reads the finger itself
// (style.css takes the scrolling away from the browser there). Below the film the browser scrolls as ever.
let finger = null
addEventListener('touchstart', e => {
  touching = true
  // at the upper edge of the page a swipe down leads back into the film
  const edge = film && Math.abs(scrollY - paperTop) <= 2
  finger = (edge || inFilm()) && e.touches.length === 1 ? { y: e.touches[0].clientY, at: e.timeStamp, by: 0, gone: false, edge } : null
}, { passive: true })
addEventListener('touchmove', e => {
  if (!finger) return
  if (e.touches.length > 1) { finger = null; return }
  finger.by = finger.y - e.touches[0].clientY
  if (finger.edge && finger.by > 0) { finger = null; return }
  if ((finger.edge || Math.abs(finger.by) > 6) && e.cancelable) e.preventDefault()
  if (!finger.gone && Math.abs(finger.by) > 48) swiped()
}, { passive: false })
addEventListener('touchend', e => { touching = e.touches.length > 0; if (finger && !finger.gone && Math.abs(finger.by) > 16 && e.timeStamp - finger.at < 250) swiped(); finger = null })
addEventListener('touchcancel', () => { touching = false; finger = null })
function swiped() { finger.gone = true; document.activeElement?.blur?.(); ask(Math.sign(finger.by)) }
// One stroke on the touchpad or one flick of the wheel is a step too, however long it glides on: a stroke is over when nothing has come
// for a moment, or when it has died down and clearly swells again.
let stroke = null
addEventListener('wheel', e => {
  if (e.ctrlKey || !film) return
  const now = e.timeStamp, size = Math.abs(e.deltaY), here = inFilm() || jump !== null || (scrollY <= paperTop + 2 && e.deltaY < 0)
  if (!stroke || now - stroke.last > 200 || (size > 20 && stroke.low < stroke.peak * .5 && size > stroke.low * 2.2)) stroke = { film: here, spent: false, peak: 0, low: 0 }
  stroke.last = now
  if (size >= stroke.peak) stroke.peak = stroke.low = size; else stroke.low = Math.min(stroke.low, size)
  if (!stroke.film) { if (here && e.cancelable) e.preventDefault(); return }
  if (e.cancelable) e.preventDefault()
  if (stroke.spent || size < 4) return
  stroke.spent = true; ask(Math.sign(e.deltaY))
}, { passive: false })
addEventListener('keydown', e => {
  if (!inFilm() || e.target.closest?.('input, textarea') || e.ctrlKey || e.altKey || e.metaKey) return
  const by = { ArrowDown: 1, PageDown: 1, ArrowUp: -1, PageUp: -1 }[e.key] ?? (e.key === ' ' && !e.target.closest?.('button, a') ? (e.shiftKey ? -1 : 1) : 0)
  if (by) { e.preventDefault(); if (!e.repeat) ask(by) }
})

// the film goes to the step at its own pace, a little faster on the way back or when it is far behind
function advance(dt) {
  const way = STEPS[step] - second, top = Math.max(1, Math.abs(way) / 3.4) * (way < 0 ? 1.7 : 1)
  const want = Math.sign(way) * Math.min(top, Math.sqrt(4 * Math.abs(way)))
  speed += clamp(want - speed, -dt * 4, dt * 4)
  if (Math.abs(way) < .004 && Math.abs(speed) < .2) { second = STEPS[step]; speed = 0 } else second += speed * dt
}
// the last scene follows the finger, as an ordinary page does
function place() {
  const [endTop, endHeight] = tops.at(-1), y = scrollY
  return y + innerHeight > endTop ? END + clamp((y + innerHeight - endTop) / endHeight, 0, .999) : placeAt(still ? STEPS[step] : second)
}

// --- motion on or off

let still = calm.matches || store.get('mt-still') === '1'
function stillButton() {
  const b = $('#still')
  b.setAttribute('aria-pressed', still); b.setAttribute('aria-label', say.still); root.classList.toggle('still', still)
}
$('#still').addEventListener('click', () => { still = !still; store.set('mt-still', still ? '1' : '0'); stillButton(); stop = null; second = STEPS[step]; T = place() })
const hold = () => { still = true; stop = null; stillButton() }
// a picture that the processor has to draw alone is far too slow to move
const drawn = document.createElement('canvas').getContext('webgl2', { failIfMajorPerformanceCaveat: true })
const drawer = drawn && drawn.getParameter(drawn.getExtension('WEBGL_debug_renderer_info')?.UNMASKED_RENDERER_WEBGL ?? drawn.RENDERER)
if (!drawn || /swiftshader|llvmpipe|softpipe|basic render/i.test(drawer)) still = true
drawn?.getExtension('WEBGL_lose_context')?.loseContext()
calm.addEventListener('change', () => { still = calm.matches; stillButton(); stop = null })
// when nothing may move, the steps are pictures
const stopAt = goal => goal >= END ? 8.99 : goal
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
  film.boxes = [0, 1, 2, 3, 4].map(i => {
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
  whereabouts(); advance(dt)
  const goal = place()
  if (still) {
    if (stopAt(goal) !== stop) {
      const first = stop === null
      stop = stopAt(goal)
      if (first) dirty = true
      else { canvas.classList.add('change'); setTimeout(() => { dirty = true }, 180) }
    }
    T = goal
  } else if (goal < END || T < END) T = goal
  else T = lerp(T, goal, 1 - Math.exp(-dt * 7.5))
  follow(goal)
  if (!ready) return
  const covered = paperTop <= scrollY && goal < END
  if (covered && step === LAST) { second = STEPS[LAST]; speed = 0 }
  if (covered || document.hidden) { slow = frames = 0; count(1); return }
  if (still) { if (!dirty) return; dirty = false; film.intro = 1 } else film.intro = clamp(film.intro + dt / 2.6)
  const at = still ? stop : T, state = film.frame(at, dt, view, still)
  for (const el of titles) {
    const end = el.tagName === 'H2'
    if (end ? at < END : at > .7) continue
    const r = el.getBoundingClientRect(), p = end ? span(at - END, .42, .72) : smooth(film.intro, .12, .9), leave = end ? 0 : at
    state.titles.push({ el, at: [r.left, r.top - leave * view[1] * .3], z: +el.dataset.gl, ink: PALE.map(v => v ** .4545), show: p, gone: end ? 0 : smooth(at, .34, .56) })
  }
  world.render(state); name()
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
let tone = '', askedBy = false, shownStep = -1, pull = 0
// a text comes while the film is still on its way to its picture
const arriving = i => i === 0 ? T < .52 : Math.abs(STEPS[i] - second) < Math.min(2.6, (STEPS[i] - STEPS[i - 1]) * .7)
function follow(goal) {
  const at = still ? goal : T, ended = goal >= END
  beats.forEach((b, i) => {
    const on = b.chapter > LAST ? goal > END + .04 : !ended && b.chapter === step && (still || arriving(i))
    if (b.on !== on) { b.on = on; b.el.classList.toggle('on', on); b.el.classList.toggle('past', !on && step > b.chapter) }
  })
  // the text goes a little way with the finger, so that one feels the swipe
  pull = still ? 0 : lerp(pull, clamp(step - position, -1, 1) * 80, .3)
  if (Math.abs(pull) < .2) pull = 0
  stages[step].style.transform = pull && !ended ? `translate3d(0,${pull.toFixed(1)}px,0)` : ''
  if (step !== shownStep) { if (shownStep >= 0) stages[shownStep].style.transform = ''; shownStep = step; dots.forEach((b, i) => b.setAttribute('aria-current', i === step ? 'step' : 'false')) }
  root.classList.toggle('filming', scrollY < paperTop - view[1] * .35)
  // the bar takes the colour of what lies under it
  const inPaper = paperTop - 40 <= scrollY && tops.at(-1)[0] - 40 > scrollY
  const now = inPaper ? 'paper' : at < 2.34 ? 'night' : at < 3.5 ? 'day' : at < 6.95 ? 'vault' : at < END ? 'gold' : 'fir'
  if (now !== tone) { tone = now; document.body.dataset.tone = now }
  if (film) { typing(at); if (step !== TIDY) reset() }
  tour()
}
// which of the two is the original and which the copy, said beside them
const tags = [[$('#tag-original'), () => add(PLINTH, [0, .1, .8])], [$('#tag-copy'), () => add(film.copyAt, [0, 1, 0])]]
function name() {
  const on = step === HOME && T > 4.02 && T < 4.7
  for (const [el, where] of tags) {
    el.classList.toggle('on', on)
    if (T < 3.8 || T > 5) continue
    const [x, y] = project(world.vp, where())
    const half = el.offsetWidth / 2 + 10
    el.style.left = clamp((x + 1) / 2 * view[0], half, view[0] - half - 34) + 'px'; el.style.top = (1 - y) / 2 * view[1] + 'px'
  }
}

// whoever gets into a text with the keyboard that is not on the picture yet is taken there
for (const b of beats) b.el.addEventListener('focusin', () => { if (!b.on && b.chapter <= LAST) goStep(b.chapter) })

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
  const n = still ? say.query.length : Math.round(span(at, 6.36, 6.62) * say.query.length), text = say.query.slice(0, n)
  if (field.value !== text) field.value = text
  look(text)
}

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
  whereabouts(); step = clamp(Math.round(position), 0, LAST); second = STEPS[step]; T = place()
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
