// A run (internal/server/ablauf.go): save the mails, then sort the mailboxes with „Postfach sortieren“, one after the other and without a
// preview. A job on the server, started from the overview, the page „Postfächer“, the tray or the schedule. Each step is an ordinary job, shown
// there like one started alone; the page stays where it is.
import { api, melde, guard, speicher, stand, setzeStand } from './gemeinsam.js'
import { sichtbar } from './navigation.js'
import { sieht } from './sicht.js'
import { laeufeNeu, nachLauf, verfolgeSortieren } from './sortieren.js'
import { verfolgeSichern } from './sichern.js'
import { syncStartet } from './syncknopf.js'

let folgt = false
let gesehen // id of the last run shown or known; undefined until the start knows the state

const fertig = [] // called after a run ended
export const nachKurz = fn => { fertig.push(fn) }
nachKurz(laeufeNeu)
nachKurz(nachLauf) // a step may end before the page asks for it, so also where its job was not followed

function ende(kj) {
  setzeStand('kurz', kj)
  if (sichtbar('uebersicht') || sieht('liste')) melde('') // the overview and the mailboxes show the result themselves
  else if (kj.message) melde(kj.message, kj.problem)
  for (const fn of fertig) fn(kj)
}

/** Follows the job of a step on the page until it ends */
async function verfolgeSchritt(step) {
  if (step === 'sichern' || step === 'match') return verfolgeSichern(await api('/api/backup/job', { abfrage: true }))
  return verfolgeSortieren(await api('/api/sorter/job', { abfrage: true }))
}

/** Follows the run until it ends */
async function verfolge(kj) {
  if (folgt) return
  folgt = true
  gesehen = kj.id
  try {
    let gezeigt = null
    while (kj.status === 'running') {
      setzeStand('kurz', kj)
      if (kj.jobId && kj.jobId !== gezeigt) {
        gezeigt = kj.jobId
        await verfolgeSchritt(kj.step)
      } else {
        await new Promise(r => setTimeout(r, 700))
      }
      kj = await api('/api/kurz/job', { abfrage: true })
    }
  } finally {
    folgt = false
    if (stand.kurz?.status === 'running') setzeStand('kurz', { ...stand.kurz, status: 'unbekannt' })
  }
  for (const merker of ['mt-job', 'mt-backup-job']) speicher.set(merker, null)
  ende(kj)
}

/** konto: the name of the one account to synchronise, else all of them */
export async function starteKurz(konto) {
  const { id } = await api('/api/kurz/run', { method: 'POST', body: konto ? { account: konto } : undefined })
  await verfolge({ ...await api('/api/kurz/job', { abfrage: true }), id })
}
syncStartet(starteKurz)

/** At the start; true if a run is under way (its steps are followed from here) */
export async function kurzAufgreifen() {
  const kj = await api('/api/kurz/job')
  gesehen = kj.id ?? null // one that ended already is not new
  if (kj.status !== 'running') return false
  guard(verfolge)(kj)
  return true
}

// Started by the tray or the schedule while the page is open: take it up. If it was faster than the next request, at
// least show how it ended.
setInterval(async () => {
  if (folgt || document.hidden || gesehen === undefined) return
  try {
    const kj = await api('/api/kurz/job', { abfrage: true })
    if (kj.status === 'running') return await guard(verfolge)(kj)
    if (kj.id && kj.id !== gesehen) {
      gesehen = kj.id
      ende(kj)
    }
  } catch { /* Server weg: meldet die naechste Aktion */ }
}, 2000)
