// One tree of folders for several accounts, to tick what something is to look at (neusortieren.js). Folders of the same name are one row
// that says in how many accounts there is one (internal/server/ordnerbaum.go). A tick on a folder takes those below it along.
import { el, zahl, kontoName } from './gemeinsam.js'
import { ordnerSymbol } from './bausteine.js'

const RANG = { posteingang: 0, spam: 8, papierkorb: 9 }

/**
 * beiWahl() runs whenever the owner ticks or unticks. setze(folders, konten): the folders [{ key, label, purpose, accounts: [{ account }] }], of which
 * those of these accounts show. waehle(keys) sets the ticks, gewaehlt() says what is ticked and shown.
 */
export function ordnerBaum({ name, beiWahl }) {
  const element = el('ul', { className: 'ob-baum', attrs: { 'aria-label': name } })
  const an = new Set() // keys
  const auf = new Map() // key -> open or not, as the owner left it
  let wurzel = { kinder: new Map() }
  let mehrere = false
  let zeilen = [] // [{ knoten, haken }] of the rows shown

  const eigene = k => [...(k.ordner ? [k.key] : []), ...[...k.kinder.values()].flatMap(eigene)]
  const gewaehlt = () => eigene(wurzel).filter(k => an.has(k))

  function setze(folders, konten) {
    const da = new Set(konten)
    wurzel = { kinder: new Map() }
    mehrere = da.size > 1
    for (const f of folders) {
      const accounts = f.accounts.filter(a => da.has(a.account))
      if (!accounts.length) continue
      const namen = f.label.split('/')
      let knoten = wurzel
      f.key.split('/').forEach((teil, i, teile) => {
        if (!knoten.kinder.has(teil)) knoten.kinder.set(teil, { key: teile.slice(0, i + 1).join('/'), name: namen[i] ?? teil, kinder: new Map() })
        knoten = knoten.kinder.get(teil)
      })
      knoten.ordner = f
      knoten.konten = accounts.map(a => a.account)
    }
    zeichne()
  }

  function zustaende() {
    for (const { knoten, haken } of zeilen) {
      const alle = eigene(knoten)
      const n = alle.filter(k => an.has(k)).length
      haken.checked = n > 0 && n === alle.length
      haken.indeterminate = n > 0 && n < alle.length
    }
  }

  /** Open as the owner left it, else where only a part is ticked, because nobody could see which */
  const istAuf = (k) => {
    if (auf.has(k.key)) return auf.get(k.key)
    const alle = eigene(k)
    const n = alle.filter(x => an.has(x)).length
    return n > 0 && n < alle.length
  }

  function zeile(k) {
    const haken = el('input', { type: 'checkbox', autocomplete: 'off', attrs: { 'data-ordner': k.key } })
    haken.addEventListener('change', () => {
      for (const key of eigene(k)) if (haken.checked) an.add(key); else an.delete(key)
      zustaende()
      beiWahl()
    })
    zeilen.push({ knoten: k, haken })
    const wieViele = mehrere && k.konten ? el('span', { className: 'hinweis', title: k.konten.map(kontoName).join(', ') }, `${zahl(k.konten.length)} ${k.konten.length === 1 ? 'Postfach' : 'Postfächer'}`) : ''
    const li = el('li', {})
    const darunter = k.kinder.size ? liste(k) : null
    let klapp = el('span', { className: 'ob-klapp', attrs: { 'aria-hidden': 'true' } })
    if (darunter) {
      klapp = el('button', { type: 'button', className: 'ob-klapp', attrs: { 'aria-label': `Ordner in „${k.name}“`, 'aria-expanded': String(istAuf(k)) } })
      darunter.hidden = !istAuf(k)
      klapp.addEventListener('click', () => {
        auf.set(k.key, darunter.hidden)
        darunter.hidden = !darunter.hidden
        klapp.setAttribute('aria-expanded', String(!darunter.hidden))
      })
    }
    li.append(el('div', { className: 'ob-zeile' }, klapp, el('label', { className: 'haken' }, haken, ordnerSymbol(k.key), el('span', { className: 'ob-name' }, k.name), wieViele)), ...(darunter ? [darunter] : []))
    return li
  }

  const liste = k => el('ul', { className: 'ob-baum' }, kinder(k).map(zeile))
  const rang = k => RANG[k.ordner?.purpose] ?? 5
  const kinder = k => [...k.kinder.values()].sort((a, b) => rang(a) - rang(b) || a.name.localeCompare(b.name, 'de', { numeric: true }))

  function zeichne() {
    const dran = element.contains(document.activeElement) ? document.activeElement.dataset.ordner : null
    zeilen = []
    element.replaceChildren(...kinder(wurzel).map(zeile))
    zustaende()
    if (dran) zeilen.find(z => z.knoten.key === dran)?.haken.focus()
  }

  return {
    element, setze, gewaehlt,
    waehle(keys) {
      an.clear()
      for (const k of keys) an.add(k)
      auf.clear() // the new choice shows itself
      zeichne()
    },
  }
}
