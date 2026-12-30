// „Zum Durchgehen“ on the overview: mails to notice that ask for nothing. They stay in the inbox (or the default folder of their account) because their rule only suggests or waits until they
// are read (internal/server/vorschlaege.go). One click marks them as read and moves them, one by one or a group at once.
import { $, el, api, aktion, fokusRetten, knopf, kontoName, mails as mailsText, melde, speicher, tresorHinweis, uhrzeit, wann, zahl } from './gemeinsam.js'
import { absender, avatar, imEingang, mehrMenue, ordnerMarke, standardOrdner } from './bausteine.js'
import { beimZeigen, sichtbar } from './navigation.js'
import { oeffneDurchgehen } from './unbestaetigt.js'

const box = $('#ue-vorschlaege')
const GRUPPIERT = 'vorschlaege-gruppen'
const NACH = { tag: 'Tag', ordner: 'Ordner', beides: 'Beides' }
const JE_GRUPPE = 5 // rows of a group, and groups; a click shows more
const GRUPPEN = 4

let vorschlaege = [] // GET /api/uebersicht, suggested; the newest first
let neuLaden = null // asks the server again (uebersicht.js)
let nach = NACH[speicher.get(GRUPPIERT)] ? speicher.get(GRUPPIERT) : 'tag'
let gruppenGrenze = GRUPPEN
const aufgeklappt = new Set() // groups that show all of their mails

const wessen = liste => [...new Set(liste.map(m => m.account))] // accounts
const schluessel = m => `${m.account}\n${m.messageId}`
const unterwegs = new Set() // pressed already, so they are gone from the list while the server still moves them
const offene = () => vorschlaege.filter(m => !unterwegs.has(schluessel(m)))

export function zeigeVorschlaege(liste, laden) {
  vorschlaege = liste
  neuLaden = laden
  zeichne()
}

// --- What the last clicks did, above the list
let ergebnis = null // { text, runs, mails, fehler }: runs to undo it, mails that were left in the inbox

function meldung() {
  if (schlange.length || arbeitet) return el('p', { className: 'vo-stand hinweis', attrs: { role: 'status' } }, `Sortiere ${mailsText(unterwegs.size)} weg … `, el('span', { id: 'vo-tresor' }))
  if (!ergebnis) return el('p', { className: 'vo-stand', attrs: { role: 'status' }, hidden: true })
  const { text, runs = [], lassen = [], fehler } = ergebnis
  return el('div', { className: `vo-stand ergebnis ${fehler ? 'fehler' : 'ok'}`, attrs: { role: fehler ? 'alert' : 'status' } }, el('span', {}, text),
    runs.length ? knopf('Rückgängig', aktion(() => zurueck(runs))) : lassen.length ? knopf('Rückgängig', aktion(() => lasse(lassen, false))) : '')
}

beimZeigen('uebersicht', () => { // coming back, what was done before is old news
  if (arbeitet) return
  ergebnis = null
  zeichne()
})

// --- The list
const TAG = 86_400_000
const AELTER = 'Älter' // than a week: a group for each of these days would be a long list of single mails
function tagWort(at) {
  if (!at) return AELTER
  const d = new Date(at)
  const tage = Math.round((new Date().setHours(0, 0, 0, 0) - new Date(d).setHours(0, 0, 0, 0)) / TAG)
  return tage <= 0 ? 'Heute' : tage === 1 ? 'Gestern' : tage > 7 ? AELTER : d.toLocaleDateString('de-DE', { weekday: 'long', day: 'numeric', month: 'long' })
}

/** [{ id, tag, ordner, konto, mails }]: days the newest first, folders by name, below each day too if both count */
function gruppen(liste) {
  const alle = new Map()
  for (const m of liste) {
    const tag = nach === 'ordner' ? '' : tagWort(m.at)
    const ordner = nach === 'tag' ? '' : m.folder
    const id = `${tag}\n${ordner}`
    if (!alle.has(id)) alle.set(id, { id, tag, ordner, konto: m.account, mails: [] })
    alle.get(id).mails.push(m)
  }
  const out = [...alle.values()]
  const tage = [...new Set(out.map(g => g.tag))]
  return out.sort((a, b) => tage.indexOf(a.tag) - tage.indexOf(b.tag) || a.ordner.localeCompare(b.ordner, 'de'))
}

function zeichne() {
  const liste = offene()
  box.hidden = !liste.length && !ergebnis && !unterwegs.size
  if (box.hidden) return box.replaceChildren()
  const alle = gruppen(liste)
  const mehrere = new Set(liste.map(m => m.account)).size > 1
  const n = alle.length > gruppenGrenze + 1 ? gruppenGrenze : alle.length
  const rest = alle.slice(n).reduce((s, g) => s + g.mails.length, 0)
  box.replaceChildren(
    el('div', { className: 'abschnitt-kopf' }, el('h3', { id: 'vo-titel' }, 'Zum Durchgehen', liste.length ? el('span', { className: 'zahl hinweis' }, zahl(liste.length)) : ''),
      liste.length > 1 ? umschalter() : ''),
    el('p', { className: 'hinweis' }, liste.length ? `Sie bleiben ${imEingang(wessen(liste))}, bis du sie wegsortierst. Dabei werden sie auch als gelesen markiert.` : 'Alles durchgesehen.'),
    meldung(),
    ...alle.slice(0, n).map(g => gruppe(g, mehrere)),
    rest ? el('div', { className: 'ue-mehr' }, knopf(`${mailsText(rest)} in weiteren Gruppen anzeigen`, () => {
      gruppenGrenze += GRUPPEN
      zeichne()
      fokusRetten(box.querySelectorAll('.vo-gruppe')[n]?.querySelector('button'))
    })) : '')
}

function umschalter() {
  return el('div', { className: 'su-umschalter', attrs: { role: 'group', 'aria-label': 'Gruppieren nach' } }, Object.entries(NACH).map(([k, wort]) => {
    const b = el('button', { type: 'button', attrs: { 'aria-pressed': String(k === nach) } }, wort)
    b.addEventListener('click', () => {
      nach = k
      speicher.set(GRUPPIERT, k)
      gruppenGrenze = GRUPPEN
      aufgeklappt.clear()
      zeichne()
      box.querySelector('.su-umschalter [aria-pressed="true"]')?.focus()
    })
    return b
  }))
}

function gruppe(g, mehrere) {
  const n = aufgeklappt.has(g.id) || g.mails.length <= JE_GRUPPE + 1 ? g.mails.length : JE_GRUPPE
  const alle = g.mails.length > 1 ? knopf(`Alle ${zahl(g.mails.length)} wegsortieren`, () => weg(g.mails), '') : ''
  if (alle) alle.setAttribute('aria-label', `Alle ${zahl(g.mails.length)} wegsortieren: ${[g.tag, g.ordner].filter(Boolean).join(', ')}`)
  return el('div', { className: 'vo-gruppe', attrs: { 'data-gruppe': g.id } },
    el('div', { className: 'vo-kopf' }, el('h4', {}, g.tag, g.ordner ? ordnerMarke(g.ordner, { konto: g.konto }) : ''), alle),
    el('ul', { className: 'ue-absender' }, g.mails.slice(0, n).map(m => zeile(m, g, mehrere))),
    g.mails.length > n ? el('div', { className: 'ue-mehr' }, knopf(`${zahl(g.mails.length - n)} weitere anzeigen`, () => {
      aufgeklappt.add(g.id)
      zeichne()
      fokusRetten(zeilenIn(g.id)[n]?.querySelector('button'))
    })) : '')
}

const zeilenIn = id => box.querySelectorAll(`[data-gruppe="${CSS.escape(id)}"] li`)

/** Who and what about, where it goes unless its group says so, and when it came */
function zeile(m, g, mehrere) {
  const [name, adresse] = absender(m.from)
  const wer = name || adresse
  const benannt = (k, wort) => { k.setAttribute('aria-label', `${wort}: ${wer}, ${m.subject || '(ohne Betreff)'}`); return k }
  const wo = [m.at && (g.tag && g.tag !== AELTER ? uhrzeit(m.at) : wann(m.at)), mehrere && kontoName(m.account)].filter(Boolean).join(' · ')
  return el('li', { attrs: { 'data-mail': schluessel(m) } },
    avatar(wer),
    el('div', { className: 'ue-wer' }, el('strong', { title: adresse }, wer), el('span', { className: 'unterzeile' }, m.subject || '(ohne Betreff)')),
    el('div', { className: 'vo-ziel' }, g.ordner ? '' : ordnerMarke(m.folder, { konto: m.account, kurz: true }), el('span', { className: 'unterzeile' }, wo)),
    el('div', { className: 'aktion-liste' },
      benannt(knopf('Ansehen', () => ansehen(m, g)), 'Ansehen'),
      benannt(knopf('Wegsortieren', () => weg([m]), ''), 'Wegsortieren'),
      mehrMenue(`Mehr zu ${wer}`, () => [
        { text: standardOrdner([m.account]) === 'INBOX' ? 'Im Posteingang lassen' : 'Dort lassen', hinweis: 'Sie wird nicht mehr vorgeschlagen, und kein Lauf verschiebt sie.', tun: aktion(() => lasse([m], true)) }])))
}

/** The dialog leafs through the mails of the group from this one on */
const ansehen = (m, g) => oeffneDurchgehen(g.mails, g.mails.indexOf(m), { weg: x => weg([x]), lassen: x => lasse([x], true) })

// --- Sorting away. The rows go at once, the server follows: what is pressed meanwhile waits and goes out together, so that nobody has to wait
// between two mails.
let schlange = []
let arbeitet = false

const reduziert = () => matchMedia('(prefers-reduced-motion: reduce)').matches

/** The rows of these mails fold up; a group none are left of goes as a whole */
async function klappeZu(liste) {
  const keys = new Set(liste.map(schluessel))
  const zu = [...box.querySelectorAll('.vo-gruppe')].flatMap((g) => {
    const zeilen = [...g.querySelectorAll('li')]
    const weg = zeilen.filter(z => keys.has(z.dataset.mail))
    return weg.length === zeilen.length && !g.querySelector('.ue-mehr') ? [g] : weg
  })
  if (reduziert() || !zu.length) return
  await Promise.all(zu.map(z => z.animate([{ height: `${z.offsetHeight}px`, opacity: 1, overflow: 'hidden' }, { height: 0, paddingBlock: 0, marginBlock: 0, opacity: 0, overflow: 'hidden' }],
    { duration: 240, easing: 'ease', fill: 'forwards' }).finished))
}

/** What has the focus once these mails are gone: the same button of the next row, else the heading */
function naechster(liste) {
  const jetzt = document.activeElement?.closest('#ue-vorschlaege li')
  if (!jetzt || liste.length > 1) return () => $('#vo-titel')
  const alle = [...box.querySelectorAll('li[data-mail]')]
  const danach = alle.slice(alle.indexOf(jetzt) + 1).concat(alle.slice(0, alle.indexOf(jetzt)).reverse()).map(z => z.dataset.mail)
  return () => danach.map(k => box.querySelector(`li[data-mail="${CSS.escape(k)}"] .aktion-liste > button:nth-child(2)`)).find(Boolean) ?? $('#vo-titel')
}

/** Resolves once these mails are dealt with, and throws if the server could not */
async function weg(liste) {
  liste = liste.filter(m => !unterwegs.has(schluessel(m)))
  if (!liste.length) return
  melde('')
  if (!arbeitet && !schlange.length) ergebnis = null
  const ziel = naechster(liste)
  const fertig = new Promise((gut, schlecht) => schlange.push({ liste, gut, schlecht }))
  fertig.catch(() => {}) // the list says it too
  for (const m of liste) unterwegs.add(schluessel(m))
  arbeite()
  await klappeZu(liste)
  zeichne()
  if (!document.querySelector('dialog[open]')) fokusRetten(ziel())
  return fertig
}

async function arbeite() {
  if (arbeitet) return
  arbeitet = true
  const summe = { moved: 0, gone: 0, starred: 0, folders: new Set(), runs: [], fehler: [] }
  const seit = new Date().toISOString()
  const uhr = setInterval(() => { const t = $('#vo-tresor'); if (t) t.textContent = tresorHinweis({ phase: 'passwort', startedAt: seit }) }, 1000)
  const erledigt = []
  while (schlange.length) {
    const auftraege = schlange
    schlange = []
    const liste = auftraege.flatMap(a => a.liste)
    try {
      const r = await api('/api/vorschlaege', { method: 'POST', body: { mails: liste.map(({ account, messageId }) => ({ account, messageId })) } })
      for (const k of ['moved', 'gone', 'starred']) summe[k] += r[k]
      for (const f of r.folders) summe.folders.add(f)
      summe.runs.push(...r.runs)
      summe.fehler.push(...(r.errors ?? []).map(f => `${kontoName(f.account)}: ${f.text}`))
      for (const a of auftraege) a.gut()
    } catch (e) {
      summe.fehler.push(e.message)
      for (const a of auftraege) a.schlecht(e)
    }
    erledigt.push(...liste)
  }
  clearInterval(uhr)
  arbeitet = false
  ergebnis = { text: satz(summe), runs: summe.runs, fehler: summe.fehler.length > 0 }
  await neuLaden().catch(() => {}) // before the rows may come back: what was moved is not in it any more
  for (const m of erledigt) unterwegs.delete(schluessel(m))
  if (sichtbar('uebersicht')) zeichneMitFokus()
}

/** Draws anew, and whoever is on a row stays there */
function zeichneMitFokus() {
  const a = document.activeElement
  const key = a?.closest('#ue-vorschlaege li')?.dataset.mail
  const nr = key ? [...a.parentElement.children].indexOf(a) + 1 : 0
  const innen = box.contains(a)
  zeichne()
  if (innen) fokusRetten((nr && box.querySelector(`li[data-mail="${CSS.escape(key)}"] .aktion-liste > button:nth-child(${nr})`)) || $('#vo-titel'))
}

function satz({ moved, gone, starred, folders, fehler }) {
  const ziele = [...folders].map(f => `„${f}“`)
  return [
    moved && (ziele.length > 2 ? `${mailsText(moved)} in ${zahl(ziele.length)} Ordner sortiert.` : `${mailsText(moved)} nach ${new Intl.ListFormat('de').format(ziele)} sortiert.`),
    gone && (gone === 1 ? `Eine lag nicht mehr ${imEingang()}.` : `${zahl(gone)} lagen nicht mehr ${imEingang()}.`),
    starred && (starred === 1 ? 'Eine hat inzwischen einen Stern und bleibt.' : `${zahl(starred)} haben inzwischen einen Stern und bleiben.`),
    ...fehler,
  ].filter(Boolean).join(' ')
}

/** As „Falscher Ordner“ is taken back, each account on its own; the mails are unread again and stand here again */
async function zurueck(runs) {
  ergebnis = null
  const n = { text: `Rückgängig gemacht. Die Mails liegen wieder ${imEingang(wessen(runs))}, was ungelesen war, ist es wieder.` }
  box.querySelector('.vo-stand button').disabled = true
  try {
    for (const run of runs.toReversed()) await api('/api/sorter/korrektur/zurueck', { method: 'POST', body: run })
    ergebnis = n
  } finally {
    await neuLaden()
    zeichne()
    fokusRetten($('#vo-titel'))
  }
}

/** an: they stay in the inbox for good; false takes it back */
async function lasse(liste, an) {
  const ziel = naechster(liste)
  await api('/api/vorschlaege/lassen', { method: 'POST', body: { mails: liste.map(({ account, messageId }) => ({ account, messageId })), keep: an } })
  if (an) await klappeZu(liste)
  ergebnis = an ? { text: liste.length === 1 ? `Die Mail bleibt ${imEingang(wessen(liste))}.` : `${mailsText(liste.length)} bleiben ${imEingang(wessen(liste))}.`, lassen: liste } : null
  await neuLaden()
  zeichne()
  if (!document.querySelector('dialog[open]')) fokusRetten(ziel())
}
