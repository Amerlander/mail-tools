// The page „Regeln“: the rule groups to switch on, the rules the owner made or changed, and folded below them all rules in the
// order they apply, in sentences, to change, switch off and delete, and which rule a mail would meet. A set without supplied rules has only
// one list, the owner's, unfolded and with the filter. #sortieren/regeln?verlauf opens a folded part.
import { $, el, api, guard, aktion, beschaeftigt, fokusRetten, melde, stand, inhaltPille, knopf, kontoName, zahl } from './gemeinsam.js'
import { ausgeschaltet, imEingang, kontoZiele, ladeOrdnerBilder, mehrMenue, ordnerMarke, POSTEINGANG, regelSatz, regelWort } from './bausteine.js'
import { beimZeigen, sichtbar } from './navigation.js'
import { oeffneRegel } from './regeleditor.js'
import { aendere, loescheRegel, oeffneText, schalteAus } from './regelaendern.js'
import { gruppenGeaendert } from './sortieren.js'
import { ladeRegelHinweis } from './regelhinweis.js'
import { ladeZahlen, regelMails, sortiert, sortiertText } from './regelmails.js'
import { beiNeuenRegeln, ladeRegelOrdner } from './regelordner.js'
import { beiNeuenOrdnern, ladeZielordner } from './zielordner.js'

const ZUERST = { 'regel-zeilen': 15, 'eigene-zeilen': 5 } // rules shown at first
const TEILE = { alle: '#regel-alle', ordner: '#regel-ordnerliste', verlauf: '#regel-verlauf', pruefen: '#regel-pruefen' } // what an address can open

let regeln = [] // GET /api/regeln/alle
let aenderbar = false // those in files, too, not only the own ones
let ziel = null // the part the address asked for, until the page is drawn
const ganz = new Set() // lists that show all their rules
const laufOffen = new Set() // rules of switched-off groups the owner unfolded
const gruppeOffen = new Set() // groups whose text is shown

const HERKUNFT = { supplied: 'Mitgeliefert', suppliedChanged: 'Mitgeliefert, geändert', yours: 'Von dir' }
const ZEIGE = { // the filter
  supplied: r => r.origin === 'supplied', suppliedChanged: r => r.origin === 'suppliedChanged', yours: r => r.origin === 'yours', aus: r => r.disabled,
}

beiNeuenRegeln(() => lade())
beiNeuenOrdnern(async () => { gruppenGeaendert(); await lade() })

export function fuelleRegelKonten() {
  const konten = stand.konten.accounts.filter(k => k.rules)
  for (const sel of [$('#regel-konto'), $('#chk-konto')]) {
    const vorher = sel.value
    sel.replaceChildren(sel.id === 'regel-konto' && konten.length !== 1 ? el('option', { value: '' }, 'Alle Postfächer') : '', ...konten.map(k => el('option', { value: k.name }, k.display)))
    if (konten.some(k => k.name === vorher)) sel.value = vorher
  }
  $('#regel-konto').closest('label').hidden = konten.length < 2
  if (sichtbar('sortieren/regeln')) guard(lade)()
}

async function lade() {
  ladeRegelHinweis().catch(() => {}) // counting takes its time, and the page can do without it
  await Promise.all([ladeRegelOrdner(), ladeZielordner(), ladeRegelnUndGruppen()])
  if (!ziel) return
  const [teil, oben] = ziel.hidden ? [$('#regel-eigene'), $('#t-eigene')] : [ziel, ziel.querySelector('summary')]
  ziel = null
  teil.scrollIntoView({ block: 'start' })
  oben.focus({ preventScroll: true })
}

async function ladeRegelnUndGruppen() {
  await Promise.all([ladeZahlen($('#regel-zeitraum')), ladeOrdnerBilder().catch(() => {})])
  if (!await ladeRegeln()) { // the groups would only fail with the same message
    $('#regel-pruefen').hidden = $('#regel-gruppen').hidden = true
    return
  }
  $('#regel-pruefen').hidden = !await ladeGruppen()
}

// --- Rule groups, and last the switch for new senders nothing confirms: they count from the next run on. A set of rules without groups has only that one
async function ladeGruppen() {
  const box = $('#regel-gruppen')
  try {
    const gruppen = await api('/api/regeln/gruppen')
    box.hidden = false
    $('#gruppen-liste').replaceChildren(el('ul', { className: 'gruppen-liste', attrs: { 'aria-labelledby': 't-gruppen' } }, gruppen.map(gruppenZeile)))
    return true
  } catch (e) {
    box.hidden = false
    $('#gruppen-liste').replaceChildren(el('div', { className: 'ergebnis fehler' }, el('p', {}, e.message)))
    return false
  }
}

function gruppenZeile(g) {
  const id = `gruppe-${g.key}`
  const box = el('input', { type: 'checkbox', className: 'schalter', id, checked: g.on, attrs: { role: 'switch', 'aria-describedby': `${id}-text` } })
  const anzeige = el('span', { className: 'gruppe-stand', attrs: { 'aria-hidden': 'true' } }, g.on ? 'an' : 'aus')
  box.addEventListener('change', aktion(async () => {
    const an = box.checked
    box.disabled = true
    try {
      await api('/api/regeln/gruppen', { method: 'PUT', body: { groups: { [g.key]: an } } })
    } catch (e) {
      box.checked = !an
      throw e
    } finally {
      box.disabled = false
      box.focus({ preventScroll: true })
      anzeige.textContent = box.checked ? 'an' : 'aus'
    }
    melde(`„${g.name}“ ${an ? 'eingeschaltet' : 'ausgeschaltet'}.`)
    gruppenGeaendert()
    guard(ladeRegelOrdner)()
    await ladeRegeln()
  }))
  const text = el('div', { className: 'gruppe-text hinweis', hidden: !gruppeOffen.has(g.key) }, el('p', { id: `${id}-text` }, g.text),
    el('p', {}, 'Der Schalter verschiebt nichts, was schon einsortiert ist. Soll es zurück in den Posteingang, schalte die Gruppe aus und mache dann den Lauf unter ',
      el('a', { href: '#postfaecher?laeufe' }, 'Postfächer'), ' rückgängig. Die Mails der anderen Gruppen sortiert der nächste Lauf wieder ein.'))
  const mehr = el('button', { type: 'button', className: 'leise klapp', title: 'Was dazugehört', attrs: { 'aria-label': `Was zu „${g.name}“ gehört`, 'aria-expanded': String(!text.hidden) } })
  mehr.addEventListener('click', () => {
    text.hidden = !text.hidden
    mehr.setAttribute('aria-expanded', String(!text.hidden))
    if (text.hidden) gruppeOffen.delete(g.key); else gruppeOffen.add(g.key)
  })
  return el('li', {}, box, anzeige, el('label', { htmlFor: id }, g.name), el('div', { className: 'gruppe-ordner' }, g.folders.map(f => ordnerMarke(f))), mehr, text)
}

// --- The rules
/** Made or changed by the owner; one switched off, too, else it would only be found among a hundred others */
const vonDir = r => r.origin !== 'supplied' || r.disabled
const klartext = r => r.sentence.map(t => (t.values ?? []).join(' oder ') + (t.text ?? '')).join('')
const stelle = r => `${r.at} ${r.id}` // the same ID may stand in the files of two accounts

async function ladeRegeln() {
  $('#chk-ergebnis').hidden = true // of the rules before
  try {
    const { rules, editable } = await api('/api/regeln/alle')
    regeln = rules
    aenderbar = editable
  } catch (e) {
    $('#btn-regel-neu').disabled = true
    $('#regel-alle').hidden = $('#regel-liste').hidden = $('#eigene-hinweis').hidden = true
    $('#eigene-mehr').replaceChildren()
    $('#eigene-zeilen').replaceChildren(el('li', { className: 'ergebnis fehler' }, el('p', {}, e.message)))
    $('#regel-verlauf').open = true // from there a version that can be read comes back
    return false
  }
  $('#btn-regel-neu').disabled = false
  const sel = $('#regel-zeige')
  const vorher = sel.value
  const da = Object.entries({ ...HERKUNFT, aus: 'Ausgeschaltet' }).filter(([k]) => regeln.some(ZEIGE[k]))
  sel.replaceChildren(el('option', { value: '' }, 'Alle Regeln'), ...da.map(([k, t]) => el('option', { value: k }, t)))
  sel.value = da.some(([k]) => k === vorher) ? vorher : ''
  teileAuf()
  zeigeRegeln()
  return true
}

/** Which rules stand where: the owner's on top and all of them folded, or, without supplied ones, a single list */
function teileAuf() {
  const eigene = regeln.filter(vonDir)
  const mitgeliefert = regeln.filter(r => r.origin?.startsWith('supplied')).length
  const neue = regeln.length - mitgeliefert
  const einzig = !mitgeliefert
  const [liste, ort] = [$('#regel-liste'), einzig ? $('#regel-eigene') : $('#regel-alle')]
  if (liste.parentElement !== ort) ort.append(liste)
  liste.hidden = !regeln.length
  $('#regel-alle').hidden = einzig
  $('#regel-alle-titel').textContent = [`${zahl(mitgeliefert)} mitgelieferte ${mitgeliefert === 1 ? 'Regel' : 'Regeln'}`, neue ? `und ${zahl(neue)} von dir` : ''].filter(Boolean).join(' ')
  const hinweis = $('#eigene-hinweis')
  hinweis.hidden = false
  hinweis.textContent = !eigene.length ? 'Noch keine: Am schnellsten entsteht eine aus einer Mail: bei „Neu sortieren …“ im Vergleich beim Posteingang oder in der Suche im Menü „⋯“.'
    : `${einzig ? 'In der Reihenfolge, in der sie gelten. ' : ''}Neue gelten vor allen anderen, auch vor dem Spam-Schutz, und können Mails ${imEingang()} lassen.`
  zeichne($('#eigene-zeilen'), $('#eigene-mehr'), einzig ? [] : eigene, '', { kopf: $('#t-eigene') })
}

document.addEventListener('regel-gespeichert', () => { if (sichtbar('sortieren/regeln')) guard(ladeRegeln)() })

const suchtext = r => `${r.id} ${r.label} ${r.folderPath} ${klartext(r)} ${r.when} ${r.note ?? ''}${r.content ? ' inhalt inhaltsregel' : ''} ${r.off ? ausgeschaltet(r.group) : r.group ?? ''} ${r.disabled ? 'ausgeschaltet' : ''} ${r.suggest ? 'schlägt nur vor' : ''}`.toLowerCase()

/** Neighbours of one switched-off group stand under one heading, which says so once: [{ gruppe?, regeln }] */
function bloecke(liste) {
  const out = []
  for (const r of liste) {
    const vorher = out.at(-1)
    if (r.off && vorher?.gruppe === r.group) vorher.regeln.push(r)
    else out.push({ gruppe: r.off ? r.group : undefined, regeln: [r] })
  }
  return out
}

/**
 * Draws rules into a list and keeps what is unfolded there and the focus, which goes to kopf when its rule has gone.
 * falten: those of switched-off groups are folded. kurz: only the first ones, with a button for the rest in mehr.
 */
function zeichne(body, mehr, liste, konto, { kopf, falten = false, kurz = true }) {
  const dran = body.contains(document.activeElement) ? document.activeElement.closest('.regel')?.dataset.regel : null // whose button was pressed
  const offen = new Set([...body.querySelectorAll('.regel > details[open]')].map(d => d.parentElement.dataset.regel))
  const alle = bloecke(liste)
  const zuerst = ZUERST[body.id]
  const viele = kurz && !ganz.has(body.id) && alle.length > zuerst + 5
  body.replaceChildren(...(viele ? alle.slice(0, zuerst) : alle).map(b => (b.gruppe === undefined ? zeile(b.regeln[0], konto) : lauf(b, konto, falten))))
  const zeilen = [...body.querySelectorAll('.regel')]
  for (const z of zeilen) if (offen.has(z.dataset.regel)) z.querySelector(':scope > details').open = true
  mehr.replaceChildren(viele ? knopf(`Alle ${zahl(liste.length)} Regeln zeigen`, () => {
    ganz.add(body.id)
    zeichne(body, mehr, liste, konto, { kopf, falten, kurz })
    fokusRetten(body.children[zuerst]?.querySelector('button, summary'))
  }) : '')
  if (dran) fokusRetten(zeilen.find(z => z.dataset.regel === dran)?.querySelector('.aktion-liste button') ?? kopf)
}

/** The rules of a switched-off group that follow each other */
function lauf({ gruppe, regeln: liste }, konto, falten) {
  const id = `${gruppe} ${stelle(liste[0])}`
  const kopf = el('summary', {}, el('span', {}, el('strong', {}, gruppe), `, ausgeschaltet: ${liste.length === 1 ? 'Diese Regel verschiebt' : `Diese ${zahl(liste.length)} Regeln verschieben`} nichts`))
  if (falten) kopf.addEventListener('click', () => { if (laufOffen.has(id)) laufOffen.delete(id); else laufOffen.add(id) })
  return el('li', { className: 'regel-lauf' }, el('details', { open: !falten || laufOffen.has(id) }, kopf,
    el('ol', { className: 'regel-liste' }, liste.map(r => zeile(r, konto)))))
}

function zeigeRegeln() {
  const konto = $('#regel-konto').value
  const q = $('#regel-filter').value.trim().toLowerCase()
  const zeige = ZEIGE[$('#regel-zeige').value] ?? (() => true)
  const hier = regeln.filter(r => !konto || !r.account || r.account === konto).map((r, i) => ({ ...r, nr: i + 1 }))
  const treffer = hier.filter(r => zeige(r) && (!q || suchtext(r).includes(q)))
  const gefiltert = treffer.length < hier.length
  zeichne($('#regel-zeilen'), $('#regel-mehr'), treffer, konto, { kopf: $('#regel-alle').hidden ? $('#t-eigene') : $('#t-alle'), falten: !gefiltert, kurz: !gefiltert })
  if (!treffer.length) $('#regel-zeilen').append(el('li', { className: 'hinweis' }, 'Keine Regel passt dazu.'))
  $('#regel-anzahl').textContent = gefiltert ? `${zahl(treffer.length)} von ${zahl(hier.length)} Regeln` : `${zahl(hier.length)} ${hier.length === 1 ? 'Regel' : 'Regeln'}`
}

/** r.nr: its place in the order, only in the list of all rules */
function zeile(r, konto) {
  const nur = r.account || konto
  return el('li', { className: `regel${r.disabled ? ' aus' : ''}${r.nr ? '' : ' ohne-nr'}`, attrs: { 'data-regel': stelle(r) } },
    r.nr ? el('span', { className: 'regel-nr zahl' }, r.nr) : '',
    el('div', { className: 'regel-text' }, r.disabled ? [el('span', { className: 'pille neutral' }, 'aus'), ' '] : '', regelSatz(r.sentence),
      r.account || r.suggest ? el('span', { className: 'unterzeile' }, [r.suggest && 'schlägt nur vor', r.account && `nur ${kontoName(r.account)}`].filter(Boolean).join(' · ')) : ''),
    ordnerMarke(ordnerVon(r, nur), { konto: nur }),
    r.own || aenderbar ? aktionen(r) : el('span'),
    details(r, nur))
}

const ordnerVon = (r, konto) => (r.folder === POSTEINGANG.key ? POSTEINGANG.name : kontoZiele(konto).find(o => o.keys.includes(r.folder))?.name ?? r.folderPath)

function aktionen(r) {
  const text = { text: 'Als Text bearbeiten', tun: () => bearbeiteText(r) }
  const bearbeiten = { text: 'Bearbeiten', tun: () => bearbeite(r) }
  return el('div', { className: 'aktion-liste' }, r.disabled ? knopf('Einschalten', () => schalteEin(r)) : knopf('Bearbeiten', () => bearbeite(r)),
    mehrMenue(`Mehr zur Regel: ${klartext(r)}`, () => [
      r.disabled ? bearbeiten : null, r.conditions ? text : null,
      r.disabled ? null : { text: 'Ausschalten …', tun: aus(r) },
      { text: 'Löschen …', gefahr: true, tun: loesche(r) },
    ]))
}

/** Where a rule comes from and what it sorted; folded in: its mails, its condition as text, its name and file */
function details(r, konto) {
  const n = sortiert(r.id, konto)
  const kopf = [HERKUNFT[r.origin], n === null ? '' : sortiertText(n), r.content ? inhaltPille() : ''].filter(Boolean)
  const box = el('details', {}, el('summary', {}, el('span', {}, kopf.length ? kopf.flatMap((x, i) => (i ? [' · ', x] : [x])) : 'Mehr zur Regel')), r.note ? el('p', {}, r.note) : '')
  box.append(n ? regelMails(box, r.id, konto) : '', ...(r.kinds ?? []).map(k => el('p', { className: 'unterzeile' }, `„${k.name}“: `, regelSatz(k.sentence), k.note ? `. ${k.note}` : '')),
    el('code', {}, r.when), el('p', { className: 'unterzeile' }, `Datei ${r.at}, Regel ${r.id}`))
  return box
}

async function danach(text) {
  gruppenGeaendert() // the dry run does not know it yet
  await lade()
  melde(text)
}

/** The dialog where it can say all of the rule, else the text */
const bearbeite = aktion(async (rule) => {
  if (!(rule && !rule.conditions ? await oeffneText(rule) : await oeffneRegel({ rule }))) return
  await danach(rule ? 'Regel geändert.' : 'Regel gespeichert.')
})
const bearbeiteText = aktion(async (r) => { if (await oeffneText(r)) await danach('Regel geändert.') })
$('#btn-regel-neu').addEventListener('click', () => bearbeite(null))

const schalteEin = aktion(async (r) => {
  if (await aendere({ at: r.at, id: r.id, do: 'on' }, 'Anpassen und einschalten')) await danach('Regel eingeschaltet.')
})
const aus = r => aktion(async () => { if (await schalteAus(r)) await danach('Regel ausgeschaltet.') })
const loesche = r => aktion(async () => { if (await loescheRegel(r, aenderbar)) await danach('Regel gelöscht.') })

$('#regel-filter').addEventListener('input', zeigeRegeln)
$('#regel-zeige').addEventListener('change', zeigeRegeln)
$('#regel-konto').addEventListener('change', zeigeRegeln)
beimZeigen('sortieren/regeln', (angaben) => {
  const teil = Object.keys(TEILE).find(t => angaben.has(t))
  ziel = teil ? $(TEILE[teil]) : null
  if (ziel) ziel.open = true
  if (stand.konten) guard(lade)()
})

// --- Which rule a mail meets
$('#check-form').addEventListener('submit', aktion(async (e) => {
  e.preventDefault()
  const knopf = e.submitter ?? $('#check-form button[type=submit]')
  const konto = $('#chk-konto').value
  const res = await beschaeftigt(knopf, 'Prüfe …', () => api('/api/sorter/check', { method: 'POST', body: {
    account: konto, from: $('#chk-from').value, to: $('#chk-to').value, subject: $('#chk-subject').value, body: $('#chk-body').value,
    replyTo: $('#chk-reply').value, origin: $('#chk-origin').value,
  } }))
  const out = $('#chk-ergebnis')
  out.hidden = false
  out.className = res.id && !res.off ? 'treffer' : 'kein-treffer'
  const wo = imEingang(konto ? [konto] : null)
  const finde = id => regeln.find(r => r.id === id && (!r.account || r.account === konto))
  if (res.spared) {
    const regel = finde(res.spared)
    return out.replaceChildren(el('p', {}, `Die Mail bliebe ${wo}, denn du kennst den Absender. Sonst träfe diese Spamregel:`),
      el('p', {}, regel ? regelSatz(regel.sentence) : el('strong', {}, regelWort(res.spared))), regel ? details(regel, konto) : '')
  }
  const weiter = res.thenPath ? ['Der nächste Lauf sortiert sie nach ', ordnerMarke(res.thenPath, { konto }), '.'] : ''
  const bis = !res.waitsRead ? `bis ${res.waits} nach der Ankunft` : res.waits ? `bis du sie gelesen hast, mindestens ${res.waits}` : 'bis du sie gelesen hast'
  if (res.then && (!res.id || res.id === res.then)) { // no rule yet, or its own rule keeps it until then
    const regel = finde(res.then)
    out.className = 'treffer'
    return out.replaceChildren(el('p', {}, `Die Mail wartet ${wo}, ${bis}. `, weiter), ...regel ? [el('p', {}, regelSatz(regel.sentence)), details(regel, konto)] : [])
  }
  if (!res.id) return out.replaceChildren(el('p', {}, `Keine Regel trifft zu: Die Mail bliebe ${wo}.${res.bodyGiven ? '' : ' Inhaltsregeln wurden ohne Textauszug nicht geprüft.'}`))
  const regel = finde(res.id)
  out.replaceChildren(
    res.off ? el('p', {}, `${ausgeschaltet(res.group)}: Die Mail bliebe ${wo}. Eingeschaltet träfe diese Regel:`) : '',
    el('p', {}, regel ? regelSatz(regel.sentence) : el('strong', {}, regelWort(res.id)), ' → ', ordnerMarke(res.folderPath, { konto }), res.content ? [' ', inhaltPille()] : ''),
    res.content && !res.off ? el('p', {}, 'Getroffen über den Textauszug, weil keine andere Regel passte.') : '',
    res.suggest && !res.off ? el('p', {}, `Die Regel schlägt das nur vor: Die Mail bleibt ${wo}, bis du sie auf der Übersicht wegsortierst.`) : '',
    res.waits || res.waitsRead ? el('p', {}, `Dort wartet die Mail, ${bis}. `, weiter
      || [res.thenGroup ? `Danach bleibt sie liegen: ${ausgeschaltet(res.thenGroup)}.` : 'Danach trifft keine Regel zu, die ohne den Text auskommt.']) : '',
    regel ? details(regel, konto) : '')
}))
