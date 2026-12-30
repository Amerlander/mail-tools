// „Mails übertragen“, a view of the page „Postfächer“: copies the mails of one account into another. First both are compared; the result says for every folder where
// it goes and what is missing there, and the owner ticks what is to be copied. Old accounts whose new mails go along by themselves stand below the mailboxes.
import { HIER, sieht } from './sicht.js'
import {
  $, el, api, melde, guard, aktion, beschaeftigt, bestaetige, stand, setzeStand, beiStand, laeuft, belegt, kontoName, tresorHinweis,
  speicher, zahl, mails, uhrzeit, wann, dauer, groesse, sanft, knopf, feldFehler, feldOk, fokusRetten, tresorModus,
} from './gemeinsam.js'
import { ordnerMarke } from './bausteine.js'
import { beimZeigen, geheZu, sichtbar } from './navigation.js'

let plan = null // GET /api/transfer/plan
let gewaehlt = new Map() // folder in the old account -> ticked? (only what the owner changed)
let laufTimer = null
let ablaufTimer = null
let planSeq = 0

// --- Choosing the accounts

export function fuelleUebertragKonten() {
  const konten = stand.konten.accounts.filter(k => k.inVault)
  for (const s of ['#ut-von', '#ut-nach']) $(s).replaceChildren(...konten.map(k => el('option', { value: k.name }, k.display)))
  const genug = konten.length > 1
  if (genug) { // the ones chosen before, as far as they are still there
    const von = konten.find(k => k.name === paar[0]) ?? konten.find(k => k.name !== paar[1])
    const nach = konten.find(k => k.name === paar[1] && k !== von) ?? konten.find(k => k !== von)
    setzeKonten(von.name, nach.name)
  }
  $('#ut-zuwenig').hidden = genug
  $('#ut-form').hidden = $('#ut-hinweis').hidden = !genug
  aktualisiereKnoepfe()
}

/** The two lists never name the same account: choosing it in one swaps them. paar: what they named before */
let paar = []
function setzeKonten(von, nach) {
  if (von === nach) [von, nach] = von === paar[0] ? [paar[1], nach] : [von, paar[0]]
  $('#ut-von').value = von
  $('#ut-nach').value = nach
  paar = [von, nach]
}
/** Others than before: what is shown belongs to those */
function andereKonten(von, nach) {
  setzeKonten(von, nach)
  for (const s of ['#ut-von', '#ut-nach']) feldOk($(s))
  zeigePlan(null)
  $('#ut-ergebnis').replaceChildren()
}
for (const s of ['#ut-von', '#ut-nach']) $(s).addEventListener('change', () => andereKonten($('#ut-von').value, $('#ut-nach').value))

beimZeigen(HIER, (angaben) => { // from the menu of an account
  const von = angaben.get('von')
  if (von && von !== paar[0] && !belegt() && [...$('#ut-von').options].some(o => o.value === von)) andereKonten(von, paar[1])
})

const vergleiche = aktion(async () => {
  const body = { from: $('#ut-von').value, to: $('#ut-nach').value }
  let r
  try {
    r = await api('/api/transfer/check', { method: 'POST', body })
  } catch (e) {
    const feld = { from: $('#ut-von'), to: $('#ut-nach') }[e.field]
    if (feld) return feldFehler(feld, e.message)
    throw e
  }
  zeigePlan(null)
  gewaehlt = new Map()
  await nachLauf(await folge({ id: r.id, kind: 'check', status: 'running', phase: 'passwort', ...body, startedAt: new Date().toISOString() }))
})
$('#ut-form').addEventListener('submit', (e) => { e.preventDefault(); vergleiche() })

// --- Old accounts whose new mails go along by themselves

let begleitet = [] // GET /api/transfer/follow
const wirdBegleitet = p => begleitet.some(f => f.from === p.from && f.to === p.to)

async function ladeBegleitet() {
  const { following } = await api('/api/transfer/follow', { abfrage: true })
  if (JSON.stringify(following) === JSON.stringify(begleitet)) return
  begleitet = following
  const fokus = document.activeElement?.closest?.('#ut-mit-liste button')?.dataset.zu
  $('#ut-mit').hidden = !begleitet.length
  $('#ut-mit-master').hidden = tresorModus() !== 'master'
  $('#ut-mit-liste').replaceChildren(...begleitet.map(begleitZeile))
  if (fokus) [...$('#ut-mit-liste').querySelectorAll('button')].find(b => b.dataset.zu === fokus)?.focus()
  aktualisiereKnoepfe()
}

function begleitZeile(f) {
  const [von, nach] = [kontoName(f.from), kontoName(f.to)]
  const taste = (text, tun) => Object.assign(knopf(text, tun, ''), { ariaLabel: `${text}: ${von}` })
  const pruefen = taste('Jetzt prüfen', aktion(async () => {
    if (f.running) return // not disabled meanwhile, that would lose the focus
    await api('/api/transfer/follow/check', { method: 'POST', body: { from: f.from } })
    await ladeBegleitet()
  }))
  const beenden = taste('Beenden', aktion(async () => {
    await api('/api/transfer/follow/stop', { method: 'POST', body: { from: f.from } })
    await ladeBegleitet()
    melde(`Beendet: Neue Mails aus „${von}“ kommen nicht mehr von selbst mit.`)
    fokusRetten($('#ut-mit-liste button') ?? $('#t-postfaecher'))
  }))
  pruefen.dataset.zu = `pruefen ${f.from}`
  beenden.dataset.zu = `beenden ${f.from}`
  const naechstes = new Date(f.nextAt) <= Date.now() ? 'gleich' : `um ${uhrzeit(f.nextAt)}`
  return el('li', {},
    el('div', {},
      el('strong', {}, `„${von}“ nach „${nach}“`), f.own ? `, in den Ordner „${f.own}“` : '',
      el('p', { className: 'hinweis' }, f.copied ? `${mails(f.copied)} übernommen, zuletzt ${wann(f.copiedAt)}. ` : `Seit ${wann(f.since)} kam noch keine neue Mail. `,
        f.running ? 'Sucht gerade nach neuen Mails …' : f.error ? '' : f.checkedAt ? `Zuletzt geprüft ${wann(f.checkedAt)}, das nächste Mal ${naechstes}.` : `Erste Prüfung ${naechstes}.`),
      f.error && !f.running ? el('p', { className: 'warnung' }, `Zuletzt gescheitert: ${f.error.replace(/\.$/, '')}. Nächster Versuch ${naechstes}. Gibt es das alte Postfach nicht mehr, hier beenden.`) : '',
      f.refused ? el('p', { className: 'warnung' }, `${mails(f.refused)} von „${nach}“ abgelehnt (${f.refusedMails.join('; ')}). Die Postfächer zu vergleichen zeigt, was fehlt.`) : ''),
    el('div', { className: 'knoepfe' }, pruefen, beenden))
}
beimZeigen(HIER, guard(ladeBegleitet))
setInterval(() => { if (sichtbar(HIER) && !document.hidden) ladeBegleitet().catch(() => {}) }, 3000)

// --- What the comparison found

const eigenerOrdner = () => ($('#ut-extra').checked ? $('#ut-ordner').value.trim() : '')
const abgelaufen = () => !plan || Date.now() >= new Date(plan.expiresAt).getTime()

async function ladePlan() {
  const seq = ++planSeq
  let r
  try {
    r = await api(`/api/transfer/plan?${new URLSearchParams({ own: eigenerOrdner() })}`)
  } catch (e) {
    if (e.field === 'own') return feldFehler($('#ut-ordner'), e.message)
    throw e
  }
  if (seq === planSeq) zeigePlan(r.plan)
}

const mitWeg = () => $('#ut-weg').checked && !$('#ut-weg-label').hidden
const offen = f => f.missing + (mitWeg() ? f.gone : 0)
const offeneBytes = f => f.bytes + (mitWeg() ? f.goneBytes : 0)
const gewollt = f => gewaehlt.get(f.from) ?? !f.aside
const dabei = f => offen(f) > 0 && gewollt(f)
const weiter = () => $('#ut-weiter').checked && !$('#ut-weiter-feld').hidden // new mails are to go along afterwards
const summe = (liste, wert) => liste.reduce((n, f) => n + wert(f), 0)

function zeigePlan(p) {
  plan = p
  clearTimeout(ablaufTimer)
  $('#ut-plan').hidden = !p
  if (!p) return aktualisiereKnoepfe()
  const [von, nach] = [kontoName(p.from), kontoName(p.to)]
  const wichtig = p.folders.filter(f => !f.aside)
  const fehlt = summe(wichtig, f => f.missing)
  const abseits = summe(p.folders.filter(f => f.aside), f => f.missing)
  const weg = summe(p.folders, f => f.gone)
  $('#ut-plan-titel').textContent = fehlt ? `${mails(fehlt)} aus „${von}“ ${fehlt === 1 ? 'fehlt' : 'fehlen'} in „${nach}“`
    : !p.folders.length ? `„${von}“ ist leer: Es gibt nichts zu übertragen.`
      : weg ? `Alles übertragen: Aus „${von}“ fehlt in „${nach}“ nur, was dort gelöscht wurde.`
        : `Alles da: Die Mails aus „${von}“ liegen auch in „${nach}“.`
  $('#ut-plan-stand').textContent = `Verglichen um ${uhrzeit(p.checkedAt)}.${abgelaufen() ? ' Dieser Vergleich ist zu alt zum Übertragen. Bitte neu vergleichen.' : ''}${
    abseits ? ` In Papierkorb und Spam fehlen noch ${mails(abseits)}, sie kommen nur auf Wunsch mit.` : ''}`
  $('#ut-wahl').hidden = !p.folders.length
  $('#ut-spalte-von').textContent = `Ordner in „${von}“`
  $('#ut-spalte-nach').textContent = `kommt in „${nach}“ nach`
  $('#ut-weiter-text').textContent = `Auch neue Mails mitnehmen, die später noch in „${von}“ ankommen`
  $('#ut-weg-label').hidden = !weg
  $('#ut-weg-text').textContent = `Auch ${weg === 1 ? 'die eine Mail' : `die ${mails(weg)}`} noch einmal kopieren, die schon übertragen und in „${nach}“ inzwischen gelöscht ${weg === 1 ? 'wurde' : 'wurden'}`
  zeigeZeilen()
  if (!abgelaufen()) ablaufTimer = setTimeout(() => zeigePlan(plan), new Date(p.expiresAt).getTime() - Date.now() + 500)
}

const marke = name => ordnerMarke(name.replaceAll(' / ', '/'), { text: name })

function zeigeZeilen() {
  $('#ut-ordner-zeilen').replaceChildren(...plan.folders.map((f) => {
    const n = offen(f)
    const box = el('input', { type: 'checkbox', checked: dabei(f), disabled: !n, autocomplete: 'off' })
    box.addEventListener('change', () => { gewaehlt.set(f.from, box.checked); zeile.classList.toggle('ruhig', !box.checked); aktualisiereKnoepfe() })
    const zeile = el('tr', { className: dabei(f) ? '' : 'ruhig' },
      el('th', { scope: 'row' }, el('label', { className: 'haken' }, box, marke(f.name)),
        f.kind === 'all' ? el('span', { className: 'unterzeile' }, 'nur Mails, die in keinem anderen Ordner liegen') : ''),
      el('td', { attrs: { 'data-label': 'kommt nach' } }, el('div', { className: 'ut-ziel' }, marke(f.toName), f.new && n ? el('span', { className: 'pille neutral' }, 'neuer Ordner') : '')),
      el('td', { className: 'zahl', attrs: { 'data-label': 'Schon da' } }, zahl(f.present)),
      el('td', { className: 'zahl', attrs: { 'data-label': 'Fehlen' } }, zahl(n)),
      el('td', { className: `zahl groesse${n ? '' : ' leer'}`, attrs: { 'data-label': 'Größe' } }, n ? groesse(offeneBytes(f)) : '–'))
    return zeile
  }))
  aktualisiereKnoepfe()
}

function aktualisiereKnoepfe() {
  $('#ut-vergleichen').disabled = belegt()
  $('#ut-weiter-feld').hidden = !plan || wirdBegleitet(plan) || abgelaufen()
  const liste = plan ? plan.folders.filter(dabei) : []
  // Nothing to do if only trash and spam have something left and nobody ticked them
  const bereit = !!plan && !abgelaufen() && (liste.length > 0 || plan.folders.some(f => !f.aside && offen(f)) || weiter())
  $('#ut-aktion').hidden = !bereit
  $('#ut-vergleichen').className = bereit ? '' : 'primaer' // one filled button: the next step
  $('#ut-vergleichen').textContent = plan ? 'Neu vergleichen' : 'Postfächer vergleichen'
  if (!bereit) return
  const ohneName = $('#ut-extra').checked && !eigenerOrdner()
  const nurNeue = !liste.length && weiter() && plan.folders.some(gewollt)
  $('#ut-start').disabled = !liste.length && !nurNeue || belegt() || ohneName
  $('#ut-start').textContent = nurNeue ? 'Neue Mails mitnehmen' : 'Mails übertragen …'
  $('#ut-summe').textContent = ohneName ? 'Bitte einen Namen für den eigenen Ordner angeben.'
    : nurNeue ? 'Jetzt wird nichts übertragen, nur was ab jetzt ankommt.'
    : !liste.length ? 'Kein Ordner ausgewählt.'
      : `${mails(summe(liste, offen))} (${groesse(summe(liste, offeneBytes))}) aus ${zahl(liste.length)} ${liste.length === 1 ? 'Ordner' : 'Ordnern'}`
}
beiStand((teil) => { if (teil !== 'konten') aktualisiereKnoepfe() })

for (const r of [$('#ut-gleich'), $('#ut-extra')]) {
  r.addEventListener('change', guard(async () => {
    const feld = $('#ut-ordner')
    feld.hidden = !$('#ut-extra').checked
    feldOk(feld)
    if (!feld.hidden && !feld.value.trim() && plan) feld.value = kontoName(plan.from)
    await ladePlan()
  }))
}
let tippTimer = null
$('#ut-ordner').addEventListener('input', () => {
  clearTimeout(tippTimer)
  planSeq++ // the answer for the name before comes too late
  $('#ut-start').disabled = true // until the plan fits the name
  tippTimer = setTimeout(guard(ladePlan), 300)
})
$('#ut-weg').addEventListener('change', () => { if (plan) zeigeZeilen() })
$('#ut-weiter').addEventListener('change', aktualisiereKnoepfe)

// --- Copying

$('#ut-start').addEventListener('click', aktion(async () => {
  const p = plan
  const liste = p.folders.filter(dabei)
  const n = summe(liste, offen)
  const neue = new Set(liste.filter(f => f.new).map(f => f.to)).size
  const [von, nach] = [kontoName(p.from), kontoName(p.to)]
  const body = { id: p.id, own: eigenerOrdner(), gone: mitWeg(), folders: liste.map(f => f.from) }
  if (weiter()) body.follow = p.folders.filter(gewollt).map(f => f.from)
  if (!liste.length) { // nothing to copy now
    await api('/api/transfer/follow', { method: 'POST', body })
    $('#ut-weiter').checked = false
    zeigePlan(null)
    $('#ut-ergebnis').replaceChildren()
    await ladeBegleitet()
    return melde(`Neue Mails aus „${von}“ kommen ab jetzt mit.`)
  }
  const sortiert = stand.konten.accounts.find(k => k.name === p.to)?.sorter.enabled && liste.some(f => f.to === 'INBOX')
  const ja = await bestaetige({
    titel: `${mails(n)} übertragen?`,
    zeilen: [
      el('dl', { className: 'wh-plan' },
        el('dt', {}, 'Aus'), el('dd', {}, el('strong', {}, von)),
        el('dt', {}, 'In'), el('dd', {}, el('strong', {}, nach)),
        el('dt', {}, 'Ordner'), el('dd', {}, zahl(liste.length), neue ? `, ${zahl(neue)} ${neue === 1 ? 'wird' : 'werden'} neu angelegt` : ''),
        el('dt', {}, 'Mails'), el('dd', {}, `${zahl(n)} (${groesse(summe(liste, offeneBytes))})`)),
      `Die Mails werden kopiert, in „${von}“ bleibt alles liegen. Datum, gelesen oder ungelesen und der Stern bleiben erhalten.`,
      ...(body.follow ? [`Danach kommen neue Mails aus „${von}“ alle 15 Minuten von selbst mit, bis du es beendest.`] : []),
      ...(sortiert ? [`„${nach}“ steht auf „Postfach sortieren“: Der nächste Lauf sortiert auch die übertragenen Mails im Posteingang.`] : []),
    ],
    ok: `${mails(n)} übertragen`,
  })
  if (!ja) return
  const { id } = await api('/api/transfer/run', { method: 'POST', body })
  zeigePlan(null)
  guard(async () => nachLauf(await folge({ id, kind: 'transfer', status: 'running', phase: 'passwort', from: p.from, to: p.to, total: n, done: 0, copied: 0,
    bytes: 1, bytesDone: 0, folder: '', startedAt: new Date().toISOString() })))()
}))

const leseText = (konto, r) => `${kontoName(konto)}: ${!r?.folders ? 'verbinde' : r.foldersDone + 1 >= r.folders && r.done >= r.total ? 'gelesen'
  : `Ordner ${zahl(r.foldersDone + 1)} von ${zahl(r.folders)}, ${zahl(r.done)} von ${mails(r.total)}`}`
const leseTeil = r => (r?.folders ? (r.foldersDone + (r.total ? r.done / r.total : 1)) / r.folders : 0)

function zeigeFortschritt() {
  const job = stand.uebertragen
  $('#ut-titel').textContent = job.phase === 'passwort' ? 'Passwörter werden geholt'
    : job.kind === 'check' ? 'Beide Postfächer werden gelesen' : `Mails werden in „${kontoName(job.to)}“ kopiert`
  const balken = $('#ut-balken')
  if (job.phase === 'lesen') {
    balken.max = 2; balken.value = leseTeil(job.reading?.from) + leseTeil(job.reading?.to)
    $('#ut-zahl').textContent = `${leseText(job.from, job.reading?.from)}. ${leseText(job.to, job.reading?.to)}.`
  } else if (job.phase === 'kopieren') {
    balken.max = Math.max(1, job.bytes); balken.value = job.bytesDone
    $('#ut-zahl').textContent = `${zahl(job.done)} von ${mails(job.total)}, ${groesse(job.bytesDone)} von ${groesse(job.bytes)}${job.folder ? `, Ordner „${job.folder}“` : ''}.`
  } else {
    balken.removeAttribute('value')
    $('#ut-zahl').textContent = ''
  }
}

function tick() {
  const job = stand.uebertragen
  $('#ut-laufzeit').textContent = `Läuft seit ${dauer(Math.max(0, Math.floor((Date.now() - new Date(job.startedAt).getTime()) / 1000)))}.`
  const hinweis = tresorHinweis(job)
  $('#ut-tresor').textContent = hinweis
  $('#ut-tresor').hidden = !hinweis
}

/** Follows a job to its end and returns how it ended */
async function folge(job) {
  speicher.set('mt-transfer-job', merkmal(job))
  $('#ut-ergebnis').replaceChildren()
  $('#ut-fortschritt').hidden = false
  setzeKonten(job.from, job.to)
  for (const s of ['#ut-von', '#ut-nach']) $(s).disabled = true
  Object.assign($('#ut-abbrechen'), { disabled: false, textContent: 'Abbrechen' })
  setzeStand('uebertragen', job)
  zeigeFortschritt()
  $('#ut-fortschritt').scrollIntoView({ block: 'nearest', behavior: sanft() })
  fokusRetten($('#ut-abbrechen'))
  clearInterval(laufTimer)
  tick()
  laufTimer = setInterval(tick, 1000)
  try {
    while (laeuft('uebertragen')) {
      await new Promise(r => setTimeout(r, 500))
      setzeStand('uebertragen', await api('/api/transfer/job', { abfrage: true }))
      if (laeuft('uebertragen')) zeigeFortschritt()
    }
  } finally {
    clearInterval(laufTimer)
    $('#ut-fortschritt').hidden = true
    for (const s of ['#ut-von', '#ut-nach']) $(s).disabled = false
    if (laeuft('uebertragen')) setzeStand('uebertragen', { ...stand.uebertragen, status: 'unbekannt' })
  }
  speicher.set('mt-transfer-job', null)
  return stand.uebertragen
}

async function nachLauf(job) {
  if (job.kind === 'check' && job.status === 'done') {
    await ladePlan()
    if (!sieht('uebertragen')) melde('Der Vergleich ist fertig: unter „Postfächer“ im Menü „⋯“ bei „Mails übertragen …“.')
    return fokusRetten($('#ut-plan-titel'))
  }
  if (job.following) {
    $('#ut-weiter').checked = false
    await ladeBegleitet()
  }
  zeigeEnde(job)
  fokusRetten($('#ut-vergleichen'))
}

function zeigeEnde(job) {
  const [von, nach] = [kontoName(job.from), kontoName(job.to)]
  const zeilen = []
  let titel, art
  if (job.kind === 'check') {
    art = job.status === 'error' ? 'fehler' : 'teil'
    titel = job.status === 'error' ? `Vergleich gescheitert: ${job.error}` : 'Vergleich abgebrochen.'
    zeilen.push(el('p', {}, 'In beiden Postfächern hat sich nichts geändert.'))
  } else {
    const alle = job.copied === job.total
    art = job.status === 'error' ? 'fehler' : job.status === 'done' && alle ? 'ok' : 'teil'
    titel = job.status === 'error' ? `Übertragen gescheitert: ${job.error}`
      : job.status === 'cancelled' ? `Abgebrochen: ${zahl(job.copied)} von ${mails(job.total)} übertragen.`
        : alle ? `Fertig: ${mails(job.copied)} übertragen.` : `Fertig: ${zahl(job.copied)} von ${mails(job.total)} übertragen.`
    if (job.status === 'error') zeilen.push(el('p', {}, `Bis dahin ${job.copied === 1 ? 'kam' : 'kamen'} ${zahl(job.copied)} von ${mails(job.total)} an.`))
    if (job.copied) zeilen.push(el('p', {}, `${job.copied === 1 ? 'Sie liegt' : 'Sie liegen'} in „${nach}“ in ${zahl(job.folders)} ${job.folders === 1 ? 'Ordner' : 'Ordnern'}. In „${von}“ ist alles geblieben.`))
    if (job.lost) zeilen.push(el('p', { className: 'warnung' }, `${mails(job.lost)} gab „${von}“ nicht mehr heraus, vielleicht inzwischen gelöscht oder verschoben.`))
    if (job.failed) {
      zeilen.push(el('p', { className: 'warnung' }, `${mails(job.failed)} von „${nach}“ abgelehnt:`),
        el('ul', {}, job.refused.map(t => el('li', {}, t)), job.failed > job.refused.length && job.refused.length === 10 ? el('li', {}, 'und weitere') : ''))
    }
    if (job.following) zeilen.push(el('p', {}, `Neue Mails aus „${von}“ kommen ab jetzt von selbst mit.`))
    if (!job.following || art !== 'ok') zeilen.push(el('p', {}, art === 'ok' ? 'Kommt unter der alten Adresse noch etwas an, einfach später noch einmal vergleichen: Was schon da ist, wird übersprungen.'
      : 'Neu vergleichen findet den Rest, was schon angekommen ist, wird übersprungen.'))
  }
  if (!sieht('uebertragen')) melde(titel, art === 'fehler')
  $('#ut-ergebnis').replaceChildren(el('div', { className: `ergebnis ${art}` },
    el('p', {}, el('strong', {}, titel), job.finishedAt ? ` (${uhrzeit(job.finishedAt)})` : ''), ...zeilen,
    job.kind === 'transfer' && job.copied ? knopf(art === 'ok' ? 'Prüfen, ob alles da ist' : 'Neu vergleichen', () => vergleiche(), '') : ''))
}

$('#ut-abbrechen').addEventListener('click', guard(async () => {
  await beschaeftigt($('#ut-abbrechen'), 'Breche ab …', () => api('/api/transfer/cancel', { method: 'POST' }))
  Object.assign($('#ut-abbrechen'), { disabled: true, textContent: 'Wird abgebrochen …' })
}))

// Remembered in the browser while a job runs, to know after a reload or a restart what became of it
const PRUEFUNG = 'check:'
const merkmal = job => (job.kind === 'check' ? PRUEFUNG : '') + job.id

/** At the start: take up a run, or show the result of one that ended while the page was closed */
export async function starteUebertragen() {
  const job = await api('/api/transfer/job')
  const vorher = speicher.get('mt-transfer-job')
  if (job.status === 'idle') {
    if (!vorher) return
    speicher.set('mt-transfer-job', null)
    if (!vorher.startsWith(PRUEFUNG)) {
      melde('Das Übertragen der Mails brach ab, weil Mail-Tools neu gestartet wurde. Unter „Mails übertragen“ neu vergleichen: Das findet den Rest.', true)
      geheZu(HIER, 'uebertragen')
    }
    return
  }
  if (job.status === 'running') return nachLauf(await folge(job))
  setzeKonten(job.from, job.to)
  if (vorher === merkmal(job)) {
    speicher.set('mt-transfer-job', null)
    if (job.kind !== 'check' || job.status !== 'done') return zeigeEnde(job)
  }
  if (job.kind === 'check') await ladePlan()
}
