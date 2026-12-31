// What the rules have sorted so far, for the view „Regeln“: how many mails each one, and in its details which. The numbers come
// from the log of the runs (internal/server/regelmails.go), the mails of a rule when it is opened.
import { el, api, kontoName, mails, tagLang } from './gemeinsam.js'
import { mailListen } from './mailliste.js'
import { korrekturFeld, korrekturImFenster } from './korrektur.js'

let zahlen = null // { since, rules: { id: { account: n } } }, null if they could not be loaded

/** Loads the numbers and says in box what they cover */
export async function ladeZahlen(box) {
  let text
  try {
    zahlen = await api('/api/regeln/sortiert')
    text = zahlen.since ? `Die Zahlen an den Regeln reichen bis zum ${tagLang(zahlen.since)} zurück, so weit wie das Protokoll der Läufe. Jede Mail zählt bei der Regel, die sie zuletzt sortiert hat. Rückgängig gemachte Läufe zählen nicht.` : ''
  } catch (e) {
    zahlen = null
    text = `Wie viele Mails die Regeln sortiert haben, ist gerade nicht bekannt: ${e.message}`
  }
  box.textContent = text
  box.hidden = !text
}

/** How many mails the rule sorted, konto: only those of this account. null: not known */
export function sortiert(id, konto = '') {
  if (!zahlen) return null
  const je = zahlen.rules[id] ?? {}
  return konto ? je[konto] ?? 0 : Object.values(je).reduce((s, n) => s + n, 0)
}

/** The number at the head of the details */
export const sortiertText = n => (n ? el('strong', {}, `${mails(n)} sortiert`) : 'Noch keine Mail sortiert')

/** The mails of the rule as they are to stand in details, loaded when these are opened for the first time */
export function regelMails(details, id, konto = '') {
  const box = el('div', { className: 'regel-mails' })
  let geladen = false
  details.addEventListener('toggle', async () => {
    if (!details.open || geladen) return
    geladen = true
    box.replaceChildren(el('p', { attrs: { role: 'status' } }, 'Lade Mails …'))
    try {
      zeige(box, await api(`/api/regeln/sortiert/mails?${new URLSearchParams({ rule: id, account: konto })}`), konto)
    } catch (e) {
      geladen = false // opening it again tries again
      box.replaceChildren(el('p', { className: 'ergebnis fehler', attrs: { role: 'alert' } }, e.message))
    }
  })
  return box
}

function zeige(box, liste, konto) {
  const listen = mailListen()
  const gruppen = new Map() // by account and folder: a rule for several accounts, or whose folder was changed
  for (const m of liste) {
    const k = JSON.stringify([m.account, m.folder])
    if (!gruppen.has(k)) gruppen.set(k, [])
    gruppen.get(k).push(m)
  }
  const mehrere = new Set(liste.map(m => m.account)).size > 1
  box.replaceChildren(
    el('p', {}, `Seit ${tagLang(zahlen.since)}${konto ? ` im Postfach ${kontoName(konto)}` : ''}, zuletzt sortierte zuerst.`),
    listen.filter(liste.length),
    ...[...gruppen.values()].sort((a, b) => b.length - a.length).map(x => listen.gruppe({
      titel: x[0].folder, ordner: x[0].folder, konto: x[0].account, mails: x, hinweis: mehrere ? kontoName(x[0].account) : '',
      feld: m => korrekturFeld(m, null, `sortiert ${tagLang(m.runId)}`), imFenster: korrekturImFenster,
    })))
}
