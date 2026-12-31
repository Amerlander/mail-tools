// Area „Newsletter“: one row per sender and account, unsubscribing, and what the owner decided. The page never knows a link
// to unsubscribe: it identifies the owner, so the server sends the request or leads the browser there (newsletter.go).
import { $, el, api, guard, aktion, beschaeftigt, fokusRetten, knopf, kontoName, mails, melde, stand, tagLang, vorWann, zahl } from './gemeinsam.js'
import { kontoKopf, mehrMenue, menueOffen, ordnerMarke, POSTEINGANG } from './bausteine.js'
import { beimZeigen, sichtbar } from './navigation.js'
import { oeffneRegel } from './regeleditor.js'
import { suchen } from './suche.js'
import { oeffneVonAbsender } from './mailfenster.js'

const FILTER_AB = 10 // no filter for fewer senders
const SPAM = 'spamWerbung' // folder key for „Als Spam einsortieren“ (rules.SpamKey), in every set of rules
const GITHUB = 'https://github.com/settings/notifications'

let daten = null // GET /api/newsletter
let gezeigt = ''
let gefragt = new Set() // senders whose page was opened just now: did it work?
let filter = ''

const schluessel = n => `${n.account}|${n.address}`
const name = n => (n.way === 'github' ? 'GitHub' : n.name || n.address) // there the name is whoever wrote last
const absenderZahl = n => `${zahl(n)} Absender`

async function lade(options = {}) {
  try {
    daten = await api('/api/newsletter', options)
  } catch (e) {
    if (e.status !== 409) throw e
    return zeigeWarten()
  }
  const neu = JSON.stringify([daten, stand.konten?.accounts.map(k => k.display), new Date().toDateString()])
  if (neu === gezeigt) return
  gezeigt = neu
  zeige()
}

/** No numbers yet: the search index they come from is missing or being built */
async function zeigeWarten() {
  gezeigt = ''
  const { job } = await api('/api/suche/status', { abfrage: true })
  const baut = job?.status === 'running'
  $('#nl-inhalt').hidden = true
  $('#nl-kopf').textContent = ''
  $('#nl-leer').hidden = false
  $('#nl-leer').replaceChildren(el('p', {}, baut
    ? `Der Suchindex wird gerade aufgebaut${job.stats?.zuLesen ? `, ${zahl(job.stats.gelesen)} von ${mails(job.stats.zuLesen)}` : ''}. Danach stehen hier die Absender.`
    : 'Die Absender kommen aus dem Suchindex, und den gibt es noch nicht. Er entsteht nach der ersten Sicherung von selbst.'),
  baut ? '' : el('p', {}, el('a', { href: '#postfaecher' }, 'Zu den Postfächern')))
}

function zeige() {
  const nach = z => daten.senders.filter(n => n.state === z)
  const [offen, weiter, abgemeldet, behalten] = ['offen', 'weiter', 'abgemeldet', 'behalten'].map(nach)
  const da = daten.senders.length > 0
  $('#nl-inhalt').hidden = !da
  $('#nl-leer').hidden = da
  if (!da) $('#nl-leer').replaceChildren(el('p', {}, `In den letzten ${daten.months} Monaten kam kein Newsletter.`))
  const n = daten.senders.reduce((s, x) => s + x.count, 0)
  $('#nl-kopf').textContent = da ? `${absenderZahl(daten.senders.filter(x => x.count).length)} in den letzten ${daten.months} Monaten, zusammen ${mails(n)}` : ''

  $('#nl-weiter').hidden = !weiter.length
  $('#nl-weiter').replaceChildren(
    el('h3', {}, 'Schickt trotz Abmeldung weiter'),
    el('p', { className: 'hinweis lesebreite' }, `Hier hilft eine Regel, die künftige Mails wegsortiert. Mails aus den ersten ${daten.graceDays} Tagen nach dem Abmelden zählen nicht, sie können noch unterwegs gewesen sein.`),
    tabelle(weiter, 'Schickt trotz Abmeldung weiter'))

  $('#nl-offen').hidden = false
  $('#nl-offen').replaceChildren(...(offen.length ? [
    el('h3', {}, 'Noch nicht entschieden'),
    offen.length >= FILTER_AB ? el('div', { className: 'zeile filter-zeile' }, el('label', {}, 'Filtern', filterFeld), filterLeer) : '',
    tabelle(offen, 'Newsletter'),
  ].filter(Boolean) : [el('p', {}, 'Über alle Absender ist entschieden.')]))
  filtere()

  klapp('#nl-abgemeldet', `Abgemeldet (${zahl(abgemeldet.length)})`, abgemeldet)
  klapp('#nl-behalten', `Behalten oder mit eigener Regel (${zahl(behalten.length)})`, behalten)
}

function klapp(id, titel, liste) {
  const box = $(id)
  box.hidden = !liste.length
  box.querySelector('summary').textContent = titel
  box.querySelector('div').replaceChildren(tabelle(liste, titel))
}

// --- Filter
const filterFeld = el('input', { type: 'search', placeholder: 'Name, Adresse oder Betreff', autocomplete: 'off' })
const filterLeer = el('p', { className: 'hinweis', hidden: true, attrs: { role: 'status' } }, 'Kein Absender passt.')
filterFeld.addEventListener('input', () => { filter = filterFeld.value.trim().toLowerCase(); filtere() })
function filtere() {
  let da = false
  for (const z of document.querySelectorAll('#nl-offen tbody tr')) {
    z.hidden = !!filter && filterFeld.isConnected && !z.dataset.text.includes(filter)
    da ||= !z.hidden
  }
  filterLeer.hidden = da
}

// --- Rows
const tabelle = (liste, titel) => el('div', { className: 'tabelle' }, el('table', { className: 'stapel nl-tabelle' },
  el('caption', { className: 'sr-only' }, titel),
  el('thead', {}, el('tr', {}, ['Absender', 'Mails', 'Neueste', 'Ordner'].map(t => el('th', { scope: 'col', className: t === 'Mails' ? 'zahl' : '' }, t)), el('th', { scope: 'col' }, el('span', { className: 'sr-only' }, 'Aktion')))),
  el('tbody', {}, liste.map(zeile))))

function zeile(n) {
  const ordner = n.folder?.toUpperCase() === 'INBOX' ? 'Posteingang' : n.folder?.replaceAll('/', ' / ')
  const z = el('tr', { attrs: { 'data-nl': schluessel(n), 'data-text': `${n.name ?? ''} ${n.address} ${n.subject ?? ''}`.toLowerCase() } },
    kontoKopf(name(n)),
    el('td', { className: n.count === 1 ? 'zahl eine' : 'zahl', attrs: { 'data-label': 'Mails' } }, zahl(n.count)),
    el('td', { className: 'nl-neueste', attrs: { 'data-label': 'Neueste' } }, n.date ? el('div', {}, tagLang(n.date), el('span', { className: 'unterzeile kuerze', title: n.subject }, n.subject || '(ohne Betreff)')) : '–'),
    el('td', { className: 'nl-ordner', attrs: { 'data-label': 'Ordner' } }, n.folder ? ordnerMarke(ordner, { konto: n.account, kurz: true }) : '–'),
    el('td', { className: 'aktionen' }, aktionen(n)))
  z.querySelector('th .konto-zelle > div').append(...lage(n))
  return z
}

/** Below the name: account and address, and what there is to say about the sender */
function lage(n) {
  const klein = (text, art = '') => el('span', { className: `unterzeile ${art}`.trim() }, text)
  const wer = [stand.konten?.accounts.length > 1 ? kontoName(n.account) : '', name(n) === n.address ? '' : n.address].filter(Boolean).join(' · ')
  const out = wer ? [Object.assign(klein(wer, 'kuerze'), { title: n.address })] : []
  if (n.unsubscribedAt) {
    const ruhig = !n.since && !n.underWay && Date.now() - new Date(n.unsubscribedAt) > daten.graceDays * 86_400_000 // before that it says nothing
    out.push(klein(`${n.how === 'selbst' ? 'Selbst abgemeldet' : 'Abgemeldet'} am ${tagLang(n.unsubscribedAt)}${ruhig ? ', seitdem nichts mehr' : ''}`))
    if (n.since) out.push(klein(`Danach noch ${mails(n.since)}`, n.state === 'weiter' ? 'warnung' : ''))
    else if (n.underWay) out.push(klein(`Danach ${mails(n.underWay)}, vielleicht noch unterwegs gewesen`))
  }
  if (n.sending) out.push(klein('Abmeldung ist unterwegs …'))
  if (n.problem) out.push(klein(`Nicht abgemeldet (${vorWann(n.triedAt)}): ${n.problem}`, 'warnung'))
  if (n.rule) out.push(klein(`Eigene Regel: ${n.rule.folderPath === POSTEINGANG.name ? 'bleibt im' : 'immer nach'} ${n.rule.folderPath}`))
  if (n.state !== 'offen' && n.state !== 'weiter') return out
  if (n.spam) out.push(klein('Landet im Spam, deshalb keine Abmeldung'))
  else if (!n.confirmed) out.push(klein('Nicht bestätigt: Der Absender kann gefälscht sein'))
  else if (n.way === 'mail') out.push(klein('Nimmt Abmeldungen nur per Mail an'))
  return out
}

const nachAussen = (text, href, klick, klasse = 'knopf') => {
  const a = el('a', { className: klasse, href, target: '_blank', rel: 'noopener noreferrer' }, text, el('span', { className: 'sr-only' }, ' (neuer Tab)'))
  if (klick) a.addEventListener('click', klick)
  return a
}
const seite = n => `/api/newsletter/seite?${new URLSearchParams({ account: n.account, address: n.address })}`

function aktionen(n) {
  const regel = knopf('Regel anlegen', aktion(() => regelFuer(n)), n.state === 'weiter' ? '' : 'leise')
  const behalten = knopf('Behalten', aktion(() => merke(n, 'behalten')))
  const mehr = (...punkte) => mehrMenue(`Mehr zu ${name(n)}`, () => [...punkte, { text: 'Mails ansehen', tun: guard(() => oeffneVonAbsender(n.address, suchen)) }])
  const ordnen = [{ text: 'Immer in einen Ordner …', hinweis: 'Legt eine eigene Regel an.', tun: aktion(() => regelFuer(n)) },
    { text: 'Als Spam einsortieren …', hinweis: 'Legt eine eigene Regel an.', tun: aktion(() => regelFuer(n, SPAM)) }]
  const selbst = n.confirmed && n.way !== 'github' && { text: 'Schon abgemeldet', hinweis: 'Wenn du es selbst erledigt hast.', tun: aktion(() => merke(n, 'abgemeldet')) }
  const inliste = text => ({ text, tun: aktion(() => merke(n, 'offen')) })

  if (n.state === 'abgemeldet') return el('div', { className: 'aktion-liste' }, mehr(...ordnen, inliste('Doch nicht abgemeldet')))
  if (n.state === 'behalten') return el('div', { className: 'aktion-liste' }, n.keptAt ? knopf('Doch nicht behalten', aktion(() => merke(n, 'offen'))) : '', mehr(...weg(n), ...n.rule ? [{ text: 'Regel ansehen', href: '#sortieren/regeln' }] : ordnen))
  if (n.state === 'weiter') {
    return el('div', { className: 'aktion-liste' }, regel, mehr(ordnen[1], ...weg(n, 'Noch einmal abmelden'), inliste('Doch nicht abgemeldet')))
  }
  if (gefragt.has(schluessel(n))) {
    return el('div', { className: 'aktion-liste nl-frage' }, el('span', {}, 'Hat es geklappt?'),
      knopf('Ja, abgemeldet', aktion(() => merke(n, 'abgemeldet')), ''), knopf('Nein', () => { gefragt.delete(schluessel(n)); neuZeichnen(n) }))
  }
  const ab = {
    klick: () => [Object.assign(knopf('Abmelden', e => abmelden(n, e.currentTarget), ''), { disabled: !!n.sending })],
    seite: () => [nachAussen('Abmeldeseite öffnen', seite(n), () => geoeffnet(n))],
    github: () => [nachAussen('Bei GitHub einstellen', GITHUB)],
  }[n.way]?.()
  return el('div', { className: 'aktion-liste' }, ab ?? regel, behalten,
    mehr(...n.problem ? [{ text: 'Abmeldeseite öffnen', hinweis: 'Im Browser, beim Absender.', href: seite(n), neu: true, tun: () => geoeffnet(n) }] : [], ...ordnen, selbst))
}

/** Unsubscribing as an entry of the menu, where it is not the first thing to do */
function weg(n, text = 'Abmelden') {
  if (n.way === 'klick') return [{ text, hinweis: 'Schickt dem Absender eine Anfrage.', tun: () => abmelden(n) }]
  if (n.way === 'seite') return [{ text: 'Abmeldeseite öffnen', hinweis: 'Im Browser, beim Absender.', href: seite(n), neu: true, tun: () => geoeffnet(n) }]
  return []
}

function geoeffnet(n) {
  if (n.state !== 'offen') return
  gefragt.add(schluessel(n))
  setTimeout(() => neuZeichnen(n)) // after the browser has followed the link
}

// --- Deciding
// A decided row goes and the next one moves up under the pointer: the second click of a double click must not decide about
// that sender too.
const RUHE = 700 // ms
let ruheBis = 0
$('#nl-inhalt').addEventListener('click', (e) => {
  if (performance.now() < ruheBis && e.target.closest('td.aktionen')) { e.preventDefault(); e.stopPropagation() }
}, true)

/** Draws everything anew. The focus goes to the sender of the row that was next, or stays with this one; not to a button,
    or a key held down would decide about one after the other. */
function neuZeichnen(n) {
  const zeilen = [...document.querySelectorAll('#nl-inhalt tr[data-nl]')]
  const i = zeilen.findIndex(z => z.dataset.nl === schluessel(n))
  const naechste = [zeilen[i], zeilen[i + 1], zeilen[i - 1]].filter(z => z && z.closest('div[id], details') === zeilen[i]?.closest('div[id], details')).map(z => z.dataset.nl)
  const ort = zeilen[i]?.closest('[id]').id
  zeige()
  ruheBis = performance.now() + RUHE
  const ziel = naechste.map(k => [...document.querySelectorAll(`#${ort} tr[data-nl]`)].find(z => z.dataset.nl === k)).find(z => z?.checkVisibility())
  fokusRetten(ziel?.querySelector('th') ?? $('#nl-titel'))
}

async function erneuern(n) {
  daten = await api('/api/newsletter')
  gezeigt = ''
  neuZeichnen(n)
}

const abmelden = aktion(async (n, taste = null) => {
  const sende = () => api('/api/newsletter/abmelden', { method: 'POST', body: { account: n.account, address: n.address, name: n.name, stand: n.triedAt ?? '' } })
  let r
  try {
    r = taste ? await beschaeftigt(taste, 'Melde ab …', sende) : await sende()
  } catch (e) {
    await erneuern(n).catch(() => {}) // another window may have been faster: show how things are
    throw e
  }
  await erneuern(n)
  melde(r.confirmed ? `Abgemeldet: ${name(n)} hat es bestätigt.` : `Nicht abgemeldet: ${name(n)}. ${r.message}`, !r.confirmed)
})

async function merke(n, was) {
  await api('/api/newsletter/merken', { method: 'POST', body: { account: n.account, address: n.address, name: n.name, was } })
  gefragt.delete(schluessel(n))
  await erneuern(n)
}

async function regelFuer(n, folder = '') {
  if (!await oeffneRegel({ from: `${n.name ?? ''} <${n.address}>`, folder })) return
  await erneuern(n)
  melde('Regel gespeichert. Sie gilt ab dem nächsten Lauf.')
}

beimZeigen('newsletter', guard(lade))
setInterval(() => {
  if (!sichtbar('newsletter') || document.hidden || menueOffen() || document.querySelector('dialog[open]')) return
  lade({ abfrage: true }).catch(() => {}) // the index follows every run
}, 5_000)
