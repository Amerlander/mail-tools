// Newer supplied rules (internal/server/neueregeln.go): the hint on the page „Regeln“, and in the draft that has them the choice where the user changed or
// deleted something and Mail-Tools has a better one. Theirs counts until they choose the other.
import { $, el, api, aktion, fokusRetten, knopf, zahl } from './gemeinsam.js'
import { ordnerMarke, regelSatz, regelSeite } from './bausteine.js'

// --- The hint
const neueWort = n => (n === 1 ? 'eine neue' : `${zahl(n)} neue`)
const bessereWort = n => (n === 1 ? 'eine bessere' : `${zahl(n)} bessere`)
const WARUM = { // why they cannot be looked at just now
  draft: 'Du hast noch einen anderen Regel-Entwurf offen. Übernimm oder verwirf ihn, dann kannst du sie ansehen.',
  edits: 'Im Regelordner sind Dateien von Hand geändert. Übernimm sie erst, dann kannst du die neuen ansehen.',
}

/** n: { new, better, state }, or nothing. ansehen(button) begins the draft or goes to it */
export function zeigeNeueRegeln(n, ansehen) {
  const box = $('#regel-neue')
  box.hidden = !n
  if (!n) return box.replaceChildren()
  const eine = n.new + n.better === 1
  const weg = knopf('Ausblenden', aktion(async () => {
    await api('/api/regeln/neue/ausblenden', { method: 'POST' })
    zeigeNeueRegeln(null)
    fokusRetten($('#t-eigene'))
  }), 'leise')
  weg.title = 'Bis es wieder etwas Besseres gibt'
  box.replaceChildren(
    el('div', {},
      el('p', { id: 't-neue-regeln' }, 'Mail-Tools bringt ', n.new ? el('strong', {}, neueWort(n.new)) : '', n.new && n.better ? ' und ' : '', n.better ? el('strong', {}, bessereWort(n.better)) : '', eine ? ' Regel mit.' : ' Regeln mit.'),
      el('p', { className: 'hinweis' }, WARUM[n.state] ?? 'Deine bleiben, wie sie sind, bis du etwas übernimmst.')),
    el('div', { className: 'neue-knoepfe' },
      n.state === 'draft' ? el('a', { className: 'knopf', href: '#sortieren/entwurf' }, 'Zum Entwurf')
        : n.state === 'edits' ? '' : knopf('Ansehen', aktion(e => ansehen(e.currentTarget)), ''), weg))
}

/** A draft has begun or ended, so what the hint says may be wrong: the page asks anew when it shows */
export const hinweisVeraltet = () => zeigeNeueRegeln(null)

// --- In the draft
/** What the choices are about, for their heading */
function ueberschrift(wahlen) {
  const n = wahlen.length
  if (wahlen.every(w => w.rule)) return n === 1 ? 'Eine Regel hast du geändert, und es gibt sie besser' : `${zahl(n)} Regeln hast du geändert, und es gibt sie besser`
  return n === 1 ? 'Etwas hast du geändert, und es gibt es besser' : `${zahl(n)} Dinge hast du geändert, und es gibt sie besser`
}

const nur = (wort, teil) => (teil?.values?.length || teil?.patterns ? [wort, regelSatz([teil])] : '')
/** One side of a list, a folder or a group: only what the other side does not have */
const seite = (w, neu) => (w.fields?.length ? w.fields.map(f => `${f.name}: ${neu ? f.new : f.mine}`).join(' · ')
  : (neu ? nur('Nur hier: ', w.onlyNew) : nur('Nur hier: ', w.onlyMine)) || 'Hat nichts, was der anderen fehlt.')

/** waehle(id, on, button) changes the draft. klapp: something that stays folded out (entwurf.js) */
export function neueRegelnBlatt(offers, waehle, klapp) {
  const geaendert = offers.filter(o => !o.deleted)
  const geloescht = offers.filter(o => o.deleted)
  const weg = geloescht.length ? klapp('ent-neu-weg', { className: geaendert.length ? 'zahlen' : 'bereich' }, geloescht.length === 1 ? 'Eine gelöschte Regel gibt es besser' : `${zahl(geloescht.length)} gelöschte Regeln gibt es besser`,
    () => geloeschte(geloescht, waehle)) : ''
  if (!geaendert.length) return weg
  return el('div', { className: 'blatt' }, el('h3', { id: 't-ent-neu', tabIndex: -1 }, ueberschrift(geaendert)),
    el('p', { className: 'hinweis lesebreite' }, 'Was du geändert hast, gilt weiter, solange du nicht die neue nimmst.'),
    geaendert.map(w => wahl(w, waehle)), weg)
}

function wahl(w, waehle) {
  const id = `ent-neu-${w.id.replace(/[^\w-]+/g, '-')}`
  const punkt = (neu, wort, inhalt) => {
    const box = el('input', { type: 'radio', name: id, className: 'ent-aendert', checked: w.taken === neu })
    box.addEventListener('change', aktion(async () => {
      try { await waehle(w.id, neu) } catch (e) { // the draft still has the other one
        for (const b of box.closest('fieldset').querySelectorAll('input')) b.checked = b !== box
        throw e
      }
    }))
    return el('label', { className: 'haken' }, box, el('span', {}, wort, inhalt))
  }
  const [mine, neu] = w.rule ? [el('span', { className: 'ent-regel' }, regelSeite(w.mine, w.new)), el('span', { className: 'ent-regel' }, regelSeite(w.new, w.mine))]
    : [el('span', { className: 'unterzeile' }, seite(w, false)), el('span', { className: 'unterzeile' }, seite(w, true))]
  return el('fieldset', { className: 'ent-konflikt', id, tabIndex: -1 },
    el('legend', { className: w.rule ? 'sr-only' : '' }, `${w.what} „${w.name}“`),
    w.users?.length ? el('p', { className: 'hinweis lesebreite' }, w.users.length === 1 ? 'Danach richtet sich eine Regel: ' : `Danach richten sich ${zahl(w.users.length)} Regeln: `, w.users.join(' · ')) : '',
    punkt(false, 'Deine behalten', mine), punkt(true, 'Die neue nehmen', neu))
}

const geloeschte = (offers, waehle) => [
  el('p', { className: 'hinweis' }, offers.length === 1 ? 'Sie bleibt weg, wenn du sie nicht nimmst.' : 'Sie bleiben weg, wenn du sie nicht nimmst.'),
  el('ul', { className: 'ent-teile' }, offers.map((w) => {
    const k = knopf(w.taken ? 'Wieder weglassen' : 'Doch nehmen', aktion(() => waehle(w.id, !w.taken, k)), 'leise')
    k.classList.add('ent-aendert')
    return el('li', {}, el('div', {}, w.taken ? el('span', { className: 'unterzeile ok' }, 'kommt wieder dazu') : '', regelSatz(w.new.sentence), ' ', ordnerMarke(w.new.folder, { konto: w.new.account })), k)
  }))]
