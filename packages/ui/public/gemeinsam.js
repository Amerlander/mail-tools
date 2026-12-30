// Shared by all areas: DOM helpers, server requests, messages, dialog, number and date texts, and the state several
// areas look at (accounts, running jobs). Data from the server (senders, subjects) only ever goes in via textContent.
import { SYSTEM } from './system.js'

export const $ = sel => document.querySelector(sel)
export const el = (tag, props = {}, ...kids) => {
  const { attrs, ...rest } = props
  const e = Object.assign(document.createElement(tag), rest)
  for (const [k, v] of Object.entries(attrs ?? {})) if (v != null) e.setAttribute(k, v)
  for (const k of kids.flat()) if (k !== '' && k != null) e.append(k instanceof Node ? k : document.createTextNode(String(k)))
  return e
}

// --- Texte
export const zeitKurz = d => new Date(d).toLocaleString('de-DE', { dateStyle: 'short', timeStyle: 'short' })
export const zeitLang = d => new Date(d).toLocaleString('de-DE', { day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit' }).replace(', ', ' ')
export const uhrzeit = d => new Date(d).toLocaleTimeString('de-DE', { timeStyle: 'short' })
export const datum = s => (s ? new Date(`${s}T00:00:00`).toLocaleDateString('de-DE', { dateStyle: 'medium' }) : '')
export const tagLang = d => new Date(d).toLocaleDateString('de-DE', { day: '2-digit', month: '2-digit', year: 'numeric' })
export const zahl = n => Number(n).toLocaleString('de-DE')
export const mails = n => `${zahl(n)} ${n === 1 ? 'Mail' : 'Mails'}`
/** Why undoing a run leaves n of its mails where they are */
export const ohneMessageId = n => `${mails(n)} ${n === 1 ? 'hat' : 'haben'} keine Message-ID, ${n === 1 ? 'lässt' : 'lassen'} sich deshalb nicht wiederfinden und ${n === 1 ? 'bleibt, wo sie ist' : 'bleiben, wo sie sind'}.`
/** After undoing a run: n of the mails that went back are in the inbox instead of where they came from */
export const ordnerWeg = n => `${zahl(n)} davon ${n === 1 ? 'liegt' : 'liegen'} im Posteingang, weil es ihren ursprünglichen Ordner nicht mehr gibt.`
export const groesse = b => (b < 1024 * 1024 ? `${Math.max(1, Math.round(b / 1024))} KB` : b < 1024 ** 3 ? `${(b / 1024 ** 2).toLocaleString('de-DE', { maximumFractionDigits: 1 })} MB`
  : `${(b / 1024 ** 3).toLocaleString('de-DE', { maximumFractionDigits: 1 })} GB`)
export const dauer = s => `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`

/** „heute 14:00“, „gestern 08:15“, „morgen 06:00“, otherwise date and time */
export function wann(d) {
  const tag = x => { const t = new Date(x); return new Date(t.getFullYear(), t.getMonth(), t.getDate()) }
  const tage = Math.round((tag(d) - tag(Date.now())) / 86_400_000)
  const wort = { 0: 'heute', 1: 'morgen', [-1]: 'gestern' }[tage]
  return wort ? `${wort} ${uhrzeit(d)}` : zeitLang(d)
}
/** When something was done last, short: „heute 9:00“, „gestern 9:00“, „Sonntag 9:00“ within a week, then the date. ganz: with the time of day */
export function zuletztAm(d, ganz = true) {
  const tag = x => { const t = new Date(x); return new Date(t.getFullYear(), t.getMonth(), t.getDate()) }
  const tage = Math.round((tag(Date.now()) - tag(d)) / 86_400_000)
  if (tage > 6 || tage < 0) return new Date(d).toLocaleDateString('de-DE', { dateStyle: 'medium' })
  const wort = { 0: 'heute', 1: 'gestern' }[tage] ?? new Date(d).toLocaleDateString('de-DE', { weekday: 'long' })
  return ganz ? `${wort} ${uhrzeit(d)}` : wort
}
const relativ = new Intl.RelativeTimeFormat('de', { numeric: 'always' })
export function vorWann(d) {
  const sek = (new Date(d).getTime() - Date.now()) / 1000
  const ab = Math.abs(sek)
  if (ab < 60) return 'gerade eben'
  if (ab < 3600) return relativ.format(Math.round(sek / 60), 'minute')
  if (ab < 86_400) return relativ.format(Math.round(sek / 3600), 'hour')
  return relativ.format(Math.round(sek / 86_400), 'day')
}

export const speicher = {
  get(k) { try { return localStorage.getItem(k) } catch { return null } },
  set(k, v) { try { if (v == null) localStorage.removeItem(k); else localStorage.setItem(k, v) } catch { /* privat/gesperrt */ } },
}

// --- Server
export class ApiFehler extends Error {
  // antwort: what else the server said, such as why connecting failed and what to do (einrichtung.js)
  constructor(message, { status, field, antwort } = {}) { super(message); this.status = status; this.field = field; this.antwort = antwort }
}

// options.abfrage: regelmaessige Abfrage ohne Zutun des Nutzers; zaehlt fuer den Neustart von selbst nicht als Bedienung
export async function api(path, options = {}) {
  let res
  try {
    res = await fetch(path, {
      ...options,
      headers: { 'Content-Type': 'application/json', ...(options.abfrage ? { 'X-Mail-Abfrage': '1' } : {}) },
      body: options.body ? JSON.stringify(options.body) : undefined,
    })
  } catch (e) {
    if (e?.name === 'AbortError') throw e // options.signal: the caller wanted this
    throw new ApiFehler(`Mail-Tools antwortet nicht. Läuft es noch? Sonst ${SYSTEM.neuOeffnen}.`)
  }
  if (res.status === 401) throw new ApiFehler(`Diese Seite gehört zu einem früheren Start. Mail-Tools über ${SYSTEM.symbol} neu öffnen.`, { status: 401 })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new ApiFehler(data.error || `Der Server meldet einen Fehler (${res.status}).`, { status: res.status, field: data.field, antwort: data })
  return data
}

// --- Gemeinsamer Stand
// konten: GET /api/konten. tresor: GET /api/tresor while the vault waits for the owner, else null. The others are the job the interface follows or last saw (status 'running' while it runs).
export const stand = { konten: null, tresor: null,sortieren: null, sichern: null, nachsortieren: null, abgleichen: null, wiederherstellen: null, uebertragen: null, kurz: null }
const hoerer = []
/** fn runs after every change of the shared state */
export const beiStand = fn => { hoerer.push(fn) }
export function setzeStand(teil, wert) {
  stand[teil] = wert
  for (const fn of hoerer) fn(teil)
}
export const laeuft = teil => stand[teil]?.status === 'running'
/** Something runs that sorting, backup, re-sorting, restoring and copying to another account have to wait for */
export const belegt = () => laeuft('sortieren') || laeuft('sichern') || laeuft('nachsortieren') || laeuft('abgleichen') || laeuft('wiederherstellen') || laeuft('uebertragen') || laeuft('kurz')

/** The language of the interface: 'de' or 'en'. The server sends the pages in it, so another one takes loading them anew. */
export const SPRACHE = document.documentElement.lang
export async function sprich(language) {
  await api('/api/sprache', { method: 'PUT', body: { language } })
  location.reload()
}

/** The one name of an account (its label, else its address); the server uses the same one in its messages */
export const kontoName = name => stand.konten?.accounts.find(k => k.name === name)?.display ?? name
/** An account in which nothing can be moved on the server, neither by the rules nor by hand or by undoing a run: its method is not „Postfach sortieren“ */
export const nichtSortiert = name => stand.konten?.accounts.find(k => k.name === name)?.sorter.enabled === false
/** „Backup sortieren“: the rules file the mails of this account in the backup, and its mailbox stays as it is */
export const nurImBackup = name => stand.konten?.accounts.some(k => k.name === name && k.method === 'sort-backup' && !k.paused) === true
/** Instead of a button to undo runs that all are of such accounts */
export const NUR_SORTIERT = 'Rückgängig geht nur mit „Postfach sortieren“.'
export const tresorModus = () => stand.konten?.vault?.mode

/** What the owner is asked so that the vault opens, and where; empty while nobody is asked. At the top of every page (tresorfrage.js), and in dialogs, which cover that */
export const tresorFrage = () => ({
  hello: 'Windows Hello wartet auf deine Bestätigung, vorher geht es nicht weiter. Das Fenster liegt vielleicht hinter dem Browser.',
  touchid: 'Dein Mac wartet auf Touch ID oder dein Passwort, vorher geht es nicht weiter. Das Fenster liegt vielleicht hinter dem Browser.',
  keychain: 'Dein Mac fragt, ob Mail-Tools den Schlüsselbund benutzen darf. Wähle „Immer erlauben“, dann geht es weiter.',
  master: 'Mail-Tools wartet auf dein Master-Passwort, vorher geht es nicht weiter. Das Fenster dafür liegt vielleicht hinter dem Browser.',
}[stand.tresor?.asks] ?? '')

/** The same in a few words beside a sorting or backup job that waits for it; empty if it does not */
export function tresorHinweis(job) {
  const wartet = job.phase ? ['passwort', 'start'].includes(job.phase) : /Tresor|vault/.test(job.log?.at(-1) ?? '')
  if (!wartet) return ''
  return {
    hello: 'Wartet auf Windows Hello.',
    touchid: 'Wartet auf Touch ID oder dein Passwort.',
    keychain: 'Wartet auf den Schlüsselbund.',
    master: 'Wartet auf dein Master-Passwort.',
  }[stand.tresor?.asks] ?? ''
}

// --- Meldungen
// quelle: wer den angezeigten Fehler ausgeloest hat (bei guard die Funktion selbst)
let meldungQuelle = null
export function melde(text, fehler = false, quelle = null) {
  const m = $('#meldung')
  m.textContent = text
  m.className = fehler ? 'fehler' : ''
  m.setAttribute('role', fehler ? 'alert' : 'status')
  m.hidden = !text
  meldungQuelle = text ? quelle : null
  if (text && fehler) m.scrollIntoView({ block: 'nearest', behavior: sanft() })
}
/** Another view: what was reported in the last one is done, except for errors */
export const alteMeldungWeg = () => { if (!$('#meldung').classList.contains('fehler')) melde('') }
// Klappt dieselbe Aktion wieder, verschwindet ihr Fehler; Meldungen anderer Herkunft bleiben stehen
export const guard = fn => async (...a) => {
  try {
    await fn(...a)
    if (meldungQuelle === fn) melde('')
  } catch (e) { melde(e.message, true, fn) }
}
// Vom Nutzer ausgeloeste Aktion: alte Meldung weg, Fehler anzeigen
export const aktion = fn => guard(async (...a) => { melde(''); await fn(...a) })

/** For scrollIntoView: smooth, unless the owner wants no motion */
export const sanft = () => (matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth')

/** What had the keyboard focus may be redrawn, hidden or disabled by its own action. Then the focus goes to `ziel` (the new
    button, else a heading), so that Tab goes on from there and not from the top of the page. */
export function fokusRetten(ziel) {
  const a = document.activeElement
  if (!ziel || (a && a !== document.body && !a.disabled && a.checkVisibility())) return
  if (ziel.tabIndex < 0) ziel.tabIndex = -1
  ziel.focus({ preventScroll: true })
}

// Feldfehler direkt am Feld (aria-invalid, aria-describedby, Fokus)
export function feldFehler(input, text) {
  const id = `${input.id || (input.id = `f-${Math.random().toString(36).slice(2, 8)}`)}-fehler`
  let hinweis = document.getElementById(id)
  if (!hinweis) {
    hinweis = el('span', { id, className: 'feld-fehler' })
    ;(input.closest('label.haken') ?? input).insertAdjacentElement('afterend', hinweis) // a tick has its words beside it, the mistake goes below
  }
  hinweis.textContent = text
  input.setAttribute('aria-invalid', 'true')
  const ids = new Set((input.getAttribute('aria-describedby') ?? '').split(' ').filter(Boolean))
  ids.add(id)
  input.setAttribute('aria-describedby', [...ids].join(' '))
  input.focus()
  input.addEventListener('input', () => feldOk(input), { once: true })
}
export function feldOk(input) {
  input.removeAttribute('aria-invalid')
  const id = `${input.id}-fehler`
  document.getElementById(id)?.remove()
  const rest = (input.getAttribute('aria-describedby') ?? '').split(' ').filter(x => x && x !== id)
  if (rest.length) input.setAttribute('aria-describedby', rest.join(' ')); else input.removeAttribute('aria-describedby')
}

// Knopf waehrend eines Requests sperren und Text tauschen
export async function beschaeftigt(knopf, text, fn) {
  const alt = knopf.textContent
  knopf.disabled = true
  knopf.textContent = text
  try { return await fn() } finally { knopf.textContent = alt; knopf.disabled = false }
}

// --- Bestaetigungsdialog (statt confirm()). art 'gefahr' (red) only for what cannot be undone. haken: what has to be ticked before ok works; nein: the other button
export function bestaetige({ titel, zeilen, ok, art = 'primaer', haken = '', nein = 'Abbrechen' }) {
  const dlg = $('#bestaetigung')
  $('#dlg-titel').textContent = titel
  $('#dlg-text').replaceChildren(...zeilen.map(z => (z instanceof Node ? z : el('p', {}, z))))
  $('#dlg-abbrechen').textContent = nein
  $('#dlg-ok').textContent = ok
  $('#dlg-ok').className = art
  $('#dlg-ok').disabled = !!haken
  if (haken) {
    const feld = el('input', { type: 'checkbox', autocomplete: 'off' })
    feld.addEventListener('change', () => { $('#dlg-ok').disabled = !feld.checked })
    $('#dlg-text').append(el('label', { className: 'haken dlg-haken' }, feld, haken))
  }
  dlg.returnValue = ''
  dlg.showModal()
  $('#dlg-abbrechen').focus()
  return new Promise(resolve => dlg.addEventListener('close', () => resolve(dlg.returnValue === 'ok'), { once: true }))
}

// --- Bausteine
export const leerZeile = (spalten, text, klasse = 'hinweis') => el('tr', {}, el('td', { colSpan: spalten, className: klasse }, text))
export const knopf = (text, onClick, klasse = 'leise') => {
  const k = el('button', { type: 'button', className: klasse }, text)
  k.addEventListener('click', onClick)
  return k
}

// Kennzeichen fuer Inhaltsregeln (pruefen den Mailtext, nur wenn keine andere Regel zutrifft)
const INHALT_TITEL = 'Inhaltsregel: prüft den Mailtext, nur wenn keine Regel nach Absender, Betreff oder Kopfzeilen zutrifft'
export const inhaltPille = () => el('span', { className: 'pille neutral inhalt-pille', title: INHALT_TITEL },
  el('span', { attrs: { 'aria-hidden': 'true' } }, 'Inhalt'), el('span', { className: 'sr-only' }, 'Inhaltsregel'))
