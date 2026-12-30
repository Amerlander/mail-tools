// „Wie lange Mails bleiben“ on the page „Backup“: every period on one sheet. For each mailbox how long its mails stay on the server (loeschfrist.js asks before
// anything goes from there), and one setting each for all mailboxes on this computer (internal/backup/cold.go) and in the second copy.
import { $, el, api, aktion, beiStand, bestaetige, groesse, melde, stand, mails, zahl } from './gemeinsam.js'
import { sichtbar } from './navigation.js'
import { ladeKonten } from './konten.js'
import { FRISTEN, frageFrist, jahre, zaehleAlte } from './loeschfrist.js'

const HIER = 'archiv/backup'
const RECHNER = [60, 24, 12, 6, 3, 1] // months offered for this computer

/** „2 Jahre“, „3 Monate“, „immer“ */
export const dauer = n => (!n ? 'immer' : n % 12 === 0 ? jahre(n) : n === 1 ? '1 Monat' : `${zahl(n)} Monate`)

let kopie = null // GET /api/backup/files: its copy
let neu = null // takes the answer of a change (dateien.js)
let gezeigt = ''
let dran = null // { id, wert, text }: the setting being changed, what was chosen there and what stands below it meanwhile

export function zeigeFristen(copy, danach) {
  kopie = copy
  neu = danach
  zeige()
}
beiStand((teil) => { if (teil === 'konten') zeige() })

function auswahl(id, monate, wert, setze) {
  const alle = [0, ...monate]
  if (!alle.includes(wert)) alle.push(wert) // set through the API
  alle.sort((a, b) => (a && b ? b - a : a - b)) // „immer“ first, then ever shorter
  const s = el('select', { id, autocomplete: 'off', disabled: !!dran }, alle.map(m => el('option', { value: String(m) }, dauer(m))))
  s.value = String(dran?.id === id ? dran.wert : wert)
  s.addEventListener('change', aktion(() => aendere(id, Number(s.value), n => setze(n, wert))))
  return s
}

const zeile = (id, name, was, hinweis = '') => {
  const text = (dran?.id === id && dran.text) || hinweis
  if (was instanceof Node && text) was.setAttribute('aria-describedby', `${id}-text`)
  return el('div', { className: 'fr-zeile' },
    was instanceof Node ? el('label', { htmlFor: id }, name) : el('span', {}, name),
    was instanceof Node ? was : el('span', { className: 'fr-fest' }, was),
    text ? el('p', { id: `${id}-text`, className: 'hinweis', attrs: { role: 'status' } }, text) : '')
}

function zeige() {
  if (!kopie || !stand.konten) return
  const konten = stand.konten.accounts
  $('#bk-fristen').hidden = !konten.length
  const key = JSON.stringify([konten.map(k => [k.name, k.display, k.backup]), kopie.dir, kopie.keepMonths, dran])
  if (key === gezeigt) return
  gezeigt = key
  const fokus = $('#bk-fristen').contains(document.activeElement) && document.activeElement.id
  $('#fr-server').replaceChildren(
    ...konten.map((k, i) => zeile(`fr-server-${i}`, k.display, k.backup.mayClear ? auswahl(`fr-server-${i}`, FRISTEN, k.backup.serverMonths, (n, galt) => setzeServer(k, n, galt)) : 'immer (Gmail)')),
    konten.some(k => !k.backup.mayClear) ? el('p', { className: 'hinweis' }, 'Bei Gmail löscht Mail-Tools nichts: Jede Mail liegt dort zugleich in „Alle Nachrichten“.') : '')
  $('#fr-backup').replaceChildren(
    zeile('fr-rechner', 'Auf diesem Rechner', kopie.dir ? auswahl('fr-rechner', RECHNER, kopie.keepMonths, setzeRechner) : 'immer',
      !kopie.dir ? 'Kürzer geht es hier, sobald es eine zweite Kopie gibt.'
        : kopie.keepMonths ? 'Ältere Mails liegen nur in der zweiten Kopie. Die Suche findet sie weiterhin, öffnen lassen sie sich, solange die Kopie erreichbar ist.' : ''),
    zeile('fr-kopie', 'In der zweiten Kopie', kopie.dir ? 'immer' : 'keine'))
  if (fokus) document.getElementById(fokus)?.focus()
}

/** One change at a time. What was chosen but not taken over goes back. */
async function aendere(id, wert, tun) {
  dran = { id, wert, text: '' }
  try { await tun(wert) } finally {
    dran = null
    gezeigt = ''
    zeige()
    if (sichtbar(HIER) && !document.querySelector('dialog[open]')) document.getElementById(id)?.focus()
  }
}
const sage = (text) => { dran.text = text; zeige() }

// --- On the server
async function setzeServer(k, months, galt) {
  const body = { serverMonths: months }
  if (months && (!galt || months < galt)) { // a longer one deletes less
    sage('Zähle alte Mails …')
    const alte = await zaehleAlte(k, months)
    if (!sichtbar(HIER) || !await frageFrist(k, months, alte)) return // whoever has left the page is not asked there
    body.confirmDelete = true
  }
  sage('Speichere …')
  const { account: nachher } = await api(`/api/konten/${encodeURIComponent(k.name)}`, { method: 'PATCH', body })
  await ladeKonten()
  const abgleich = k.method !== 'sort-backup' && k.backup.match === 'never' && nachher.backup.match !== 'never' // the old mails go with the full match
  melde(`${k.display}: ${!months ? 'Auf dem Server bleiben ab jetzt alle Mails.'
    : k.paused ? `Auf dem Server bleiben Mails nur noch ${jahre(months)}, sobald du das Postfach fortsetzt.`
      : body.confirmDelete ? `Was älter als ${jahre(months)} ist, löscht der nächste Lauf vom Server.` : `Auf dem Server bleiben Mails jetzt ${jahre(months)}.`}${
    abgleich ? ' Dafür gleicht Mail-Tools dieses Postfach jetzt jede Woche ganz ab.' : ''}`)
}

// --- On this computer
async function frageRechner(n) {
  const p = await api(`/api/backup/copy/keep?months=${n}`)
  if (!p.leave) return true
  return sichtbar(HIER) && bestaetige({
    titel: `Mails nur ${dauer(n)} auf diesem Rechner behalten?`,
    zeilen: [
      el('p', {}, el('strong', {}, `${mails(p.leave)} (${groesse(p.leaveBytes)})`), ` ${p.leave === 1 ? 'verlässt' : 'verlassen'} diesen Rechner, ${zahl(p.hot)} ${p.hot === 1 ? 'bleibt' : 'bleiben'} hier. Weitere folgen von selbst, sobald sie so alt sind.`),
      'Jede Mail wird erst entfernt, wenn sie in der zweiten Kopie unversehrt ist. Ist die Kopie nicht erreichbar, bleibt alles hier, egal wie lange.',
      'Die älteren Mails gibt es danach nur noch einmal, auf dem Laufwerk der Kopie. Mit einem längeren Zeitraum kommen sie zurück.',
    ],
    ok: 'Zeitraum übernehmen',
  })
}

async function setzeRechner(n) {
  if (n && !await frageRechner(n)) return
  sage('Speichere …')
  neu(await api('/api/backup/copy', { method: 'PUT', body: { keepMonths: n } }))
}
