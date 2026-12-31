// Area „Archiv“, view „Backup“: second copy and file check. Both run on the server by themselves; this page only shows
// where they are, chooses the folder of the copy, starts a check and lets the owner repair or accept what the check found.
import {
  $, el, api, guard, aktion, beschaeftigt, bestaetige, beiStand, laeuft, kontoName, knopf, feldFehler, feldOk, fokusRetten, groesse, melde, zahl, mails, wann,
} from './gemeinsam.js'
import { aelter, ladeAlter } from './alter.js'
import { beimZeigen, sichtbar } from './navigation.js'
import { zeigeFristen } from './fristen.js'

const WENIGE = 10 // findings shown before „Alle anzeigen“
let st = null // GET /api/backup/files
let gezeigt = ''
let alle = false
let aendern = false // the folder of the copy is being changed
let naechste = 0

async function lade(options = {}) {
  st = await api('/api/backup/files', options)
  const neu = JSON.stringify([st, alle, aendern, new Date().toDateString()])
  if (neu !== gezeigt) {
    gezeigt = neu
    zeigeBefunde()
    zeigeKopie()
    zeigePruefung()
  }
  if (await ladeAlter(st)) zeigeKopie() // it says how much leaves this computer
}

const balken = (r, name) => {
  const p = el('progress', { max: r.total || 1, attrs: { 'aria-label': name } })
  if (r.total) p.value = r.done
  return p
}
const stand = r => (r.total ? `${zahl(r.done)} von ${mails(r.total)}` : 'liest die Ordner …')
const wo = r => (r.account ? `${kontoName(r.account)}: ` : '')

// --- Second copy
const KOPIE_LAUF = {
  copy: 'Mails werden in die zweite Kopie kopiert',
  away: 'Ältere Mails verlassen diesen Rechner',
  back: 'Mails kommen auf diesen Rechner zurück',
  copycheck: 'Dateien der zweiten Kopie werden geprüft',
}
const setze = (id, text) => { if ($(id).textContent !== text) $(id).textContent = text } // what is read aloud only when it changes

/** „Noch etwa 20 Minuten.“ */
function nochEtwa(sekunden) {
  if (!sekunden) return ''
  const minuten = sekunden / 60
  if (minuten < 1.5) return 'Noch etwa eine Minute.'
  if (minuten < 55) return `Noch etwa ${zahl(minuten < 10 ? Math.round(minuten) : Math.round(minuten / 5) * 5)} Minuten.`
  if (minuten < 90) return 'Noch etwa eine Stunde.'
  if (minuten < 36 * 60) return `Noch etwa ${zahl(Math.round(minuten / 60))} Stunden.`
  return `Noch etwa ${zahl(Math.round(minuten / 1440))} Tage.`
}

/** What is being done with the copy, for all mailboxes together. The block stays and only its texts change, so that the button keeps the focus. */
function zeigeLauf(r) {
  $('#kp-lauf').hidden = !r
  if (!r) return
  setze('#kp-titel', KOPIE_LAUF[r.step])
  const b = $('#kp-balken')
  b.max = r.total || 1
  if (r.total) b.value = r.done
  else b.removeAttribute('value')
  setze('#kp-zahl', !r.total ? 'Vergleicht, was schon da ist …'
    : r.step === 'copy' ? `${zahl(r.done)} von ${mails(r.total)} sind dort, ${groesse(r.bytes ?? 0)} von ${groesse(r.bytesTotal ?? 0)}.` : `${zahl(r.done)} von ${mails(r.total)}.`)
  setze('#kp-rest', [nochEtwa(r.left), r.account ? `Gerade: Postfach ${kontoName(r.account)}.` : ''].filter(Boolean).join(' '))
}

/** What comes after the current step, or why it takes its time */
function danach(c, r) {
  const { here, hereBytes } = c.keepMonths ? aelter(c.keepMonths) : { here: 0, hereBytes: 0 }
  if (r.step === 'copy') {
    return [here ? `Danach ${here === 1 ? 'verlässt' : 'verlassen'} ${mails(here)} (${groesse(hereBytes)}) diesen Rechner. Bis dahin bleibt hier alles.` : '',
      'Läuft im Hintergrund und geht nach einer Unterbrechung dort weiter, wo es war.']
  }
  if (r.step === 'away') return ['Jede wird vorher in der Kopie geprüft. Mit „immer“ bei „Wie lange Mails bleiben“ kommen sie zurück.']
  if (r.step === 'copycheck') return ['Vergleicht die Dateien der Kopie mit ihrem Zustand beim Sichern.']
  return []
}

function zeigeKopie() {
  const c = st.copy
  const r = KOPIE_LAUF[st.running?.step] && !c.stopped ? st.running : null
  const offen = !c.dir || aendern
  const zeilen = []
  $('#kp-ort').replaceChildren(c.dir ? el('p', {}, el('code', {}, c.dir)) : '')
  zeigeLauf(c.dir ? r : null)
  if (c.dir) {
    if (r) {
      zeilen.push(...danach(c, r).filter(Boolean).map(t => el('p', { className: 'hinweis' }, t)))
    } else if (c.stopped) {
      zeilen.push(el('p', {}, el('span', { className: 'pille warn' }, 'angehalten'), c.pending ? ` ${mails(c.mails)} ${c.mails === 1 ? 'ist' : 'sind'} dort, ${zahl(c.pending)} ${c.pending === 1 ? 'fehlt' : 'fehlen'} noch.` : ` ${mails(c.mails)} ${c.mails === 1 ? 'ist' : 'sind'} dort.`),
        el('p', { className: 'hinweis' }, `Was dort ist, bleibt dort. Neue Mails kommen erst dazu, wenn du fortsetzt.${c.keepMonths ? ' Solange wird auf diesem Rechner nichts entfernt.' : ''} Ganz beenden kannst du die Kopie unter „Ordner ändern“.`))
    } else if (c.error) {
      zeilen.push(el('p', { className: 'warnung' }, `${c.pending ? `Im Rückstand, ${mails(c.pending)} ${c.pending === 1 ? 'fehlt' : 'fehlen'} dort. ` : ''}${c.error}`),
        el('p', { className: 'hinweis' }, `${c.completeAt ? `Letzter vollständiger Stand: ${wann(c.completeAt)}. ` : ''}Mail-Tools versucht es alle zehn Minuten wieder und holt dann alles nach.${c.keepMonths ? ' Bis dahin wird auf diesem Rechner nichts entfernt.' : ''}`))
    } else if (c.pending || !c.completeAt) {
      zeilen.push(el('p', {}, c.pending ? `${mails(c.pending)} ${c.pending === 1 ? 'fehlt' : 'fehlen'} noch, geht von selbst weiter.` : 'Beginnt nach der ersten Sicherung.'))
    } else {
      zeilen.push(el('p', {}, el('span', { className: 'pille ok' }, 'aktuell'), ` ${mails(c.mails)}, Stand ${wann(c.completeAt)}`))
    }
    if (c.cold) zeilen.push(el('p', {}, `${mails(c.cold)} (${groesse(c.coldBytes)}) ${c.cold === 1 ? 'liegt' : 'liegen'} nur noch dort.${c.back && !r ? ` ${c.back === c.cold ? 'Sie kommen' : `${zahl(c.back)} davon ${c.back === 1 ? 'kommt' : 'kommen'}`} zurück, sobald die Kopie erreichbar ist.` : ''} ${c.check.finishedAt ? `Zuletzt geprüft ${wann(c.check.finishedAt)}.` : 'Seit dem Umzug noch nicht wieder geprüft.'}`))
    if (c.stuck) zeilen.push(el('p', { className: 'warnung' }, `${mails(c.stuck)} ${c.stuck === 1 ? 'lässt' : 'lassen'} sich nicht zurückholen, weil die Dateien in der Kopie beschädigt sind oder fehlen.`))
    if (c.held) zeilen.push(el('p', { className: 'warnung' }, `${mails(c.held)} nicht übernommen, weil im Backup beschädigt.`))
    if (c.sameDrive) zeilen.push(el('p', { className: 'hinweis' }, 'Liegt auf demselben Laufwerk wie das Backup. Fällt es aus, sind beide weg.'))
  } else {
    zeilen.push(el('p', {}, 'Es gibt noch keine zweite Kopie.'))
  }
  $('#kp-stand').replaceChildren(...zeilen)
  $('#kp-frist').hidden = offen
  zeigeFristen({ ...c, missing: r?.step === 'copy' && r.total ? r.total - r.done : c.pending }, st.expiry, neueFrist)
  zeigeAbstand(c, r?.step === 'copycheck', r?.step === 'copy')
  $('#kp-form').hidden = !offen
  $('#kp-ok').textContent = c.dir ? 'Ordner wechseln' : 'Kopie einrichten'
  $('#kp-aus').hidden = !c.dir
  $('#kp-abbrechen').hidden = !c.dir
  $('#kp-knoepfe').hidden = offen
  $('#kp-weiter').hidden = !c.stopped
  $('#kp-nochmal').hidden = !c.error || !!r || c.stopped
  $('#kp-pruefen').hidden = !!c.error || !!r || c.stopped || !c.completeAt
  $('#kp-pruefen').disabled = laeuft('sichern')
}

// --- Stopping what is done with the copy, and letting it go on
const halte = (knopf, wort, stopped) => $(knopf).addEventListener('click', aktion(async () => {
  await beschaeftigt($(knopf), wort, async () => { st = await api('/api/backup/copy', { method: 'PUT', body: { stopped } }) })
  gezeigt = ''
  naechste = 0
  zeigeKopie()
  fokusRetten(stopped ? $('#kp-weiter') : $('#kp-aendern'))
}))
halte('#kp-anhalten', 'Halte an …', true)
halte('#kp-weiter', 'Setze fort …', false)

// --- How often the files of the copy are checked
let waehltAbstand = false
function zeigeAbstand({ check: p, error, stopped, completeAt }, prueft, kopiert) {
  if (!waehltAbstand) $('#kp-abstand').value = p.every
  const teile = []
  if (p.finishedAt) teile.push(`Zuletzt vollständig geprüft ${wann(p.finishedAt)}, ${mails(p.mails)}.`)
  if (prueft) teile.push('Die Prüfung läuft gerade.')
  else if (stopped) teile.push('Solange die Kopie angehalten ist, wird dort nichts geprüft.')
  else if (!completeAt || (kopiert && p.due)) teile.push('Geprüft wird, sobald alle Mails dort sind.')
  else if (p.due && error) teile.push('Die nächste Prüfung ist fällig und wird nachgeholt, sobald die Kopie erreichbar ist.')
  else if (p.due) teile.push('Eine Prüfung ist im Gang. Sie läuft in kleinen Abschnitten, damit sie Laufwerk und Netz nicht auslastet.')
  else if (p.nextAt) teile.push(`Nächste Prüfung ab ${new Date(p.nextAt).toLocaleDateString('de-DE', { day: 'numeric', month: 'long' })}.`)
  if (p.repaired) teile.push(`${mails(p.repaired)} ${p.repaired === 1 ? 'war' : 'waren'} in der Kopie beschädigt oder unvollständig und ${p.repaired === 1 ? 'wurde' : 'wurden'} neu aus dem Backup kopiert. Beschädigte Dateien liegen dort noch, mit „.frueher-“ im Namen.`)
  $('#kp-abstand-hinweis').textContent = teile.join(' ')
}
$('#kp-abstand').addEventListener('change', aktion(async () => {
  waehltAbstand = true
  try {
    st = await api('/api/backup/copy', { method: 'PUT', body: { checkEvery: $('#kp-abstand').value } })
  } finally {
    waehltAbstand = false
    gezeigt = ''
    naechste = 0
    zeigeKopie()
  }
}))
$('#kp-pruefen').addEventListener('click', aktion(async () => {
  await beschaeftigt($('#kp-pruefen'), 'Starte …', async () => {
    await api('/api/backup/copy/check', { method: 'POST' })
    await new Promise(r => setTimeout(r, 300))
  })
  gezeigt = ''
  naechste = 0
  await lade()
}))

/** A period changed on the sheet beside (fristen.js) */
function neueFrist(antwort) {
  st = antwort
  gezeigt = ''
  naechste = 0
  zeigeKopie()
}

const setzeOrdner = async (dir) => {
  const frist = st.copy.lastMonths
  st = await api('/api/backup/copy', { method: 'PUT', body: { dir } })
  if (frist && !st.copy.lastMonths) melde('Mails bleiben jetzt wieder für immer. Unter „Wie lange Mails bleiben“ kannst du es neu einstellen.') // the last place is another one
  aendern = false
  $('#kp-ordner').value = ''
  naechste = 0
  await lade()
}
$('#kp-form').addEventListener('submit', (e) => {
  e.preventDefault()
  const feld = $('#kp-ordner')
  feldOk(feld)
  aktion(async () => {
    if (!feld.value.trim()) return feldFehler(feld, 'Bitte einen Ordner angeben.')
    try {
      await beschaeftigt($('#kp-ok'), 'Prüfe Ordner …', () => setzeOrdner(feld.value))
    } catch (f) {
      if (f.status !== 400) throw f
      feldFehler(feld, f.message)
    }
    gezeigt = ''
    await lade()
  })()
})
$('#kp-aendern').addEventListener('click', aktion(async () => { aendern = true; await lade(); $('#kp-ordner').focus() }))
$('#kp-abbrechen').addEventListener('click', aktion(async () => { aendern = false; feldOk($('#kp-ordner')); await lade() }))
$('#kp-aus').addEventListener('click', aktion(async () => {
  const ja = await bestaetige({
    titel: 'Nicht mehr in die zweite Kopie sichern?',
    zeilen: [el('p', {}, 'Was in ', el('code', {}, st.copy.dir), ' liegt, bleibt dort. Neue Mails kommen nicht mehr dazu.')], ok: 'Nicht mehr kopieren',
  })
  if (ja) await setzeOrdner('')
}))
$('#kp-nochmal').addEventListener('click', aktion(async () => {
  await beschaeftigt($('#kp-nochmal'), 'Versuche es …', async () => {
    await api('/api/backup/copy/run', { method: 'POST' })
    await new Promise(r => setTimeout(r, 800))
  })
  naechste = 0 // follow the run from now on
  await lade()
}))

// --- File check
function zeigePruefung() {
  const c = st.check
  const r = st.running && !KOPIE_LAUF[st.running.step] && !['expired', 'delete'].includes(st.running.step) ? st.running : null // fristen.js says these two
  const n = c.findings.length + c.more
  const zeilen = []
  if (r) {
    const was = r.step === 'record' ? 'Vermerkt einmal, wie die gesicherten Dateien jetzt aussehen.'
      : r.step === 'texts' ? 'Bringt die Texte der Mails (.md) auf den neuen Stand, zum Beispiel für Obsidian. Die Mails selbst bleiben, wie sie sind.'
        : 'Vergleicht die Dateien mit ihrem Zustand beim Sichern.'
    zeilen.push(el('p', { attrs: { 'aria-live': 'polite' } }, was), balken(r, 'Dateiprüfung'), el('p', { className: 'laufzeit' }, wo(r), stand(r)))
  } else if (!c.finishedAt) {
    zeilen.push(el('p', {}, 'Beginnt nach der ersten Sicherung.'))
  } else {
    zeilen.push(el('p', {}, n ? el('span', { className: 'pille warn' }, mails(n)) : el('span', { className: 'pille ok' }, 'in Ordnung'),
      n ? ' nicht wie gesichert, siehe oben.' : ` ${mails(c.mails)}, geprüft ${wann(c.finishedAt)}`))
    if (c.open) zeilen.push(el('p', { className: 'hinweis' }, 'Eine Prüfung ist unterbrochen und geht von selbst weiter.'))
  }
  $('#dp-stand').replaceChildren(...zeilen)
  $('#dp-pruefen').disabled = !!r || !c.finishedAt || laeuft('sichern')
}
let sicherte = false
beiStand((teil) => {
  if (st) { zeigePruefung(); zeigeKopie() }
  if (teil === 'konten') gezeigt = ''
  if (sicherte && !laeuft('sichern')) naechste = 0 // copy and check start now
  sicherte = laeuft('sichern')
})
$('#dp-pruefen').addEventListener('click', aktion(async () => {
  await beschaeftigt($('#dp-pruefen'), 'Starte …', async () => {
    await api('/api/backup/files/check', { method: 'POST' })
    await new Promise(r => setTimeout(r, 300))
  })
  gezeigt = ''
  naechste = 0
  await lade()
}))

const ART = { missing: ['fehlt', 'gefahr'], damaged: ['beschädigt', 'gefahr'], changed: ['verändert', 'warn'] }
const DATEI = [[/^attachments\//, 'Anhänge'], [/\.eml$/i, 'die Mail selbst (.eml)'], [/^assets\//, 'Bilder'], [/\.zip$/i, 'Anhänge (.zip)'], [/\.md$/i, 'Textansicht (.md)']]
const dateien = f => [...new Set(f.files.map(n => DATEI.find(([re]) => re.test(n))?.[1] ?? n))].join(', ')

function befund(f) {
  const [wort, farbe] = ART[f.kind]
  const teile = f.path.split('/')
  const name = teile.pop()
  return el('li', {},
    el('div', { className: 'dp-kopf' }, el('strong', {}, f.subject || name), el('span', { className: `pille ${farbe}` }, wort)),
    el('span', { className: 'unterzeile' }, [f.from, kontoName(f.account), teile.join(' / ')].filter(Boolean).join(' · ')),
    f.files.length ? el('span', { className: 'unterzeile' }, `Betroffen: ${dateien(f)}`) : '',
    el('span', { className: 'unterzeile' }, 'Im Backup: ', el('code', {}, `${f.account}/${f.path}`)),
    f.copy ? el('span', { className: 'unterzeile ok' }, 'Unversehrt in der zweiten Kopie: ', el('code', {}, f.copy))
      : st.copy.dir ? el('span', { className: 'unterzeile' }, 'In der zweiten Kopie war bei der Prüfung keine unversehrte Fassung zu finden.') : '',
    el('div', { className: 'knopf-zeile' },
      f.copy && st.copy.dir ? knopf('Unversehrte Fassung zurückholen …', aktion(e => holeZurueck(f, e.currentTarget)), '') : '',
      knopf('Das ist richtig so …', aktion(() => uebernehme(f)))))
}

// A mail the check of the second copy found and could not put right
function befundKopie(f) {
  const [wort, farbe] = ART[f.kind]
  const teile = f.path.split('/')
  const name = teile.pop()
  const mailWeg = f.files.some(n => /^[^/]+\.eml$/i.test(n)) // not one that was attached
  return el('li', {},
    el('div', { className: 'dp-kopf' }, el('strong', {}, f.subject || name), el('span', { className: `pille ${farbe}` }, wort)),
    el('span', { className: 'unterzeile' }, [f.from, kontoName(f.account), teile.join(' / ')].filter(Boolean).join(' · ')),
    el('span', { className: 'unterzeile' }, `Betroffen: ${dateien(f)}`),
    el('span', { className: 'unterzeile' }, 'In der zweiten Kopie: ', el('code', {}, `${f.account}/${f.path}`)),
    el('span', { className: 'unterzeile' }, f.only
      ? `Diese Mail liegt nur in der zweiten Kopie. ${mailWeg ? 'Eine unversehrte Fassung zum Holen gibt es nicht.' : 'Die Mail selbst ist in Ordnung, die betroffenen Dateien gibt es nirgends sonst.'}`
      : `Im Backup auf diesem Rechner ist sie unversehrt, ließ sich aber nicht neu in die Kopie schreiben. Mail-Tools versucht es täglich wieder. ${f.error ?? ''}`),
    f.server ? el('span', { className: 'unterzeile' }, 'Sie kann noch auf dem Mailserver liegen. Nach „Nicht mehr erwarten …“ holt „Jetzt alles abgleichen“ unter „Postfächer“ im Menü „⋯“ sie dann von dort.') : '',
    f.only ? el('div', { className: 'knopf-zeile' }, knopf(mailWeg ? 'Nicht mehr erwarten …' : 'Ohne diese Dateien behalten …', aktion(() => gibAuf(f, mailWeg)))) : '')
}

async function gibAuf(f, mailWeg) {
  const ja = await bestaetige({
    titel: mailWeg ? 'Diese Mail nicht mehr erwarten?' : 'Mail ohne diese Dateien behalten?',
    zeilen: [el('p', {}, el('strong', {}, f.subject || f.path.split('/').pop())),
      mailWeg ? 'Mail-Tools meldet sie dann nicht mehr, und die Suche findet sie nicht mehr. Liegt sie noch auf dem Mailserver, sichert Mail-Tools sie von dort wieder, sobald eine Sicherung sie sieht.'
        : 'Mail-Tools vermisst die betroffenen Dateien dann nicht mehr. Die Mail selbst bleibt und lässt sich weiter finden und öffnen.',
      'In der zweiten Kopie wird dabei nichts gelöscht.'],
    ok: mailWeg ? 'Nicht mehr erwarten' : 'Behalten',
  })
  if (!ja) return
  await api('/api/backup/copy/accept', { method: 'POST', body: { account: f.account, path: f.path } })
  naechste = 0
  await lade()
  melde('Übernommen.')
}

const ERSETZT = {
  missing: 'Was im Backup fehlt, kommt aus der zweiten Kopie wieder an seinen Platz.',
  damaged: 'Die Fassung aus der zweiten Kopie ersetzt die beschädigte im Backup. Die beschädigte wird nicht aufgehoben.',
  changed: 'Die Fassung aus der zweiten Kopie ersetzt die veränderte im Backup. Die Änderungen gehen dabei verloren.',
}
async function holeZurueck(f, k) {
  const ja = await bestaetige({
    titel: 'Unversehrte Fassung zurückholen?',
    zeilen: [el('p', {}, el('strong', {}, f.subject || f.path.split('/').pop())), ERSETZT[f.kind], 'Die zweite Kopie bleibt, wie sie ist.'],
    ok: 'Zurückholen',
  })
  if (!ja) return
  await beschaeftigt(k, 'Hole zurück …', () => api('/api/backup/files/repair', { method: 'POST', body: { account: f.account, path: f.path } }))
  naechste = 0
  await lade()
  melde('Zurückgeholt. Die Mail ist wieder wie gesichert.')
}

async function uebernehme(f) {
  const weg = f.kind === 'missing'
  const ja = await bestaetige({
    titel: 'Als richtig übernehmen?',
    zeilen: [weg ? 'Mail-Tools vermisst dann nichts mehr an dieser Mail.' : 'Mail-Tools merkt sich die Mail dann so, wie sie jetzt im Backup liegt.',
      st.copy.dir ? 'Die Fassung in der zweiten Kopie bleibt dabei, wie sie ist.' : 'Eine zweite Kopie mit der früheren Fassung gibt es nicht.'],
    ok: 'Übernehmen',
  })
  if (!ja) return
  await api('/api/backup/files/accept', { method: 'POST', body: { account: f.account, path: f.path } })
  await lade()
  melde('Übernommen.')
}

function zeigeBefunde() {
  const liste = st.check.findings
  const n = liste.length + st.check.more
  zeigeBefundeKopie(st.copy.check)
  const box = $('#dp-befunde')
  box.hidden = !n
  if (!n) return box.replaceChildren()
  const rest = liste.length - WENIGE
  box.replaceChildren(
    el('h3', {}, n === 1 ? 'Eine Mail ist nicht mehr wie gesichert' : `${mails(n)} sind nicht mehr wie gesichert`),
    el('p', { className: 'hinweis lesebreite' }, 'Mail-Tools ändert hier von selbst nichts.',
      st.copy.dir && liste.some(f => f.copy) ? ' Was in der zweiten Kopie unversehrt ist, lässt sich von dort zurückholen.' : ''),
    el('ul', {}, (alle ? liste : liste.slice(0, WENIGE)).map(befund)),
    !alle && rest > 0 ? knopf(`${zahl(rest)} weitere anzeigen`, guard(async () => { alle = true; await lade() })) : '',
    st.check.more ? el('p', { className: 'hinweis' }, `${mails(st.check.more)} mehr stehen nicht in der Liste.`) : '')
}

function zeigeBefundeKopie({ findings: liste, more }) {
  const n = liste.length + more
  const box = $('#kp-befunde')
  box.hidden = !n
  if (!n) return box.replaceChildren()
  const rest = liste.length - WENIGE
  box.replaceChildren(
    el('h3', {}, n === 1 ? 'Eine Mail in der zweiten Kopie ist nicht mehr in Ordnung' : `${mails(n)} in der zweiten Kopie sind nicht mehr in Ordnung`),
    el('ul', {}, (alle ? liste : liste.slice(0, WENIGE)).map(befundKopie)),
    !alle && rest > 0 ? knopf(`${zahl(rest)} weitere anzeigen`, guard(async () => { alle = true; await lade() })) : '',
    more ? el('p', { className: 'hinweis' }, `${mails(more)} mehr stehen nicht in der Liste.`) : '')
}

beimZeigen('archiv/backup', guard(() => lade()))
setInterval(() => {
  if (!sichtbar('archiv/backup') || document.hidden || Date.now() < naechste) return
  naechste = Date.now() + (st?.running || laeuft('sichern') ? 900 : 5000)
  lade({ abfrage: true }).catch(() => {})
}, 500)
