// The mails that are too old for the last place of the backup (internal/backup/expire.go), asked about on the overview: one question for all mailboxes. „Mails
// ansehen“ shows the list, where whole mailboxes can be left out; „Endgültig löschen …“ warns, and only its red button deletes. The answer turns into what
// becomes of it, in the same place.
import { $, el, api, aktion, bestaetige, beschaeftigt, fokusRetten, groesse, knopf, kontoName, mails, melde, zahl } from './gemeinsam.js'
import { ordnerWort } from './bausteine.js'
import { mailListen, nachOrdner } from './mailliste.js'
import { jahre } from './loeschfrist.js'
import { sichtbar } from './navigation.js'
import { symbol } from './symbole.js'

const WENIGE = 6 // mailboxes named in the question
const BALD = 2000 // ms until the next look while mails are being deleted

let st = null // expiry of GET /api/uebersicht
let neu = null // loads the overview anew
let gezeigt = ''
const bleiben = { id: '', konten: new Set() } // the mailboxes left out, of this question
let beantwortet = '' // the question answered here: what became of it is said until the page is left
let warten = null

export function zeigeAbgelaufen(expiry, lade) {
  st = expiry
  neu = lade
  if (st?.question && st.question.id !== bleiben.id) { bleiben.id = st.question.id; bleiben.konten.clear() }
  zeige()
  clearTimeout(warten)
  if (st?.deleting) warten = setTimeout(() => { if (sichtbar('uebersicht') && !document.hidden) neu({ abfrage: true }).catch(() => {}) }, BALD)
}

/** The page was left: what became of the answer has been read */
export function vergissAbgelaufen() {
  beantwortet = ''
  gezeigt = ''
}

function zeige() {
  const box = $('#ue-abgelaufen')
  const ende = st?.last?.id === beantwortet && beantwortet ? st.last : null
  const key = JSON.stringify([st?.question, st?.deleting, ende, [...bleiben.konten]])
  if (key === gezeigt) return
  gezeigt = key
  const fokus = box.contains(document.activeElement)
  const teil = st?.deleting ? laeuft(st.deleting) : st?.question ? frage(st.question) : ende ? fertig(ende) : null
  box.hidden = !teil
  box.replaceChildren(...(teil ? [teil] : []))
  if (fokus) fokusRetten(teil?.querySelector('button') ?? teil ?? $('#ue-titel'))
}

// --- The question
/** What of the question is to go: without the mailboxes left out */
function gewaehlt(q) {
  const accounts = q.accounts.filter(a => !bleiben.konten.has(a.account))
  return { accounts, n: accounts.reduce((s, a) => s + a.n, 0), bytes: accounts.reduce((s, a) => s + a.bytes, 0) }
}

const und = namen => new Intl.ListFormat('de').format(namen)
const monat = d => new Date(d).toLocaleDateString('de-DE', { month: 'long', year: 'numeric' })
const zeitraum = q => (monat(q.from) === monat(q.to) ? `aus dem ${monat(q.from)}` : `von ${monat(q.from)} bis ${monat(q.to)}`)

function frage(q) {
  const w = gewaehlt(q)
  const reihe = [...q.accounts].sort((a, b) => b.n - a.n)
  const rest = reihe.slice(WENIGE)
  const weg = knopf('Endgültig löschen …', aktion(() => warne(q)), 'leise gefahr-text')
  weg.disabled = !w.n
  return el('div', { className: 'ergebnis teil', tabIndex: -1, attrs: { 'aria-labelledby': 'abl-frage' } },
    el('p', { id: 'abl-frage' }, el('strong', {}, q.n === 1 ? `Eine Mail im Backup ist älter als ${jahre(q.months)}` : `${mails(q.n)} im Backup sind älter als ${jahre(q.months)}`)),
    el('p', {}, q.n === 1 ? `Sie ist ${zeitraum(q)} und belegt ${groesse(q.bytes)}.` : `Sie sind ${zeitraum(q)} und belegen ${groesse(q.bytes)}.`),
    el('ul', {}, reihe.slice(0, WENIGE).map(a => el('li', {}, `${kontoName(a.account)}: ${zahl(a.n)}`, bleiben.konten.has(a.account) ? ' (hier bleibt alles)' : '')),
      rest.length ? el('li', {}, `${rest.length === 1 ? 'Ein weiteres Postfach' : `${zahl(rest.length)} weitere Postfächer`}: ${zahl(rest.reduce((s, a) => s + a.n, 0))}`) : ''),
    el('p', {}, q.n === 1 ? 'Ohne deine Bestätigung bleibt sie dort.' : 'Ohne deine Bestätigung bleiben sie dort.'),
    el('div', { className: 'aktion-liste' },
      knopf('Mails ansehen', aktion(() => oeffneListe(q)), ''), weg,
      knopf('Später', aktion(() => spaeter(q)))))
}

async function spaeter(q) {
  await api('/api/backup/expired', { method: 'POST', body: { id: q.id, answer: 'later' } })
  await neu()
  fokusRetten($('#ue-titel'))
  melde('Alle Mails bleiben. In einem Monat fragen wir wieder.')
}

/** The warning. Exactly what is on the list goes, without the mailboxes left out. */
async function warne(q) {
  const w = gewaehlt(q)
  const eine = w.n === 1
  const ja = await bestaetige({
    titel: `${mails(w.n)} endgültig löschen?`,
    zeilen: [
      el('div', { className: 'ergebnis fehler' }, el('p', {}, el('strong', {}, eine ? 'Danach gibt es diese Mail nirgends mehr.' : 'Danach gibt es diese Mails nirgends mehr.'),
        ' Auch Mail-Tools kann sie nicht zurückholen.')),
      ...(bleiben.konten.size ? [`Nur aus ${und(w.accounts.map(a => kontoName(a.account)))}.`] : []),
      eine ? 'Es kann eine Rechnung oder ein Beleg sein. Manche musst du viele Jahre aufheben.' : 'Es können Rechnungen und Belege dabei sein. Manche musst du viele Jahre aufheben.',
    ],
    haken: eine ? 'Ich brauche diese Mail nicht mehr.' : 'Ich brauche diese Mails nicht mehr.',
    ok: `${mails(w.n)} löschen`,
    nein: 'Behalten',
    art: 'gefahr',
  })
  if (!ja) return
  await api('/api/backup/expired', { method: 'POST', body: { id: q.id, answer: 'delete', accounts: w.accounts.map(a => a.account), confirm: true } })
  beantwortet = q.id
  await neu()
  fokusRetten($('#ue-abgelaufen').firstElementChild ?? $('#ue-titel'))
}

// --- What becomes of the answer
const zeile = (art, bild, text, ...mehr) => el('div', { className: `ergebnis ab-antwort ${art}`, tabIndex: -1 }, symbol(bild), el('p', {}, text), ...mehr)

function laeuft(r) {
  if (r.error) return zeile('wartet', 'zeitplan', `${mails(r.n)} endgültig löschen: geht von selbst weiter. ${r.error}`)
  const text = `${mails(r.n)} ${r.n === 1 ? 'wird' : 'werden'} endgültig gelöscht …`
  return zeile('laeuft', 'sicherung', text, el('progress', { max: 1, attrs: { 'aria-label': text } }))
}

/** „3 Mails endgültig gelöscht (2 MB).“ and what stayed; also on the page „Backup“ (fristen.js) */
export function geloescht(e) {
  return [e.n ? `${mails(e.n)} endgültig gelöscht (${groesse(e.bytes)}).` : 'Es wurde keine Mail gelöscht.',
    e.server && `${mails(e.server)} ${e.server === 1 ? 'bleibt, sie liegt' : 'bleiben, sie liegen'} wieder auf dem Server.`,
    e.kept && `${mails(e.kept)} ${e.kept === 1 ? 'bleibt' : 'bleiben'}, weil gerade eine Datei offen war oder etwas anderes im Ordner liegt.`,
    e.left && `${mails(e.left)} ${e.left === 1 ? 'ließ' : 'ließen'} sich in der zweiten Kopie nicht löschen und ${e.left === 1 ? 'liegt' : 'liegen'} noch dort.`,
    e.error].filter(Boolean).join(' ')
}

const fertig = e => zeile(e.error || e.left || !e.n ? 'teil' : 'ok', e.error || e.left || !e.n ? 'achtung' : 'gut', geloescht(e))

// --- „Mails ansehen“: the mailboxes with their mails, by folder
function oeffneListe(q) {
  const dlg = $('#abgelaufen-dialog')
  const weg = knopf('', aktion(() => { dlg.close(); return warne(q) }), 'gefahr-text')
  const summe = () => {
    const w = gewaehlt(q)
    weg.disabled = !w.n
    weg.textContent = w.n ? `${mails(w.n)} endgültig löschen …` : 'Keine Mail ausgewählt'
  }
  const postfach = (a) => {
    const haken = el('input', { type: 'checkbox', checked: !bleiben.konten.has(a.account) })
    haken.addEventListener('change', () => {
      if (haken.checked) bleiben.konten.delete(a.account)
      else bleiben.konten.add(a.account)
      summe()
    })
    const liste = el('div', { hidden: true })
    const zeigen = knopf('Mails zeigen', aktion(async () => {
      if (!liste.firstChild) await beschaeftigt(zeigen, 'Lade …', async () => liste.append(...await ladeListe(q, a.account)))
      liste.hidden = !liste.hidden
      zeigen.textContent = liste.hidden ? 'Mails zeigen' : 'Mails ausblenden'
      zeigen.setAttribute('aria-expanded', String(!liste.hidden))
    }))
    zeigen.setAttribute('aria-expanded', 'false')
    zeigen.setAttribute('aria-label', `Mails von ${kontoName(a.account)}`)
    return { zeigen, element: el('div', { className: 'abl-postfach' },
      el('div', { className: 'abl-kopf' }, el('label', { className: 'haken' }, haken, el('strong', {}, kontoName(a.account))), el('span', { className: 'hinweis' }, `${mails(a.n)}, ${groesse(a.bytes)}`), zeigen), liste) }
  }
  const teile = q.accounts.map(postfach)
  $('#abl-titel').textContent = q.n === 1 ? `Eine Mail ist älter als ${jahre(q.months)}` : `${mails(q.n)} sind älter als ${jahre(q.months)}`
  $('#abl-hinweis').textContent = q.accounts.length > 1 ? 'Nimm den Haken bei einem Postfach weg, wenn dort alles bleiben soll.' : ''
  $('#abl-liste').replaceChildren(...teile.map(t => t.element))
  $('#abl-knoepfe').replaceChildren(knopf('Schließen', () => dlg.close(), ''), weg)
  summe()
  dlg.showModal()
  $('#abl-titel').focus()
  $('#abl-liste').scrollTop = 0
  if (teile.length === 1) teile[0].zeigen.click()
  dlg.addEventListener('close', zeige, { once: true })
}

async function ladeListe(q, account) {
  const { mails: liste } = await api(`/api/backup/expired?${new URLSearchParams({ id: q.id, account })}`)
  const listen = mailListen()
  const zeilen = liste.map(m => ({ ...m, folder: m.path.slice(0, Math.max(0, m.path.lastIndexOf('/'))) }))
  return [listen.filter(zeilen.length), ...nachOrdner(zeilen).map(([ordner, dort]) => listen.gruppe({ titel: ordnerWort(ordner), ordner, konto: account, mails: dort, feld: m => groesse(m.size) }))]
}
