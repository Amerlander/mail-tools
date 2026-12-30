// „Wie lange Mails bleiben“ on the page „Backup“: every period on one sheet. For each mailbox how long its mails stay on the server (loeschfrist.js asks before
// anything goes from there), and one setting each for all mailboxes on this computer (internal/backup/cold.go) and in the second copy (expire.go beside it).
import { $, el, api, aktion, beiStand, bestaetige, groesse, kontoName, melde, stand, mails, wann, zahl } from './gemeinsam.js'
import { geloescht } from './abgelaufen.js'
import { sichtbar } from './navigation.js'
import { ladeKonten } from './konten.js'
import { FRISTEN, frageFrist, jahre, zaehleAlte } from './loeschfrist.js'

const HIER = 'archiv/backup'
const RECHNER = [120, 60, 36, 24, 12, 6, 3, 1] // months offered for this computer
const ZULETZT = [120, 60, 36, 24, 12] // for the last place (LastChoices in internal/backup/expire.go)

/** „2 Jahre“, „3 Monate“, „immer“ */
export const dauer = n => (!n ? 'immer' : n % 12 === 0 ? jahre(n) : n === 1 ? '1 Monat' : `${zahl(n)} Monate`)

let kopie = null // GET /api/backup/files: its copy
let ablauf = null // its expiry (internal/backup/expire.go)
let neu = null // takes the answer of a change (dateien.js)
let gezeigt = ''
let dran = null // { id, wert, text }: the setting being changed, what was chosen there and what stands below it meanwhile

export function zeigeFristen(copy, expiry, danach) {
  kopie = copy
  ablauf = expiry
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
  const key = JSON.stringify([konten.map(k => [k.name, k.display, k.backup]), kopie.dir, kopie.keepMonths, kopie.lastMonths, kopie.stopped, !!kopie.missing, !!kopie.cold, ablauf, dran])
  if (key === gezeigt) return
  gezeigt = key
  const fokus = $('#bk-fristen').contains(document.activeElement) && document.activeElement.id
  $('#fr-server').replaceChildren(
    ...konten.map((k, i) => zeile(`fr-server-${i}`, k.display, k.backup.mayClear ? auswahl(`fr-server-${i}`, FRISTEN, k.backup.serverMonths, (n, galt) => setzeServer(k, n, galt)) : 'immer (Gmail)')),
    konten.some(k => !k.backup.mayClear) ? el('p', { className: 'hinweis' }, 'Bei Gmail löscht Mail-Tools nichts: Jede Mail liegt dort zugleich in „Alle Nachrichten“.') : '')
  const letzter = id => auswahl(id, ZULETZT.filter(n => n >= kopie.keepMonths), kopie.lastMonths, setzeZuletzt) // at least as long as on this computer
  $('#fr-backup').replaceChildren(...(kopie.dir
    ? [zeile('fr-rechner', 'Auf diesem Rechner', auswahl('fr-rechner', RECHNER, kopie.keepMonths, setzeRechner),
        !kopie.keepMonths ? '' : kopie.stopped ? 'Die zweite Kopie ist angehalten. Solange wird hier nichts entfernt.'
          : kopie.missing && !kopie.cold ? 'Ältere Mails bleiben hier, bis die zweite Kopie fertig ist. Erst danach werden sie entfernt.'
            : 'Ältere Mails liegen nur in der zweiten Kopie. Die Suche findet sie weiterhin, öffnen lassen sie sich, solange die Kopie erreichbar ist.'),
      zeile('fr-kopie', 'In der zweiten Kopie', kopie.keepMonths ? letzter('fr-kopie') : 'immer', kopie.keepMonths ? '' : 'Kürzer geht es dort, sobald auf diesem Rechner ein Zeitraum gilt.')]
    : [zeile('fr-rechner', 'Auf diesem Rechner', letzter('fr-rechner')), zeile('fr-kopie', 'In der zweiten Kopie', 'keine')]))
  $('#fr-stand').replaceChildren(...ablaufText().map(t => el('p', { className: 'hinweis' }, t)))
  if (fokus) document.getElementById(fokus)?.focus()
}

/** Where the last period stands: what is asked or deleted now, and of which mailboxes everything stays because nobody knows what is on the server */
function ablaufText() {
  const { question: q, deleting: d, last, unknown } = ablauf
  const wer = why => unknown.filter(u => u.why === why).map(u => kontoName(u.account))
  const und = namen => new Intl.ListFormat('de').format(namen)
  const [liest, pausiert, entfernt] = ['pass', 'paused', 'removed'].map(wer)
  return [
    d ? (d.error ? `${mails(d.n)} endgültig löschen: geht von selbst weiter. ${d.error}` : `${mails(d.n)} ${d.n === 1 ? 'wird' : 'werden'} endgültig gelöscht …`)
      : q ? [q.n === 1 ? 'Eine Mail ist jetzt so alt. ' : `${mails(q.n)} sind jetzt so alt. `, el('a', { href: '#uebersicht' }, 'Auf der Übersicht entscheiden')]
        : last && `Zuletzt ${wann(last.at)}: ${geloescht(last)}`,
    liest.length && `Von ${und(liest)} bleibt alles, bis Mail-Tools ${liest.length === 1 ? 'das Postfach' : 'die Postfächer'} einmal ganz gelesen hat.`,
    pausiert.length && `Von ${und(pausiert)} bleibt alles, solange ${pausiert.length === 1 ? 'das Postfach pausiert ist' : 'die Postfächer pausiert sind'}.`,
    entfernt.length && `Von ${und(entfernt)} bleibt alles, weil ${entfernt.length === 1 ? 'das Postfach' : 'die Postfächer'} nicht mehr eingetragen ${entfernt.length === 1 ? 'ist' : 'sind'}.`,
  ].filter(Boolean)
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
      ...(kopie.stopped ? [el('p', {}, el('strong', {}, 'Die zweite Kopie ist angehalten.'), ' Entfernt wird erst etwas, wenn du sie fortsetzt und sie fertig ist.')]
        : kopie.missing ? [el('p', {}, el('strong', {}, 'Die zweite Kopie ist noch nicht fertig.'), ` ${mails(kopie.missing)} ${kopie.missing === 1 ? 'fehlt' : 'fehlen'} dort. Bis alle da sind, bleibt hier alles.`)] : []),
      'Jede Mail wird erst entfernt, wenn sie in der zweiten Kopie unversehrt ist. Ist die Kopie nicht erreichbar, bleibt alles hier, egal wie lange.',
      'Die älteren Mails gibt es danach nur noch einmal, auf dem Laufwerk der Kopie. Mit einem längeren Zeitraum kommen sie zurück.',
    ],
    ok: 'Zeitraum übernehmen',
  })
}

async function setzeRechner(n) {
  if (n && !await frageRechner(n)) return
  sage('Speichere …')
  const vorher = kopie.lastMonths
  const st = await api('/api/backup/copy', { method: 'PUT', body: { keepMonths: n } })
  neu(st)
  const jetzt = st.copy.lastMonths
  if (jetzt !== vorher) melde(jetzt ? `In der zweiten Kopie bleiben Mails jetzt auch ${jahre(jetzt)}, mindestens so lange wie auf diesem Rechner.` : 'Mails bleiben jetzt auch in der zweiten Kopie für immer.')
}

// --- At the last place: in the second copy, without one on this computer. What is older is deleted for good, but only after the overview asked (abgelaufen.js)
async function setzeZuletzt(n, galt) {
  const kuerzer = n && (!galt || n < galt)
  if (kuerzer && !await bestaetige({
    titel: kopie.dir ? `Mails nur ${jahre(n)} in der zweiten Kopie behalten?` : `Mails nur ${jahre(n)} auf diesem Rechner behalten?`,
    zeilen: [
      el('p', {}, el('strong', {}, 'Jetzt wird nichts gelöscht.'), ' Vor jedem Löschen fragen wir dich auf der Übersicht, höchstens einmal im Monat. Ohne deine Bestätigung bleibt alles.'),
      `Gefragt wird nach Mails, die älter als ${jahre(n)} und nicht mehr auf dem Server sind. Bestätigst du, gibt es sie danach nirgends mehr.`,
    ],
    ok: 'Zeitraum übernehmen',
  })) return
  sage('Speichere …')
  neu(await api('/api/backup/copy', { method: 'PUT', body: { lastMonths: n } }))
}
