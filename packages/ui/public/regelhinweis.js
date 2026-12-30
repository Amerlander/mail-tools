// After a change of the rules: how many mails that are sorted already would lie elsewhere by now (internal/server/hinweis.go). One quiet line on the page
// „Regeln“ and on the overview, until the mails are sorted again or the owner puts it away. The server counts in the background.
import { $, el, api, aktion, fokusRetten, knopf, mails } from './gemeinsam.js'
import { sichtbar } from './navigation.js'

const NOCHMAL = 1500 // ms between two looks while it is being counted

/** h: { moves, accounts, pending }, or nothing. nachher: what gets the focus once the line is put away */
export function zeigeRegelHinweis(box, h, nachher) {
  if (h?.pending) return // the accounts are counted one after the other: no number that grows
  box.hidden = !h?.moves
  if (box.hidden) return box.replaceChildren()
  const weg = knopf('Ausblenden', aktion(async () => {
    await api('/api/regeln/hinweis/weg', { method: 'POST' })
    zeigeRegelHinweis(box, null)
    fokusRetten(nachher)
  }), 'leise')
  weg.title = 'Bis sich die Regeln wieder ändern'
  const ziel = new URLSearchParams([['ordner', ''], ['los', ''], ...h.accounts.map(k => ['konto', k])])
  box.replaceChildren(
    el('p', {}, el('strong', {}, mails(h.moves)), h.moves === 1 ? ' läge nach deinen Regeln jetzt in einem anderen Ordner.' : ' lägen nach deinen Regeln jetzt in einem anderen Ordner.'),
    el('div', { className: 'neue-knoepfe' }, el('a', { className: 'knopf', href: '#postfaecher?' + ziel }, 'Ansehen'), weg))
}

// --- The page „Regeln“. The overview has it from GET /api/uebersicht, which it asks for every few seconds anyway
let timer = null
export async function ladeRegelHinweis() {
  clearTimeout(timer)
  const h = await api('/api/regeln/hinweis', { abfrage: true })
  zeigeRegelHinweis($('#regel-hinweis'), h, $('#t-regeln'))
  if (h.pending && sichtbar('sortieren/regeln')) timer = setTimeout(() => { ladeRegelHinweis().catch(() => {}) }, NOCHMAL)
}
