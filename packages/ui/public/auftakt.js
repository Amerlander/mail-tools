// Plays the opening film (auftaktfilm.js): once, before the first page of a new installation, and again from „Einstellungen › Programm“.
// It never stands in the way: „Überspringen“, Esc and Enter end it, the page loads behind it meanwhile, and without 3D or on a computer
// that is too slow for it the page comes at once. With reduced motion only its closing picture is shown.
// index.html keeps the page hidden until it is decided here (class auftakt-warten), so that the form does not flash up before the film.
import { clamp, smooth, span } from './welt/math.js'
import { $, api, el, speicher } from './gemeinsam.js'

const GESEHEN = 'mt-auftakt' // in the browser: it was decided here before (index.html reads it too)
const FRIST = 2000 // ms until the first picture, otherwise no film
const LESEZEIT = 3.5 // seconds for the closing picture, with reduced motion
const ZU_LANGSAM = 50 // ms for a picture on average, with the plainest one
const root = document.documentElement

/** At the start; umzug: what umzugAngebot() promises. Does not hold anything up and never fails. */
export async function auftaktZeigen(umzug) {
  if (!root.classList.contains('auftakt-warten')) return
  try {
    const [einrichtung, { offer }] = await Promise.all([api('/api/einrichtung'), umzug])
    speicher.set(GESEHEN, '1')
    if (!speicher.get(GESEHEN)) return // nothing can be kept here: it would come again with every reload
    if (!einrichtung.open || einrichtung.started || offer?.exists) return // set up already, here or in another folder
    await spiele({ ziel: () => $('#um-form') ?? $('#er-form'), fokus: () => $('#um-ordner[aria-invalid]') ?? $('#um-titel') ?? $('#er-user') })
  } catch (e) {
    console.info('Mail-Tools: no opening film.', e.message)
  } finally {
    root.classList.remove('auftakt-warten')
  }
}

/** Plays it over the page. ziel(): the sheet of the page that the blank one of the film becomes. fokus(): where the keyboard goes on. Fails if there is no film here. */
export async function spiele({ ziel, fokus, frist = FRIST }) {
  if ($('#auftakt')) return
  const ruhig = matchMedia('(prefers-reduced-motion: reduce)').matches
  const canvas = el('canvas', { attrs: { 'aria-hidden': 'true' } })
  const zeilen = ['Was dir wichtig ist,', 'geht nicht mehr unter.'].map(z => el('span', { attrs: { style: 'opacity: 0' } }, z))
  const weg = el('button', { type: 'button' }, 'Überspringen')
  const box = el('div', { id: 'auftakt', className: ruhig ? 'hell' : '', tabIndex: -1, attrs: { role: 'dialog', 'aria-modal': 'true', 'aria-label': 'Auftakt' } }, canvas, el('p', {}, zeilen), weg)

  let zu = false // skipped, or there is no film
  let genug
  const vorbei = new Promise((r) => { genug = r })
  const ueberspringen = () => { zu = true; genug() }
  const taste = (e) => {
    if (e.key !== 'Escape' && e.key !== 'Enter') return
    e.preventDefault()
    e.stopPropagation()
    ueberspringen()
  }
  weg.addEventListener('click', ueberspringen)
  canvas.addEventListener('webglcontextlost', ueberspringen)
  addEventListener('keydown', taste, true)

  // The page behind it does not react and keeps its layout without its scroll bar
  const dahinter = [...document.body.children].filter(e => !e.inert)
  for (const e of dahinter) e.inert = true
  const leiste = scrollleiste()
  root.classList.add('auftakt-laeuft')
  const halteBreite = () => { document.body.style.paddingRight = root.scrollHeight > innerHeight ? `${leiste}px` : '' }
  halteBreite()
  document.body.append(box)
  const zeigeSeite = () => root.classList.remove('auftakt-warten')
  Promise.allSettled(box.getAnimations().map(a => a.finished)).then(zeigeSeite) // the page does not shine through while the box fades in
  box.focus({ preventScroll: true })

  let frei = false
  /** The page can be used again, while the last of the film still fades */
  const gibFrei = () => {
    if (frei) return
    frei = true
    removeEventListener('keydown', taste, true)
    root.classList.remove('auftakt-laeuft')
    zeigeSeite()
    document.body.style.paddingRight = ''
    for (const e of dahinter) e.inert = false
    box.style.pointerEvents = 'none'
    fokus()?.focus({ preventScroll: true })
  }

  let film
  let blatt = null
  const passe = () => film.resize(box.clientWidth, box.clientHeight)
  const beiGroesse = () => { if (film?.view) passe() }
  addEventListener('resize', beiGroesse)
  try {
    const seit = performance.now()
    let zeiten
    const bereit = (async () => {
      zeiten = await import('./auftaktfilm.js')
      if (frei) return // it is over already
      film = new zeiten.Film(canvas)
      await film.load()
    })()
    const zuSpaet = () => performance.now() - seit > frist
    await Promise.race([bereit, vorbei, new Promise((_, nein) => setTimeout(() => nein(new Error('it takes too long')), frist))])
    if (zu) return
    const { LICHT, SATZ, BLATT, FORM, ENDE } = zeiten

    const lande = () => {
      halteBreite()
      const z = ziel()
      const r = z?.getBoundingClientRect()
      if (!r?.width || r.bottom < 0 || r.top > innerHeight) return
      film.landOn(r, getComputedStyle(z).backgroundColor, getComputedStyle(document.body).backgroundColor)
      if (blatt !== z) blatt?.classList.remove('auftakt-leer')
      blatt = z
    }
    const zeige = (t) => {
      if (t > BLATT - 1 && t < FORM) lande()
      film.draw(t)
      box.classList.toggle('hell', t > LICHT + .7)
      zeilen.forEach((z, i) => {
        const kommt = 1 - (1 - span(t, SATZ + i * .42, SATZ + i * .42 + .95)) ** 4
        const geht = smooth(t, BLATT - .15, BLATT + .4)
        z.style.opacity = kommt * (1 - geht)
        z.style.transform = `translateY(${(1 - kommt) * 26 - geht * 18}px)`
      })
      weg.style.opacity = t > FORM - .3 ? 0 : ''
      // Sheet and form have the same place, size and colour by now: only what is around them changes, and the words come onto it
      blatt?.classList.toggle('auftakt-leer', t < FORM)
      blatt?.classList.toggle('auftakt-kommt', t >= FORM)
      canvas.style.opacity = 1 - smooth(t, FORM, FORM + .8)
    }

    const schluss = BLATT - .4
    passe()
    film.cost(schluss) // the first one also gets everything ready
    if (zuSpaet()) throw new Error('it takes too long')
    if (!ruhig && film.cost(schluss) > ZU_LANGSAM && film.plainer(3) && film.cost(schluss) > ZU_LANGSAM) throw new Error('it would not run smoothly')
    zeige(ruhig ? schluss : 0)
    box.style.background = 'none' // from here on the canvas covers the page, and in the end uncovers it

    if (new URLSearchParams(location.search).has('standbild')) { // to look at single moments: auftakt.zeige(12)
      window.auftakt = { zeige, ENDE }
      return await new Promise(() => {})
    }

    if (ruhig) await Promise.race([vorbei, new Promise(r => setTimeout(r, LESEZEIT * 1000))])
    else await new Promise((fertig) => {
      let vorher = performance.now()
      let uhr = 0
      let summe = 0
      let n = 0
      requestAnimationFrame(function bild(jetzt) {
        const ms = Math.max(0, jetzt - vorher)
        vorher = jetzt
        uhr += Math.min(ms, 100) / 1000 // whoever looks away or loads something sees the film later, not with a jump
        if (uhr >= BLATT && !film.card) zu = true // no page to land on: something else is there, an error perhaps
        if (zu || uhr >= ENDE) return fertig()
        zeige(uhr)
        if (uhr >= FORM) gibFrei()
        if (uhr > 1.2) { summe += Math.min(ms, 150); n++ } // before that the program loads behind it
        if (n === 24 || summe > 900) {
          const mittel = summe / n
          if (mittel > 26 && !film.plainer(mittel > ZU_LANGSAM ? 3 : 1) && mittel > ZU_LANGSAM) zu = true
          summe = n = 0
        }
        requestAnimationFrame(bild)
      })
    })
  } finally {
    removeEventListener('resize', beiGroesse)
    gibFrei()
    blatt?.classList.remove('auftakt-leer')
    if (blatt) setTimeout(() => blatt.classList.remove('auftakt-kommt'), 1600)
    if (canvas.style.opacity !== '0') await box.animate({ opacity: [1, 0] }, { duration: 450, easing: 'ease' }).finished
    box.remove()
    film?.end()
  }
}

/** How much of the width a scroll bar takes; 0 where it floats over the page */
function scrollleiste() {
  const probe = el('div', { attrs: { style: 'position: absolute; visibility: hidden; width: 99px; height: 9px; overflow: scroll' } })
  document.body.append(probe)
  const breite = clamp(probe.offsetWidth - probe.clientWidth, 0, 40)
  probe.remove()
  return breite
}
