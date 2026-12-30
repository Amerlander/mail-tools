// What is shown before anything moves, by „Neu sortieren“ (sortieren.js) and by the comparison of backup and mailbox (abgleichen.js): the folders now and
// afterwards, each with its mails on a click. And whether that of „Neu sortieren“ is on the page.
import { $, el, kontoName, mails, speicher, zahl } from './gemeinsam.js'
import { ordnerMarke } from './bausteine.js'

const hoerer = []
export const vorschauOffen = () => !$('#sort-vorschau').hidden
/** fn runs whenever it opens or closes */
export const beiVorschau = fn => { hoerer.push(fn) }

export function oeffneVorschau(auf) {
  $('#sort-vorschau').hidden = !auf
  speicher.set('mt-vorschau', auf ? 'server' : null) // reloading the page opens it again, if there is still something to show
  for (const fn of hoerer) fn()
}
export const warOffen = () => speicher.get('mt-vorschau') === 'server'

/** What moving does, in one sentence */
export const wechselSatz = (moves, created) => (moves
  ? [el('strong', {}, `${mails(moves)} ${moves === 1 ? 'wechselt' : 'wechseln'} den Ordner,`), ` ${created ? `${created === 1 ? '1 Ordner wird' : `${zahl(created)} Ordner werden`} angelegt, ` : ''}gelöscht wird nichts.`]
  : [el('strong', {}, 'Kein Unterschied:'), ' Jede Mail liegt schon, wo sie nach den Regeln hingehört.'])

/** An empty cell that takes the width left over, so that the numbers stand beside the folders */
const rest = () => el('td', { className: 'vg-rest', attrs: { 'aria-hidden': 'true' } })

/**
 * The table: folders [{ folder, now, after, new, newIn (accounts that do not have it yet) }], mailsVon(folder) makes what a row folds out to, when it is opened.
 * setze(folders) puts in other numbers for the same rows, as mails are unticked. A folder with leer is left out as long as nothing changes there.
 */
export function ordnerVergleich(folders, mailsVon) {
  const zellen = new Map()
  const reihen = new Map() // folder -> its two rows
  const zeilen = folders.flatMap((f, i) => {
    const id = `vg-${Math.random().toString(36).slice(2, 7)}-${i}`
    const inhalt = el('td', { colSpan: 4 })
    const darunter = el('tr', { id, className: 'vg-mails', hidden: true }, inhalt)
    const klapp = el('button', { type: 'button', className: 'vg-ordner', attrs: { 'aria-expanded': 'false', 'aria-controls': id } }, ordnerMarke(f.folder))
    klapp.addEventListener('click', () => {
      const auf = darunter.hidden
      if (auf && !inhalt.hasChildNodes()) inhalt.append(...[mailsVon(f.folder)].flat().filter(Boolean))
      darunter.hidden = !auf
      klapp.setAttribute('aria-expanded', String(auf))
    })
    const nachher = el('td', { className: 'zahl' })
    zellen.set(f.folder, nachher)
    const zeile = el('tr', {}, el('th', { scope: 'row' }, klapp, f.new || f.newIn ? el('span', { className: 'pille neutral' }, f.new ? 'neu' : `neu in ${f.newIn.map(kontoName).join(', ')}`) : ''),
      el('td', { className: 'zahl' }, f.new ? '–' : zahl(f.now)), nachher, rest())
    reihen.set(f.folder, { zeile, darunter, klapp })
    return [zeile, darunter]
  })
  const element = el('table', { className: 'vg-tabelle' },
    el('caption', { className: 'sr-only' }, 'Mails je Ordner, jetzt und nachher'),
    el('thead', {}, el('tr', {}, el('th', { scope: 'col' }, 'Ordner'), el('th', { scope: 'col', className: 'zahl' }, 'jetzt'), el('th', { scope: 'col', className: 'zahl' }, 'nachher'), rest())),
    el('tbody', {}, zeilen))
  const setze = (liste) => {
    let gezeigt = 0
    for (const f of liste) {
      const reihe = reihen.get(f.folder)
      if (!reihe) continue
      zellen.get(f.folder).replaceChildren(f.new && !f.after ? '–' : zahl(f.after))
      reihe.zeile.hidden = !!f.leer && f.after === (f.new ? 0 : f.now)
      reihe.darunter.hidden = reihe.zeile.hidden || reihe.klapp.getAttribute('aria-expanded') !== 'true'
      if (!reihe.zeile.hidden) gezeigt++
    }
    element.hidden = !gezeigt
  }
  setze(folders)
  return { setze, element }
}
