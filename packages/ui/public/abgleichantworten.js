// The answers to the questions of the full match (abgleichfrage.js), from the click until they are carried out (internal/server/abgleichantworten.go). All of
// them can be given right after one another: the server does them in their order, and this follows it.
import { api, guard, laeuft } from './gemeinsam.js'
import { verfolgeSichern } from './sichern.js'
import { postfachStaende } from './leiste.js'

let vomServer = [] // GET /api/backup/match/answers
const unterwegs = new Map() // account -> an answer the server has not listed yet; angekommen: it has it
const gesehen = new Set() // accounts whose answer was open while this page was: only of those the result is shown
let folgt = false

const hoerer = []
const fertige = []
/** fn runs whenever something changed; nachAntwort: once answers were carried out, so that what they asked about can be read anew */
export const beiAntworten = fn => { hoerer.push(fn) }
export const nachAntwort = fn => { fertige.push(fn) }

const alle = () => [...vomServer.filter(a => !unterwegs.has(a.account)), ...unterwegs.values()]
/** What became of the answer for this mailbox: { answer, n, state: waiting, running or done, match, error, cancelled }, or undefined */
export const antwortVon = account => alle().find(a => a.account === account && (a.state !== 'done' || gesehen.has(account)))
/** Is the backup that runs one for an answer? It stays that until its end, also when the server has the result before this page knows that it is over. */
export function antwortLaeuft() {
  if (!laeuft('sichern') || laeuft('kurz')) fuerAntwort = false
  else if (alle().some(a => a.state === 'running')) fuerAntwort = true
  return fuerAntwort
}
let fuerAntwort = false
export const antwortKonten = () => alle().map(a => a.account).filter(antwortVon)
/** The questions of a list without those that are being answered. The page keeps only these: once an answer is carried out, its question would else be back
 *  until the list was read anew. */
export const offeneFragen = fragen => fragen.filter(f => !alle().some(a => a.account === f.account && a.state !== 'done'))

let gemeldet = ''
function sage() {
  for (const a of alle()) if (a.state !== 'done') gesehen.add(a.account)
  const s = postfachStaende()
  if (s) s.matches = offeneFragen(s.matches)
  const neu = JSON.stringify([alle(), [...gesehen]])
  if (neu === gemeldet) return
  gemeldet = neu
  for (const fn of hoerer) fn()
}

/** The results have been seen: whoever comes back to a page does not find them again */
export function vergissFertige() {
  for (const a of vomServer) if (a.state === 'done') gesehen.delete(a.account)
  sage()
}

/** n: the mails the question was about */
export async function beantworte(account, answer, n) {
  const a = { account, answer, n, state: 'waiting' }
  unterwegs.set(account, a)
  sage()
  try {
    await api('/api/backup/match/answer', { method: 'POST', body: { account, answer } })
    a.angekommen = true
  } catch (e) {
    unterwegs.delete(account)
    gesehen.delete(account)
    sage()
    for (const fn of fertige) fn() // the question is there again
    throw e
  }
  guard(folge)()
}

/** Follows the answers until all are carried out, also those given in another window */
async function folge() {
  if (folgt) return
  folgt = true
  try {
    for (;;) {
      const da = [...unterwegs.values()].filter(a => a.angekommen)
      const vorher = new Set(alle().filter(a => a.state !== 'done').map(a => a.account))
      vomServer = await api('/api/backup/match/answers', { abfrage: true })
      for (const a of da) if (unterwegs.get(a.account) === a) unterwegs.delete(a.account)
      sage()
      if (alle().some(a => a.state === 'done' && vorher.has(a.account))) for (const fn of fertige) fn()
      if (alle().every(a => a.state === 'done')) return
      if (alle().some(a => a.state === 'running') && !laeuft('sichern') && !laeuft('kurz')) {
        const job = await api('/api/backup/job', { abfrage: true })
        if (job.status === 'running') guard(verfolgeSichern)(job)
      }
      await new Promise(r => setTimeout(r, 600))
    }
  } finally {
    folgt = false
  }
}
guard(folge)() // some may still be open from before the page was loaded
