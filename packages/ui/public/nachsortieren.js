// What moves mails in the backup alone (internal/server/backup.go, abgleich.go): following such a job, and taking back a run, for the
// comparison of backup and mailbox (abgleichen.js) and the runs under „Postfächer“ (sortieren.js).
import { $, el, api, melde, bestaetige, stand, setzeStand, beiStand, laeuft, belegt, kontoName, zahl, mails, wann, sanft } from './gemeinsam.js'
import { laeufeNeu } from './sortieren.js'

/** Follows a job to its end, calls zeige whenever it says something new, and returns it as it ended */
export async function folgeJob(job, zeige = () => {}) {
  const teil = job.compare ? 'abgleichen' : 'nachsortieren'
  setzeStand(teil, job)
  zeige()
  try {
    while (laeuft(teil)) {
      await new Promise(r => setTimeout(r, 700))
      setzeStand(teil, await api('/api/backup/resort/job', { abfrage: true }))
      zeige()
    }
  } finally {
    if (laeuft(teil)) setzeStand(teil, { ...stand[teil], status: 'unbekannt' })
  }
  return stand[teil]
}

beiStand(() => {
  const zurueck = laeuft('nachsortieren') && stand.nachsortieren.kind === 'undo'
  for (const p of document.querySelectorAll('[data-rs-zurueck]')) p.hidden = !zurueck // at both lists of runs
  for (const b of document.querySelectorAll('[data-rs-undo]')) b.disabled = belegt()
})

/** Asks once, then takes back these runs ([{ account, runId, moved, compare (abgleichen.js) }]) one after the other, only in the backup */
export async function macheImBackupRueckgaengig(runs) {
  runs = runs.toSorted((a, b) => (a.runId < b.runId ? 1 : -1)) // the newest first, so that a mail moved twice gets back to where it was at first
  const konten = [...new Set(runs.map(r => r.account))]
  const zeilen = konten.length === runs.length ? runs.map(r => `${kontoName(r.account)}: ${mails(r.moved)}, verschoben ${wann(r.runId)}`)
    : konten.map(k => `${kontoName(k)}: ${mails(runs.filter(r => r.account === k).reduce((s, r) => s + r.moved, 0))}`) // those of a day
  const ja = await bestaetige({
    titel: 'Im Backup rückgängig machen?',
    zeilen: [
      zeilen.length === 1 ? `${zeilen[0]}.` : el('ul', {}, zeilen.map(z => el('li', {}, z))),
      'Die Mails gehen im Backup an ihren vorigen Platz zurück. Was ein späterer Lauf weiterverschoben hat, bleibt dort. Der Mailserver ändert sich nicht.',
      ...(runs.some(r => r.compare) ? ['Erst ein neuer Abgleich legt sie wieder dorthin, wo sie auf dem Server liegen.'] : []),
    ],
    ok: 'Rückgängig machen',
  })
  if (!ja) return
  const fertig = new Map() // account -> { total, restored, cold } of its runs so far
  const gesagt = () => [...fertig].map(([account, r]) => `${kontoName(account)}: ${zahl(r.restored)} von ${mails(r.total)} im Backup zurückgeschoben.${r.cold
    ? ` ${mails(r.cold)} ${r.cold === 1 ? 'liegt' : 'liegen'} nur noch in der zweiten Kopie und ${r.cold === 1 ? 'bleibt' : 'bleiben'} dort, wo ${r.cold === 1 ? 'sie ist' : 'sie sind'}.` : ''}${r.restored + r.cold < r.total
    ? ' Die übrigen hat ein späterer Lauf weiterverschoben, sie bleiben dort.' : ''}`)
  for (const { account, runId } of runs) {
    const { id } = await api('/api/backup/resort/undo', { method: 'POST', body: { account, runId } })
    const job = await folgeJob({ id, status: 'running', kind: 'undo', startedAt: new Date().toISOString() })
    if (job.status === 'error') return melde([...gesagt(), `${kontoName(account)}: Rückgängig machen gescheitert: ${job.error}`].join(' '), true)
    for (const r of job.results ?? []) {
      const bisher = fertig.get(r.account) ?? { total: 0, restored: 0, cold: 0 }
      fertig.set(r.account, { total: bisher.total + r.total, restored: bisher.restored + r.restored, cold: bisher.cold + (r.cold ?? 0) })
    }
  }
  await laeufeNeu()
  melde(gesagt().join(' '))
  $('#meldung').scrollIntoView({ block: 'nearest', behavior: sanft() }) // the button may be far down in the list
}
