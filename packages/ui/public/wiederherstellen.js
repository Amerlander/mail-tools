// Area „Archiv“: put mails from the backup back on the mail server, into a new folder of their own. Chosen by folder in
// the view „Backup“ or mail by mail in the view „Suche“ (suche.js); the confirmation names account, folder and number.
// Either all of them or, after a check of the whole account on the server, only those that are missing there. „Wo fehlt
// etwas?“ checks all folders of the backup at once; its overview stays while one folder after another is restored.
import {
  $, el, api, melde, guard, aktion, beschaeftigt, bestaetige, stand, setzeStand, beiStand, laeuft, belegt, kontoName, tresorHinweis,
  speicher, zahl, mails, uhrzeit, tagLang, dauer, groesse, sanft, knopf, feldFehler, feldOk, fokusRetten,
} from './gemeinsam.js'
import { beimZeigen, geheZu, sichtbar } from './navigation.js'
import { ordnerText } from './mailvorschau.js'

const ANSICHT = 'archiv/backup'
const SUCHE = 'archiv/suche'
const tagAusYmd = s => tagLang(`${s}T00:00:00`)
let laufTimer = null
let ordnerSeq = 0

// --- Choosing a folder of the backup

export function fuelleWiederherstellKonten() {
  const sel = $('#wh-konto')
  const vorher = sel.value
  sel.replaceChildren(...stand.konten.accounts.map(k => el('option', { value: k.name }, k.display)))
  if ([...sel.options].some(o => o.value === vorher)) sel.value = vorher
}

async function ladeOrdner() {
  const konto = $('#wh-konto').value
  const sel = $('#wh-ordner')
  const vorher = sel.dataset.konto === konto ? sel.value : ''
  const seq = ++ordnerSeq
  let folders = []
  let deletedBefore = null
  try {
    if (konto) ({ folders, deletedBefore } = await api(`/api/backup/restore/folders?account=${encodeURIComponent(konto)}`))
  } finally {
    if (seq === ordnerSeq) {
      sel.dataset.konto = konto
      sel.replaceChildren(el('option', { value: '' }, folders.length ? 'Ordner wählen …' : 'Nichts gesichert'),
        ...folders.map(f => el('option', { value: f.folder }, `${ordnerText(f.folder)} (${zahl(f.n)})`)))
      if (folders.some(f => f.folder === vorher)) sel.value = vorher
      setzeDatum(konto, deletedBefore)
      aktualisiereKnoepfe()
    }
  }
}
beimZeigen(ANSICHT, guard(() => { if ($('#restore').open) return ladeOrdner() }))
$('#restore').addEventListener('toggle', guard(() => { if ($('#restore').open && sichtbar(ANSICHT)) return ladeOrdner() }))
$('#wh-konto').addEventListener('change', guard(ladeOrdner))
$('#wh-ordner').addEventListener('change', aktualisiereKnoepfe)

function aktualisiereKnoepfe() {
  $('#wh-start').disabled = belegt() || !$('#wh-ordner').value
  $('#wo-start').disabled = belegt() || $('#wh-ordner').options.length < 2 // nothing backed up
  for (const b of $('#wo-uebersicht').querySelectorAll('button')) b.disabled = belegt() || abgelaufen()
}
beiStand((teil) => {
  aktualisiereKnoepfe()
  if (teil === 'sichern' && !laeuft('sichern') && sichtbar(ANSICHT) && $('#restore').open) guard(ladeOrdner)() // new mails in the backup
})

$('#wh-form').addEventListener('submit', aktion(async (e) => {
  e.preventDefault()
  const auswahl = { account: $('#wh-konto').value, folder: $('#wh-ordner').value }
  if ($('#wh-nur-fehlende').checked) await fehlendeWiederherstellen(auswahl); else await wiederherstellen(auswahl)
}))

// --- The whole account: in which folders is something missing?

let uebersicht = null // GET /api/backup/restore/overview
let ablaufTimer = null
const abgelaufen = () => !uebersicht || Date.now() >= new Date(uebersicht.expiresAt).getTime()

/** „Nur Mails ab“ starts at the limit of the last deletion. What the owner entered stays until the account or that limit changes. */
function setzeDatum(konto, grenze) {
  const feld = $('#wo-ab')
  const herkunft = `${konto} ${grenze ?? ''}`
  if (feld.dataset.herkunft !== herkunft) {
    feld.dataset.herkunft = herkunft
    feld.value = grenze ?? ''
    feldOk(feld)
  }
  $('#wo-hinweis').textContent = `${grenze ? `Mails vor dem ${tagAusYmd(grenze)} hat die Löschfrist vom Server gelöscht. ` : ''}Leer: alle Mails.`
}

$('#wo-form').addEventListener('submit', aktion(async (e) => {
  e.preventDefault()
  const feld = $('#wo-ab')
  if (feld.validity.badInput) return feldFehler(feld, 'Bitte ein vollständiges Datum eingeben oder das Feld leeren.')
  const account = $('#wh-konto').value
  const { id } = await api('/api/backup/restore/overview', { method: 'POST', body: { account, since: feld.value } })
  zeigeUebersicht(null)
  await nachKontoPruefung(await folge({ id, kind: 'check', whole: true, status: 'running', phase: 'passwort', account, startedAt: new Date().toISOString() }))
}))

async function nachKontoPruefung(job) {
  if (job.status === 'done') await ladeUebersicht()
  else zeigePruefungOhnePlan(job)
  fokusRetten(job.status === 'done' ? $('#wo-titel') : $('#wo-start'))
}

const ladeUebersicht = async () => zeigeUebersicht((await api('/api/backup/restore/overview')).overview)

const fehlen = n => `${n === 1 ? 'fehlt' : 'fehlen'} ${mails(n)}`
const summe = (liste, feld) => liste.reduce((n, f) => n + f[feld], 0)

function zeigeUebersicht(u) {
  uebersicht = u
  clearTimeout(ablaufTimer)
  $('#wo-uebersicht').hidden = !u
  if (!u) return
  const luecken = u.folders.filter(f => !f.aside)
  const abseits = u.folders.filter(f => f.aside)
  const fehlt = summe(luecken, 'missing')
  $('#wo-titel').textContent = fehlt ? `In ${zahl(luecken.length)} ${luecken.length === 1 ? 'Ordner' : 'Ordnern'} ${fehlen(fehlt)}`
    : !u.present ? `Nichts fehlt: ${u.since ? 'Aus diesem Zeitraum' : 'Außer in Papierkorb und Spam'} liegen im Backup keine Mails.`
      : u.present === 1 ? 'Nichts fehlt: Die eine Mail liegt noch auf dem Server.' : `Nichts fehlt: Alle ${mails(u.present)} liegen noch auf dem Server.`
  const ende = u.folders.length ? abgelaufen()
    ? ' Diese Prüfung ist zu alt zum Wiederherstellen. Bitte neu prüfen.' : ` Wiederherstellen geht bis ${uhrzeit(u.expiresAt)}, danach neu prüfen.` : ''
  $('#wo-stand').textContent = `${kontoName(u.account)}, ${u.since ? `Mails ab ${tagAusYmd(u.since)}` : 'alle Mails'}, geprüft um ${uhrzeit(u.checkedAt)}.${
    u.folders.length ? ' Auch absichtlich gelöschte Mails zählen als fehlend.' : ''}${ende}`
  $('#wo-ordner').replaceChildren(...luecken.map(lueckenZeile))
  $('#wo-abseits').hidden = !abseits.length
  $('#wo-abseits-titel').textContent = `Papierkorb und Spam im Backup: ${mails(summe(abseits, 'missing'))}, nicht mitgezählt`
  $('#wo-abseits-ordner').replaceChildren(...abseits.map(lueckenZeile))
  aktualisiereKnoepfe()
  if (!abgelaufen()) ablaufTimer = setTimeout(() => zeigeUebersicht(uebersicht), new Date(u.expiresAt).getTime() - Date.now() + 500)
}

function lueckenZeile(f) {
  const r = f.restored
  const wieder = knopf('Wiederherstellen …', aktion(async () => bestaetigePlan(
    await api('/api/backup/restore/overview/plan', { method: 'POST', body: { id: uebersicht.id, folder: f.folder } }))), '')
  wieder.setAttribute('aria-label', `${ordnerText(f.folder)} wiederherstellen …`)
  return el('li', {}, el('div', {},
    el('strong', {}, ordnerText(f.folder)), el('br'), `${zahl(f.missing)} ${f.missing === 1 ? 'fehlt' : 'fehlen'}`,
    f.trashed ? el('span', { className: 'unterzeile' }, `davon ${zahl(f.trashed)} noch in Papierkorb oder Spam`) : '',
    r ? el('span', { className: 'unterzeile' }, `${r.n < f.missing ? `${zahl(r.n)} von ${mails(f.missing)}` : mails(r.n)} ${r.n === 1 ? 'liegt' : 'liegen'} jetzt in „${r.name}“.${
      r.n < f.missing ? ' Für den Rest das Postfach neu prüfen.' : ''}`) : ''),
  !r ? wieder : r.n < f.missing ? el('span', { className: 'pille warn' }, 'teilweise wiederhergestellt') : el('span', { className: 'pille ok' }, 'wiederhergestellt'))
}

// --- Check, confirmation and run

/** auswahl: { ids } (mails of the search) or { account, folder }. True if it was confirmed and started. */
export const wiederherstellen = async auswahl => bestaetigePlan(await api('/api/backup/restore/plan', { method: 'POST', body: auswahl }))

/** The same with only those of the mails that are missing on the server. The check runs in the view „Backup“; if nothing comes
    of it, back to the search it started from. */
export async function fehlendeWiederherstellen(auswahl) {
  const { id } = await api('/api/backup/restore/check', { method: 'POST', body: auswahl })
  const ausSuche = sichtbar(SUCHE)
  geheZu(ANSICHT)
  const job = await folge({ id, kind: 'check', status: 'running', phase: 'passwort', account: auswahl.account, startedAt: new Date().toISOString() })
  if (await nachPruefung(job)) return true
  if (ausSuche && sichtbar(ANSICHT)) {
    geheZu(SUCHE)
    if (!job.plan) melde(pruefungText(job), job.status === 'error')
  }
  return false
}

/** What the check found: the confirmation, or why there is none. True if confirmed and started. */
async function nachPruefung(job) {
  if (job.plan) return bestaetigePlan(job.plan, job.found)
  zeigePruefungOhnePlan(job)
  return false
}

function zeigePruefungOhnePlan(job) {
  $('#wh-ergebnis').replaceChildren(el('div', { className: `ergebnis ${{ error: 'fehler', done: 'ok' }[job.status] ?? 'teil'}` },
    el('p', {}, el('strong', {}, pruefungText(job)), job.finishedAt ? ` (${uhrzeit(job.finishedAt)})` : ''),
    el('p', {}, `${kontoName(job.account)}: Auf dem Server hat sich nichts geändert.`)))
}

const pruefungText = job => (job.status === 'error' ? `Prüfung gescheitert: ${job.error}`
  : job.status !== 'done' ? 'Prüfung abgebrochen.'
    : job.found.present === 1 ? 'Nichts fehlt: Die Mail liegt noch auf dem Server.' : `Nichts fehlt: Alle ${mails(job.found.present)} liegen noch auf dem Server.`)

/** p: a plan of the server; found: what the check said, if there was one (a plan from the overview brings it along) */
async function bestaetigePlan(p, found = p.found) {
  const name = kontoName(p.account)
  const rest = p.count - p.examples.length
  const menge = ` (${groesse(p.bytes)})${p.source ? ` aus „${ordnerText(p.source)}“ im Backup` : ''}`
  const ja = await bestaetige({
    titel: found ? `${zahl(p.count)} fehlende ${p.count === 1 ? 'Mail' : 'Mails'} wiederherstellen?` : `${mails(p.count)} auf dem Server wiederherstellen?`,
    zeilen: [
      el('dl', { className: 'wh-plan' },
        el('dt', {}, 'Postfach'), el('dd', {}, el('strong', {}, name), name.includes(p.user) ? '' : ` (${p.user})`),
        el('dt', {}, 'Neuer Ordner'), el('dd', {}, el('strong', {}, p.folder)),
        p.former ? [el('dt', {}, 'Lagen vorher in'), el('dd', {}, p.former.map(f => `${ordnerText(f.folder)} (${zahl(f.n)})`).join(', '))] : '',
        p.since ? [el('dt', {}, 'Nur Mails'), el('dd', {}, `ab ${tagAusYmd(p.since)}`)] : '',
        el('dt', {}, found ? 'Fehlen' : 'Anzahl'), el('dd', {}, el('strong', {}, mails(p.count)), menge,
          found?.trashed ? el('span', { className: 'unterzeile' }, `davon ${zahl(found.trashed)} noch im Papierkorb oder Spam`) : ''),
        found ? [el('dt', {}, 'Noch da'), el('dd', {}, el('strong', {}, found.present ? mails(found.present) : 'keine'),
          found.present ? found.present === 1 ? ', bleibt, wo sie ist' : ', bleiben, wo sie sind' : '')] : ''),
      el('ul', { className: 'wh-beispiele' }, p.examples.map(m => el('li', {},
        m.subject || '(ohne Betreff)', el('span', { className: 'unterzeile' }, `${m.from.trim() || '(ohne Absender)'}${m.date ? ` · ${tagLang(m.date)}` : ''}`))),
      rest > 0 ? el('li', { className: 'leer' }, `und ${mails(rest)} mehr`) : ''),
      ...(found ? ['Auch absichtlich gelöschte Mails gelten als fehlend.'] : []),
      'Vorhandene Ordner und Mails auf dem Server bleiben, wie sie sind. Das Datum bleibt erhalten. Ob eine Mail gelesen war, steht nicht im Backup: Alle erscheinen als gelesen.',
    ],
    ok: `${mails(p.count)} wiederherstellen`,
  })
  if (!ja) return false
  const { id } = await api('/api/backup/restore/run', { method: 'POST', body: { planId: p.planId } })
  geheZu(ANSICHT)
  $('#restore').open = true
  guard(verfolge)({ id, kind: 'restore', whole: !!p.found, status: 'running', phase: 'passwort', account: p.account, name: p.folder, total: p.count, done: 0, restored: 0, startedAt: new Date().toISOString() })
  return true
}

function zeigeFortschritt() {
  const job = stand.wiederherstellen
  const titel = {
    passwort: 'Passwort wird geholt', verbinden: 'verbinde mit dem Server', schreiben: `lege Mails in „${job.name}“`,
    lesen: 'lese die Mails im Backup', pruefen: 'prüfe, welche Mails auf dem Server fehlen',
  }[job.phase] ?? 'startet'
  $('#wh-titel').textContent = job.account ? `${kontoName(job.account)}: ${titel}` : titel[0].toUpperCase() + titel.slice(1) // ticked mails: the server names their account
  const balken = $('#wh-balken')
  const p = job.progress
  if (job.phase === 'schreiben') {
    balken.max = job.total; balken.value = job.done
    $('#wh-zahl').textContent = `${zahl(job.done)} von ${mails(job.total)}.`
  } else if (job.phase === 'lesen' && p?.total) {
    balken.max = p.total; balken.value = p.done
    $('#wh-zahl').textContent = `${zahl(p.done)} von ${mails(p.total)}.`
  } else if (job.phase === 'pruefen') {
    balken.max = p.folders; balken.value = p.foldersDone + (p.total ? p.done / p.total : 0)
    $('#wh-zahl').textContent = `Ordner ${zahl(p.foldersDone + 1)} von ${zahl(p.folders)}, „${p.folder}“: ${zahl(p.done)} von ${mails(p.total)}.`
  } else {
    balken.removeAttribute('value')
    $('#wh-zahl').textContent = ''
  }
}

function tick() {
  const job = stand.wiederherstellen
  $('#wh-laufzeit').textContent = `Läuft seit ${dauer(Math.max(0, Math.floor((Date.now() - new Date(job.startedAt).getTime()) / 1000)))}.`
  const hinweis = tresorHinweis(job)
  $('#wh-tresor').textContent = hinweis
  $('#wh-tresor').hidden = !hinweis
}

/** Follows a restore or a check to its end and returns how it ended */
async function folge(job) {
  speicher.set('mt-restore-job', merkmal(job))
  $('#restore').open = true
  $(job.whole ? '#wo-lauf' : '#wh-lauf-unten').append($('#wh-lauf')) // where it was started
  $('#wh-ergebnis').replaceChildren()
  $('#wh-fortschritt').hidden = false
  Object.assign($('#wh-abbrechen'), { disabled: false, textContent: 'Abbrechen' })
  setzeStand('wiederherstellen', job)
  zeigeFortschritt()
  $('#wh-fortschritt').scrollIntoView({ block: 'nearest', behavior: sanft() })
  clearInterval(laufTimer)
  tick()
  laufTimer = setInterval(tick, 1000)
  try {
    while (laeuft('wiederherstellen')) {
      await new Promise(r => setTimeout(r, 700))
      setzeStand('wiederherstellen', await api('/api/backup/restore/job', { abfrage: true }))
      zeigeFortschritt()
    }
  } finally {
    clearInterval(laufTimer)
    $('#wh-fortschritt').hidden = true
    if (laeuft('wiederherstellen')) setzeStand('wiederherstellen', { ...stand.wiederherstellen, status: 'unbekannt' })
  }
  speicher.set('mt-restore-job', null)
  return stand.wiederherstellen
}

const verfolge = async job => nachWiederherstellen(await folge(job))

async function nachWiederherstellen(job) {
  zeigeEnde(job)
  if (!job.whole) return
  await ladeUebersicht() // the folder is marked there
  fokusRetten($('#wo-titel'))
}

// Remembered in the browser while a job runs, to know after a reload or a restart what became of it
const PRUEFUNG = 'check:'
const merkmal = job => (job.kind === 'check' ? PRUEFUNG : '') + job.id

function zeigeEnde(job) {
  const alle = job.restored === job.total
  const art = job.status === 'error' ? 'fehler' : job.status === 'done' && alle ? 'ok' : 'teil'
  const titel = job.status === 'error' ? `Wiederherstellen gescheitert: ${job.error}`
    : job.status === 'cancelled' ? 'Abgebrochen.'
      : alle ? `Fertig: ${mails(job.restored)} wiederhergestellt.` : `Fertig: ${zahl(job.restored)} von ${mails(job.total)} wiederhergestellt.`
  const zeilen = [job.folder
    ? el('p', {}, `${kontoName(job.account)}: ${alle ? '' : `${zahl(job.restored)} von ${mails(job.total)} `}${alle ? 'Die Mails liegen' : job.restored === 1 ? 'liegt' : 'liegen'} im neuen Ordner `, el('strong', {}, `„${job.name}“`), ' auf dem Server.')
    : el('p', {}, 'Auf dem Server hat sich nichts geändert.')]
  if (job.folder && !alle) zeilen.push(el('p', {}, `${job.whole ? 'Eine neue Prüfung des Postfachs findet nur noch den Rest; er kommt' : 'Ein neuer Versuch mit „Nur Mails, die auf dem Server fehlen“ holt nur den Rest,'} in einen weiteren Ordner. Diesen hier löscht Mail-Tools nicht.`))
  if (job.folder && job.status === 'done' && job.onServer >= 0 && job.onServer !== job.restored) {
    zeilen.push(el('p', { className: 'warnung' }, `Der Server zählt im Ordner ${mails(job.onServer)}. Bitte dort nachsehen.`))
  }
  if (job.missing) zeilen.push(el('p', { className: 'warnung' }, `${mails(job.missing)} nicht mehr im Backup gefunden.`))
  if (job.failed) {
    zeilen.push(el('p', { className: 'warnung' }, `${mails(job.failed)} vom Server abgelehnt:`),
      el('ul', {}, job.refused.map(t => el('li', {}, t)), job.failed > job.refused.length ? el('li', {}, `und ${zahl(job.failed - job.refused.length)} mehr`) : ''))
  }
  $('#wh-ergebnis').replaceChildren(el('div', { className: `ergebnis ${art}` },
    el('p', {}, el('strong', {}, titel), job.finishedAt ? ` (${uhrzeit(job.finishedAt)})` : ''), ...zeilen))
}

$('#wh-abbrechen').addEventListener('click', guard(async () => {
  await beschaeftigt($('#wh-abbrechen'), 'Breche ab …', () => api('/api/backup/restore/cancel', { method: 'POST' }))
  Object.assign($('#wh-abbrechen'), { disabled: true, textContent: 'Wird abgebrochen …' })
}))

/** At the start: take up a run, or show the result of one that ended while the page was closed */
export async function starteWiederherstellen() {
  const job = await api('/api/backup/restore/job')
  const vorher = speicher.get('mt-restore-job')
  if (job.status === 'idle') {
    if (vorher) {
      speicher.set('mt-restore-job', null)
      melde(vorher.startsWith(PRUEFUNG) ? 'Die Prüfung, welche Mails auf dem Server fehlen, brach ab, weil Mail-Tools neu gestartet wurde. Auf dem Server hat sich nichts geändert.'
        : 'Das letzte Wiederherstellen brach ab, weil Mail-Tools neu gestartet wurde. Was bis dahin ankam, liegt auf dem Server im Ordner „Wiederhergestellt …“.', true)
    }
    return
  }
  const zeige = job.kind !== 'check' ? nachWiederherstellen : job.whole ? nachKontoPruefung : nachPruefung
  await ladeUebersicht()
  if (job.status === 'running') return zeige(await folge(job))
  if (vorher !== merkmal(job)) return
  speicher.set('mt-restore-job', null)
  $('#restore').open = true
  $(job.whole ? '#wo-lauf' : '#wh-lauf-unten').append($('#wh-lauf'))
  return zeige(job)
}
