// „Alter und Speicherplatz“ on the page „Backup“: from which years the backed-up mails are, what space they take, and how much is older than each period one can
// choose on the sheet above (internal/backup/ages.go). What is only in the second copy is paler.
import { $, el, api, groesse, mails, zahl } from './gemeinsam.js'
import { rund, zeigeTipp } from './diagramm.js'
import { jahre } from './loeschfrist.js'

const JAHRE = 25 // bars at most; what is older shares the first one
const GRENZEN = [12, 24, 36, 60, 120] // the periods of the table
const WIEDER = 30_000 // ms until it is asked again although nothing seems to have changed
const PAUSE = 5000 // ms between two requests while mails move

let alter = null // GET /api/backup/ages
let gefragtFuer = ''
let gefragt = 0
let gezeigt = ''

/** What of the backup is older than so many months: { mails, bytes, here, hereBytes } */
export const aelter = months => alter?.older.find(o => o.months === months) ?? { mails: 0, bytes: 0, here: 0, hereBytes: 0 }

/** Asks again when the status of copy and check (dateien.js) says that something may have moved. true: there is something new */
export async function ladeAlter({ copy, check, running }) {
  const fuer = JSON.stringify([copy.cold, copy.keepMonths, check.mails, check.finishedAt, running?.step ?? ''])
  const her = Date.now() - gefragt
  if (her < PAUSE || (fuer === gefragtFuer && her < WIEDER)) return false
  gefragt = Date.now()
  gefragtFuer = fuer
  alter = await api('/api/backup/ages', { abfrage: true })
  const neu = JSON.stringify([alter, new Date().getFullYear()])
  if (neu === gezeigt) return false
  gezeigt = neu
  zeige()
  return true
}

/** One entry a year without gaps: { jahr, frueher, mails, bytes, here, hereBytes }, oldest first */
function reihe(years) {
  const bis = Math.max(new Date().getFullYear(), years.at(-1).year)
  const von = Math.max(years[0].year, bis - JAHRE + 1)
  const out = Array.from({ length: bis - von + 1 }, (_, i) => ({ jahr: von + i, frueher: i === 0 && years[0].year < von, mails: 0, bytes: 0, here: 0, hereBytes: 0 }))
  for (const y of years) {
    const r = out[Math.max(0, y.year - von)]
    for (const k of ['mails', 'bytes', 'here', 'hereBytes']) r[k] += y[k]
  }
  return out
}

function bild(years, kalt) {
  const r = reihe(years)
  const hoechste = Math.max(...r.map(j => j.bytes), 1)
  const einheit = 1024 ** Math.min(3, Math.floor(Math.log(hoechste) / Math.log(1024)))
  const stufe = rund(hoechste / einheit / 3) * einheit
  const max = Math.ceil(hoechste / stufe) * stufe
  const jede = Math.ceil(r.length / 9) // years written below: as many as have room
  const name = j => (j.frueher ? `${j.jahr} und früher` : String(j.jahr))
  const text = j => (j.mails ? `${name(j)}: ${mails(j.mails)}, ${groesse(j.bytes)}` : `${name(j)}: keine Mails`)
  const dort = j => (kalt && j.mails > j.here ? `, davon ${groesse(j.bytes - j.hereBytes)} nur in der zweiten Kopie` : '')
  const saeulen = r.map((j, i) => el('li', { className: 'dg-tag' },
    el('span', { className: 'dg-saeule', attrs: { style: `height:${j.mails ? `max(2px, ${(j.bytes / max) * 100}%)` : 0};--i:${i}` } },
      j.here ? el('span', { className: 'al-hier fuge', attrs: { style: `flex-grow:${j.hereBytes}` } }) : '',
      j.mails > j.here ? el('span', { className: 'al-kopie', attrs: { style: `flex-grow:${j.bytes - j.hereBytes}` } }) : ''),
    el('span', { className: 'sr-only' }, text(j) + dort(j)),
    (r.length - 1 - i) % jede === 0 ? el('span', { className: 'dg-datum', attrs: { 'aria-hidden': 'true' } }, String(j.jahr)) : ''))
  const linien = []
  for (let n = stufe; n <= max; n += stufe) linien.push(el('span', { className: 'dg-linie', attrs: { style: `bottom:${(n / max) * 100}%` } }, el('span', {}, groesse(n))))
  const liste = el('ol', { className: 'dg-tage' }, saeulen)
  const tipp = el('p', { className: 'dg-tipp', hidden: true, attrs: { 'aria-live': 'polite' } })
  const flaeche = el('div', { className: 'dg-flaeche al-flaeche', tabIndex: 0, attrs: { role: 'group', 'aria-label': 'Platz der gesicherten Mails je Jahr. Pfeiltasten gehen von Jahr zu Jahr.' } },
    el('div', { className: 'dg-linien', attrs: { 'aria-hidden': 'true' } }, linien), liste, tipp)
  zeigeTipp(flaeche, liste, tipp, (i) => { if (i >= 0) tipp.textContent = text(r[i]) + dort(r[i]) })
  return flaeche
}

function tabelle(kalt) {
  const zahlen = GRENZEN.map(n => [n, aelter(n)])
  const ende = zahlen.findIndex(([, a]) => !a.mails) // of the periods without any mail the first is enough
  const spalten = ['Älter als', 'Mails', kalt ? 'Platz gesamt' : 'Platz', ...(kalt ? ['auf diesem Rechner'] : [])]
  return el('table', { className: 'al-tabelle' },
    el('thead', {}, el('tr', {}, spalten.map((s, i) => el('th', { className: i ? 'zahl' : '', scope: 'col' }, s)))),
    el('tbody', {}, (ende < 0 ? zahlen : zahlen.slice(0, ende + 1)).map(([n, a]) => el('tr', {}, el('th', { scope: 'row' }, jahre(n)),
      el('td', { className: 'zahl' }, a.mails ? zahl(a.mails) : 'keine'),
      el('td', { className: 'zahl' }, a.mails ? groesse(a.bytes) : '–'),
      kalt ? el('td', { className: 'zahl' }, a.here ? groesse(a.hereBytes) : '–') : ''))))
}

function zeige() {
  const a = alter
  $('#bk-alter').hidden = !a.mails
  if (!a.mails) return
  const kalt = a.mails > a.here
  const [erstes, letztes] = [a.years[0].year, a.years.at(-1).year]
  $('#al-summe').textContent = erstes === letztes ? `${mails(a.mails)} aus ${erstes}. Platz: ${groesse(a.bytes)}.` : `${mails(a.mails)} von ${erstes} bis ${letztes}. Platz: ${groesse(a.bytes)}.`
  const fokus = $('#al-bild').contains(document.activeElement)
  $('#al-bild').replaceChildren(bild(a.years, kalt),
    kalt ? el('ul', { className: 'al-legende' }, el('li', {}, el('span', { className: 'al-hier' }), `auf diesem Rechner, ${groesse(a.hereBytes)}`),
      el('li', {}, el('span', { className: 'al-kopie' }), `nur in der zweiten Kopie, ${groesse(a.bytes - a.hereBytes)}`)) : '')
  if (fokus) $('#al-bild .dg-flaeche').focus()
  $('#al-grenzen').replaceChildren(tabelle(kalt))
}
