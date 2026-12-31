// The sidebar: in a narrow window it slides in over the page, and it says of every account how it is doing.
import { $, el, api, beiStand, belegt, kontoName, speicher, stand, zuletztAm } from './gemeinsam.js'
import { symbol } from './symbole.js'
import { sichtbar } from './navigation.js'
import { syncKnopf } from './syncknopf.js'

// --- Narrow window: the sidebar is closed until the button opens it
const schmal = window.matchMedia('(max-width: 900px)')
const HINTER = ['#inhalt', '.kopf', '#sprung'] // out of reach while it lies over them

function setze(offen) {
  document.body.classList.toggle('leiste-offen', offen)
  $('#leiste-auf').setAttribute('aria-expanded', String(offen))
  for (const s of HINTER) $(s).inert = offen
}
const istOffen = () => document.body.classList.contains('leiste-offen')

$('#leiste-auf').addEventListener('click', () => {
  setze(true)
  ;($('#leiste [aria-current]') ?? $('#leiste-zu')).focus()
})
function zurueck() { setze(false); $('#leiste-auf').focus() }
$('#leiste-zu').addEventListener('click', zurueck)
$('#schleier').addEventListener('click', zurueck)
document.addEventListener('keydown', (e) => {
  if (!istOffen()) return
  if (e.key === 'Escape') { e.preventDefault(); zurueck() }
  if (e.key === '/') setze(false) // the search takes the focus (suche.js)
}, true)
$('#leiste').addEventListener('click', (e) => {
  if (!istOffen() || !e.target.closest('a')) return
  setze(false)
  $('#inhalt').focus({ preventScroll: true })
})
/** After something in it that is no link has led to another page */
export const schliesseLeiste = () => { if (istOffen()) setze(false) }
schmal.addEventListener('change', () => { if (!schmal.matches) setze(false) })

$('#sprung').addEventListener('click', () => $('#inhalt').focus())

// --- The accounts and their status
let gezeigt = ''
const alle = syncKnopf('', 'Alle Postfächer synchronisieren')
$('#l-konten').after(alle)
$('#leiste-suche').hidden = !speicher.get('mt-leiste-suche') // as it was last time: the entries below do not move once the states are there

let staende = null // GET /api/uebersicht
const hoerer = []
/** What the server last said about all accounts: states, problems, matches, runs; null before that. beiStaenden: fn runs whenever it was read anew. */
export const postfachStaende = () => staende
export const beiStaenden = fn => { hoerer.push(fn) }

/** Takes the answer of GET /api/uebersicht */
export function zeigePostfaecher(antwort) {
  staende = antwort
  for (const fn of hoerer) fn()
  const { states } = staende
  const syncbar = (stand.konten?.accounts ?? []).filter(k => k.inVault && !k.paused).map(k => k.name)
  const neu = JSON.stringify([states, syncbar, stand.konten?.accounts.map(k => k.display), new Date().toDateString()])
  if (neu === gezeigt) return
  gezeigt = neu
  const dran = document.activeElement?.closest?.('#leiste-konten li a, #leiste-konten .sync-knopf') // what had the focus is drawn anew
  const [wer, amKnopf] = [dran?.closest('li')?.dataset.konto, dran?.matches('.sync-knopf')]
  $('#leiste-konten').hidden = !states.length
  alle.hidden = !syncbar.length
  $('#leiste-suche').hidden = !states.some(k => k.backup)
  speicher.set('mt-leiste-suche', $('#leiste-suche').hidden ? '' : '1')
  $('#leiste-liste').replaceChildren(...states.map((k) => {
    const art = k.text ? 'warn' : k.off ? 'aus' : k.new ? 'neu' : 'ok' // neu: its first backup is an open step on the overview
    const text = k.text ?? (k.off ? 'pausiert' : k.backup ? `gesichert ${zuletztAm(k.backup)}` : 'noch nicht gesichert')
    // To what is wrong, else to its mails; without any, to its row
    const wohin = k.area ?? `${k.backup ? 'archiv/suche' : 'postfaecher'}?${new URLSearchParams({ konto: k.account })}`
    return el('li', { attrs: { 'data-konto': k.account } }, el('a', { href: `#${wohin}`, className: `postfach ${art}`, title: art === 'ok' ? text : '' },
      symbol({ ok: 'gut', warn: 'achtung', aus: 'gesperrt', neu: 'konto' }[art]),
      el('span', {}, el('span', { className: 'postfach-name' }, kontoName(k.account)), el('span', { className: art === 'ok' ? 'sr-only' : 'postfach-stand' }, text))),
    syncbar.includes(k.account) ? syncKnopf(k.account, `${kontoName(k.account)} synchronisieren`) : '')
  }))
  if (!wer) return // the button for all of them stays as it is
  const zeile = [...$('#leiste-liste').children].find(z => z.dataset.konto === wer)
  ;((amKnopf && zeile?.querySelector('.sync-knopf')) ?? zeile?.querySelector('a'))?.focus({ preventScroll: true })
}

export async function ladeStaende() {
  try { zeigePostfaecher(await api('/api/uebersicht', { abfrage: true })) } catch { /* the page says so itself */ }
}
// The overview passes on what it loads; on the other pages after everything that may have changed it, and once a minute
let warBelegt = false
beiStand((teil) => {
  if (!sichtbar('uebersicht') && (teil === 'konten' || warBelegt && !belegt())) ladeStaende()
  warBelegt = belegt()
})
setInterval(() => { if (!document.hidden && !sichtbar('uebersicht') && !belegt()) ladeStaende() }, 60_000)
