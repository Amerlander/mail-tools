// The page „Postfächer“: „Neu sortieren“, the comparison (a dry run) and moving what it found, and below the list of the mailboxes the runs with undo, each
// with its mails. Every one is a job on the server, followed by polling. It also moves mails that are only in the backup, and with „Backup sortieren“ those alone:
// one comparison, one run, one undo (internal/server/imbackup.go). Which mails, is neusortieren.js.
import { HIER, sieht } from './sicht.js'
import {
  $, el, api, melde, guard, aktion, feldFehler, beschaeftigt, bestaetige, stand, setzeStand, beiStand, laeuft, belegt, kontoName, nichtSortiert, nurImBackup, NUR_SORTIERT, tresorHinweis,
  leerZeile, inhaltPille, knopf, speicher, zahl, mails, uhrzeit, datum, dauer, wann, fokusRetten, ohneMessageId, ordnerWeg, sanft, tagLang,
} from './gemeinsam.js'
import { beimZeigen, geheZu, merkeAngaben, sichtbar } from './navigation.js'
import { mailListen, nachOrdner } from './mailliste.js'
import { oeffneMails, schliesseMails } from './mailfenster.js'
import { KENNST_DU, ausgeschaltet, bereiche, imEingang, laufBalken, ordnerMarke, ordnerWort, regelnGeaendert, regelWort, standardOrdner, vorgeschlagen, wartet, wartetNoch, wieWeit } from './bausteine.js'
import { symbol } from './symbole.js'
import { tageDiagramm } from './diagramm.js'
import { oeffneRegel, regelTrifft } from './regeleditor.js'
import { korrekturFeld, korrekturImFenster } from './korrektur.js'
import { beiVorschau, oeffneVorschau, ordnerVergleich, vorschauOffen, warOffen, wechselSatz } from './vergleich.js'
import { macheImBackupRueckgaengig } from './nachsortieren.js'
import { backupStand } from './sichern.js'
import { geloeschtText } from './loeschfrist.js'
import { auswahl, auswahlFehlt, auswahlSatz, auswahlText, kannSortieren, kontenGeaendert, ladeOrdner, setzeAuswahl, starteAuswahl, waehleKurz } from './neusortieren.js'

// { dryRunId, createdAt, expiresAt, accounts, since, again (folders sorted again, else null), total, konten: [{ account, moved, ordner }], weg: account -> Set of
// the ids of mails that are not ticked, angebote: account -> Set of those that are only an offer (offered: unticked at first), listen: account -> { mails, stay } or
// null if the mails could not be loaded, vergleich: the folders now and afterwards (vergleich.go) or null }
let vorschau = null
let ablaufTimer = null
let laufTimer = null

const VORGANG = { dryrun: 'Der Vergleich', apply: 'Das Verschieben', undo: 'Rückgängig machen' }

/** The comparison as it is: { total (mails that would move, or could if they were ticked), offen (ticked), gilt: can be applied }, or null without one */
export const vergleichStand = () => vorschau && { total: vorschau.total + angeboten(), offen: ausgewaehlt(), wann: vorschau.createdAt, gilt: !veraltet() && Date.now() < vorschau.expiresAt, nochmal: !!vorschau.again }
const veraltet = () => auswahlText(auswahl()) !== auswahlText(vorschau) // also where another account sorts on the server only since then
/** Is the account still sorted where the comparison says, on the server or only in the backup? */
const nochSo = k => (k.onlyBackup ? nurImBackup(k.account) : stand.konten.accounts.find(x => x.name === k.account)?.sorter.enabled)

/** Accounts that sort, for the choice in the form */
export function fuelleSortKonten() {
  kontenGeaendert()
  const geht = kannSortieren()
  if (!geht) $('#sort-auswahl').open = false
  $('#sort-wo').replaceChildren(...(geht ? ['Wendet deine Regeln auf Mails an, die schon da sind. Der Vergleich zeigt vorher, was umzieht.']
    : ['Das geht mit den Methoden „Postfach sortieren“ und „Backup sortieren“. ', el('a', { href: `#${HIER}` }, 'Methode wählen')]))
  if (vorschau?.konten.some(k => !nochSo(k))) verwirfVorschau()
  else aktualisiereKnoepfe()
}

/** A run of the steps (kurz.js) sorts the inbox, so a comparison of the inbox is over with it. One of folders sorted again stays:
    the run leaves those folders alone, and moving skips what has left the inbox since. */
const bleibtBeimLauf = () => !!vorschau?.again
export function nachLauf() { if (!bleibtBeimLauf()) verwirfVorschau() }

/** The comparison is not to be applied any more: it holds mails of an account that is not sorted from now on, or a run of the steps
    has moved them */
export function verwirfVorschau() {
  if (endSatz) return // no comparison any more, but what came of it
  vorschau = felder = null
  $('#sort-ergebnis').replaceChildren()
  if (vorschauOffen()) oeffneVorschau(false)
  aktualisiereKnoepfe()
}

function aktualisiereKnoepfe() {
  const an = laeuft('sortieren')
  const art = an ? stand.sortieren.kind : null
  const auf = vorschauOffen()
  const dran = auf && vorschau && ausgewaehlt() > 0 && !veraltet() && Date.now() < vorschau.expiresAt // the mails can move: that is the main button then, else comparing
  $('#btn-apply').classList.toggle('primaer', dran)
  for (const k of [$('#btn-dry'), $('#sn-start')]) { // the second one stands below the choice while that is open
    k.classList.toggle('primaer', !dran)
    k.disabled = belegt() || !kannSortieren() // no account sorts
    k.textContent = art === 'dryrun' && !stand.sortieren.kurz ? 'Vergleiche …' : auf && vorschau ? 'Neu vergleichen' : 'Vergleich ansehen'
    k.setAttribute('aria-expanded', String(auf))
  }
  $('#btn-dry').hidden = $('#sort-auswahl').open || !!endSatz // done: another comparison is not the next step
  $('#sort-wo').hidden = !!endSatz
  $('#sort-auswahl').hidden = !kannSortieren() || !!endSatz
  $('#sort-welche').textContent = kannSortieren() ? auswahlSatz() : ''
  $('#btn-cancel').hidden = !an || art === 'undo'
  for (const b of document.querySelectorAll('[data-undo]')) b.disabled = belegt() || b.dataset.undone === '1'

  const block = $('#sort-aktion')
  const knopf = $('#btn-apply')
  const status = $('#vorschau-status')
  clearTimeout(ablaufTimer)
  if (!vorschau || !vorschau.total && !angeboten()) { block.hidden = true; return }
  block.hidden = false
  const abgelaufen = Date.now() >= vorschau.expiresAt
  const anders = veraltet()
  const weg = abgewaehlt()
  const n = ausgewaehlt()
  knopf.textContent = art === 'apply' ? 'Verschiebe …' : !n ? 'Keine Mail ausgewählt' : !nurBackup() ? `${mails(n)} auf dem Server verschieben` : nurBackup() === n ? `${mails(n)} im Backup verschieben` : `${mails(n)} verschieben`
  knopf.disabled = belegt() || abgelaufen || anders || !n
  status.className = abgelaufen || anders ? 'warnung' : 'hinweis'
  if (anders) status.textContent = 'Auswahl geändert: bitte neu vergleichen.'
  else if (abgelaufen) status.textContent = 'Der Vergleich ist älter als 60 Minuten: bitte neu vergleichen.'
  else {
    status.textContent = weg
      ? `${zahl(weg)} abgewählt: ${weg === 1 ? 'Diese Mail bleibt' : 'Diese Mails bleiben'} ${vorschau.again ? 'liegen' : 'nur diesmal liegen'}. Gültig bis ${uhrzeit(vorschau.expiresAt)}.`
      : `Genau diese Mails, gültig bis ${uhrzeit(vorschau.expiresAt)}. Danach unter „Frühere Läufe“ rückgängig machbar.`
    ablaufTimer = setTimeout(aktualisiereKnoepfe, vorschau.expiresAt - Date.now() + 500)
  }
}
beiStand(aktualisiereKnoepfe)
beiVorschau(aktualisiereKnoepfe)

// --- Which mails are ticked: kept in the browser with the dry run they belong to, so that reloading does not change it. Offers (mails that lie in
// spam, or that Mail-Tools has not filed) are unticked until the owner takes them.
const KEINE = new Set()
const angebotVon = k => vorschau?.angebote[k] ?? KEINE
/** Mails that would move but are unticked, and offers that are ticked, of one account or of all */
const abgewaehlt = konto => Object.entries(vorschau?.weg ?? {}).filter(([k]) => !konto || k === konto).reduce((s, [k, ids]) => s + [...ids].filter(id => !angebotVon(k).has(id)).length, 0)
const dazu = konto => Object.entries(vorschau?.angebote ?? {}).filter(([k]) => !konto || k === konto).reduce((s, [k, ids]) => s + [...ids].filter(id => !vorschau.weg[k]?.has(id)).length, 0)
const angeboten = () => Object.values(vorschau?.angebote ?? {}).reduce((s, x) => s + x.size, 0)
const ausgewaehlt = () => vorschau.total - abgewaehlt() + dazu()
/** Of these, the mails that move in the backup alone */
const nurBackup = () => vorschau.konten.reduce((s, k) => s + (k.onlyBackup ? k.moved - abgewaehlt(k.account) + dazu(k.account)
  : vorschau.listen ? (vorschau.listen[k.account]?.mails ?? []).filter(m => m.onlyBackup && wahl.an(m)).length : k.inBackup), 0)

const alsMengen = o => Object.fromEntries(Object.entries(o).map(([k, ids]) => [k, new Set(ids)]))
function gemerkteWahl(dryRunId, angebote) {
  try {
    const w = JSON.parse(speicher.get('mt-abgewaehlt'))
    if (w?.dryRunId === dryRunId) return alsMengen(w.weg)
  } catch { /* unreadable: as it was at first */ }
  return alsMengen(angebote)
}
const alsListe = (mengen, passt) => Object.fromEntries(Object.entries(mengen).map(([k, ids]) => [k, [...ids].filter(id => passt(k, id))]).filter(([, ids]) => ids.length))
/** The ticks as the server takes them: which mails it would move and shall not, which offers it shall */
const wahlAlsListen = v => ({ exclude: alsListe(v.weg, (k, id) => !angebotVon(k).has(id)), include: alsListe(v.angebote, (k, id) => !v.weg[k]?.has(id)) })

const wahl = {
  an: m => !vorschau?.weg[m.konto]?.has(m.id),
  setze(liste, an) {
    if (!vorschau) return
    for (const m of liste) {
      const ids = vorschau.weg[m.konto] ??= new Set()
      if (an) ids.delete(m.id); else ids.add(m.id)
    }
    speicher.set('mt-abgewaehlt', JSON.stringify({ dryRunId: vorschau.dryRunId, weg: alsListe(vorschau.weg, () => true) }))
    zeigeZahlen()
    aktualisiereKnoepfe()
  },
}

// The same bar in the preview, while the mails move and in the result
const balken = laufBalken('sort-titel')
$('#sort-balken').append(balken.element)
/** mails: [{ folder }], da: they are there already */
const jeOrdner = (liste, da = false) => nachOrdner(liste).map(([folder, m]) => ({ folder, n: m.length, moved: da ? m.length : 0 }))

function zeigeFortschritt() {
  const job = stand.sortieren
  const s = Math.max(0, Math.floor((Date.now() - new Date(job.startedAt).getTime()) / 1000))
  balken.zeige(job.agent || job.kurz && vorschau ? { progress: job.progress } : job) // the bar of the inbox may stand in an own comparison below
  const letzte = job.folders?.some(o => o.moved) ? `${wieWeit(job.folders)}.` : job.log?.at(-1) ?? ''
  const titel = job.kurz && job.kind === 'dryrun' ? 'Der Server wird gelesen' : `${VORGANG[job.kind] ?? 'Ein Vorgang'}${job.agent ? ` für ${job.agent}` : ''} läuft`
  if ($('#sort-titel').textContent !== titel) $('#sort-titel').textContent = titel // read aloud, so only once
  $('#sort-laufzeit').textContent = `Seit ${dauer(s)}. ${letzte}`
  const hinweis = tresorHinweis(job)
  $('#sort-tresor').textContent = hinweis
  $('#sort-tresor').hidden = !hinweis
}

function zeigeProtokoll(job) {
  const log = $('#sort-log')
  log.textContent = (job.log ?? []).join('\n')
  log.scrollTop = log.scrollHeight
  $('#sort-protokoll').hidden = !job.log?.length
}

/** Follows a sorting job until it ends and shows its result */
export async function verfolgeSortieren(job) {
  speicher.set('mt-job', job.id)
  $('#sort-status').hidden = false
  Object.assign($('#btn-cancel'), { disabled: false, textContent: 'Abbrechen' })
  const nebenher = job.agent || job.kurz && bleibtBeimLauf() // the own comparison stays as it is
  if (job.kind !== 'undo' && !nebenher) { endSatz = null; $('#sort-ergebnis').replaceChildren() }
  if (job.kurz && !nebenher) vorschau = felder = null // it moves by itself, or only counts: nothing to confirm any more
  if (!nebenher && (job.kind === 'dryrun' || job.kind === 'apply' && !vorschau)) balken.inbox.leere() // not what was in the comparison; undoing leaves the result as it is
  if (job.kind !== 'undo' && !nebenher && vorschauOffen()) oeffneVorschau(false) // the result opens it again
  clearInterval(laufTimer)
  setzeStand('sortieren', { startedAt: new Date().toISOString(), ...job })
  zeigeFortschritt()
  laufTimer = setInterval(zeigeFortschritt, 1000)
  try {
    while (laeuft('sortieren')) {
      await new Promise(r => setTimeout(r, 1000))
      setzeStand('sortieren', await api('/api/sorter/job', { abfrage: true }))
      zeigeProtokoll(stand.sortieren)
    }
  } finally {
    clearInterval(laufTimer)
    $('#sort-status').hidden = true
    $('#sort-titel').textContent = ''
    if (laeuft('sortieren')) setzeStand('sortieren', { ...stand.sortieren, status: 'unbekannt' })
  }
  await zeigeSortierEnde(stand.sortieren)
}

async function starte(path, body) {
  const { id } = await api(path, { method: 'POST', body })
  const lauf = verfolgeSortieren({ id, status: 'running', kind: { '/api/sorter/run': 'dryrun', '/api/sorter/apply': 'apply', '/api/sorter/undo': 'undo' }[path] })
  // The button just pressed is disabled now: on to the progress, whose next stop is „Abbrechen“, and then to the result
  fokusRetten($('#sort-status'))
  // Both stand above the runs, while the button may be far down
  $('#sort-status').scrollIntoView({ block: 'nearest', behavior: sanft() })
  await lauf
  if (path !== '/api/sorter/undo' && sieht('sortieren')) $('#neu-sortieren').scrollIntoView({ block: 'nearest', behavior: sanft() })
  fokusRetten(sieht('sortieren') && vorschauOffen() &&$('#sort-ergebnis').hasChildNodes() ? $('#sort-ergebnis') : $('#meldung'))
}

export async function zeigeSortierEnde(job) {
  speicher.set('mt-job', null)
  zeigeProtokoll(job)
  if (job.agent) { // its result is the agent's; an own preview stays as it was
    aktualisiereKnoepfe()
    if (job.kind !== 'dryrun') await laeufeNeu()
    return
  }
  if (job.kurz && job.kind === 'dryrun') return aktualisiereKnoepfe() // not a trial: the mails move at once, and that is the result
  const fertig = job.results ?? []
  const abbruch = job.status === 'error' ? `bei ${job.failedAccount ? kontoName(job.failedAccount) : 'einem Postfach'} gescheitert: ${job.error}` : ''
  if (job.kind === 'dryrun') {
    vorschau = null
    let hinweis = ''
    if (job.status === 'done' && job.dryRunId) {
      let listen = null
      let vergleich = null
      try {
        const [konten, v] = await Promise.all([api(`/api/sorter/dryrun/${job.dryRunId}/mails`), api(`/api/sorter/dryrun/${job.dryRunId}/vergleich`)])
        listen = Object.fromEntries(konten.map(k => [k.account, k]))
        for (const k of Object.values(listen)) for (const m of k.mails) m.konto = k.account
        vergleich = v
      } catch (e) {
        hinweis = `Die Mails lassen sich gerade nicht auflisten: ${e.message}`
      }
      const angebote = Object.fromEntries(Object.values(listen ?? {}).map(k => [k.account, new Set(k.mails.filter(m => m.offered).map(m => m.id))]))
      vorschau = {
        dryRunId: job.dryRunId, createdAt: new Date(job.createdAt).getTime(), expiresAt: new Date(job.expiresAt).getTime(),
        accounts: job.accounts, since: job.since ?? '', again: job.again ?? null,
        total: fertig.reduce((s, r) => s + r.moved, 0),
        konten: fertig.filter(r => r.moved || r.offered).map(r => ({ account: r.account, moved: r.moved, ordner: r.createdFolders, onlyBackup: !!r.onlyBackup, inBackup: r.inBackup ?? 0 })),
        weg: gemerkteWahl(job.dryRunId, angebote), angebote, listen, vergleich,
      }
      guard(ladeOrdner)() // the servers have just listed their folders
    }
    zeigeVorschau(fertig, hinweis, job)
    if (vorschau && (!job.wieder || warOffen())) oeffneVorschau(true) // wieder: found when the page opened
    if (vorschau) melde('')
    else if (job.status === 'error') melde(`Vergleich ${abbruch} Es wurde nichts verschoben.`, true)
    else if (job.status === 'cancelled') melde('Vergleich abgebrochen, nichts verschoben.')
    aktualisiereKnoepfe()
    return
  }
  if (job.kind === 'apply') {
    if (!job.kurz || !bleibtBeimLauf()) {
      vorschau = null
      speicher.set('mt-abgewaehlt', null)
    }
    aktualisiereKnoepfe()
    if (!job.kurz) { // that one goes on with the backup, and stands in the list of runs when it is through
      const runs = fertig.filter(r => r.runId && r.moved)
      let laeufe = []
      try {
        if (runs.length) laeufe = await api(`/api/sorter/runs/mails?${laufAngaben(runs)}`)
      } catch { /* the numbers are there, the mails stay reachable in the list of runs */ }
      zeigeVerschoben(fertig, laeufe, job)
      oeffneVorschau(true)
    }
    const erledigt = fertig.filter(bewegtIn).map(r => `${kontoName(r.account)} verschoben (rückgängig machbar)`).join(', ')
    if (job.status === 'error') melde(`${erledigt ? `${erledigt}, ` : 'Nichts verschoben, '}${abbruch}`, true)
    else if (job.status === 'cancelled') melde(`${erledigt || 'Nichts verschoben'}. Abgebrochen, die übrigen Postfächer sind unverändert.`)
    else melde('')
  } else if (job.kind === 'undo') {
    for (const b of document.querySelectorAll('[data-undo]')) {
      if (b.dataset.runId.split(' ').every(id => fertig.some(r => r.runId === id))) Object.assign(b, { textContent: 'Rückgängig gemacht', disabled: true }).dataset.undone = '1'
    }
    zeigeZurueckgenommen()
    const zurueck = jeKonto(fertig).map(r => (r.onlyBackup ? `${kontoName(r.account)}: ${zahl(r.restored)} von ${mails(r.total)} im Backup zurückgeschoben.`
      : `${kontoName(r.account)}: ${zahl(r.restored)} von ${mails(r.total)} zurückgeschoben.`))
    const ohneId = summe(fertig, 'noId')
    const woanders = summe(fertig, 'total') - summe(fertig, 'restored') - ohneId
    const statt = summe(fertig, 'inbox')
    const imBackup = fertig.map(r => r.backup ?? r)
    if (imBackup.some(b => b.cold || b.left || b.error)) zurueck.push('Im Backup ließen sich nicht alle zurücklegen, dort liegen einige noch im neuen Ordner.')
    else if (imBackup.some(b => b.open)) zurueck.push(folgenNoch(summe(imBackup, 'open')))
    else if (imBackup.some(b => b.moved)) zurueck.push('Im Backup liegen sie auch wieder am alten Platz.')
    if (statt) zurueck.push(ordnerWeg(statt))
    if (ohneId) zurueck.push(ohneMessageId(ohneId))
    if (woanders) zurueck.push(`${mails(woanders)} ${woanders === 1 ? 'liegt' : 'liegen'} inzwischen woanders und ${woanders === 1 ? 'bleibt' : 'bleiben'} dort.`)
    if (job.status === 'error') melde([...zurueck, `Rückgängig machen ${abbruch}`].join(' '), true)
    else if (fertig.length) {
      melde(zurueck.join(' '))
      $('#meldung').scrollIntoView({ block: 'nearest', behavior: sanft() }) // the button may be far down, as in the agents' log
    }
  }
  await laeufeNeu()
}

/** The results of undoing runs with one entry for each account, and one for what was moved in its backup alone: a day has many runs */
function jeKonto(results) {
  const konten = new Map()
  for (const r of results) {
    const key = `${r.account} ${!!r.onlyBackup}`
    const k = konten.get(key) ?? { account: r.account, onlyBackup: r.onlyBackup, total: 0, restored: 0 }
    konten.set(key, Object.assign(k, { total: k.total + r.total, restored: k.restored + r.restored }))
  }
  return [...konten.values()]
}

// --- Ergebnis
const summe = (results, feld) => results.reduce((s, r) => s + (r[feld] ?? 0), 0)
/** How many mails moving moved in this account: on the server, and in the backup what is only there */
const bewegtIn = r => r.moved + (r.inBackup?.moved ?? 0)
const ordnerTitel = ordner => (ordner === 'INBOX' ? 'Zurück in den Posteingang' : ordner)
const ordnerNamen = liste => liste.map(ordnerWort).join(', ')

let felder = null // of the comparison shown: { results, wann, satz, tabelle, kennzahlen, konten: account -> element }; the numbers follow the ticks

/** Folders that moving the ticked mails would create */
function neueOrdner() {
  if (!vorschau?.listen) return new Set(felder.results.flatMap(r => r.createdFolders)).size
  return new Set(Object.values(vorschau.listen).flatMap(k => k.mails.filter(m => m.newFolder && wahl.an(m)).map(m => m.folder))).size
}

function zeigeZahlen() {
  if (!felder) return
  const n = vorschau ? ausgewaehlt() : summe(felder.results, 'moved')
  if (balken.inbox.element.isConnected && vorschau?.listen) {
    const listen = Object.values(vorschau.listen)
    balken.inbox.setze(jeOrdner(listen.flatMap(k => k.mails.filter(wahl.an))), listen.reduce((s, k) => s + k.mails.filter(m => !wahl.an(m)).length + daheim(k).length, 0))
  }
  felder.satz.replaceChildren(...(abgewaehlt() && !n ? [el('strong', {}, 'Alle Mails sind abgewählt,'), ' es ändert sich nichts.']
    : angeboten() && !n ? [el('strong', {}, 'Von selbst verschiebt Mail-Tools hier nichts.'), ' Du kannst Mails einzeln anhaken.'] : wechselSatz(n, neueOrdner())),
    el('span', { className: 'hinweis' }, ` Stand ${wann(felder.wann)}.`))
  felder.tabelle?.setze(nachWahl())
  felder.kennzahlen.textContent = (felder.again ? zahlenNochmal() : zahlen()).filter(Boolean).join(' · ')
  for (const r of felder.results) {
    const w = abgewaehlt(r.account)
    const feld = felder.konten[r.account]
    if (feld) feld.textContent = w ? `${zahl(r.moved - w)} von ${mails(r.moved)}` : mails(r.moved + dazu(r.account))
  }
}

/** Out of spam or trash and not genuine for certain: it stands below the folders, with what the check found */
const bleibtEher = m => !!m.why && m.why !== 'genuine'

/** The folder a mail lies in now, and that where those of an account (k) stay */
const heim = k => k.home ?? 'INBOX'
const liegtIn = (m, k) => m.source ?? m.way?.[0] ?? heim(k)
/** What stays there, and what waits in another folder (in) for a rule of that folder */
const daheim = k => k.stay.filter(m => !m.in)
const woanders = k => k.stay.filter(m => m.in)

/** The folders of the comparison as they would be with these ticks. The server has counted what moves without any. leer: the folder is there only
    for mails that stand below, and shows once one of them is ticked. */
function nachWahl() {
  const liste = new Map(vorschau.vergleich.folders.map(f => [f.folder, { ...f, leer: vorschau.again !== null }]))
  for (const k of Object.values(vorschau.listen)) {
    for (const m of k.mails) {
      const [hin, her] = [liste.get(m.folder), liste.get(liegtIn(m, k))]
      if (!bleibtEher(m)) for (const f of [hin, her]) if (f) f.leer = false
      const n = Number(wahl.an(m)) - Number(!m.offered)
      if (hin) hin.after += n
      if (her) her.after -= n
    }
  }
  return [...liste.values()]
}

const teil = (feld, text, eins = text) => { const x = summe(felder.results, feld); return x && `${zahl(x)} ${x === 1 ? eins : text}` }
const zahlen = () => [`${zahl(summe(felder.results, 'unmatchedCount'))} ohne Regel`, teil('waiting', 'warten noch', 'wartet noch'), teil('later', 'warten in ihrem Ordner', 'wartet in ihrem Ordner'), teil('suggested', 'zum Durchgehen'), teil('spared', 'von Bekannten'),
  teil('groupOff', 'aus ausgeschalteten Gruppen'), teil('folderGone', 'ohne Ordner'), teil('starred', 'mit Stern'), teil('byHand', 'von dir zurückgelegt'),
  teil('stayRule', 'bleiben durch eigene Regel', 'bleibt durch eigene Regel')]

/** The numbers of folders sorted again: how many, and what stays */
function zahlenNochmal() {
  return [`${zahl(summe(felder.results, 'folders'))} Ordner geprüft`, teil('starred', 'mit Stern'),
    teil('byHand', 'von dir zurückgelegt'), teil('noId', 'ohne Message-ID, nicht verschiebbar'), teil('groupOff', 'aus ausgeschalteten Gruppen'),
    teil('folderGone', 'ohne Ordner'), teil('spared', 'von Bekannten')]
}

/** Which mails stay in the inbox of the server although the backup has them in a folder, and why */
function andersAlsImBackup({ star, byHand, old, waiting }) {
  const teile = [star && `${zahl(star)} mit Stern`, byHand && `${zahl(byHand)} von dir zurückgelegt`,
    old && `${zahl(old)} älter als ${vorschau.since ? datum(vorschau.since) : 'das eigene Datum des Postfachs'} („Nur Mails ab“)`, waiting && `${zahl(waiting)} ${waiting === 1 ? 'wartet' : 'warten'} noch auf dich oder einen Zeitpunkt`].filter(Boolean)
  return teile.length ? el('p', { className: 'hinweis lesebreite' }, `Bleibt anders als im Backup: ${teile.join(', ')}.`) : ''
}

/** What a folder of the comparison folds out to: the mails that come, each with a tick, in the inbox those that stay, and what leaves */
function mailsVonOrdner(ordner) {
  const konten = Object.values(vorschau.listen)
  const again = vorschau.again
  const listen = mailListen(wahl)
  const gruppen = []
  let n = 0
  const dazu = (k, liste, titel, was) => {
    if (!liste.length) return
    n += liste.length
    gruppen.push(listen.gruppe({ titel: konten.length > 1 ? `${kontoName(k.account)}${titel ? `: ${titel}` : ''}` : titel || ordnerWort(ordner), ordner, konto: k.account, mails: liste, ...was }))
  }
  for (const k of konten) {
    const kommen = k.mails.filter(m => m.folder === ordner && !bleibtEher(m)).map(m => (m.onlyBackup ? { ...m, hinweis: 'nur im Backup' } : m))
    dazu(k, kommen.filter(m => !m.offered), '', { waehlbar: true })
    dazu(k, kommen.filter(m => m.offered), '', { waehlbar: true, angebot: true, hinweis: 'nicht von Mail-Tools einsortiert' })
    const da = !again && ordner === heim(k)
    if (da) dazu(k, bleibende(k, daheim(k)), `Bleibt ${imEingang(null, heim(k))}`, { aktion: regelAktion })
    else dazu(k, k.mails.filter(m => liegtIn(m, k) === ordner && !m.offered).map(m => ({ ...m, source: '', way: null, hinweis: `nach ${ordnerWort(m.folder)}` })), 'Geht weg', {})
    dazu(k, bleibende(k, woanders(k).filter(m => m.in === ordner)), 'Wartet dort', {})
  }
  return [listen.filter(n), ...gruppen, gruppen.length ? '' : el('p', { className: 'hinweis' }, again ? 'Die Mails dazu stehen unter dieser Tabelle.' : 'Hier bleibt keine Mail liegen.')]
}

/** What the check found in mails that rather stay, in the order of how likely they are genuine after all (internal/sorter/rescue.go) */
const BLEIBT = [
  ['network', 'Gerät aus deinem Netz, nicht prüfbar'], ['read', 'Von dir gelesen'], ['unconfirmed', 'Du kennst den Absender, er ist aber nicht bestätigt'], ['text', 'Text nicht lesbar'],
  ['unknown', 'Unbekannter Absender'], ['own', 'Deine eigene Adresse, vermutlich gefälscht'], ['failed', 'Prüfung des Absenders fehlgeschlagen'], ['rule', 'Eine Spamregel trifft zu'],
]

/** „Bleibt im Spam“ and „Bleibt im Papierkorb“: folded, by what the check found, each mail can be ticked but never all at once */
function bleibtImSpam() {
  const alle = Object.values(vorschau.listen).flatMap(k => k.mails.filter(bleibtEher))
  const mehrere = Object.keys(vorschau.listen).length > 1
  return [[false, 'Bleibt im Spam'], [true, 'Bleibt im Papierkorb']].map(([trash, titel]) => {
    const liste = alle.filter(m => !!m.trash === trash)
    if (!liste.length) return ''
    const listen = mailListen(wahl)
    const zeile = m => Object.assign(m, { hinweis: el('span', {}, [mehrere && kontoName(m.konto), m.whyRule && regelWort(m.whyRule), m.folder !== 'INBOX' && `angehakt nach ${ordnerWort(m.folder)}`]
      .filter(Boolean).flatMap((x, i) => (i ? [' · ', x] : [x]))) })
    return el('details', { className: 'zahlen' }, el('summary', {}, titel, el('span', { className: 'hinweis' }, mails(liste.length))),
      listen.filter(liste.length), BLEIBT.map(([why, text]) => {
        const passt = liste.filter(m => m.why === why).map(zeile)
        return passt.length ? listen.gruppe({ titel: text, ordner: trash ? 'Papierkorb' : 'Spam', mails: passt, waehlbar: true, angebot: true, einzeln: true, ohneQuelle: true }) : ''
      }))
  })
}

const bleibende = (k, liste) => liste.map(m => ({ ...m, konto: k.account, hinweis: m.byHand ? 'von dir zurückgelegt' : wartetNoch(m) ? wartet(m) : m.suggest ? vorgeschlagen(m) : m.known ? KENNST_DU : m.group ? ausgeschaltet(m.group) : m.gone ? `Ordner „${m.gone}“ fehlt` : undefined }))

/** The mails that stay where no row of the comparison holds them: folders sorted again, or an inbox nothing leaves; and those that wait in a
    folder nothing moves in or out of */
function bleibtDarunter() {
  const ohneZeile = ordner => !vorschau.vergleich.folders.some(f => f.folder === ordner)
  const alle = Object.values(vorschau.listen)
  const block = (titel, gruppen) => {
    const n = gruppen.reduce((s, g) => s + g.mails.length, 0)
    if (!n) return ''
    const listen = mailListen(wahl)
    return el('details', { className: 'zahlen' }, el('summary', {}, titel, el('span', { className: 'hinweis' }, mails(n))), listen.filter(n), gruppen.map(g => listen.gruppe(g)))
  }
  const konten = alle.filter(k => daheim(k).length && (vorschau.again || ohneZeile(heim(k))))
  return [
    block(vorschau.again ? 'Bleibt liegen' : `Bleibt ${imEingang(konten.map(k => k.account))}`,
      konten.map(k => ({ titel: kontoName(k.account), ordner: vorschau.again ? '' : heim(k), mails: bleibende(k, daheim(k)), aktion: vorschau.again ? null : regelAktion }))),
    block('Wartet in anderen Ordnern', alle.flatMap(k => [...new Set(woanders(k).map(m => m.in))].filter(ohneZeile)
      .map(ordner => ({ titel: `${alle.length > 1 ? `${kontoName(k.account)}: ` : ''}${ordnerWort(ordner)}`, ordner, mails: bleibende(k, woanders(k).filter(m => m.in === ordner)) })))),
  ]
}

/** The result of a dry run: what it would do in a sentence, the folders now and afterwards, and what stays */
function zeigeVorschau(results, hinweis, { again, createdAt, startedAt }) {
  const out = $('#sort-ergebnis')
  out.replaceChildren()
  felder = null
  if (!results.length) return
  const v = vorschau?.vergleich
  felder = { results, again, wann: createdAt ?? startedAt, satz: el('p', { className: 'ab-satz', attrs: { 'aria-live': 'polite' } }), kennzahlen: el('p', { className: 'hinweis' }), regeln: el('div'), regelZellen: [], konten: {},
    tabelle: v?.folders.length ? ordnerVergleich(v.folders, mailsVonOrdner) : null }
  const alles = vorschau ? vorschau.total + angeboten() : 0
  const abgelegte = again && Object.values(vorschau?.listen ?? {}).some(k => k.mails.some(m => m.offered && !m.why))
  out.append(felder.satz, vorschau?.listen && alles ? balken.inbox.element : '', felder.regeln,
    hinweis ? el('p', { className: 'warnung' }, hinweis) : '',
    ...results.flatMap(r => warnungen(r, again, results.length > 1)),
    felder.tabelle?.element ?? '',
    alles && results.every(r => r.onlyBackup || !r.moved && !r.offered) ? el('p', { className: 'hinweis lesebreite' }, 'Das geschieht nur im Backup, dein Postfach bleibt, wie es ist.')
      : summe(results, 'inBackup') ? el('p', { className: 'hinweis lesebreite' }, 'Mitgezählt sind Mails, die es nur noch im Backup gibt.') : '',
    v ? andersAlsImBackup(v.differs) : '',
    v && (vorschau.total || abgelegte) ? el('p', { className: 'hinweis lesebreite' }, again ? `Ein Klick auf einen Ordner zeigt die Mails. Haken weg: Die Mail bleibt, wo sie ist.${abgelegte ? ' Was nicht Mail-Tools einsortiert hat, ist nicht angehakt.' : ''}`
      : 'Ein Klick auf einen Ordner zeigt die Mails. Haken weg: Die Mail bleibt diesmal liegen und ist beim nächsten Mal wieder dabei. Dauerhaft bleibt sie mit einem Stern im Mailprogramm oder einer eigenen Regel.') : '',
    ...(v ? bleibtImSpam() : []),
    ...(v ? bleibtDarunter() : []),
    el('details', { className: 'zahlen' }, el('summary', {}, 'Zahlen nach Regel und Absender'), felder.kennzahlen, ...results.map(r => kontoBlock(r, false, null, again))))
  zeigeZahlen()
  $('#sort-ansage').textContent = `Vergleich fertig: ${felder.satz.textContent}`
}

/** What needs the owner before the mails move, above the folders */
function warnungen(r, again, mitName) {
  const wer = mitName ? `${kontoName(r.account)}: ` : ''
  const wo = again ? 'liegen' : imEingang([r.account])
  const out = []
  if (r.backupError) out.push(el('p', { className: 'warnung' }, `${wer}Mails, die es nur noch im Backup gibt, fehlen in diesem Vergleich: ${r.backupError}.`))
  if (r.limited) out.push(el('p', { className: 'warnung' }, `${wer}Limit erreicht. Nach dem Verschieben noch einmal vergleichen, für den Rest.`))
  if (r.foldersGone.length) {
    const eins = r.foldersGone.length === 1
    out.push(el('p', { className: 'warnung' }, `${wer}${eins ? 'Der Ordner' : 'Die Ordner'} ${r.foldersGone.map(o => `„${o}“`).join(', ')} ${eins ? 'ist' : 'sind'} nicht mehr da. ${
      r.folderGone ? `${mails(r.folderGone)} dafür ${r.folderGone === 1 ? 'bleibt' : 'bleiben'} ${wo}. ` : ''}`, el('a', { href: `#${HIER}?ordnerwahl=${encodeURIComponent(r.account)}` }, 'Anderen Ordner wählen')))
  }
  return out
}

// Rules made from the mails that stay. The dry run does not know them: their mails say so until there is a new one.
const neueRegeln = [] // { rule, dryRunId }
const nochNeu = () => neueRegeln.filter(r => r.dryRunId === vorschau?.dryRunId).map(r => r.rule)

function regelAktion(m) {
  if (wartetNoch(m) || m.rule && !m.group && !m.known) return null // it only waits, stays because of an own rule, or its folder is gone
  const box = el('span', { className: 'ml-aktion' })
  const zeige = () => box.replaceChildren(nochNeu().some(r => regelTrifft(r, m, m.konto))
    ? el('span', { className: 'ok', tabIndex: -1 }, 'Regel angelegt')
    : knopf('Regel aus dieser Mail', guard(async () => {
      const dryRunId = vorschau?.dryRunId
      const rule = await oeffneRegel({ from: m.from, subject: m.subject })
      if (!rule) return
      neueRegeln.push({ rule, dryRunId })
      for (const zeigeAndere of felder?.regelZellen ?? []) zeigeAndere()
      box.querySelector('[tabindex]')?.focus()
      zeigeRegelHinweis()
    })))
  zeige()
  felder?.regelZellen.push(zeige)
  return box
}

let gruppenNach = null // the dry run after which a rule group was switched, a rule or a folder changed (regeln.js)
export function gruppenGeaendert() {
  regelnGeaendert()
  gruppenNach = vorschau?.dryRunId ?? null
  zeigeRegelHinweis()
}

let ordnerNach = null // the dry run after which an account got other folders (konten.js)
export function ordnerGeaendert(konto) {
  if (!vorschau?.konten.some(k => k.account === konto)) return
  ordnerNach = vorschau.dryRunId
  zeigeRegelHinweis()
}

/** Above the list: what the dry run shown does not know yet */
function zeigeRegelHinweis() {
  const n = nochNeu().length
  const gruppen = gruppenNach && gruppenNach === vorschau?.dryRunId
  const ordner = ordnerNach && ordnerNach === vorschau?.dryRunId
  if (!felder || !n && !gruppen && !ordner) return
  felder.regeln.replaceChildren(el('div', { className: 'ergebnis' }, el('p', {},
    el('strong', {}, `${n ? `${n === 1 ? 'Eine neue Regel' : `${zahl(n)} neue Regeln`} gespeichert. ` : ''}${gruppen ? 'Regeln geändert. ' : ''}${ordner ? 'Andere Ordner gewählt. ' : ''}`),
    'Dieser Vergleich kennt das noch nicht. ', knopf('Neu vergleichen',() => $('#sort-form').requestSubmit()))))
}

// --- „Neu sortieren“ is done: the sheet says so and what can still be done, and nothing on it asks for another comparison
let endSatz = null // the sentence at the top of the result, while that is on the page

/** Back to the start, with the choice of the mails */
function fangeNeuAn() {
  if (!endSatz) return
  endSatz = null
  $('#sort-ergebnis').replaceChildren()
  oeffneVorschau(false)
}

/** The result of moving: that it is done, undo, numbers and the mails (from the log, laeufe as in ladeLaufMails) */
function zeigeVerschoben(results, laeufe, { again, status }) {
  const out = $('#sort-ergebnis')
  out.replaceChildren()
  felder = endSatz = null
  if (!results.length) return
  const skip = summe(results, 'skipped') + results.reduce((s, r) => s + (r.inBackup?.skipped ?? 0) + (r.inBackup?.failed ?? 0), 0)
  const weg = summe(results, 'excluded')
  const ordner = new Set(results.flatMap(r => r.createdFolders)).size
  const listen = mailListen()
  const imBackup = results.reduce((s, r) => s + (r.backup?.moved ?? 0), 0)
  const nurDort = results.reduce((s, r) => s + (r.inBackup?.moved ?? 0), 0)
  const server = summe(results, 'moved')
  const alle = server + nurDort
  const bewegt = results.filter(bewegtIn)
  const einzeln = bewegt.length === 1
  const ganz = status === 'done' && !skip
  const [art, wort] = { error: ['fehler', 'Nicht fertig geworden'], cancelled: ['teil', 'Abgebrochen'] }[status] ?? [ganz ? 'ok' : 'teil', 'Fertig']
  const wo = !alle ? '' : !server ? 'Nur im Backup, dein Postfach ist wie vorher.' : imBackup >= server ? 'In deinem Postfach und im Backup.' : `In deinem Postfach${imBackup ? `, ${zahl(imBackup)} davon auch im Backup` : ''}.`
  const runs = bewegt.filter(r => r.runId && r.moved)
  const zurueck = !alle ? '' : runs.some(r => nichtSortiert(r.account)) ? el('span', { className: 'hinweis' }, NUR_SORTIERT)
    : undoKnopf(runs.map(({ account, runId }) => ({ account, runId })), 'Rückgängig machen', false, results.filter(r => r.inBackup?.runId && r.inBackup.moved).map(r => ({ account: r.account, runId: r.inBackup.runId, moved: r.inBackup.moved })))
  endSatz = el('strong', {}, alle ? `${wort}: ${mails(alle)} verschoben` : `${wort}: nichts verschoben`)
  out.append(
    el('div', { className: `ergebnis so-fertig ${art}` }, symbol(art === 'ok' ? 'gut' : 'achtung'),
      el('div', {}, el('p', {}, endSatz), el('p', {}, [wo, ganz && 'Mehr ist nicht zu tun.'].filter(Boolean).join(' ')),
        el('div', { className: 'aktion-liste' }, el('a', { className: 'knopf primaer', href: `#${HIER}` }, 'Zu den Postfächern'), zurueck,
          knopf('Weitere Mails sortieren', () => { fangeNeuAn(); klappeAuf(true); fokusRetten($('#sort-auswahl > summary')) })))),
    laeufe.length ? balken.inbox.element : '',
    el('p', { className: 'hinweis' }, [weg && `${zahl(weg)} abgewählt`, skip && `${zahl(skip)} übersprungen`, server && nurDort && `${zahl(nurDort)} davon nur im Backup`, ordner && `${zahl(ordner)} Ordner angelegt`].filter(Boolean).join(' · ')),
    weg && !again ? el('p', { className: 'hinweis lesebreite' }, 'Die abgewählten Mails sind beim nächsten Mal wieder dabei, auch wenn es von selbst läuft. Ein Stern im Mailprogramm lässt sie dauerhaft liegen.') : '',
    ...results.map(r => kontoBlock(r, true, laeufe.length > 0, again, einzeln)))
  const gruppen = laeufe.map(l => el('div', { className: 'konto-block' }, einzeln ? '' : el('h3', {}, kontoName(l.account)),
    nachOrdner(l.mails).map(([o, liste]) => listen.gruppe({ titel: ordnerTitel(o), ordner: o, konto: l.account, mails: liste.map(m => ({ ...m, account: l.account, runId: l.runId })), feld: korrekturFeld, imFenster: korrekturImFenster }))))
  if (laeufe.length) {
    out.append(el('details', { className: 'zahlen' }, el('summary', {}, 'Mails ansehen'), listen.filter(laeufe.reduce((s, l) => s + l.mails.length, 0)), gruppen))
    balken.inbox.setze(jeOrdner(laeufe.flatMap(l => l.mails), true))
  }
}

/** After undoing from there: once nothing of it is left, the sentence says so */
function zeigeZurueckgenommen() {
  if (!endSatz) return
  const kasten = endSatz.closest('.so-fertig')
  const weg = k => k.dataset.undone === '1'
  const knoepfe = [...$('#sort-ergebnis').querySelectorAll('[data-undo]')]
  const jedes = knoepfe.filter(k => !kasten.contains(k)) // one for each account
  if (!knoepfe.some(k => kasten.contains(k) && weg(k)) && !(jedes.length && jedes.every(weg))) return
  endSatz.textContent = 'Rückgängig gemacht'
  kasten.className = 'ergebnis so-fertig'
  endSatz.closest('p').nextElementSibling.textContent = 'Die Mails wurden zurückgelegt.'
  for (const k of knoepfe) k.hidden = true
  $('#sort-ergebnis').replaceChildren(kasten) // the numbers below told what had been moved
  fokusRetten($('#sort-ergebnis')) // the button is gone
}

/** A file is open in another program, or the backup is busy: Mail-Tools goes on trying by itself */
const folgenNoch = n => `${mails(n)} ${n === 1 ? 'zieht' : 'ziehen'} im Backup noch um, das geschieht von selbst.`

/** What the backup could not follow in a run (backupErgebnis in mitziehen.go) */
function backupNotiz({ cold = 0, open = 0, left = 0, error }) {
  if (open && !cold && !left && !error) return [el('p', { className: 'hinweis' }, folgenNoch(open))]
  const text = [
    error ? `Im Backup nicht mitgezogen: ${error}` : '',
    open ? folgenNoch(open) : '',
    cold ? `${mails(cold)} ${cold === 1 ? 'liegt' : 'liegen'} nur noch in der zweiten Kopie und ${cold === 1 ? 'bleibt' : 'bleiben'} dort im alten Ordner.` : '',
    left ? `${mails(left)} ${left === 1 ? 'ließ' : 'ließen'} sich im Backup nicht verschieben.` : '',
  ].filter(Boolean).join(' ')
  return text ? [el('p', { className: 'warnung' }, text)] : []
}

function regelTabelle(r) {
  return el('div', { className: 'tabelle' }, el('table', {},
    el('caption', {}, 'Nach Regel'),
    el('thead', {}, el('tr', {}, el('th', { scope: 'col' }, 'Regel'), el('th', { scope: 'col', className: 'zahl' }, 'Mails'))),
    el('tbody', {}, r.rules.map(x => el('tr', {}, el('td', {}, regelWort(x.id), x.content ? [' ', inhaltPille()] : ''), el('td', { className: 'zahl' }, zahl(x.n)))))))
}

/** An account in numbers, or what moving did there (applied). gruppen: its mails stand below, by folder; again: folders sorted again;
    einzeln: the run moved mails in this account alone, so the result above has the undo */
function kontoBlock(r, applied, gruppen, again, einzeln) {
  const name = kontoName(r.account)
  const wo = again ? 'liegen' : imEingang([r.account])
  const b = applied ? r.inBackup : null // what moved in the backup alone
  const leer = applied ? !r.moved && !r.skipped && !r.excluded && !b : !r.moved && !r.offered && (again || !r.unmatchedCount && !r.starred && !r.byHand && !r.stayRule && !r.waiting && !r.later && !r.suggested && !r.groupOff && !r.spared && !r.foldersGone.length)
  if (leer) return el('p', { className: 'konto-notiz' }, el('strong', {}, name), ': nichts zu verschieben.')
  const anzahl = el('span', { className: 'zahl' }, applied ? `${mails(bewegtIn(r))} verschoben` : mails(r.moved))
  if (!applied) felder.konten[r.account] = anzahl
  const kopf = el('div', { className: 'konto-kopf' }, el('h3', {}, name), anzahl)
  const notizen = []
  if (applied && r.excluded) notizen.push(el('p', {}, `${mails(r.excluded)} abgewählt, ${r.excluded === 1 ? 'bleibt' : 'bleiben'} ${wo}.`))
  if (applied && r.backup) notizen.push(...backupNotiz(r.backup))
  if (b?.moved) notizen.push(el('p', { className: 'hinweis' }, r.moved ? `${zahl(b.moved)} davon gibt es nur noch im Backup.` : 'Nur im Backup, auf dem Server hat sich nichts geändert.'))
  if (b?.skipped || b?.failed) notizen.push(el('p', { className: 'warnung' }, `${mails((b.skipped ?? 0) + (b.failed ?? 0))} im Backup übersprungen: seit dem Vergleich verschoben oder gerade geöffnet.`))
  if (r.createdFolders.length && (applied || !gruppen)) notizen.push(el('p', { className: 'hinweis' }, `${applied ? 'Neu angelegt' : 'Wird angelegt'}: ${ordnerNamen(r.createdFolders)}`))
  if (applied && r.limited) notizen.push(el('p', { className: 'warnung' }, 'Limit erreicht. Für den Rest noch einmal vergleichen.'))
  if (!applied && r.groupOff) {
    notizen.push(el('p', { className: 'hinweis' }, `${mails(r.groupOff)} ${r.groupOff === 1 ? 'bleibt' : 'bleiben'} ${wo}, weil die Gruppe ausgeschaltet ist: ${
      r.groupsOff.map(g => `${g.id} (${zahl(g.n)})`).join(', ')}. `, el('a', { href: '#sortieren/regeln' }, 'Gruppen ändern')))
  }
  if (!applied && r.waiting) {
    notizen.push(el('p', { className: 'hinweis' }, `${mails(r.waiting)} ${r.waiting === 1 ? 'wartet' : 'warten'} noch ${wo}: ein Anmeldecode, bis er abgelaufen ist, eine wichtige Meldung, bis du sie gelesen hast, oder eine Mail, bis sie für ihre Regel alt genug ist. Der erste Lauf danach sortiert sie.`))
  }
  if (!applied && r.later) {
    notizen.push(el('p', { className: 'hinweis' }, `${mails(r.later)} ${r.later === 1 ? 'wartet' : 'warten'} in einem Ordner mit eigener Regel, bis ${r.later === 1 ? 'sie' : 'jede'} alt genug oder gelesen ist. Der erste Lauf danach verschiebt sie.`))
  }
  if (!applied && r.suggested) {
    notizen.push(el('p', { className: 'hinweis' }, `${mails(r.suggested)} ${r.suggested === 1 ? 'bleibt' : 'bleiben'} ${wo}, weil die Regel nur vorschlägt. `, el('a', { href: '#uebersicht' }, 'Auf der Übersicht durchgehen')))
  }
  if (!applied && r.spared) {
    notizen.push(el('p', { className: 'hinweis' }, `${mails(r.spared)} ${r.spared === 1 ? 'bleibt' : 'bleiben'} ${wo}, obwohl eine Spamregel zutrifft: Du kennst ${r.spared === 1 ? 'den Absender' : 'die Absender'}.`))
  }
  if (!applied && r.bodyChecked) notizen.push(el('p', { className: 'hinweis' }, `Bei ${mails(r.bodyChecked)} ohne andere Regel wurde auch der Text geprüft.`))
  if (!applied && r.bodyLimited) notizen.push(el('p', { className: 'warnung' }, 'Obergrenze für Textprüfungen erreicht: Bei älteren Mails ohne Regel wurde der Text diesmal nicht geprüft.'))
  if (applied && r.skipped) {
    notizen.push(el('p', { className: 'warnung' }, r.skippedSources?.length
      ? `${mails(r.skipped)} übersprungen: Der Ordner ${ordnerNamen(r.skippedSources)} wurde seit dem Vergleich auf dem Server neu angelegt.`
      : `${mails(r.skipped)} übersprungen: nicht mehr da oder inzwischen markiert.`))
  }
  const tabellen = []
  if (r.rules.length) tabellen.push(regelTabelle(r))
  else if (!applied && !again && !r.stayRule && !r.waiting && !r.suggested && !r.groupOff && !r.spared && !r.folderGone) notizen.push(el('p', { className: 'hinweis' }, 'Keine Mail passt auf eine Regel.'))
  if (!applied && !again && r.unmatchedTop?.length) {
    tabellen.push(el('div', { className: 'tabelle' }, el('table', {},
      el('caption', {}, `Ohne Regel: ${zahl(r.unmatchedCount)}, häufigste Absender`),
      el('thead', {}, el('tr', {}, el('th', { scope: 'col' }, 'Absender'), el('th', { scope: 'col', className: 'zahl' }, 'Mails'))),
      el('tbody', {}, r.unmatchedTop.map(x => el('tr', {}, el('td', { className: 'umbruch' }, x.from), el('td', { className: 'zahl' }, zahl(x.n))))))))
  }
  return el('div', { className: 'konto-block' }, kopf, notizen,
    applied && !einzeln && (r.runId && r.moved || b?.runId) ? el('p', {}, undoFeld(r, 'In diesem Postfach rückgängig machen', true, b?.runId ? [{ account: r.account, runId: b.runId, moved: b.moved }] : [])) : '',
    !tabellen.length ? '' : !applied ? el('div', { className: 'tabellen-paar' }, tabellen)
      : el('details', { className: 'zahlen', open: !gruppen }, el('summary', {}, 'Zahlen nach Regel'), el('div', { className: 'tabellen-paar' }, tabellen)))
}

/** undoKnopf, or what stands there if the method of the account does not allow it. backup: what the run moved in the backup alone, as in undoKnopf */
const undoFeld = (run, text, leise, backup = []) => (run.runId && nichtSortiert(run.account) ? el('span', { className: 'hinweis' }, NUR_SORTIERT) : undoKnopf(run.runId ? [run] : [], text, leise, backup))

/** runs: [{ account, runId }], one or those of a run in several accounts; backup: [{ account, runId, moved }], what it moved in the backup alone. tag: they are all those of
    a day (zeitraumWann), and have moved and noId */
function undoKnopf(runs, text, leise = true, backup = [], tag = '') {
  const k = knopf(text, aktion(() => macheLaeufeRueckgaengig(runs, () => {
    k.textContent = 'Mache rückgängig …'
    return () => { if (k.dataset.undone !== '1') k.textContent = text }
  }, backup, tag)), leise ? 'leise' : '')
  Object.assign(k.dataset, { undo: '1', runId: [...runs, ...backup].map(r => r.runId).join(' ') })
  k.disabled = belegt()
  return k
}

/** Asks before undoing the runs of a day (undoKnopf): how many mails go back in each account */
function frageTag(runs, backup, tag) {
  const zeilen = [...new Set(runs.map(r => r.account))].map(k => `${kontoName(k)}: ${mails(summe(runs.filter(r => r.account === k), 'moved'))}`)
  const dort = [...new Set(backup.map(r => r.account))].map(k => `${kontoName(k)}: ${mails(summe(backup.filter(r => r.account === k), 'moved'))} nur im Backup`)
  const ohneId = summe(runs, 'noId')
  return bestaetige({
    titel: 'Alle diese Läufe rückgängig machen?',
    zeilen: [
      `Was von selbst verschoben wurde, ${tag}:`,
      el('ul', {}, [...zeilen, ...dort].map(z => el('li', {}, z))),
      'Die Mails kommen in ihren ursprünglichen Ordner zurück. Was inzwischen woanders liegt, bleibt dort.',
      weiterSatz(runs),
      ...(ohneId ? [ohneMessageId(ohneId)] : []),
    ],
    ok: 'Rückgängig machen',
  })
}

/** The rules go on. About the inbox alone: what goes back to another folder (a move by hand, a folder sorted again) no usual run looks at */
const weiterSatz = runs => `Die Regeln gelten weiter: Was in den ${standardOrdner(runs.map(r => r.account)) === 'INBOX' ? 'Posteingang' : 'Standardordner'} zurückkommt, kann der nächste Lauf wieder verschieben.`

/** Asks before undoing runs ([{ account, runId }]), and what they moved in the backup alone. The log says how many mails they moved and which cannot be found again. */
async function frageRueckgaengig(runs, backup) {
  const laeufe = runs.length ? await api(`/api/sorter/runs/mails?${laufAngaben(runs)}`) : []
  const zeilen = [...laeufe.map(l => `${kontoName(l.account)}: ${mails(l.mails.length)}, verschoben ${wann(l.runId)}`),
    ...backup.map(l => `${kontoName(l.account)}: ${mails(l.moved)} nur im Backup, verschoben ${wann(l.runId)}`)]
  const ohneId = laeufe.flatMap(l => l.mails).filter(m => !m.messageId).length
  return bestaetige({
    titel: 'Lauf rückgängig machen?',
    zeilen: [
      zeilen.length === 1 ? `${zeilen[0]}.` : el('ul', {}, zeilen.map(z => el('li', {}, z))),
      'Die Mails kommen in ihren ursprünglichen Ordner zurück. Was inzwischen woanders liegt, bleibt dort.',
      laeufe.length ? weiterSatz(laeufe) : 'Dein Postfach ändert sich nicht.',
      ...(ohneId ? [ohneMessageId(ohneId)] : []),
    ],
    ok: 'Rückgängig machen',
  })
}

/** Asks, then undoes these runs ([{ account, runId }]) and what they moved in the backup alone; zeigeAn says that it is under way and returns what takes that back. tag as in undoKnopf */
export async function macheLaeufeRueckgaengig(runs, zeigeAn, backup = [], tag = '') {
  if (!await (tag ? frageTag(runs, backup, tag) : frageRueckgaengig(runs, backup))) return
  const fertig = zeigeAn?.()
  const nur = liste => liste.map(({ account, runId }) => ({ account, runId }))
  try {
    await starte('/api/sorter/undo', { runs: nur(runs), backup: nur(backup) })
  } finally {
    fertig?.()
  }
}

$('#sort-form').addEventListener('submit', aktion(async (e) => {
  e.preventDefault()
  const fehlt = auswahlFehlt()
  if (fehlt) { klappeAuf(true); return feldFehler(...fehlt) }
  if (!vorschauOffen() && vergleichStand()?.gilt) { // it is there already, only folded in
    klappeAuf(false)
    oeffneVorschau(true)
    return fokusRetten($('#sort-ergebnis'))
  }
  vorschau = null
  vomHinweis = ''
  const lauf = starte('/api/sorter/run', auswahl())
  klappeAuf(false) // the choice stands in one line above the result
  try {
    await lauf
  } catch (err) {
    klappeAuf(true)
    if (err.field === 'since') return feldFehler($('#sn-ab'), err.message)
    throw err
  }
}))

/** Folds the choice out or in; the button of the comparison goes with it */
function klappeAuf(auf) {
  $('#sort-auswahl').open = auf
  aktualisiereKnoepfe()
}
$('#sort-auswahl').addEventListener('toggle', aktualisiereKnoepfe)
starteAuswahl(aktualisiereKnoepfe)

$('#btn-cancel').addEventListener('click', guard(async () => {
  await beschaeftigt($('#btn-cancel'), 'Breche ab …', () => api('/api/sorter/cancel', { method: 'POST' }))
  Object.assign($('#btn-cancel'), { disabled: true, textContent: 'Wird abgebrochen …' })
}))
$('#btn-apply').addEventListener('click', aktion(async () => {
  if (!vorschau) return
  const v = vorschau
  const weg = abgewaehlt()
  const n = ausgewaehlt()
  const ordner = neueOrdner()
  const konten = v.konten.map(k => [k.account, k.moved - abgewaehlt(k.account) + dazu(k.account)]).filter(([, m]) => m)
  const ausSpam = Object.values(v.listen ?? {}).flatMap(k => k.mails.filter(m => m.why && wahl.an(m))).length
  const dort = nurBackup()
  const server = n > dort
  const ja = await bestaetige({
    titel: server && dort ? `${mails(n)} verschieben?` : server ? `${mails(n)} in deinem Postfach verschieben?` : `${mails(n)} im Backup verschieben?`,
    zeilen: [
      server ? 'Das ändert die Ordner auf dem Mailserver, also auch in deinem Mailprogramm und auf dem Handy. Gelöscht wird nichts.' : 'Nur im Backup auf diesem Rechner: Dein Postfach ändert sich nicht, gelöscht wird nichts.',
      el('ul', {},
        el('li', {}, `Postfächer: ${konten.map(([k, m]) => `${kontoName(k)} (${zahl(m)})`).join(', ')}`),
        v.since ? el('li', {}, `Zeitraum: Mails ab ${datum(v.since)}`) : '',
        server && dort ? el('li', {}, `Davon nur im Backup: ${zahl(dort)}`) : '',
        ausSpam ? el('li', {}, `Aus Spam oder Papierkorb: ${zahl(ausSpam)}`) : '',
        ordner ? el('li', {}, `Neue Ordner: ${zahl(ordner)}`) : '',
        weg ? el('li', {}, `Abgewählt: ${zahl(weg)}, ${weg === 1 ? 'bleibt' : 'bleiben'} ${v.again ? 'liegen' : 'diesmal liegen'}`) : ''),
      ...(server && backupStand()?.accounts.some(k => k.anzeige !== 'nie') ? ['Im Backup ziehen die Mails mit um.'] : []),
      'Der Lauf lässt sich danach rückgängig machen.',
    ],
    ok: `${mails(n)} verschieben`,
  })
  if (!ja || vorschau !== v) return
  await starte('/api/sorter/apply', { dryRunId: v.dryRunId, ...wahlAlsListen(v) })
}))
$('#btn-lassen').addEventListener('click', () => {
  oeffneVorschau(false)
  melde('Es bleibt alles, wie es ist.')
  fokusRetten($('#btn-dry'))
})

// --- Where it is asked for from elsewhere: the notification and the overview (#postfaecher?vergleich) want a fresh comparison at once
let bereit = false
let gewuenscht = false
function vergleiche() {
  if (!bereit || !gewuenscht) return
  gewuenscht = false
  merkeAngaben('sortieren') // reloading the page shall not read the server again
  fangeNeuAn()
  if (belegt()) return melde('Gerade läuft noch etwas. Danach zeigt „Vergleich ansehen“, was sich auf dem Server ändern würde.')
  if (vorschauOffen()) oeffneVorschau(false)
  vorschau = null
  waehleKurz('posteingang')
  $('#sort-form').requestSubmit()
}
/** The page is up and has taken up what ran (app.js) */
export function sortierenBereit() { bereit = true; vergleiche() }

// „Ansehen“ of the hint after a change of the rules (regelhinweis.js) starts a comparison once. After that it leads to the same one, until the rules change
// again or it is too old: it takes minutes, and the owner may have unticked mails in it.
let vomHinweis = '' // the accounts of the hint that the comparison running or shown was started for, '' for any other
const vergleichLaeuft = () => laeuft('sortieren') && stand.sortieren.kind === 'dryrun' && !stand.sortieren.kurz && !stand.sortieren.agent

/** Is the comparison there the one of the hint for these accounts, and as it would be made now? Then its choice is in the form again. */
async function giltNoch(konten) {
  const v = vorschau
  if (!v?.again || Date.now() >= v.expiresAt) return false
  if (vomHinweis === konten) setzeAuswahl(v) // the folders may have become more since then
  if (veraltet()) return false
  const { valid } = await api(`/api/sorter/dryrun/${v.dryRunId}/gilt`)
  return valid && vorschau === v
}

async function zeigeVomHinweis(namen) {
  const konten = JSON.stringify([...namen].sort())
  if (vomHinweis === konten && vergleichLaeuft()) return // its progress is on the page, and then the result
  waehleKurz('einsortierte', namen)
  if (await giltNoch(konten)) {
    oeffneVorschau(true)
    return fokusRetten($('#sort-ergebnis'))
  }
  if (belegt()) return melde('Gerade läuft noch etwas. Danach zeigt „Vergleich ansehen“, was sich ändern würde.')
  waehleKurz('einsortierte', namen)
  if (vorschauOffen()) oeffneVorschau(false)
  vorschau = null
  $('#sort-form').requestSubmit()
  vomHinweis = konten
}

// --- The runs, below the mailboxes. With runs, a place in the log or some days in the address the page shows only their mails.
let gezeigteLaeufe = [] // run= values of the address
let gezeigtSeit = null // seit= value of the address: what was sorted from this place in the log on (overview)
let gezeigtBackup = null // backup= value beside it: what was filed in the backups after this moment
let gezeigterZeitraum = null // zeitraum= value of the address, <from>..<to>: what ran by itself on these days (internal/server/laufzeitraum.go)

const laufAngaben = runs => new URLSearchParams(runs.map(r => ['run', `${r.account}|${r.runId}`])).toString()

/** From the list of the runs its own page is left; back in the browser leads to it again */
const aufSeite = (angaben) => {
  if (sichtbar(HIER)) merkeAngaben('laeufe')
  geheZu(HIER, angaben)
}

/** The mails of these runs ([{ account, runId }]) in the mail window */
export const zeigeLaeufe = runs => laufFenster(laufAngaben(runs))

/** The mails of the runs nobody started from this day to that one */
const zeigeZeitraum = ({ from, to }) => laufFenster(`zeitraum=${from}..${to}`)

/**
 * Opens the mails of runs in the window, by account and folder; angaben: those of the page that shows them with the times and „Rückgängig“ (ladeLaufMails), which the button
 * below leads to. What has no mails to show, because it moved them in the backup alone, opens there. vorSeite runs before that page opens, gesehen once the mails are there.
 */
async function laufFenster(angaben, { vorSeite = null, gesehen = null } = {}) {
  const laeufe = await api(`/api/sorter/runs/mails?${angaben}`)
  const da = laeufe.filter(l => l.mails.length)
  const zurSeite = () => { vorSeite?.(); aufSeite(angaben) }
  if (!da.length) return zurSeite()
  const konten = [...new Set(da.map(l => l.account))]
  const gruppen = konten.flatMap(konto => nachOrdner(da.filter(l => l.account === konto).flatMap(mailsVonLauf))
    .map(([ordner, x]) => ({ titel: ordnerTitel(ordner), ordner, konto, mails: x, wo: konten.length > 1 ? kontoName(konto) : '', knoepfe: laufImFenster })))
  const nurDort = summe(laeufe.flatMap(l => l.inBackup ?? []), 'moved')
  const mehr = da.filter(l => l.filed).reduce((s, l) => s + l.total - l.mails.length, 0) // of those only the newest are here
  const zu = oeffneMails({
    gruppen, titel: laufTitel(da, new URLSearchParams(angaben)),
    hinweis: [mehr && `Dazu ${zahl(mehr)} ältere, die im Backup einsortiert wurden.`, nurDort && `Dazu ${mails(nurDort)} nur im Backup.`].filter(Boolean).join(' '),
    seite: { text: da.some(l => !l.undone && !l.filed && !nichtSortiert(l.account)) ? 'Rückgängig machen …' : 'Als Seite öffnen', tun: zurSeite },
  })
  await gesehen?.()
  await zu
}

const mailsVonLauf = l => l.mails.map(m => ({ ...m, account: l.account, runId: l.runId, undone: l.undone, filed: l.filed }))

/** What the mails are, in words: „Seit deinem letzten Besuch“, „Lauf (heute 14:00)“ */
function laufTitel(da, angaben) {
  if (angaben.has('seit')) return 'Seit deinem letzten Besuch'
  if (angaben.has('zeitraum')) return `${gross(tageText(...angaben.get('zeitraum').split('..')))}, von selbst`
  // One run has every account once at most; what the assistant moved step by step are several
  return new Set(da.map(l => l.account)).size === da.length ? `Lauf (${wann(da.map(l => l.runId).sort()[0])})` : `${zahl(da.length)} Läufe`
}

/** „November 2026“, „1. bis 22. Dezember“ of a month that has not all its days there, „heute“ or the date of a single day */
function tageText(from, to) {
  const [a, b] = [from, to].map(d => new Date(`${d}T00:00:00`))
  const vor = n => { const t = new Date(); t.setDate(t.getDate() - n); return t.toDateString() }
  if (from === to) return { [vor(0)]: 'heute', [vor(1)]: 'gestern' }[a.toDateString()] ?? tagLang(a)
  if (a.getDate() !== 1 || from.slice(0, 7) !== to.slice(0, 7)) return `${tagLang(a)} bis ${tagLang(b)}`
  if (new Date(b.getFullYear(), b.getMonth(), b.getDate() + 1).getDate() === 1) return b.toLocaleDateString('de-DE', { month: 'long', year: 'numeric' })
  return `1. bis ${b.toLocaleDateString('de-DE', { day: 'numeric', month: 'long' })}`
}

let ungesehen = null // { from, gesehen: notes it } of the overview or the list, until its mails are shown here

/** Opens the mails the overview counts (sorted: from this place in the log on, and from this moment on in the backup). Once they are there they count as
    seen, up to where the overview had read (upTo, filedUpTo), so that what a run moves meanwhile stays new. */
export function zeigeSeit({ from, upTo, filedFrom, filedUpTo }) {
  const gesehen = () => api('/api/gesehen', { method: 'POST', body: { upTo, filed: filedUpTo } })
  return laufFenster(new URLSearchParams({ seit: from, backup: filedFrom }).toString(), { gesehen, vorSeite: () => { ungesehen = { from: String(from), gesehen } } })
}

async function merkeGesehen() {
  if (ungesehen?.from !== gezeigtSeit) return // reloaded or from the history: that was noted when it was opened
  const { gesehen } = ungesehen
  ungesehen = null
  await gesehen()
}

const nurLauf = () => gezeigtSeit != null || gezeigterZeitraum != null || gezeigteLaeufe.length > 0

beimZeigen(HIER, (angaben) => {
  gezeigteLaeufe = angaben.getAll('run')
  gezeigtSeit = angaben.get('seit')
  gezeigtBackup = angaben.get('backup')
  gezeigterZeitraum = angaben.get('zeitraum')
  if (nurLauf()) $('#lauf-mails').replaceChildren(el('p', { className: 'hinweis' }, 'Lade Mails …'))
  // „Neu sortieren …“ of an account (?neu=<account>), after its method was changed also with the inbox alone (&was=posteingang), „noch einmal sortierst“ of the
  // page „Regeln“ (?ordner), and its hint after a change of the rules (?ordner&los&konto=<account>…). With los the comparison is wanted at once (zeigeVomHinweis).
  if (angaben.has('ordner') || angaben.has('neu')) {
    const los = angaben.has('los') && bereit
    fangeNeuAn()
    klappeAuf(!los)
    merkeAngaben('sortieren') // reloading the page shall not choose anew, or read the server again
    guard(async () => {
      await ladeOrdner()
      if (los) return zeigeVomHinweis(angaben.getAll('konto'))
      if (angaben.has('neu')) waehleKurz(angaben.get('was') === 'posteingang' ? 'posteingang' : 'alle', [angaben.get('neu')])
      else waehleKurz('einsortierte', angaben.getAll('konto'))
    })()
  } else guard(ladeOrdner)()
  if (angaben.has('vergleich')) { gewuenscht = true; setTimeout(vergleiche) } // once the view is there
  guard(ladeLaeufe)()
})

const ladeLaeufe = () => (nurLauf() ? ladeLaufMails() : ladeLaufListe())
/** After whatever may have changed the runs */
export const laeufeNeu = async () => { if (sichtbar(HIER)) await guard(ladeLaeufe)() }
// Tray, schedule and agents add runs too
setInterval(() => { if (sieht('liste') && !document.hidden &&!laeuft('sortieren')) ladeLaufListe({ abfrage: true }).catch(() => {}) }, 10_000)

/** The mails of the runs in the address: by account, then by folder, however many runs there are */
async function ladeLaufMails() {
  const gefragt = gezeigteLaeufe
  const seit = gezeigtSeit != null
  const zeitraum = gezeigterZeitraum
  const laeufe = await api(`/api/sorter/runs/mails?${new URLSearchParams(seit ? { seit: gezeigtSeit, backup: gezeigtBackup ?? '' } : zeitraum ? { zeitraum } : gefragt.map(r => ['run', r]))}`)
  if (gefragt !== gezeigteLaeufe) return // another one was opened meanwhile
  const da = laeufe.filter(l => l.mails.length)
  const imBackup = laeufe.flatMap(l => l.inBackup ?? []) // of some days: runs that moved mails in the backup alone
  const offen = new Set([...$('#lauf-mails').querySelectorAll('details[data-konto][open]')].map(d => d.dataset.konto)) // of the same view, after one run was undone
  const listen = mailListen()
  const gesamt = da.reduce((s, l) => s + (l.filed ? l.total : l.mails.length), 0)
  const zurueck = da.filter(l => l.undone).reduce((s, l) => s + l.mails.length, 0)
  const tage = zeitraum && gross(tageText(...zeitraum.split('..')))
  $('#lauf-mails').replaceChildren(
    el('div', { className: 'kennzahlen' },
      el('h3', {}, zeitraum ? `${tage}, von selbst: ${da.length || !imBackup.length ? mails(gesamt) : `${mails(summe(imBackup, 'moved'))} im Backup`} verschoben`
        : da.length ? seit ? `Seit deinem letzten Besuch: ${mails(gesamt)} sortiert` : `${laufTitel(da, new URLSearchParams())}: ${mails(gesamt)} verschoben` : seit ? 'Hier ist nichts mehr zu sehen.' : 'Im Protokoll stehen keine Mails zu diesem Lauf.'),
      zurueck ? el('p', {}, zurueck === gesamt ? 'Rückgängig gemacht' : `Davon ${zahl(zurueck)} rückgängig gemacht`) : ''),
    listen.filter(gesamt),
    ...[...new Set(da.map(l => l.account))].map((account) => {
      const eigene = da.filter(l => l.account === account)
      const liste = eigene.flatMap(mailsVonLauf).map(m => ({ ...m, hinweis: !m.undone ? undefined : m.messageId ? 'rückgängig gemacht' : 'nicht zurückgeholt, keine Message-ID' }))
      return el('div', { className: 'konto-block' },
        el('div', { className: 'konto-kopf' }, el('h3', {}, kontoName(account)), el('span', { className: 'zahl' }, mails(eigene.reduce((s, l) => s + (l.filed ? l.total : l.mails.length), 0)))),
        eigene.filter(l => l.filed).map(l => el('p', { className: 'hinweis' }, l.total > l.mails.length ? `${mails(l.total)} im Backup einsortiert, dein Postfach blieb, wie es war. Hier stehen die neuesten ${zahl(l.mails.length)}, alle anderen findest du im Archiv.`
          : `${mails(l.total)} im Backup einsortiert, dein Postfach blieb, wie es war.`)),
        laufZeiten(account, eigene.filter(l => !l.filed)),
        nachOrdner(liste).map(([ordner, x]) => listen.gruppe({ titel: ordnerTitel(ordner), ordner, konto: account, mails: x, feld: laufFeld, imFenster: laufImFenster })))
    }),
    ...[...new Set(imBackup.map(k => k.account))].map((account) => {
      const eigene = imBackup.filter(k => k.account === account)
      return el('div', { className: 'konto-block' },
        el('div', { className: 'konto-kopf' }, el('h3', {}, `${kontoName(account)}, nur im Backup`), el('span', { className: 'zahl' }, mails(summe(eigene, 'moved')))),
        zeitenListe(`${account} backup`, eigene.map(k => el('li', {}, el('span', {}, `${wann(k.runId)}: ${mails(k.moved)}`), ' ',
          k.undone ? el('span', { className: 'hinweis' }, 'rückgängig gemacht') : backupUndoKnopf([k], 'Rückgängig')))))
    }))
  for (const d of $('#lauf-mails').querySelectorAll('details[data-konto]')) d.open = offen.has(d.dataset.konto)
  if (seit) await merkeGesehen()
}

/** An undone run has nothing to correct, nor has what was only filed in the backup; where the run is itself the owner's move, taking that back changes the whole page */
const laufFeld = m => (m.undone || m.filed ? null : korrekturFeld(m, m.rule !== 'von-hand' ? null : async () => {
  await ladeLaufMails()
  fokusRetten($('#lauf-zurueck'))
}))

/** The same below the open mail. After taking back the owner's own move there is nothing left to show of it */
const laufImFenster = (m, neu) => (m.undone || m.filed ? null : korrekturImFenster(m, m.rule !== 'von-hand' ? neu : async () => {
  schliesseMails()
  await laeufeNeu()
}))

const EINZELN = 5 // more runs of an account than this are folded in: after a long absence the mails come first

/** When each run moved these mails, with undo. That always takes back the whole run, also the part seen earlier (total). */
function laufZeiten(account, laeufe) {
  return zeitenListe(account, laeufe.map((l) => {
    const n = l.mails.length
    const alle = l.total ?? n
    return el('li', {}, el('span', {}, `${wann(l.runId)}: ${alle > n ? `${zahl(n)} von ${mails(alle)}` : mails(n)}`), ' ',
      l.undone ? el('span', { className: 'hinweis' }, 'rückgängig gemacht') : undoFeld({ account, runId: l.runId }, alle > n ? 'Ganzen Lauf rückgängig' : 'Rückgängig'))
  }))
}

function zeitenListe(konto, zeilen) {
  const liste = el('ul', { className: 'lauf-zeiten' }, zeilen)
  if (zeilen.length <= EINZELN) return liste
  const d = el('details', { className: 'zahlen' }, el('summary', {}, `${zahl(zeilen.length)} Läufe`), liste)
  d.dataset.konto = konto
  return d
}

// --- The list (internal/server/laufliste.go): a run somebody started is one row, however many accounts it had. All that ran by itself on a day is one row, too, and what
// is older than a week one row a month (period, laufzeitraum.go)
const GESTARTET = { oberflaeche: 'von Hand', tray: 'aus dem Tray-Menü', zeitplan: 'nach Zeitplan', verschoben: 'von dir verschoben', zwischendurch: 'neu angekommen' }
const LAEUFE = 20 // rows at first and with every „Ältere zeigen“
const ZIELE = 4 // folders named in a row
let anzahl = LAEUFE
let gezeigteListe = '' // as JSON, with the day: „heute“ is another one tomorrow
/** What a run sorted in the backup alone, not what matching with the mailbox moved there */
const nurDortVon = l => (l.inBackup ?? []).filter(k => !k.compare)

const nurVerschoben = $('#lauf-nur')
nurVerschoben.checked = speicher.get('mt-laeufe-nur') === '1'
nurVerschoben.addEventListener('change', guard(async () => {
  speicher.set('mt-laeufe-nur', nurVerschoben.checked ? '1' : null)
  anzahl = LAEUFE
  await ladeLaufListe()
}))
$('#lauf-mehr').addEventListener('click', guard(async () => {
  const da = $('#lauf-zeilen').children.length
  anzahl += LAEUFE
  await ladeLaufListe()
  fokusRetten($('#lauf-zeilen').children[da]?.querySelector('button') ?? $('#t-laeufe')) // the button may be gone: go on with the older ones
}))

async function ladeLaufListe(options = {}) {
  const gefragt = `anzahl=${anzahl}${nurVerschoben.checked ? '&nur=verschoben' : ''}`
  const l = await api(`/api/laeufe?${gefragt}`, options)
  if (gefragt !== `anzahl=${anzahl}${nurVerschoben.checked ? '&nur=verschoben' : ''}`) return // asked anew meanwhile
  const neu = JSON.stringify([l, stand.konten?.accounts.map(k => k.display), new Date().toDateString()])
  if (neu === gezeigteListe) return
  gezeigteListe = neu
  zeigeTage(l.days)
  zeigeNeues(l.new)
  zeigeGesperrte(l.runs)
  $('#lauf-zeilen').replaceChildren(...(l.runs.length ? l.runs.map(laufZeile)
    : [leerZeile(5, nurVerschoben.checked ? 'Noch nichts verschoben.' : 'Noch keine Läufe. Ab jetzt steht hier jeder, auch aus Tray-Menü und Zeitplan.')]))
  const rest = l.total - l.runs.length
  $('#lauf-mehr').parentElement.hidden = !rest
  $('#lauf-mehr').textContent = `Ältere zeigen (${zahl(rest)})`
}

/** What was sorted since the last look, whoever started it, with the list the overview opens for it. Its runs are in the rows below as well, so it is a line above them */
function zeigeNeues(s) {
  const p = $('#lauf-neu')
  p.hidden = !s.count
  if (!s.count) return p.replaceChildren()
  const ansehen = knopf('Ansehen', guard(async () => {
    await zeigeSeit(s)
    if (!sieht('liste')) return
    await ladeLaufListe() // the line goes, they are seen
    fokusRetten($('#t-laeufe'))
  }))
  ansehen.setAttribute('aria-label', `Ansehen: ${mails(s.count)}, die sortiert wurden`)
  p.replaceChildren(el('span', {}, `${s.seenAt ? `Seit deinem letzten Besuch (${wann(s.seenAt)})` : 'Heute'}: ${mails(s.count)} sortiert`), ansehen)
}

let gezeigteTage = ''
function zeigeTage(tage) {
  const n = summe(tage, 'count')
  $('#lauf-tage').hidden = !n
  const neu = JSON.stringify([tage, bereiche(tage.flatMap(t => t.folders))]) // more rows in the list below leave the chart as it is
  if (neu === gezeigteTage) return
  gezeigteTage = neu
  if (n) $('#lauf-tage').replaceChildren(el('div', { className: 'abschnitt-kopf' }, el('h3', {}, `Sortiert in den letzten ${tage.length} Tagen`), el('span', { className: 'zahl' }, mails(n))), tageDiagramm(tage))
}

const gross = s => s[0].toUpperCase() + s.slice(1)

/** When the runs of such a row were: „heute 00:10 bis 17:40“, „1. bis 22. Dezember“ */
function zeitraumWann({ at, period: z }) {
  if (z.month) return tageText(z.from, z.to)
  return uhrzeit(z.first) === uhrzeit(at) ? wann(at) : `${wann(z.first)} bis ${uhrzeit(at)}`
}

function laufZeile(l) {
  const z = l.period
  const bewegt = l.accounts.filter(k => k.runId && k.moved)
  const offen = bewegt.filter(k => !k.undone)
  const frei = offen.filter(k => !k.locked)
  const backup = (l.inBackup ?? []).filter(k => k.moved)
  const imBackup = backup.filter(k => !k.undone)
  const mit = frei.length ? imBackup.filter(k => !k.compare) : [] // „Neu sortieren …“ moved them in the same run, so one click takes back both
  const nurBackup = backup.length && !(z ? l.moved : bewegt.length) // then its button stands where the others have theirs
  const wer = z ? zeitraumWann(l) : wann(l.at)
  const beschriftet = (k, text) => { k.setAttribute('aria-label', z ? `${text}: ${wer}, von selbst` : `${text}: Lauf ${wer}`); return k }
  const dort = nurDortVon(l)
  const je = l.accounts.length ? [...l.accounts, ...dort] : l.inBackup ?? []
  const konten = [...new Set(je.map(k => k.account))].map(account => ({ account, moved: summe(je.filter(k => k.account === account), 'moved') }))
  const ansehen = z ? l.moved + backup.length > 0 : bewegt.length > 0
  const zurueck = z?.month ? '' : frei.length ? undoKnopf(frei, 'Rückgängig', true, mit, z ? wer : '') : nurBackup && imBackup.length ? backupUndoKnopf(imBackup, 'Rückgängig') : ''
  return el('tr', { className: z ? ansehen && !z.open ? 'ruhig' : '' : bewegt.length + backup.length && !offen.length && !imBackup.length ? 'ruhig' : '' },
    el('td', { className: 'nowrap', attrs: { 'data-label': 'Wann' } }, el('div', {}, wer, el('span', { className: 'unterzeile' }, z ? `von selbst, ${zahl(z.runs)} Läufe` : l.agent ?? GESTARTET[l.trigger] ?? ''))),
    el('td', { className: 'lauf-konten', attrs: { 'data-label': 'Postfächer' } }, el('div', {}, konten.length
      ? konten.map(k => el('div', {}, kontoName(k.account), konten.length > 1 && k.moved ? el('span', { className: 'hinweis' }, ` ${zahl(k.moved)}`) : '')) : '–')),
    el('td', { className: 'zahl', attrs: { 'data-label': 'Mails' } }, nurBackup ? zahl(summe(backup, 'moved')) : l.accounts.length ? zahl(l.moved + summe(dort, 'moved')) : '–'),
    el('td', { className: 'lauf-wohin', attrs: { 'data-label': 'Wohin' } }, el('div', {},
      backup.length && l.folders.length ? el('span', { className: 'lauf-wo' }, 'Auf dem Server') : '', nurBackup && !l.pending ? '' : wohin(l), ...(z ? zeitraumNotizen(l) : laufNotizen(l, bewegt, offen)),
      backup.length ? backupTeil(backup, z?.month ? [] : imBackup.filter(k => !mit.includes(k)), nurBackup, !z) : '')),
    el('td', { className: 'aktionen' }, !ansehen && !zurueck ? '' : el('div', { className: 'aktion-liste' },
      !ansehen ? '' : beschriftet(knopf('Ansehen', guard(() => (z ? zeigeZeitraum(z) : zeigeLaeufe(bewegt)))), 'Ansehen'),
      zurueck && beschriftet(zurueck, frei.length ? 'Rückgängig' : 'Im Backup rückgängig'))))
}

/** Which accounts have runs in the list that cannot be undone because of their method (so their rows have no button for it), and that switching back makes it possible */
function zeigeGesperrte(runs) {
  const fest = new Map(runs.flatMap(l => l.accounts).filter(k => k.locked).map(k => [k.account, k.locked]))
  const p = $('#lauf-fest')
  p.hidden = !fest.size
  if (!fest.size) return p.replaceChildren()
  const wer = [...fest].map(([name, methode]) => `${kontoName(name)} („${methode}“)`)
  p.replaceChildren(`Läufe in diesen Postfächern lassen sich gerade nicht rückgängig machen, weil ihre Methode auf dem Server nichts verschiebt: ${new Intl.ListFormat('de').format(wer)}. Stell sie wieder auf „Postfach sortieren“, dann geht es.`)
}

/** What the run moved in the backup alone: re-sorting or comparing by hand, and every run of the steps while there was one for the
    backup. einzeln: each of them with what became of it */
function backupTeil(alle, offen, allein, einzeln) {
  const n = {}
  for (const f of alle.flatMap(k => k.folders)) n[f.folder] = (n[f.folder] ?? 0) + f.n
  const folders = Object.entries(n).map(([folder, x]) => ({ folder, n: x })).sort((a, b) => b.n - a.n)
  return el('div', { className: 'lauf-backup' },
    el('span', { className: 'lauf-wo' }, allein ? alle.every(k => k.compare) ? 'Backup mit dem Postfach abgeglichen' : 'Nur im Backup' : alle.some(k => k.compare) ? `Im Backup: ${mails(summe(alle, 'moved'))}` : `Nur im Backup: ${mails(summe(alle, 'moved'))}`),
    wohin({ folders, accounts: alle }),
    ...alle.filter(k => einzeln && k.undone).map(k => el('span', { className: 'unterzeile' }, `${alle.length > 1 ? `${kontoName(k.account)}: ` : ''}rückgängig gemacht ${wann(k.undone.at)}${k.undone.restored < k.moved ? `, ${zahl(k.undone.restored)} von ${mails(k.moved)}` : ''}`)),
    !allein && offen.length ? el('span', { className: 'unterzeile' }, backupUndoKnopf(offen, 'Im Backup rückgängig machen')) : '')
}

function backupUndoKnopf(runs, text) {
  const k = knopf(text, aktion(() => macheImBackupRueckgaengig(runs)))
  k.dataset.rsUndo = '1'
  k.disabled = belegt()
  return k
}

function wohin(l) {
  if (l.pending) return el('span', { className: 'hinweis' }, `${mails(l.pending)} auf dem Server ${l.pending === 1 ? 'blieb' : 'blieben'}, wo sie ${l.pending === 1 ? 'war' : 'waren'}`) // a run of an earlier version
  // The folders come from the log and may be there a moment after the number
  if (!l.folders.length) return l.accounts.length && l.status === 'done' && !summe(l.accounts, 'moved') ? el('span', { className: 'hinweis' }, 'nichts zu verschieben') : ''
  const mehr = l.folders.length - ZIELE
  return el('ul', { className: 'lauf-ordner' },
    (mehr > 1 ? l.folders.slice(0, ZIELE) : l.folders).map(f => el('li', {}, ordnerMarke(f.folder, { kurz: true }), el('span', { className: 'zahl' }, zahl(f.n)))),
    mehr > 1 ? el('li', { className: 'hinweis' }, `und ${zahl(mehr)} weitere`) : '')
}

/** New mails the rules filed in the backup when they were saved („Backup sortieren“), '' if none */
export function einsortiert(backup) {
  const n = (backup ?? []).reduce((s, k) => s + (k.filed ?? 0), 0)
  return n ? `${zahl(n)} ${n === 1 ? 'neue Mail' : 'neue Mails'} im Backup einsortiert` : ''
}

/** Below the folders: how it ended if not well, what was undone, what was backed up */
function laufNotizen(l, bewegt, offen) {
  const zeile = (text, title) => el('span', { className: 'unterzeile', ...(title ? { title } : {}) }, text)
  const out = []
  if (l.status === 'running') out.push(el('span', { className: 'pille lauf' }, 'läuft'))
  else if (l.status === 'cancelled') out.push(el('span', { className: 'pille neutral' }, 'abgebrochen'))
  else if (l.status === 'error' || l.errors?.length) out.push(el('span', { className: 'pille gefahr' }, 'Fehler'))
  for (const f of l.errors ?? []) out.push(zeile(`${f.account ? `${kontoName(f.account)}: ` : ''}${f.text}`))
  for (const { account, moved, noId, undone } of bewegt.filter(k => k.undone)) {
    out.push(zeile(`${offen.length || bewegt.length > 1 ? `${kontoName(account)}: ` : ''}rückgängig gemacht ${wann(undone.at)}${undone.restored < moved ? `, ${zahl(undone.restored)} von ${mails(moved)}` : ''}`,
      [undone.inbox ? ordnerWeg(undone.inbox) : '', noId ? ohneMessageId(noId) : ''].filter(Boolean).join(' ')))
  }
  const nochOffen = summe(l.accounts, 'backupOpen')
  if (nochOffen) out.push(zeile(folgenNoch(nochOffen)))
  if (l.backup?.length) out.push(zeile(`${zahl(l.backup.filter(k => k.status === 'ok').length)} von ${zahl(l.backup.length)} ${l.backup.length === 1 ? 'Postfach' : 'Postfächern'} gesichert`))
  if (einsortiert(l.backup)) out.push(zeile(einsortiert(l.backup)))
  return [...out, ...geloeschtZeilen(l)]
}

/** The same for the runs of a day or a month. A month says nothing of errors and backups: those are over */
function zeitraumNotizen(l) {
  const z = l.period
  const zeile = text => el('span', { className: 'unterzeile' }, text)
  const out = []
  if (l.status === 'cancelled') out.push(el('span', { className: 'pille neutral' }, 'abgebrochen'))
  else if (l.status === 'error') out.push(el('span', { className: 'pille gefahr' }, 'Fehler')) // the last run, not one before it
  for (const f of z.errors ?? []) {
    const was = `${f.account ? `${kontoName(f.account)}: ` : ''}${f.text.replace(/\.$/, '')}`
    out.push(zeile(f.n > 1 ? `${was}, ${zahl(f.n)}-mal, zuletzt ${uhrzeit(f.at)}` : `${was}, ${uhrzeit(f.at)}`))
  }
  if (z.undone) out.push(zeile(`${zahl(z.undone)} von ${zahl(z.runs)} Läufen rückgängig gemacht`))
  const nochOffen = summe(l.accounts, 'backupOpen')
  if (nochOffen) out.push(zeile(folgenNoch(nochOffen)))
  if (l.backup?.length) out.push(zeile(`zuletzt ${zahl(l.backup.filter(k => k.status === 'ok').length)} von ${zahl(l.backup.length)} ${l.backup.length === 1 ? 'Postfach' : 'Postfächern'} gesichert`))
  if (z.filed) out.push(zeile(einsortiert([z])))
  return [...out, ...geloeschtZeilen(l)]
}

/** What the deletion period took off the server, for each mailbox: with „Jetzt alles abgleichen“ no other column names it */
const geloeschtZeilen = l => (l.deleted ?? []).map(d => el('span', { className: 'unterzeile' }, `${kontoName(d.account)}: ${geloeschtText([d])}`))

// --- Start: laufende oder zuletzt beendete Aufgabe aufgreifen
export async function starteSortieren() {
  const job = await api('/api/sorter/job')
  const vorher = speicher.get('mt-job')
  if (job.status === 'idle') {
    if (vorher) {
      speicher.set('mt-job', null)
      melde('Der letzte Vorgang ging verloren (Mail-Tools wurde neu gestartet). Was schon verschoben ist, steht unter „Postfächer“ bei den früheren Läufen.', true)
    }
    return
  }
  if (job.setup || job.draft) return // the assistant and the draft follow their own (einrichtung.js, entwurf.js)
  if (job.kind === 'dryrun' && job.accounts) { // one of the page
    await ladeOrdner()
    setzeAuswahl(job)
  }
  if (job.status === 'running') return verfolgeSortieren(job)
  setzeStand('sortieren', job)
  if (job.kind !== 'dryrun' && vorher !== job.id) return // reported already: such a run stands in the list, only a trial still waits for a decision
  await zeigeSortierEnde({ ...job, wieder: vorher !== job.id }) // letztes Ergebnis wiederherstellen
  if (vorher !== job.id) melde('')
}
