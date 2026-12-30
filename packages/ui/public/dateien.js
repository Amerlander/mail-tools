// Area „Archiv“, view „Backup“: second copy and file check. Both run on the server by themselves; this page only shows
// where they are, chooses the folder of the copy, starts a check and lets the owner repair or accept what the check found.
import {
  $, el, api, guard, aktion, beschaeftigt, bestaetige, beiStand, laeuft, kontoName, knopf, feldFehler, feldOk, melde, zahl, mails, wann,
} from './gemeinsam.js'
import { beimZeigen, sichtbar } from './navigation.js'

const WENIGE = 10 // findings shown before „Alle anzeigen“
let st = null // GET /api/backup/files
let gezeigt = ''
let alle = false
let aendern = false // the folder of the copy is being changed
let naechste = 0

async function lade(options = {}) {
  st = await api('/api/backup/files', options)
  const neu = JSON.stringify([st, alle, aendern, new Date().toDateString()])
  if (neu === gezeigt) return
  gezeigt = neu
  zeigeBefunde()
  zeigeKopie()
  zeigePruefung()
}

const balken = (r, name) => {
  const p = el('progress', { max: r.total || 1, attrs: { 'aria-label': name } })
  if (r.total) p.value = r.done
  return p
}
const stand = r => (r.total ? `${zahl(r.done)} von ${mails(r.total)}` : 'liest die Ordner …')
const wo = r => (r.account ? `${kontoName(r.account)}: ` : '')
const umfang = (b) => {
  const [teiler, einheit] = b >= 1024 ** 3 ? [1024 ** 3, 'GB'] : b >= 1024 ** 2 ? [1024 ** 2, 'MB'] : [1024, 'KB']
  return `${(b / teiler).toLocaleString('de-DE', { maximumFractionDigits: einheit === 'KB' ? 0 : 1 })} ${einheit}`
}

// --- Second copy
const KOPIE_LAUF = {
  copy: 'Wird auf den Stand des Backups gebracht.',
  away: 'Ältere Mails verlassen diesen Rechner. Jede wird vorher in der Kopie geprüft.',
  back: 'Mails kommen aus der Kopie auf diesen Rechner zurück.',
  copycheck: 'Vergleicht die Dateien der Kopie mit ihrem Zustand beim Sichern.',
}
function zeigeKopie() {
  const c = st.copy
  const r = KOPIE_LAUF[st.running?.step] ? st.running : null
  const offen = !c.dir || aendern
  const zeilen = []
  if (c.dir) {
    zeilen.push(el('p', {}, el('code', {}, c.dir)))
    if (r) {
      zeilen.push(el('p', { attrs: { 'aria-live': 'polite' } }, KOPIE_LAUF[r.step]), balken(r, 'Zweite Kopie'), el('p', { className: 'laufzeit' }, wo(r), stand(r)))
    } else if (c.error) {
      zeilen.push(el('p', { className: 'warnung' }, `${c.pending ? `Im Rückstand, ${mails(c.pending)} ${c.pending === 1 ? 'fehlt' : 'fehlen'} dort. ` : ''}${c.error}`),
        el('p', { className: 'hinweis' }, `${c.completeAt ? `Letzter vollständiger Stand: ${wann(c.completeAt)}. ` : ''}Mail-Tools versucht es alle zehn Minuten wieder und holt dann alles nach.${c.keepMonths ? ' Bis dahin wird auf diesem Rechner nichts entfernt.' : ''}`))
    } else if (c.pending || !c.completeAt) {
      zeilen.push(el('p', {}, c.pending ? `${mails(c.pending)} ${c.pending === 1 ? 'fehlt' : 'fehlen'} noch, geht von selbst weiter.` : 'Beginnt nach der ersten Sicherung.'))
    } else {
      zeilen.push(el('p', {}, el('span', { className: 'pille ok' }, 'aktuell'), ` ${mails(c.mails)}, Stand ${wann(c.completeAt)}`))
    }
    if (c.cold) zeilen.push(el('p', {}, `${mails(c.cold)} (${umfang(c.coldBytes)}) ${c.cold === 1 ? 'liegt' : 'liegen'} nur noch dort.${c.back && !r ? ` ${c.back === c.cold ? 'Sie kommen' : `${zahl(c.back)} davon ${c.back === 1 ? 'kommt' : 'kommen'}`} zurück, sobald die Kopie erreichbar ist.` : ''} ${c.check.finishedAt ? `Zuletzt geprüft ${wann(c.check.finishedAt)}.` : 'Seit dem Umzug noch nicht wieder geprüft.'}`))
    if (c.stuck) zeilen.push(el('p', { className: 'warnung' }, `${mails(c.stuck)} ${c.stuck === 1 ? 'lässt' : 'lassen'} sich nicht zurückholen, weil die Dateien in der Kopie beschädigt sind oder fehlen.`))
    if (c.held) zeilen.push(el('p', { className: 'warnung' }, `${mails(c.held)} nicht übernommen, weil im Backup beschädigt.`))
    if (c.sameDrive) zeilen.push(el('p', { className: 'hinweis' }, 'Liegt auf demselben Laufwerk wie das Backup. Fällt es aus, sind beide weg.'))
  } else {
    zeilen.push(el('p', {}, 'Es gibt noch keine zweite Kopie.'))
  }
  $('#kp-stand').replaceChildren(...zeilen)
  $('#kp-frist').hidden = offen
  if (!fragt) zeigeFrist(c.keepMonths)
  zeigeAbstand(c, st.running?.step === 'copycheck')
  $('#kp-form').hidden = !offen
  $('#kp-ok').textContent = c.dir ? 'Ordner wechseln' : 'Kopie einrichten'
  $('#kp-aus').hidden = !c.dir
  $('#kp-abbrechen').hidden = !c.dir
  $('#kp-knoepfe').hidden = offen
  $('#kp-nochmal').hidden = !c.error || !!r
  $('#kp-pruefen').hidden = !!c.error
  $('#kp-pruefen').disabled = !!r || !c.completeAt || laeuft('sichern')
}

// --- How often the files of the copy are checked
let waehltAbstand = false
function zeigeAbstand({ check: p, error }, prueft) {
  if (!waehltAbstand) $('#kp-abstand').value = p.every
  const teile = []
  if (p.finishedAt) teile.push(`Zuletzt vollständig geprüft ${wann(p.finishedAt)}, ${mails(p.mails)}.`)
  if (prueft) teile.push('Die Prüfung läuft gerade.')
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

// --- How long the backup folder keeps mails; the copy always has all of them
let fragt = false // the owner is choosing: the page must not set the choice back
const monate = n => (n === 1 ? 'des letzten Monats' : `der letzten ${n} Monate`)

function zeigeFrist(n) {
  const wahl = $('#kp-monate')
  if (![...wahl.options].some(o => Number(o.value) === n)) { // set through the API
    const nach = [...wahl.options].find(o => Number(o.value) > n)
    wahl.insertBefore(el('option', { value: String(n) }, `Mails ${monate(n)}`), nach ?? null)
  }
  wahl.value = String(n)
  $('#kp-monate-hinweis').textContent = n
    ? 'Ältere Mails liegen nur in der zweiten Kopie. Die Suche findet sie weiterhin, öffnen lassen sie sich, solange die Kopie erreichbar ist.'
    : 'Mit einem Zeitraum liegen ältere Mails nur noch in der zweiten Kopie. Dort bleibt immer alles.'
}

async function frageFrist(n) {
  const p = await api(`/api/backup/copy/keep?months=${n}`)
  if (!p.leave) return true
  return bestaetige({
    titel: `Nur Mails ${monate(n)} auf diesem Rechner behalten?`,
    zeilen: [
      el('p', {}, el('strong', {}, `${mails(p.leave)} (${umfang(p.leaveBytes)})`), ` ${p.leave === 1 ? 'verlässt' : 'verlassen'} diesen Rechner, ${zahl(p.hot)} ${p.hot === 1 ? 'bleibt' : 'bleiben'} hier. Weitere folgen von selbst, sobald sie so alt sind.`),
      'Jede Mail wird erst entfernt, wenn sie in der zweiten Kopie unversehrt ist. Ist die Kopie nicht erreichbar, bleibt alles hier, egal wie lange.',
      'Die älteren Mails gibt es danach nur noch einmal, auf dem Laufwerk der Kopie. Mit einem längeren Zeitraum kommen sie zurück.',
    ],
    ok: 'Zeitraum übernehmen',
  })
}

$('#kp-monate').addEventListener('change', aktion(async () => {
  const n = Number($('#kp-monate').value)
  fragt = true
  try {
    if (n && !await frageFrist(n)) return
    $('#kp-monate').disabled = true
    st = await api('/api/backup/copy', { method: 'PUT', body: { keepMonths: n } })
  } finally {
    fragt = false
    $('#kp-monate').disabled = false
    gezeigt = ''
    naechste = 0
    zeigeKopie()
  }
}))

const setzeOrdner = async (dir) => {
  st = await api('/api/backup/copy', { method: 'PUT', body: { dir } })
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
  const r = st.running && !KOPIE_LAUF[st.running.step] ? st.running : null
  const n = c.findings.length + c.more
  const zeilen = []
  if (r) {
    const was = r.step === 'record' ? 'Vermerkt einmal, wie die gesicherten Dateien jetzt aussehen.' : 'Vergleicht die Dateien mit ihrem Zustand beim Sichern.'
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
const DATEI = [[/\.eml$/i, 'die Mail selbst (.eml)'], [/^assets\//, 'Bilder'], [/\.zip$/i, 'Anhänge (.zip)'], [/\.md$/i, 'Textansicht (.md)']]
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
  const mailWeg = f.files.some(n => /\.eml$/i.test(n))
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
      'In der zweiten Kopie wird nichts gelöscht.'],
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
      st.copy.dir ? 'Die Fassung in der zweiten Kopie bleibt dort in jedem Fall erhalten.' : 'Eine zweite Kopie mit der früheren Fassung gibt es nicht.'],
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
