// The deletion period of a mailbox (internal/backup/clear.go): what is older goes from the server and stays in the backup. Chosen in the dialog of the method
// (methode.js), which asks here before it is switched on or shortened, with the number of mails from the server. What it did stands in the row of the mailbox
// (postfaecher.js).
import { api, bestaetige, datum, el, mails, zahl, zuletztAm } from './gemeinsam.js'

export const FRISTEN = [12, 24, 36, 60] // months (accounts.ServerMonths)
export const jahre = months => (months === 12 ? '1 Jahr' : `${zahl(months / 12)} Jahre`)

/** What stays on the server */
export const letzte = months => (months === 12 ? 'nur das letzte Jahr' : `nur die letzten ${zahl(months / 12)} Jahre`)

/** Asks the server how many mails would go. signal ends that */
export const zaehleAlte = (k, months, signal) => api(`/api/konten/${encodeURIComponent(k.name)}/alte?months=${months}`, { signal })

/** The question before the period is switched on or shortened: how many mails go at once, and before which date */
export function frageFrist(k, months, { n, before, starred, restored }) {
  const bleiben = [starred && `${mails(starred)} mit Stern`, restored && `${mails(restored)}, die du wiederhergestellt hast`].filter(Boolean)
  return bestaetige({
    titel: n ? `${mails(n)} vom Server löschen?` : `Mails älter als ${jahre(months)} vom Server löschen?`,
    zeilen: [
      el('p', {}, el('strong', {}, n ? `Der nächste Lauf löscht in „${k.display}“ ${mails(n)} von vor dem ${datum(before)} endgültig vom Mailserver.`
        : `Gerade gibt es in „${k.display}“ keine Mail von vor dem ${datum(before)}, die gelöscht würde.`)),
      `Danach löscht Mail-Tools dort regelmäßig, was älter als ${jahre(months)} geworden ist.`,
      el('ul', {},
        el('li', {}, 'Im Backup bleiben alle diese Mails, dort findest du sie weiter.'),
        el('li', {}, 'Auf dem Handy und in anderen Mailprogrammen sind sie dann weg.'),
        el('li', {}, 'Gelöscht wird nur, was nachweislich unversehrt im Backup liegt.'),
        bleiben.length ? el('li', {}, `Auf dem Server bleiben außerdem: ${bleiben.join(', ')}.`) : ''),
    ],
    ok: 'Löschen einschalten',
    art: 'gefahr',
  })
}

/** What became of the old mails that stay on the server, '' without any (backup.ClearKept) */
function warumNoch(k = {}) {
  const teile = [
    k.starred && `${zahl(k.starred)} mit Stern`,
    k.restored && `${zahl(k.restored)} wiederhergestellt`,
    k.away && `${zahl(k.away)} nur in der zweiten Kopie, die gerade fehlt`,
    k.unproven && `${zahl(k.unproven)} im Backup nicht nachweislich unversehrt`,
    k.other && `${zahl(k.other)} im Backup nicht gefunden`,
  ].filter(Boolean)
  return teile.length ? `Auf dem Server bleiben: ${teile.join(', ')}.` : ''
}

/** The deletion period in the row of a mailbox: [kind, words, words below] (c: AccountStatus.clear, m: its match) */
export function fristStand(c, m) {
  const { last } = c
  if (c.waits) return ['warn', 'Alte Mails bleiben auf dem Server, bis du die Frage beantwortet hast.', '']
  if (m?.error) return ['warn', 'Alte Mails bleiben auf dem Server, bis der Abgleich wieder gelingt.', '']
  if (last.error) return ['warn', last.n && last.months !== c.months ? 'Noch nicht alle alten Mails vom Server gelöscht' : 'Alte Mails nicht vom Server gelöscht', `${last.error.replace(/\.$/, '')}. Mail-Tools versucht es täglich wieder.`]
  if (last.triedAt) return ['ruhig', 'Löschen auf dem Server abgebrochen', 'Mail-Tools versucht es morgen wieder.']
  if (!last.at || c.due) return ['ruhig', 'Alte Mails löscht der nächste Lauf vom Server', '']
  return ['ok', last.n ? `${zahl(last.n)} alte ${last.n === 1 ? 'Mail' : 'Mails'} vom Server gelöscht: ${zuletztAm(last.at, false)}` : `Keine alten Mails zu löschen: ${zuletztAm(last.at, false)}`, warumNoch(last.kept)]
}

/** What the deletion of a run came to, as a sentence; '' where the match before it says why nothing went (c: JobAccount.clear) */
export function loeschSatz(c, m) {
  if (!c || m?.error || m?.preview || m?.missing) return ''
  if (c.error) return c.n ? `${mails(c.n)} vom Server gelöscht, dann brach es ab: ${c.error}` : `Vom Server nichts gelöscht: ${c.error}`
  return `${c.n ? `${mails(c.n)} von vor dem ${datum(c.before)} vom Server gelöscht.` : 'Vom Server war nichts zu löschen.'} ${warumNoch(c.kept)}`.trim()
}

/** „12 alte Mails vom Server gelöscht“ for the history (server.LaufGeloescht), '' if none */
export const geloeschtText = (liste) => {
  const n = (liste ?? []).reduce((s, x) => s + x.n, 0)
  return n ? `${zahl(n)} alte ${n === 1 ? 'Mail' : 'Mails'} vom Server gelöscht` : ''
}
