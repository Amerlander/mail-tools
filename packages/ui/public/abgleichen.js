// The view „Backup und Postfach vergleichen“ of the page „Postfächer“: which mails of an account the backup has in another folder than the server
// (internal/server/abgleich.go), and moving them in the backup. It is opened from the question of a mailbox (abgleichfrage.js) and after its method was changed
// (postfaecher.js). What needs no question, the full match does as a backup run (sichern.js); all runs stand under „Frühere Läufe“ (sortieren.js), with undo.
import { HIER, setzeSicht, sieht } from './sicht.js'
import {
  $, el, api, melde, guard, aktion, beschaeftigt, bestaetige, stand, setzeStand, beiStand, laeuft, belegt, kontoName, tresorHinweis,
  speicher, zahl, mails, uhrzeit, dauer, fokusRetten, sanft,
} from './gemeinsam.js'
import { ordnerWort } from './bausteine.js'
import { beimZeigen, geheZu, merkeAngaben } from './navigation.js'
import { ladeBackup } from './sichern.js'
import { mailListen } from './mailliste.js'
import { folgeJob } from './nachsortieren.js'
import { neuSortierenAdresse } from './neusortieren.js'
import { laeufeNeu } from './sortieren.js'
import { ordnerVergleich, wechselSatz } from './vergleich.js'

let konto = '' // whose comparison this is, '' before the first
let vorschau = null // { dryRunId, at, expiresAt, zahlen (the result of the job), mails }
let laufTimer = null
let ablaufTimer = null
const hoerer = []

/** The comparison that waits for a decision: { account, moves }, null without one; beiAbgleich: fn runs whenever that may have changed */
export const abgleichBereit = () => (vorschau?.zahlen.moves && Date.now() < vorschau.expiresAt ? { account: vorschau.zahlen.account, moves: vorschau.zahlen.moves } : null)
export const beiAbgleich = fn => { hoerer.push(fn) }

/** The job of this view, null while there is none: taking back a run is shown at the list of runs */
const hier = () => (laeuft('abgleichen') ? stand.abgleichen : null)

/** Is the mailbox of the account sorted? */
const postfachSortiert = name => !!stand.konten.accounts.find(k => k.name === name)?.sorter.enabled

// Without a comparison there is nothing to see here: reloading the page comes before starteAbgleichen knows of one
let gewollt = false
beimZeigen(HIER, () => {
  if (!sieht('abgleich') || konto) return
  gewollt = true
  merkeAngaben('')
  setzeSicht('liste')
})

function leere() {
  vorschau = null
  $('#pa-ergebnis').replaceChildren()
}

function aktualisiereKnoepfe() {
  const job = hier()
  $('#t-abgleich').textContent = konto ? `${kontoName(konto)}: Backup und Postfach vergleichen` : 'Backup und Postfach vergleichen'
  $('#pa-start').hidden = !konto || !!job
  $('#pa-start').disabled = belegt()
  for (const fn of hoerer) fn()

  clearTimeout(ablaufTimer)
  $('#pa-aktion').hidden = !vorschau?.zahlen.moves || !!job
  if ($('#pa-aktion').hidden) return
  const abgelaufen = Date.now() >= vorschau.expiresAt
  $('#pa-anwenden').textContent = `${mails(vorschau.zahlen.moves)} im Backup verschieben`
  $('#pa-anwenden').disabled = belegt() || abgelaufen
  $('#pa-status').className = abgelaufen ? 'warnung' : 'hinweis'
  $('#pa-status').textContent = !abgelaufen ? `Gültig bis ${uhrzeit(vorschau.expiresAt)}. Danach unter „Frühere Läufe“ rückgängig machbar.`
    : 'Der Vergleich ist älter als 60 Minuten: bitte neu vergleichen.'
  if (!abgelaufen) ablaufTimer = setTimeout(aktualisiereKnoepfe, vorschau.expiresAt - Date.now() + 500)
}

beiStand((teil) => {
  if (teil === 'nachsortieren' && laeuft(teil) && stand.nachsortieren.kind === 'undo') leere() // moves mails in the backup: what was worked out is over
  if (teil === 'sichern' && !laeuft(teil) && vorschau && !hier() && ueberholt(stand.sichern)) leere()
  aktualisiereKnoepfe()
})

/** Has the full match of this backup run moved the mails of the comparison shown, or found others? */
const ueberholt = job => job.finishedAt && new Date(job.finishedAt) > vorschau.at && job.accounts?.some(a => a.name === vorschau.zahlen.account && a.match)

// --- A job
$('#pa-start').addEventListener('click', aktion(() => starteVergleich(konto)))
async function starteVergleich(account) {
  const { id } = await api('/api/backup/compare', { method: 'POST', body: { account } })
  await verfolge({ id, compare: true, kind: 'compare', status: 'running', phase: 'passwort', account, startedAt: new Date().toISOString() })
}
/** Shows what the match would move in this account, and compares first unless that has just been done */
export async function vergleicheKonto(account) {
  if (belegt()) return melde('Gerade läuft noch etwas. Danach geht es.')
  const da = vorschau?.zahlen.account === account && Date.now() < vorschau.expiresAt
  if (!da) leere()
  konto = account
  aktualisiereKnoepfe()
  geheZu(HIER, 'abgleich')
  if (!da) await starteVergleich(account)
}
$('#pa-abbrechen').addEventListener('click', guard(async () => {
  await beschaeftigt($('#pa-abbrechen'), 'Breche ab …', () => api('/api/backup/resort/cancel', { method: 'POST' }))
  Object.assign($('#pa-abbrechen'), { disabled: true, textContent: 'Wird abgebrochen …' })
}))
$('#pa-anwenden').addEventListener('click', aktion(async () => {
  const v = vorschau
  const z = v.zahlen
  const ja = await bestaetige({
    titel: `${mails(z.moves)} im Backup verschieben?`,
    zeilen: [
      el('ul', {}, el('li', {}, `Postfach: ${kontoName(z.account)}`), ...abseits(z).map(t => el('li', {}, t)),
        z.back ? el('li', {}, `Davon zurück in den ursprünglichen Ordner: ${zahl(z.back)}`) : ''),
      'Nur im Backup auf diesem Rechner: Dein Postfach ändert sich nicht, gelöscht wird nichts. Der Lauf lässt sich danach rückgängig machen.',
    ],
    ok: `${mails(z.moves)} verschieben`,
  })
  if (!ja || vorschau !== v) return
  const { id } = await api('/api/backup/resort/apply', { method: 'POST', body: { dryRunId: v.dryRunId } })
  await verfolge({ id, compare: true, kind: 'apply', status: 'running', account: z.account, startedAt: new Date().toISOString() })
}))

function zeigeFortschritt() {
  const job = hier()
  if (!job) return
  const titel = job.kind === 'apply' ? 'verschiebe Mails im Backup' : {
    passwort: 'Passwort wird geholt', verbinden: 'verbinde mit dem Server', pruefen: 'lese die Ordner auf dem Server', vergleichen: 'sehe die Mails durch, die woanders liegen',
  }[job.phase] ?? 'startet'
  $('#pa-titel').textContent = `${kontoName(job.account)}: ${titel}`
  const balken = $('#pa-balken')
  const p = job.progress ?? job.current
  if (job.phase === 'pruefen' && p) {
    balken.max = p.folders; balken.value = p.foldersDone + (p.total ? p.done / p.total : 0)
    $('#pa-zahl').textContent = `Ordner ${zahl(p.foldersDone + 1)} von ${zahl(p.folders)}, „${p.folder}“: ${zahl(p.done)} von ${mails(p.total)}.`
  } else if (p?.total) {
    balken.max = p.total; balken.value = p.done
    $('#pa-zahl').textContent = `${zahl(p.done)} von ${mails(p.total)}.`
  } else {
    balken.removeAttribute('value')
    $('#pa-zahl').textContent = ''
  }
}

function tick() {
  const job = hier()
  if (!job) return
  $('#pa-laufzeit').textContent = `Läuft seit ${dauer(Math.max(0, Math.floor((Date.now() - new Date(job.startedAt).getTime()) / 1000)))}.`
  const hinweis = job.kind === 'compare' ? tresorHinweis(job) : ''
  $('#pa-tresor').textContent = hinweis
  $('#pa-tresor').hidden = !hinweis
}

/** Follows a job to its end and shows what came of it */
async function verfolge(job) {
  speicher.set('mt-abgleich-job', job.id)
  konto = job.account
  leere()
  $('#pa-fortschritt').hidden = false
  Object.assign($('#pa-abbrechen'), { disabled: false, textContent: 'Abbrechen' })
  const lauf = folgeJob(job, zeigeFortschritt)
  if (sieht('abgleich')) {
    fokusRetten($('#pa-fortschritt')) // the button just pressed is disabled now
    $('#pa-fortschritt').scrollIntoView({ block: 'nearest', behavior: sanft() })
  }
  clearInterval(laufTimer)
  tick()
  laufTimer = setInterval(tick, 1000)
  let ende
  try {
    ende = await lauf
  } finally {
    clearInterval(laufTimer)
    $('#pa-fortschritt').hidden = true
  }
  await zeigeEnde(ende)
  if (sieht('abgleich')) fokusRetten($('#pa-ergebnis'))
}

const kasten = (art, titel, ...inhalt) => el('div', { className: `ergebnis ${art}` }, el('p', {}, el('strong', {}, titel)), ...inhalt)

async function zeigeEnde(job) {
  speicher.set('mt-abgleich-job', null)
  const out = $('#pa-ergebnis')
  const r = job.results?.[0]
  konto = job.account
  guard(ladeBackup)() // whether everything is matched
  if (job.kind === 'apply') {
    out.replaceChildren(angewendet(job, r))
    return laeufeNeu()
  }
  if (job.status !== 'done' || !r) {
    out.replaceChildren(job.status === 'error'
      ? kasten('fehler', `Vergleich gescheitert: ${job.error}`, el('p', {}, 'Es wurde nichts verschoben.'))
      : kasten('teil', 'Vergleich abgebrochen, nichts verschoben.'))
    return aktualisiereKnoepfe()
  }
  let v = null
  if (job.dryRunId) {
    try {
      v = await api(`/api/backup/resort/plan/${job.dryRunId}`)
    } catch (e) {
      if (!hier() && e.status === 404) return // applied or gone meanwhile
      throw e
    }
    vorschau = { dryRunId: job.dryRunId, at: new Date(job.finishedAt), expiresAt: new Date(job.expiresAt).getTime(), zahlen: r, mails: v.accounts[0].mails }
  }
  $('#pa-ergebnis').replaceChildren(...vergleich(r, v))
  aktualisiereKnoepfe()
}

/** The moves into and out of trash and spam, in words */
const abseits = z => [
  z.toTrash && `In den Papierkorb: ${zahl(z.toTrash)}`, z.fromTrash && `Aus dem Papierkorb: ${zahl(z.fromTrash)}`,
  z.toSpam && `In den Spam: ${zahl(z.toSpam)}`, z.fromSpam && `Aus dem Spam: ${zahl(z.fromSpam)}`,
].filter(Boolean)

const satz = (n, v) => el('p', { className: 'ab-satz' }, ...(n ? wechselSatz(n, v?.created ?? 0) : [el('strong', {}, 'Nichts zu verschieben.')]))
const tabelle = v => (v?.folders.length ? [ordnerVergleich(v.folders, mailsVonOrdner).element, el('p', { className: 'hinweis lesebreite' }, 'Ein Klick auf einen Ordner zeigt die Mails.')] : [])

function vergleich(r, v) {
  const seite = abseits(r)
  if (r.tooMany) {
    return [kasten('teil', `Auf dem Server fehlen auf einmal ${zahl(r.tooMany.n)} von ${mails(r.tooMany.of)}.`,
      el('p', {}, 'Verschoben wird erst, wenn du die Frage dazu beantwortet hast. ', el('a', { href: `#${HIER}?${new URLSearchParams({ konto: r.account })}` }, 'Zur Frage')))]
  }
  return [satz(r.moves, v), seite.length ? el('p', {}, seite.join(' · ')) : '', regelHinweis(r), ...tabelle(v), ...bleiben(r)]
}

/** Where the server lies behind the rules, comparing carries that into the backup */
function regelHinweis(r) {
  if (!r.moves || !r.resorted) return ''
  return el('div', { className: 'ergebnis teil' },
    el('p', {}, el('strong', {}, `${mails(r.resorted)} ${r.resorted === 1 ? 'geht' : 'gehen'} dorthin zurück, wo sie vor dem Sortieren ${r.resorted === 1 ? 'lag' : 'lagen'}.`)),
    postfachSortiert(r.account)
      ? el('p', {}, 'Sie sind nur im Backup nach den Regeln einsortiert, auf dem Server nicht. Soll es nach den Regeln gehen, dann statt des Abgleichs: ',
        el('a', { href: neuSortierenAdresse(r.account) }, 'Neu sortieren …'))
      : el('p', {}, 'Du hast sie im Backup nach den Regeln sortiert, dein Postfach sortiert Mail-Tools nicht. Sollen sie im Backup so bleiben, verschiebe hier nichts.'))
}

function bleiben(r) {
  const eine = (n, eins, viele) => n > 0 && el('li', {}, `${mails(n)} ${n === 1 ? eins : viele}`)
  const zeilen = [
    eine(r.several, 'liegt auf dem Server in mehreren Ordnern, bei Gmail mit mehreren Labels.', 'liegen auf dem Server in mehreren Ordnern, bei Gmail mit mehreren Labels.'),
    eine(r.archived, 'liegt dort nur in „Alle Nachrichten“ oder einer anderen Sammelansicht.', 'liegen dort nur in „Alle Nachrichten“ oder einer anderen Sammelansicht.'),
    eine(r.gone, 'ist nicht mehr auf dem Server.', 'sind nicht mehr auf dem Server.'),
    eine(r.cold, 'liegt nur noch in der zweiten Kopie und behält dort ihren Ordner.', 'liegen nur noch in der zweiten Kopie und behalten dort ihren Ordner.'),
    eine(r.restored, 'liegt auf dem Server in einem Ordner „Wiederhergestellt …“.', 'liegen auf dem Server in einem Ordner „Wiederhergestellt …“.'),
    eine(r.drafts + r.versions, 'ist ein Entwurf oder liegt auf dem Server in einer anderen Fassung.', 'sind Entwürfe oder liegen auf dem Server in einer anderen Fassung.'),
    eine(r.later, 'wurde gerade sortiert, das Backup folgt von selbst.', 'wurden gerade sortiert, das Backup folgt von selbst.'),
  ].filter(Boolean)
  const n = r.several + r.archived + r.gone + r.cold + r.restored + r.drafts + r.versions + r.later
  return [
    r.right ? el('p', {}, `${mails(r.right)} ${r.right === 1 ? 'liegt' : 'liegen'} schon im richtigen Ordner.`) : '',
    n ? el('details', { className: 'zahlen' }, el('summary', {}, `${mails(n)} ${n === 1 ? 'bleibt' : 'bleiben'} außerdem, wo ${n === 1 ? 'sie ist' : 'sie sind'}`), el('ul', {}, zeilen)) : '',
  ]
}

function mailsVonOrdner(ordner) {
  const listen = mailListen()
  const gruppen = [
    ['Kommt dazu', vorschau.mails.filter(m => m.folder === ordner)],
    ['Geht weg', vorschau.mails.filter(m => m.source === ordner).map(m => ({ ...m, source: '', hinweis: `nach ${ordnerWort(m.folder)}` }))],
  ].filter(([, liste]) => liste.length)
  return [listen.filter(gruppen.reduce((n, [, liste]) => n + liste.length, 0)), ...gruppen.map(([titel, liste]) => listen.gruppe({ titel, ordner, konto: vorschau.zahlen.account, mails: liste }))]
}

function angewendet(job, r) {
  if (!r) return kasten(job.status === 'error' ? 'fehler' : 'teil', job.status === 'error' ? `Verschieben abgebrochen: ${job.error}` : 'Abgebrochen, nichts verschoben.')
  const fehlend = r.skippedMissing + r.skippedChanged + r.failed
  const teile = [
    r.sorted && `${mails(r.sorted)} seit dem Vergleich auf dem Server sortiert, das Backup ist dem schon gefolgt`,
    r.skippedCold && `${zahl(r.skippedCold)} übersprungen (nur noch in der zweiten Kopie)`,
    fehlend && `${zahl(fehlend)} übersprungen (seit dem Vergleich verschoben oder gerade geöffnet)`,
  ].filter(Boolean)
  return kasten(job.status === 'error' ? 'fehler' : job.status === 'cancelled' || fehlend ? 'teil' : 'ok',
    job.status === 'error' ? `Verschieben abgebrochen: ${job.error}` : `${job.status === 'cancelled' ? 'Abgebrochen' : 'Fertig'}: ${zahl(r.moved)} von ${mails(r.planned + (r.sorted ?? 0))} im Backup verschoben.`,
    teile.length ? el('ul', {}, teile.map(t => el('li', {}, t))) : '')
}

/** At the start: take up a job that runs, or show what can still be applied */
export async function starteAbgleichen() {
  const job = await api('/api/backup/resort/job')
  const vorher = speicher.get('mt-abgleich-job')
  const zurueck = () => { if (gewollt && sieht('liste')) geheZu(HIER, 'abgleich') } // the page was loaded anew at this view
  if (job.status === 'idle') {
    if (!vorher) return
    speicher.set('mt-abgleich-job', null)
    return melde('Der Vorgang im Backup brach ab, weil Mail-Tools neu gestartet wurde. Was schon verschoben ist, steht unter „Postfächer“ bei den früheren Läufen.', true)
  }
  if (job.kind === 'undo') return job.status === 'running' ? void await folgeJob(job) : undefined
  if (job.status === 'running') {
    konto = job.account
    zurueck()
    return verfolge(job)
  }
  setzeStand('abgleichen', job)
  if (vorher !== job.id && !(job.kind !== 'apply' && job.dryRunId && Date.now() < new Date(job.expiresAt))) return
  await zeigeEnde(job)
  zurueck()
}
