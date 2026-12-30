// The free page about the draft on „Regel-Entwurf“ (internal/server/entwurfseite.go): built by the assistant on a click, shown in a frame that can do nothing.
// The frame has an empty sandbox (no scripts, no forms, no other window), and its address answers with a policy that allows no address and no script, either.
// Here it says how old the page is once the proposal is another one, because its numbers stay those it was built with.
import { $, el, aktion, api, beschaeftigt, dauer, fokusRetten, guard, kontoName, vorWann, wann } from './gemeinsam.js'
import { gespraech, programm } from './gespraech.js'

let seite = null // entwurfSeiteAus
let bereit = false // there is a dry run that fits
let gezeigt = '' // which page is in the frame
let folgt = false
let neuLaden = async () => {} // asks for the draft anew and draws the page of it

/** laden: fn that asks for the draft anew and shows it */
export const beiSeite = (laden) => { neuLaden = laden }

/** st: GET /api/entwurf, gilt: its dry run fits, da: the draft has something to show */
export function zeigeSeite(st, gilt, da) {
  seite = da ? st.page ?? null : null
  bereit = gilt
  const im = !!seite && (gilt || !!seite.at)
  $('#ent-seite').hidden = !im
  if (!im) {
    gezeigt = ''
    return $('#ent-seite-rahmen').replaceChildren()
  }
  const { vendor } = gespraech() ? programm() : {}
  $('#ent-seite-wohin').textContent = !gilt ? 'Für eine neue Seite braucht es erst einen Probelauf mit diesem Stand.' : !vendor ? 'Hier antwortet ein Stellvertreter ohne KI. Nichts verlässt deinen Computer.'
    : `Dafür gehen Ordner, Regeln, Zahlen und einige Absender und Betreffs aus ${new Intl.ListFormat('de').format(seite.accounts.map(k => `„${kontoName(k)}“`))} an ${vendor}.`
  zeigeStand()
  zeigeRahmen()
  if (seite.since) folge()
}

function zeigeStand() {
  const { at, changed, since, problem } = seite
  $('#ent-seite-stand').replaceChildren(...[
    problem && !since ? el('div', { className: 'ergebnis fehler', attrs: { role: 'alert' } }, el('p', {}, problem.text)) : '',
    at && changed ? el('div', { className: 'ergebnis teil' }, el('p', {}, el('strong', {}, `Diese Seite wurde ${vorWann(at)} gebaut.`), ' Seitdem hat sich der Vorschlag geändert. Was sie zeigt, passt nicht mehr.')) : '',
    at && !changed ? el('p', { className: 'hinweis' }, `Gebaut ${wann(at)}, mit den Zahlen von jetzt.`) : '',
  ].filter(Boolean))
  $('#ent-seite-lauf').hidden = !since
  const k = $('#ent-btn-seite')
  k.parentNode.hidden = !!since
  k.textContent = at ? 'Neu bauen lassen' : 'Seite bauen lassen'
}

function zeigeRahmen() {
  if (gezeigt === (seite.at ?? '')) return // drawn anew, it would jump back to its beginning
  gezeigt = seite.at ?? ''
  if (!gezeigt) return $('#ent-seite-rahmen').replaceChildren()
  const rahmen = document.createElement('iframe')
  rahmen.setAttribute('sandbox', '')
  rahmen.setAttribute('referrerpolicy', 'no-referrer')
  rahmen.setAttribute('title', 'Der Vorschlag auf einer Seite, vom Assistenten gebaut')
  rahmen.className = 'su-rahmen ent-seite-rahmen'
  rahmen.src = `/api/entwurf/seite/ansicht?${encodeURIComponent(gezeigt)}`
  $('#ent-seite-rahmen').replaceChildren(rahmen)
}

/** While something changes the draft, no page about it can begin */
export function seiteKnopf(frei) { $('#ent-btn-seite').disabled = !frei || !bereit }

/** Follows the run to its end, whatever page is shown */
const folge = guard(async () => {
  if (folgt) return
  folgt = true
  try {
    while (seite?.since) {
      $('#ent-seite-zeit').textContent = `Seit ${dauer(Math.max(0, Math.floor((Date.now() - new Date(seite.since)) / 1000)))}. Du kannst hier inzwischen weiterarbeiten.`
      await new Promise(r => setTimeout(r, 800))
      const { since } = await api('/api/entwurf/seite', { abfrage: true })
      if (seite?.since && since !== seite.since) break
    }
  } finally { folgt = false }
  const vorher = seite?.at
  await neuLaden()
  if ($('#ent-seite').hidden || seite?.since) return
  $('#ent-ansage').textContent = seite.at !== vorher ? 'Die Seite ist fertig.' : seite.problem?.text ?? 'Die Seite wurde nicht gebaut.'
  fokusRetten($('#t-ent-seite'))
})

$('#ent-btn-seite').addEventListener('click', aktion(async (e) => {
  Object.assign(seite, { problem: undefined }, await beschaeftigt(e.currentTarget, 'Beginne …', () => api('/api/entwurf/seite', { method: 'POST', body: { program: programm().name } })))
  zeigeStand()
  fokusRetten($('#ent-seite-lauf'))
  folge()
}))
$('#ent-btn-seite-weg').addEventListener('click', aktion(e => beschaeftigt(e.currentTarget, 'Breche ab …', () => api('/api/entwurf/seite/abbrechen', { method: 'POST' }))))
setInterval(() => { if (seite?.at && seite.changed && !document.hidden) zeigeStand() }, 60_000) // it gets older
