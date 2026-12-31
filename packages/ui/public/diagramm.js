// The chart above the runs („Postfächer“): mails sorted per day, one bar a day, stacked by area in the colours of the folders. The legend above it names the
// areas: with the numbers of all days, or of the day one points at. Pressing an area leaves it alone in the chart, on a scale of its own, so that its days
// can be compared. A day far beyond the usual
// (tidying up thousands of old mails) would flatten all others, so the scale follows the usual days: a bar beyond it is
// cut, drawn with a gap and its number above.
import { el, mails, zahl } from './gemeinsam.js'
import { bereiche, ordnerMarke } from './bausteine.js'

const AUSREISSER = 4 // times the median of the days with mails
const AB_TAGEN = 4 // with fewer days one cannot tell what is usual
const ABSTAND = 6 // px between the numbers of neighbouring cut bars
const INNEN = 6 // px from the ends of a number within which it no longer stands over its bar
const HOEHE = 135 // px of .dg-tage
const FUGE_AB = 3 // px a piece needs to have a gap above it
const SVG = 'http://www.w3.org/2000/svg'

const tagKurz = d => d.toLocaleDateString('de-DE', { day: 'numeric', month: 'short' })
const tagGenau = d => d.toLocaleDateString('de-DE', { weekday: 'long', day: 'numeric', month: 'long' })

/** The next round number at or above n: 1, 2, 5, 10, 20, 50 … */
export function rund(n) {
  const p = 10 ** Math.floor(Math.log10(Math.max(1, n)))
  return [1, 2, 5, 10].map(x => x * p).find(x => x >= n)
}

/** { max, stufe }: the height of the chart and the distance of its lines */
export function skala(werte) {
  const da = werte.filter(n => n > 0).sort((a, b) => a - b)
  if (!da.length) return { max: 1, stufe: 1 }
  const median = da[Math.floor((da.length - 1) / 2)]
  const ueblich = da.length < AB_TAGEN ? da : da.filter(n => n <= median * AUSREISSER)
  const oben = ueblich.at(-1)
  const stufe = rund(oben / 3)
  return { max: Math.ceil(oben / stufe) * stufe, stufe }
}

/**
 * Left edges for numbers that share a line: in order, ABSTAND apart, each as near to its place as the others allow.
 * zahlen: [{ links, breite }] from left to right; null when they do not fit between von and bis
 */
export function verteile(zahlen, von, bis) {
  let ende = 0
  const versatz = zahlen.map((z) => { const v = ende; ende += z.breite + ABSTAND; return v })
  const frei = bis - von - (ende - ABSTAND)
  if (frei < 0) return null
  // Numbers that would overlap move as one group, to the mean of their places
  const gruppen = []
  zahlen.forEach((z, i) => {
    let g = { summe: z.links - versatz[i], n: 1 }
    while (gruppen.length && gruppen.at(-1).summe / gruppen.at(-1).n >= g.summe / g.n) {
      const davor = gruppen.pop()
      g = { summe: davor.summe + g.summe, n: davor.n + g.n }
    }
    gruppen.push(g)
  })
  return gruppen
    .flatMap(g => Array(g.n).fill(Math.max(von, Math.min(von + frei, g.summe / g.n))))
    .map((x, i) => x + versatz[i])
}

/** Neighbouring cut bars: moves their numbers apart, with a line to the bar where a number no longer stands over its own */
function ordneWerte(flaeche, liste, striche) {
  const werte = [...liste.querySelectorAll('.dg-wert')]
  for (const w of werte) { w.style.translate = ''; w.classList.remove('hoch', 'weg') }
  const rand = liste.getBoundingClientRect()
  if (!rand.width) return
  const alle = werte.map((w) => {
    const r = w.getBoundingClientRect()
    const tag = w.parentElement.getBoundingClientRect()
    return { w, links: r.left - rand.left, breite: r.width, mitte: tag.left + tag.width / 2 - rand.left, n: Number(w.dataset.n) }
  })
  // Too many for one line: the largest stay, the others are in the tip of their day
  let da = alle
  let xs
  while (!(xs = verteile(da, flaeche.getBoundingClientRect().left - rand.left, rand.width))) {
    const kleinste = da.reduce((a, b) => (b.n < a.n ? b : a))
    kleinste.w.classList.add('weg')
    da = da.filter(z => z !== kleinste)
  }
  const linien = []
  for (let i = 0, j; i < da.length; i = j) {
    j = i + 1
    while (j < da.length && xs[j] - xs[j - 1] - da[j - 1].breite < ABSTAND + 0.5) j++
    const gruppe = da.slice(i, j).map((z, k) => ({ ...z, x: xs[i + k] }))
    const hoch = gruppe.length > 1 && gruppe.some(z => z.mitte < z.x + INNEN || z.mitte > z.x + z.breite - INNEN)
    for (const z of gruppe) {
      if (z.x !== z.links) z.w.style.translate = `${z.x - z.links}px`
      if (!hoch) continue
      z.w.classList.add('hoch')
      const l = document.createElementNS(SVG, 'line')
      const oben = Math.max(z.x + INNEN, Math.min(z.x + z.breite - INNEN, z.mitte))
      for (const [k, v] of Object.entries({ x1: oben, y1: 0, x2: z.mitte, y2: '100%' })) l.setAttribute(k, v)
      linien.push(l)
    }
  }
  striche.replaceChildren(...linien)
  flaeche.classList.toggle('mit-strichen', linien.length > 0)
}

let gewaehlt = '' // the area shown alone, also when the chart is drawn anew

/** tage: [{ date: 'YYYY-MM-DD', count, folders: [{ folder, n }] }], oldest first, the last one is today */
export function tageDiagramm(tage) {
  const alle = bereiche(tage.flatMap(t => t.folders)) // the order in every bar, the largest at the foot
  if (!alle.some(b => b.name === gewaehlt)) gewaehlt = ''
  const jeTag = tage.map((t) => { const da = bereiche(t.folders); return alle.map(b => da.find(x => x.name === b.name)?.n ?? 0) })
  const zahlen = alle.map(b => el('span', { className: 'zahl', attrs: { style: `min-width:${zahl(b.n).length}ch` } }))
  const zeigeZahlen = i => zahlen.forEach((z, j) => { // of one day, or of all (-1)
    const n = i < 0 ? alle[j].n : jeTag[i][j]
    z.textContent = zahl(n)
    z.closest('li').classList.toggle('leer', !n)
  })
  const knoepfe = alle.map((b, j) => el('button', { type: 'button', className: 'leise', title: `Nur „${b.name}“ zeigen`, onclick: () => { gewaehlt = gewaehlt === b.name ? '' : b.name; zeichne() } },
    ordnerMarke(b.name), zahlen[j]))
  const legende = el('ul', { className: 'dg-legende', attrs: { 'aria-label': 'Bereiche, einzeln zu zeigen' } }, knoepfe.map(k => el('li', {}, k)))
  const diagramm = el('div', { className: 'diagramm' }, legende)
  const zeichne = () => {
    const nur = alle.findIndex(b => b.name === gewaehlt)
    knoepfe.forEach((k, j) => k.setAttribute('aria-pressed', j === nur))
    zeigeZahlen(-1)
    const teile = nur < 0 ? jeTag : jeTag.map(n => n.map((x, j) => (j === nur ? x : 0)))
    while (legende.nextSibling) legende.nextSibling.remove() // the legend stays, with the focus on its button
    diagramm.append(...saeulenBild(tage.map((t, i) => ({ date: t.date, count: nur < 0 ? t.count : teile[i][nur], teile: teile[i] })), alle, gewaehlt, zeigeZahlen))
  }
  zeichne()
  return diagramm
}

/** The bars and what stands around them. tage: [{ date, count, teile: a number for each area of alle }], nur: the one area they are about, zeigeZahlen: told the day one points at */
function saeulenBild(tage, alle, nur, zeigeZahlen) {
  const { max, stufe } = skala(tage.map(t => t.count))
  const gekuerzt = tage.some(t => t.count > max)
  const hoehe = gekuerzt ? max * 1.25 : max // room for the cut bars above the highest line
  const anteil = n => `${(n / hoehe) * 100}%`
  const tipp = el('p', { className: 'dg-tipp', hidden: true })

  const saeulen = tage.map((t, i) => {
    const d = new Date(`${t.date}T00:00:00`)
    const heute = i === tage.length - 1
    const cut = t.count > max
    const text = `${heute ? 'Heute' : tagGenau(d)}: ${t.count ? mails(t.count) : 'nichts sortiert'}${nur && t.count ? ` in „${nur}“` : ''}`
    const einzeln = nur ? '' : alle.map((b, j) => (t.teile[j] ? `${b.name} ${zahl(t.teile[j])}` : '')).filter(Boolean).join(', ')
    const px = Math.min(1, t.count / hoehe) * HOEHE
    return el('li', { className: `dg-tag${heute ? ' heute' : ''}${cut ? ' gekuerzt' : ''}` },
      cut ? el('span', { className: 'dg-wert', attrs: { 'aria-hidden': 'true', 'data-n': t.count } }, zahl(t.count)) : '',
      el('span', { className: 'dg-saeule', attrs: { style: t.count ? `height:${cut ? '100%' : `max(2px, ${anteil(t.count)})`};--i:${i}` : 'height:0' } },
        alle.map((b, j) => (t.teile[j] ? el('span', { className: `${b.farbe}${px * t.teile[j] / t.count >= FUGE_AB ? ' fuge' : ''}`, attrs: { style: `flex-grow:${t.teile[j]}` } }) : ''))),
      el('span', { className: 'sr-only' }, einzeln ? `${text}, davon ${einzeln}` : text),
      // days to go by: every seventh, counted back from today
      (tage.length - 1 - i) % 7 === 0 ? el('span', { className: 'dg-datum', attrs: { 'aria-hidden': 'true' } }, heute ? 'heute' : tagKurz(d)) : '')
  })
  const linien = []
  for (let n = stufe; n <= max; n += stufe) linien.push(el('span', { className: 'dg-linie', attrs: { style: `bottom:${anteil(n)}` } }, el('span', {}, zahl(n))))

  const liste = el('ol', { className: 'dg-tage' }, saeulen)
  // With the keyboard: arrows go from day to day
  const flaeche = el('div', { className: 'dg-flaeche', tabIndex: 0, attrs: { role: 'group', 'aria-label': `Sortierte Mails je Tag, die letzten ${tage.length} Tage. Pfeiltasten gehen von Tag zu Tag.` } },
    el('div', { className: 'dg-linien', attrs: { 'aria-hidden': 'true' } }, linien), liste, tipp)
  tipp.setAttribute('aria-live', 'polite')
  if (gekuerzt) {
    const striche = document.createElementNS(SVG, 'svg')
    striche.setAttribute('class', 'dg-striche')
    striche.setAttribute('aria-hidden', 'true')
    flaeche.insertBefore(striche, tipp)
    // Their widths change with the page and once the font is there
    const beobachter = new ResizeObserver(() => ordneWerte(flaeche, liste, striche))
    for (const e of [liste, ...liste.querySelectorAll('.dg-wert')]) beobachter.observe(e)
  }

  zeigeTipp(flaeche, liste, tipp, (i) => {
    zeigeZahlen(i)
    if (i < 0) return
    const [wann, was] = saeulen[i].querySelector('.sr-only').textContent.split(', davon ')
    tipp.replaceChildren(wann, was ? el('span', { className: 'sr-only' }, `, davon ${was}`) : '') // to see, they stand in the legend
  })

  return [flaeche,
    gekuerzt ? el('p', { className: 'hinweis dg-hinweis' }, 'Säulen mit Lücke sind gekürzt, damit die übrigen Tage lesbar bleiben.') : '']
}

/** The tip over the bar one points at or goes to with the arrows. sage is told its number (-1: none) and fills the tip. Also for the years of the backup (alter.js) */
export function zeigeTipp(flaeche, liste, tipp, sage) {
  const saeulen = [...liste.children]
  let an = -1
  const zeige = (i) => {
    saeulen[an]?.classList.remove('an')
    an = i
    tipp.hidden = i < 0
    sage(i)
    if (i < 0) return
    saeulen[i].classList.add('an')
    const mitte = saeulen[i].offsetLeft + saeulen[i].offsetWidth / 2
    tipp.style.left = `${Math.max(0, Math.min(mitte - tipp.offsetWidth / 2, liste.offsetLeft + liste.offsetWidth - tipp.offsetWidth))}px`
  }
  liste.addEventListener('pointermove', (e) => { const i = saeulen.indexOf(e.target.closest('.dg-tag')); if (i !== an) zeige(i) })
  liste.addEventListener('pointerleave', () => zeige(-1))
  liste.addEventListener('pointerdown', (e) => zeige(saeulen.indexOf(e.target.closest('.dg-tag'))))
  flaeche.addEventListener('focus', () => { if (flaeche.matches(':focus-visible')) zeige(saeulen.length - 1) })
  flaeche.addEventListener('blur', () => zeige(-1))
  flaeche.addEventListener('keydown', (e) => {
    const letzter = saeulen.length - 1
    const i = { ArrowLeft: Math.max(0, (an < 0 ? letzter + 1 : an) - 1), ArrowRight: Math.min(letzter, an < 0 ? letzter : an + 1), Home: 0, End: letzter }[e.key]
    if (i === undefined) { if (e.key === 'Escape') zeige(-1); return }
    e.preventDefault()
    zeige(i)
  })
}
