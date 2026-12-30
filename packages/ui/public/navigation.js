// The pages, and the one to approve what agents ask for (#freigabe, freigabe.js). The address says which one is open (#sortieren/regeln): reloading
// stays there and the browser's back button works. A page is a <section data-ansicht="sortieren/regeln">, a link to it an ordinary
// <a href="#sortieren/regeln">; the sidebar (index.html, leiste.js) has one for each. A part of a page is what has data-teil="laeufe":
// #postfaecher?laeufe opens the page there. „Postfächer“ also has several views of its own (sicht.js).
import { alteMeldungWeg, fokusRetten } from './gemeinsam.js'

const START = 'uebersicht'
// Short and former addresses, some with the part they lead to; one with details of its own (?run=…) keeps those instead. The tray opens
// #zeitplan, notifications #aenderungen and #vergleich, /localhost the short ones. „Postfächer“ was „Ablauf“ and „Einstellungen › Konten“ before, „Ablauf“ was
// „Sortieren“, and the schedule a part of the settings.
const ALIAS = {
  archiv: 'archiv/suche', einstellungen: 'einstellungen/programm',
  konten: 'postfaecher', 'einstellungen/konten': 'postfaecher', ablauf: 'postfaecher',
  regeln: 'sortieren/regeln', backup: 'archiv/backup', suche: 'archiv/suche', zeitplan: 'postfaecher?automatik', vergleich: 'postfaecher?vergleich',
  agenten: 'einstellungen/programm?agenten', aenderungen: 'einstellungen/programm?aenderungen',
  ersteragent: 'einstellungen/programm?erster', // connecting an agent, from „Nächste Schritte“
  programm: 'einstellungen/programm', version: 'einstellungen/programm?version',
  sortieren: 'postfaecher', 'sortieren/probelauf': 'postfaecher?sortieren', 'sortieren/laeufe': 'postfaecher?laeufe', 'ablauf?nachsortieren': 'postfaecher?abgleich', 'archiv/backup?abgleich': 'postfaecher?abgleich',
  'einstellungen/uebertragen': 'postfaecher?uebertragen',
  'einstellungen/zeitplan': 'postfaecher?automatik', 'einstellungen/programm?zeitplan': 'postfaecher?automatik','einstellungen/agenten': 'einstellungen/programm?agenten', 'einstellungen/ueber': 'einstellungen/programm?version',
}

let aktuell = ''
let angaben = '' // what follows the view in the address: #postfaecher?run=…
const lader = {} // view -> called whenever it is shown, with the URLSearchParams of the address

const ansichten = () => [...document.querySelectorAll('[data-ansicht]')]
export const sichtbar = name => aktuell === name
/** fn runs whenever the view is shown, at the start too */
export const beimZeigen = (name, fn) => { (lader[name] ??= []).push(fn) }

function zeige(name, query = '') {
  const gewechselt = !!aktuell // not when the page has just opened
  if (gewechselt) alteMeldungWeg()
  aktuell = name
  angaben = query
  for (const a of ansichten()) a.hidden = a.dataset.ansicht !== name
  // The page to approve what agents ask for is not in the sidebar: its heading says what it is
  let titel = document.querySelector(`[data-ansicht="${name}"] h2`)?.textContent ?? 'Mail-Tools'
  for (const a of document.querySelectorAll('#bereiche a')) {
    const hier = a.hash.slice(1) === name
    if (hier) { a.setAttribute('aria-current', 'page'); titel = a.textContent } else a.removeAttribute('aria-current')
  }
  document.querySelector('#kopf-titel').textContent = titel
  document.title = titel === 'Mail-Tools' ? titel : `${titel} · Mail-Tools`
  for (const fn of lader[name] ?? []) fn(new URLSearchParams(query))
  // The link or button that led here has gone with its view; one in the sidebar keeps the focus
  if (gewechselt) fokusRetten(teilDerAdresse()?.querySelector('h3, summary') ?? document.querySelector(`[data-ansicht="${name}"] h2`))
}

/** [name, query] of an address, of a former one where that is today */
function heutige(roh, eigene) {
  const ganz = ALIAS[`${roh}?${eigene}`]
  if (ganz) return ganz.split('?')
  const [name, teil = ''] = (ALIAS[roh] ?? roh).split('?')
  // Under „Konten“ this chose the folders of an account, under „Ablauf“ it sorted the folders again
  if (roh === 'einstellungen/konten' || roh === 'konten') eigene = eigene.replace(/^ordner=/, 'ordnerwahl=')
  return [name, eigene || teil]
}

function ausAdresse() {
  const [pfad, eigene = ''] = location.hash.slice(1).split('?')
  const roh = decodeURIComponent(pfad)
  let [name, query] = heutige(roh, eigene)
  if (!ansichten().some(a => a.dataset.ansicht === name)) name = START
  if (name !== roh && roh) history.replaceState(null, '', `#${name}${query ? `?${query}` : ''}`)
  if (name !== aktuell || query !== angaben) zeige(name, query)
}

export function geheZu(roh, eigene = '') {
  const [name, query] = heutige(roh, eigene)
  if (name !== aktuell || query !== angaben) {
    history.pushState(null, '', `#${name}${query ? `?${query}` : ''}`)
    zeige(name, query)
  }
  andieStelle()
}

// --- A part of a page in the address: what is above it fills up only bit by bit, so the page follows until somebody moves it
const FOLGT = 4000 // ms at most
let folgt = null // { teil, bis }
const teilDerAdresse = () => [...new URLSearchParams(angaben).keys()].map(k => document.querySelector(`[data-ansicht="${aktuell}"] [data-teil~="${CSS.escape(k)}"]`)).find(Boolean)
const hin = () => folgt.teil.scrollIntoView({ block: 'start' })
const lassLos = () => { folgt = null }

/** To the top of the page, or to the part the address names */
function andieStelle() {
  const teil = teilDerAdresse()
  folgt = teil ? { teil, bis: Date.now() + FOLGT } : null
  if (!teil) return window.scrollTo(0, 0)
  if (teil.tagName === 'DETAILS') teil.open = true
  hin()
}
new ResizeObserver(() => {
  if (folgt && Date.now() < folgt.bis) hin(); else lassLos()
}).observe(document.querySelector('#ansichten'))
for (const was of ['wheel', 'touchstart', 'pointerdown', 'keydown']) window.addEventListener(was, lassLos, { capture: true, passive: true })

/** Puts what the view shows into the address without showing it anew */
export function merkeAngaben(query) {
  angaben = query
  history.replaceState(null, '', `#${aktuell}${query ? `?${query}` : ''}`)
}

/** Once all areas have registered their loaders */
export function starteNavigation() {
  window.addEventListener('hashchange', () => { ausAdresse(); andieStelle() })
  window.addEventListener('popstate', ausAdresse)
  ausAdresse()
  if (teilDerAdresse()) andieStelle()
}
