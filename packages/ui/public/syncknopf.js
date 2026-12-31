// The small button that synchronises one mailbox, or all of them: in its row on „Postfächer“ and in the sidebar. Its arrows turn while that happens.
import { el, aktion, beiStand, belegt, laeuft, melde, stand } from './gemeinsam.js'
import { symbol } from './symbole.js'

let starte = async () => {}
/** kurz.js says how a run starts. It is not imported here: it needs the pages, and the sidebar is part of what they need. */
export const syncStartet = (fn) => { starte = fn }

/** Is this mailbox being synchronised now? konto: its name, '' for all of them */
function dran(konto) {
  if (!laeuft('kurz')) return false
  const nur = stand.kurz.account ?? ''
  return konto === nur || !!konto && !nur && laeuft('sichern') && stand.sichern.current?.account === konto
}

function stelle(knopf) {
  knopf.classList.toggle('dreht', dran(knopf.dataset.sync))
  // Not disabled: that would take the keyboard focus from the button that was just pressed
  knopf.setAttribute('aria-disabled', String(belegt()))
}

/** konto: the name of the mailbox, '' for all of them; name: what the button is called */
export function syncKnopf(konto, name) {
  const knopf = el('button', { type: 'button', className: 'mehr-knopf sync-knopf', title: name, attrs: { 'aria-label': name, 'data-sync': konto } }, symbol('sync'))
  knopf.addEventListener('click', aktion(async () => {
    if (belegt()) return melde('Gerade läuft noch etwas. Danach geht es.')
    await starte(konto)
  }))
  stelle(knopf)
  return knopf
}

beiStand(() => { for (const k of document.querySelectorAll('.sync-knopf')) stelle(k) })
