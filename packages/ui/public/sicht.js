// The page „Postfächer“ has several views, one at a time ([data-sicht] in postfaecher.html): the list of the mailboxes, the mails of single runs, „Neu sortieren“,
// the comparison of backup and mailbox, and copying mails to another account. The address says which, so the browser's back button leads out of each.
// Whoever fills a view imports this first: it has to be there before the focus or the page goes to something in it.
import { $ } from './gemeinsam.js'
import { beimZeigen, sichtbar } from './navigation.js'

export const HIER = 'postfaecher'

const SICHTEN = {
  run: 'lauf', seit: 'lauf', zeitraum: 'lauf', sortieren: 'sortieren', neu: 'sortieren', ordner: 'sortieren', vergleich: 'sortieren', server: 'sortieren', abgleich: 'abgleich', uebertragen: 'uebertragen', von: 'uebertragen',
}
let offen = 'liste'
/** Is this view on the screen, on the open page? */
export const sieht = name => sichtbar(HIER) && offen === name

export function setzeSicht(name) {
  offen = name
  for (const e of $('#ansicht-postfaecher').querySelectorAll('[data-sicht]')) e.hidden = e.dataset.sicht !== name
}

beimZeigen(HIER, angaben => setzeSicht([...angaben.keys()].map(k => SICHTEN[k]).find(Boolean) ?? 'liste'))
