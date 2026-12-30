// Backing up, a job on the server followed by polling: its progress on the pages „Postfächer“ and „Backup“ and what came of it, and the state of every
// account for whoever shows it (postfaecher.js, uebersicht.js).
import {
  $, el, api, melde, guard, beschaeftigt, stand, setzeStand, laeuft, belegt, kontoName, tresorHinweis, speicher, zahl, mails, uhrzeit, dauer,
} from './gemeinsam.js'
import { beimZeigen } from './navigation.js'
import { loeschSatz } from './loeschfrist.js'

let backup = null // GET /api/backup/status
let laufTimer = null

/** The state of all accounts as last read, null before that; beiBackup: fn runs whenever it was read anew */
export const backupStand = () => backup
const hoerer = []
export const beiBackup = fn => { hoerer.push(fn) }
export const WENIG_FREI = 5 * 1024 ** 3

export async function ladeBackup() {
  backup = await api('/api/backup/status')
  $('#backup-ordner').textContent = backup.dataDir
  $('#backup-ordner').title = `Quelle: ${backup.dataDirSource}`
  for (const fn of hoerer) fn()
}
beimZeigen('archiv/backup', guard(ladeBackup))

// --- Starting
/** The full match of one account (internal/backup/match.go), with „Backup sortieren“ looking through all its mails. Says what came of it, unless that is shown already. */
export async function gleicheAb(name) {
  if (belegt()) return melde('Gerade läuft noch etwas. Danach geht es.')
  const { id } = await api('/api/backup/run', { method: 'POST', body: { accounts: [name], mode: 'voll' } })
  await verfolgeSichern({ id, status: 'running', startedAt: new Date().toISOString(), log: ['Starte …'], accounts: [{ name, status: 'wartet' }], current: { index: 0, total: 1 } })
  const job = stand.sichern
  const a = job.accounts?.[0]
  if (gut(job) && a) melde(`${kontoName(name)}: ${a.match ? abgleichSatz(a.match) : `${kontoErgebnis(a).filter(Boolean).join('')}.`} ${loeschSatz(a.clear, a.match)}`.trim(), !!a.clear?.error)
}

// --- Following it
/** „Info sichert · Konto 1 von 5“, for the overview as well */
export function sicherungText(job) {
  const c = job?.current ?? {}
  const phase = { passwort: 'Passwort wird geholt', sichern: 'wird gesichert', abgleichen: 'alles wird abgeglichen', loeschen: 'alte Mails werden vom Server gelöscht' }[job?.phase] ?? 'startet'
  if (!c.account) return `Sicherung startet${c.total ? ` · ${c.total} ${c.total === 1 ? 'Postfach' : 'Postfächer'}` : ''}`
  return `${kontoName(c.account)}: ${phase}${c.total > 1 ? ` · Postfach ${c.index} von ${c.total}` : ''}`
}

/** The progress stands on both pages, whichever is open */
const anzeigen = ['#pf-sichern', '#bk-lauf'].map((ort, i) => {
  const titel = el('p', { id: `bk-titel-${i}`, attrs: { 'aria-live': 'polite' } })
  const abbrechen = el('button', { type: 'button' }, 'Abbrechen')
  const balken = el('progress', { max: 1, attrs: { 'aria-labelledby': titel.id } })
  const n = el('span')
  const zeit = el('span')
  const tresor = el('p', { className: 'warnung', hidden: true })
  const log = el('pre')
  const box = el('div', { className: 'fortschritt', hidden: true },
    el('div', { className: 'fortschritt-kopf' }, titel, abbrechen), balken, el('p', { className: 'laufzeit' }, n, ' ', zeit), tresor,
    el('details', { className: 'protokoll' }, el('summary', {}, 'Protokoll'), log))
  abbrechen.addEventListener('click', guard(async () => {
    await beschaeftigt(abbrechen, 'Breche ab …', () => api('/api/backup/cancel', { method: 'POST' }))
    for (const a of anzeigen) Object.assign(a.abbrechen, { disabled: true, textContent: 'Wird abgebrochen …' })
  }))
  $(ort).append(box)
  return { box, titel, abbrechen, balken, n, zeit, tresor, log }
})

function zeigeFortschritt() {
  const job = stand.sichern
  const m = job.current?.mail
  const text = `${job.agent ? `${job.agent} holt neue Mails · ` : ''}${sicherungText(job)}`
  for (const a of anzeigen) {
    if (a.titel.textContent !== text) a.titel.textContent = text // read aloud, so only once
    if (m?.total) { a.balken.max = m.total; a.balken.value = m.index } else a.balken.removeAttribute('value')
    a.n.textContent = m?.total ? `Mail ${zahl(m.index)} von ${zahl(m.total)}.` : job.phase === 'sichern' ? 'Suche Mails …' : ''
    if (!job.log) continue
    const unten = a.log.scrollTop + a.log.clientHeight >= a.log.scrollHeight - 8
    a.log.textContent = job.log.join('\n')
    if (unten) a.log.scrollTop = a.log.scrollHeight
  }
}

function tick() {
  const job = stand.sichern
  const s = Math.max(0, Math.floor((Date.now() - new Date(job.startedAt).getTime()) / 1000))
  const hinweis = tresorHinweis(job)
  for (const a of anzeigen) {
    a.zeit.textContent = `Läuft seit ${dauer(s)}.`
    a.tresor.textContent = hinweis
    a.tresor.hidden = !hinweis
  }
}

/** Follows a backup until it ends and shows its result */
export async function verfolgeSichern(job) {
  speicher.set('mt-backup-job', job.id)
  $('#pf-ergebnis').replaceChildren()
  for (const a of anzeigen) {
    a.box.hidden = false
    Object.assign(a.abbrechen, { disabled: false, textContent: 'Abbrechen' })
  }
  if (!backup) await guard(ladeBackup)()
  setzeStand('sichern', job)
  zeigeFortschritt()
  clearInterval(laufTimer)
  tick()
  laufTimer = setInterval(tick, 1000)
  try {
    while (laeuft('sichern')) {
      await new Promise(r => setTimeout(r, 1000))
      setzeStand('sichern', await api('/api/backup/job', { abfrage: true }))
      zeigeFortschritt()
    }
  } finally {
    clearInterval(laufTimer)
    for (const a of anzeigen) a.box.hidden = true
    if (laeuft('sichern')) setzeStand('sichern', { ...stand.sichern, status: 'unbekannt' })
  }
  zeigeEnde(stand.sichern)
  await guard(ladeBackup)()
}

// --- What came of it
/** How a backup of several accounts ended: { titel, art (ok, teil, fehler) } */
export function sicherungEnde(job) {
  const konten = job.accounts ?? []
  const ok = konten.filter(a => a.status === 'ok')
  const fehler = konten.filter(a => a.status === 'fehler')
  return {
    titel: job.status === 'error' ? `Sicherung abgebrochen: ${job.error}`
      : job.status === 'cancelled' ? `Sicherung abgebrochen. ${ok.length ? `${ok.length} von ${konten.length} Postfächern fertig gesichert.` : 'Kein Postfach fertig gesichert.'}`
        : fehler.length ? `${ok.length} von ${konten.length} Postfächern gesichert, ${fehler.length} mit Fehler.`
          : konten.length === 1 ? `Fertig: ${kontoName(konten[0].name)} gesichert.` : `Fertig: alle ${konten.length} Postfächer gesichert.`,
    art: job.status === 'error' || (fehler.length && !ok.length) ? 'fehler' : fehler.length || job.status === 'cancelled' ? 'teil' : 'ok',
  }
}

/** What the full match of an account came to, as a sentence */
export function abgleichSatz(m) {
  if (m.missing) return `Auf dem Server fehlen ${zahl(m.missing.n)} von ${mails(m.missing.of)}. Verschoben ist nichts, Mail-Tools fragt dich vorher.`
  if (m.preview) return `${mails(m.preview.moves)} ${m.preview.moves === 1 ? 'liegt' : 'liegen'} im Backup anders als im Postfach. Verschoben ist noch nichts, Mail-Tools fragt dich vorher.`
  if (m.error) return `Nicht ganz abgeglichen: ${m.error}`
  const alle = m.vanished > 0 && m.aside === m.vanished // else some of them were in trash or spam, where they stay
  const teile = [m.moved && `${mails(m.moved)} im Backup verschoben wie im Postfach`,
    alle ? `${mails(m.vanished)} nicht mehr im Postfach und jetzt im Backup unter „Auf dem Server gelöscht“` : m.vanished && `${mails(m.vanished)} nicht mehr im Postfach`,
    !alle && m.aside && `${zahl(m.aside)} davon jetzt im Backup unter „Auf dem Server gelöscht“`,
    m.failed && `${mails(m.failed)} ließen sich nicht verschieben`].filter(Boolean)
  return `Alles abgeglichen${teile.length ? `: ${teile.join(', ')}` : ''}.`
}

/** What a backup did in one account: words, or an element with what went wrong */
function kontoErgebnis(a) {
  if (a.status === 'ok') {
    return [a.found ? `${zahl(a.saved)} von ${mails(a.found)} gesichert` : 'nichts Neues', a.duplicates > 0 ? `, davon ${zahl(a.duplicates)} schon aus anderen Ordnern vorhanden` : '',
      a.followed ? `, ${zahl(a.followed)} im Backup verschoben wie im Postfach` : '', a.filed ? `, ${zahl(a.filed)} nach deinen Regeln einsortiert` : '',
      a.unsaved ? `, ${zahl(a.unsaved)} nicht gespeichert` : '', a.match ? `. ${abgleichSatz(a.match)}` : '']
  }
  if (a.status === 'fehler') return [el('span', { className: 'gefahr-text' }, a.error ?? 'Fehler')]
  if (a.status === 'abgebrochen') return [a.found ? `abgebrochen nach ${zahl(a.saved)} von ${mails(a.found)}` : 'nicht gesichert (abgebrochen)']
  return [a.status]
}

const ungespeichert = job => (job.accounts ?? []).some(a => a.unsaved)
/** Did everything go well, so that the rows of the mailboxes say all there is? */
const gut = job => sicherungEnde(job).art === 'ok' && !ungespeichert(job)

/** The result in full, with the log, where something went wrong. A run (kurz.js) says that itself, only not which mails could not be saved. */
function zeigeEnde(job) {
  speicher.set('mt-backup-job', null)
  if (gut(job) || laeuft('kurz') && !ungespeichert(job)) return
  const { titel, art } = sicherungEnde(job)
  $('#pf-ergebnis').replaceChildren(el('div', { className: `ergebnis ${ungespeichert(job) && art === 'ok' ? 'teil' : art}` },
    el('p', {}, el('strong', {}, titel), job.finishedAt ? ` (${uhrzeit(job.finishedAt)})` : ''),
    el('ul', {}, (job.accounts ?? []).map(a => el('li', {}, el('strong', {}, kontoName(a.name)), ': ', kontoErgebnis(a), a.clear ? ` ${loeschSatz(a.clear, a.match)}` : ''))),
    job.log?.length ? el('details', { className: 'protokoll' }, el('summary', {}, 'Protokoll'), el('pre', {}, job.log.join('\n'))) : ''))
}

/** At the start: take up a backup that runs, or show the result of one that ended while the page was closed */
export async function starteSichern() {
  const job = await api('/api/backup/job')
  const vorher = speicher.get('mt-backup-job')
  if (job.status === 'idle') {
    if (vorher) {
      speicher.set('mt-backup-job', null)
      melde('Die letzte Sicherung ging verloren (Mail-Tools wurde neu gestartet). Den Stand je Postfach zeigt „Postfächer“.', true)
    }
    return
  }
  if (job.status === 'running') return verfolgeSichern(job)
  if (vorher === job.id) zeigeEnde(job)
}
