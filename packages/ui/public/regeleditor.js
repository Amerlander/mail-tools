// The dialog for a rule: a new own one, also from a mail, or changing one it can express, own or in a file of the rule folder. Below the
// fields stands what the rule would catch in the backup and which rules sort those mails now, or for one in a file what changes for them; it
// follows the input. Saving moves nothing, a rule applies from the next run on.
import { $, el, api, aktion, feldFehler, feldOk, beschaeftigt, knopf, stand, kontoName, mails, tagLang, zahl } from './gemeinsam.js'
import { absender, imEingang, kontoZiele, mailArten, ordnerMarke, ordnerSymbol, ordnerWort, POSTEINGANG, regelOrdner, regelWort, standardOrdner } from './bausteine.js'
import { aendere, wirkungTeile } from './regelaendern.js'

const GETIPPT = { from: 'der Absender', domain: 'die Domain des Absenders', to: 'der Empfänger', subject: 'der Betreff' } // these contain a text, or are a domain
const ALLE = 'all' // stands there instead of a condition: the rule takes every mail, which only one for a folder of its own may
const FELDER = { ...GETIPPT, kind: 'die Art der Mail', origin: 'die Echtheit des Absenders', dated: 'das Datum', older: 'das Alter', read: 'der Lesestatus' } // the age is a number of days; of the others one of a few things is true. As rules.Fields on the server
const AUSWAHL = { // the values of a field that is always one of two things
  origin: { name: 'Echtheit des Absenders', werte: { confirmed: 'bestätigt', unconfirmed: 'nicht bestätigt' } },
  dated: { name: 'Datum der Mail', wort: 'liegt', werte: { ahead: 'in der Zukunft', back: 'weit zurück' }, // the limits: rules/dated.go on the server
    hinweise: { ahead: 'Mehr als 24 Stunden nach der Zustellung', back: 'Mehr als 7 Tage vor der Zustellung' } },
  read: { name: 'Lesestatus', werte: { read: 'gelesen', unread: 'ungelesen' } },
}
const HOECHSTENS = 10 // conditions, as on the server
const AB = 2 // characters a condition needs, as on the server
const TAGE = 30 // the age it starts with
const TAGE_MAX = 9999 // as on the server

const dlg = $('#regel-dialog')
let regel = null // the rule being changed, null: a new one
let vorgaben = {} // from the mail: field -> text a condition starts with
let einziges = '' // the account, if only one is sorted
let zeilen = [] // [{ element, wort, feld, mitte, nicht, platz, wert, weg }]; nicht only for the kind of mail
let nachher = null // resolves what oeffneRegel returned
let hinweisNr = 0 // hints below a value so far, for their IDs

/**
 * Opens the editor. rule: one to change (GET /api/regeln/eigene or /alle); or a new one with what is known of a mail:
 * from („Name <address>“), to, subject, and folder (its key, or that of POSTEINGANG). Resolves to the saved rule, or null if it was closed.
 */
export function oeffneRegel({ rule = null, from = '', to = '', subject = '', folder = '' } = {}) {
  regel = rule
  const [name, adresse] = absender(from)
  vorgaben = { from: adresse || name, domain: domainAus(adresse), to: absender(to.split(/,\s*(?=[^,]*@)/)[0])[1], subject: subject.trim() }
  $('#re-titel').textContent = rule ? 'Regel bearbeiten' : 'Neue Regel'
  zeigeFehler('')
  for (const s of [$('#re-ordner'), $('#re-konto'), $('#re-in')]) feldOk(s)

  zeilen = []
  $('#re-bedingungen').replaceChildren()
  if (rule?.in && !rule.conditions.length) neueZeile(ALLE)
  else if (rule) for (const c of rule.conditions) neueZeile(c.field, c.value, c.not)
  else neueZeile('from', vorgaben.from)

  const konten = (stand.konten?.accounts ?? []).filter(k => k.rules || k.name === rule?.account)
  einziges = konten.length === 1 ? konten[0].name : ''
  $('#re-konto').replaceChildren(el('option', { value: '' }, 'Alle Postfächer'), ...konten.map(k => el('option', { value: k.name }, k.display)))
  $('#re-konto').value = rule?.account ?? ''
  $('#re-konto').hidden = $('#re-konto-wort').hidden = imOrdner() // its file says for which account
  $('#re-vorschlag').checked = !!rule?.suggest
  orte = null
  fuelleOrte(rule?.in ?? '')
  fuelleZiele(rule?.folder ?? folder)

  $('#re-vorschau').replaceChildren()
  dlg.showModal()
  ladeOrte()
  const erste = zeilen[0].wert
  if (erste && !erste.value) erste.focus(); else if (folder) $('#re-speichern').focus(); else $('#re-ordner').focus()
  ladeVorschau()
  zaehleVorhandene()
  return new Promise((resolve) => { nachher = resolve })
}

// --- The folder the rule applies in (internal/server/regelorte.go)
let orte = null // { accounts, folders } of GET /api/regeln/orte
let vorhanden = null // { mails, open } of the folder chosen: what lies there already; null: not known
const LESEN = 'lesen' // value of „Ordner neu lesen …“, the others are ort:<name>
const gleicherOrt = (a, b) => a.trim().toLowerCase() === b.trim().toLowerCase()

/** The account the rule applies to, '' for all */
const regelKonto = () => (imOrdner() ? regel.account : $('#re-konto').value) || einziges
/** The folder chosen, as a rule names it; '' for the default folder */
const ort = () => ($('#re-in').value.startsWith('ort:') ? $('#re-in').value.slice(4) : '')

async function ladeOrte() {
  const diese = regel
  const r = await api('/api/regeln/orte', { abfrage: true }).catch(() => null)
  if (!r || !dlg.open || diese !== regel) return
  orte = r
  fuelleOrte(ort())
}

function fuelleOrte(wahl) {
  const konto = regelKonto()
  const dran = (orte?.accounts ?? []).filter(a => !konto || a.account === konto)
  const da = (orte?.folders ?? []).filter(f => f.accounts.some(a => !konto || a === konto))
  const gewaehlt = da.find(f => gleicherOrt(f.name, wahl))
  const standard = standardOrdner(konto ? [konto] : null)
  const option = (value, text) => el('option', { value }, text)
  $('#re-in').replaceChildren(option('', standard ? `Standardordner (${ordnerWort(standard)})` : 'Standardordner'),
    ...(wahl && !gewaehlt ? [option(`ort:${wahl}`, ordnerWort(wahl))] : []),
    da.length ? el('optgroup', { label: 'Nur in diesem Ordner' }, da.map(f => option(`ort:${f.name}`, ordnerWort(f.label)))) : '',
    dran.length ? option(LESEN, dran.every(a => a.known) ? 'Ordner neu lesen …' : 'Ordner vom Mailserver lesen …') : '')
  $('#re-in').value = wahl ? `ort:${gewaehlt?.name ?? wahl}` : ''
  $('#re-in-feld').hidden = !dran.length && !wahl // no account is sorted on its server
  zeigeOrt()
}

/** What depends on the folder: „alle Mails“, the targets, and what it says about the mails that are there */
function zeigeOrt() {
  const hier = ort()
  letzterOrt = $('#re-in').value
  $('#re-in-bild').replaceChildren(ordnerSymbol(hier || standardOrdner(regelKonto() ? [regelKonto()] : null) || 'INBOX', null))
  if (!hier && zeilen[0]?.feld.value === ALLE) setzeFeld(zeilen[0], 'from')
  ordneZeilen()
  $('#re-ab').hidden = !hier
}

/** Asks the mail server how many mails lie in the folder */
async function zaehleVorhandene() {
  vorhanden = null
  $('#re-alle').checked = false
  zeigeVorhandene()
  const [diese, hier] = [regel, ort()]
  if (!hier) return
  const r = await api(`/api/regeln/ort?${new URLSearchParams({ in: hier, account: regelKonto() })}`, { abfrage: true }).catch(() => null)
  if (!r || diese !== regel || hier !== ort()) return
  vorhanden = r
  zeigeVorhandene()
}

function zeigeVorhandene() {
  const n = vorhanden && !vorhanden.open.length ? vorhanden.mails : null
  $('#re-alle-feld').hidden = n === 0
  $('#re-alle-text').textContent = n === null ? 'Auch die Mails, die schon darin liegen' : n === 1 ? 'Auch die eine, die schon darin liegt' : `Auch die ${zahl(n)}, die schon darin liegen`
}

let letzterOrt = '' // the folder before „Ordner neu lesen …“ was chosen
$('#re-in').addEventListener('change', aktion(async () => {
  feldOk($('#re-in'))
  zeigeFehler('')
  if ($('#re-in').value === LESEN) return leseOrte()
  if (ort() && zeilen.length === 1 && zeilen[0].wert?.value.trim() === '') setzeFeld(zeilen[0], ALLE) // nothing asked for yet
  zeigeOrt()
  fuelleZiele($('#re-ordner').value)
  ladeVorschau()
  zaehleVorhandene()
}))

/** The folders as the mail servers have them now */
async function leseOrte() {
  const [feld, konto] = [$('#re-in'), regelKonto()]
  feld.value = letzterOrt
  const wahl = ort()
  feld.disabled = true
  feld.selectedOptions[0].textContent = 'Lese die Ordner auf dem Mailserver …'
  try {
    for (const { account } of orte.accounts) if (!konto || account === konto) await api(`/api/konten/${encodeURIComponent(account)}/ordner`) // the server does one thing at a time
    orte = await api('/api/regeln/orte')
  } catch (e) {
    zeigeFehler(e.message)
  } finally {
    feld.disabled = false
    fuelleOrte(wahl)
    feld.focus()
  }
}

// --- Conditions
/** Puts another field into a row */
function setzeFeld(z, feld) {
  z.feld.value = feld
  z.feld.dispatchEvent(new Event('change'))
}

function neueZeile(feld, wert = '', nicht = false) {
  const felder = Object.entries(FELDER).filter(([k]) => k !== 'kind' || mailArten.length || k === feld)
  const z = {
    wort: el('span', { className: 're-wort' }),
    feld: el('select', { attrs: { 'aria-label': 'Feld' } }, el('option', { value: ALLE }, 'alle Mails'), felder.map(([k, t]) => el('option', { value: k }, t))),
    mitte: el('div', { className: 're-mitte' }),
    platz: el('div', { className: 're-wert' }),
    weg: el('button', { type: 'button', className: 'leise', attrs: { 'aria-label': 'Bedingung entfernen' } }, 'Entfernen'),
  }
  z.feld.value = feld
  setzeWert(z, wert, nicht)
  let alt = feld
  let getippt = null // text the owner typed, kept while another field stands there
  z.feld.addEventListener('change', () => { // text nobody typed goes with its field
    if (alt in GETIPPT && z.wert) getippt = z.wert.value.trim() && z.wert.value !== vorgaben[alt] ? z.wert.value : null
    alt = z.feld.value
    setzeWert(z, alt === 'domain' ? domainAus(getippt ?? '') || vorgaben.domain : alt in GETIPPT ? getippt ?? vorgaben[alt] : undefined)
    ordneZeilen()
    ladeVorschau()
  })
  z.weg.addEventListener('click', () => {
    const i = zeilen.indexOf(z)
    zeilen.splice(i, 1)
    z.element.remove()
    ordneZeilen()
    zeilen[Math.min(i, zeilen.length - 1)].wert.focus()
    ladeVorschau()
  })
  z.element = el('div', { className: 're-bedingung' }, z.wort, z.feld, z.mitte, z.platz, z.weg)
  zeilen.push(z)
  $('#re-bedingungen').append(z.element)
  ordneZeilen()
  return z
}

/** The domain in an address or a text that is one („<a@hof.example>“, „@hof.example“), else empty */
const domainAus = text => /^(?:[^@]*@)?([^\s@<>]+\.[^\s@<>.]+)>?$/.exec(text.trim())?.[1] ?? ''

function hinweisZu(feld, text) {
  const hinweis = el('span', { id: `re-hinweis-${++hinweisNr}`, className: 'feld-hinweis' }, text)
  feld.setAttribute('aria-describedby', hinweis.id)
  return hinweis
}

/** What stands behind the field: „enthält“ and a text, „älter als“ and a number of days, or „ist“ and a domain or a choice */
function setzeWert(z, wert = '', nicht = false) {
  z.nicht = null
  let hinweis = ''
  if (z.feld.value === ALLE) {
    z.wert = null
    z.mitte.replaceChildren()
    z.platz.replaceChildren()
    return
  }
  if (z.feld.value in GETIPPT) {
    const domain = z.feld.value === 'domain'
    z.mitte.replaceChildren(domain ? 'ist' : 'enthält')
    z.wert = el('input', { type: 'text', value: wert, autocomplete: 'off', spellcheck: false, maxLength: 200, attrs: { 'aria-label': domain ? 'Domain des Absenders' : 'enthält den Text' } })
    z.wert.addEventListener('input', planeVorschau)
    if (domain) hinweis = hinweisZu(z.wert, 'Auch alle Unterdomains')
  } else if (z.feld.value === 'older') {
    z.mitte.replaceChildren('älter als')
    z.wert = el('input', { type: 'number', min: 1, max: TAGE_MAX, step: 1, value: wert || TAGE, attrs: { 'aria-label': 'Alter in Tagen' } })
    const einheit = el('span', { className: 're-tage' })
    const benenne = () => { einheit.textContent = z.wert.value === '1' ? 'Tag' : 'Tage' }
    z.wert.addEventListener('input', () => { benenne(); planeVorschau() })
    benenne()
    return z.platz.replaceChildren(z.wert, einheit, hinweisZu(z.wert, 'Ab der Ankunft auf dem Mailserver'))
  } else {
    if (z.feld.value === 'kind') {
      z.nicht = el('select', { attrs: { 'aria-label': 'ist oder ist nicht' } }, el('option', { value: '' }, 'ist'), el('option', { value: 'not' }, 'ist nicht'))
      z.nicht.value = nicht ? 'not' : ''
      z.nicht.addEventListener('change', () => { feldOk(z.wert); ladeVorschau() })
      z.mitte.replaceChildren(z.nicht)
      z.wert = el('select', { attrs: { 'aria-label': 'Art der Mail' } }, el('option', { value: '' }, 'Art wählen …'), mailArten.map(a => el('option', { value: a.key }, a.name)))
    } else {
      const { name, wort = 'ist', werte, hinweise } = AUSWAHL[z.feld.value]
      z.mitte.replaceChildren(wort)
      z.wert = el('select', { attrs: { 'aria-label': name } }, Object.entries(werte).map(([k, t]) => el('option', { value: k }, t)))
      wert ||= Object.keys(werte)[0]
      if (hinweise) {
        hinweis = hinweisZu(z.wert, hinweise[wert])
        z.wert.addEventListener('change', () => { z.platz.querySelector('.feld-hinweis').textContent = hinweise[z.wert.value] })
      }
    }
    z.wert.value = wert
    z.wert.addEventListener('change', () => { feldOk(z.wert); ladeVorschau() })
  }
  z.platz.replaceChildren(z.wert, hinweis)
}

function ordneZeilen() {
  const einzige = zeilen.length === 1
  zeilen.forEach((z, i) => {
    z.wort.textContent = i ? 'und' : 'Wenn'
    z.weg.hidden = einzige
    z.feld.options[0].hidden = z.feld.options[0].disabled = !einzige || !ort() // „alle Mails“
  })
  $('#re-mehr').hidden = zeilen.length >= HOECHSTENS
}

$('#re-mehr').addEventListener('click', () => {
  if (zeilen[0].feld.value === ALLE) { // it becomes the first condition
    setzeFeld(zeilen[0], 'from')
    return zeilen[0].wert.focus()
  }
  const frei = ['subject', 'from', 'to'].find(f => !zeilen.some(z => z.feld.value === f)) ?? 'subject'
  const z = neueZeile(frei, zeilen.some(x => x.feld.value === frei) ? '' : vorgaben[frei])
  z.wert.focus()
  z.wert.select()
  ladeVorschau()
})

/** Is there enough of it for a preview? */
const gefuellt = c => (c.field === 'domain' ? domainAus(c.value) : c.field === 'older' ? /^[1-9]\d{0,3}$/.test(c.value) : c.value.length >= AB)

const eingabe = (nurGefuellte = false) => ({
  folder: $('#re-ordner').value,
  account: $('#re-konto').value,
  in: ort(),
  suggest: $('#re-vorschlag').checked && ziel() !== POSTEINGANG && !ort(),
  conditions: zeilen.filter(z => z.wert).map(z => ({ field: z.feld.value, value: z.wert.value.trim(), ...(z.nicht?.value && { not: true }) })).filter(c => !nurGefuellte || gefuellt(c)),
})

/** A rule in a file of the rule folder, not one of the own ones: it can leave nothing in the inbox */
const imOrdner = () => !!regel && !regel.own
const aenderung = (nurGefuellte = false) => ({ at: regel.at, id: regel.id, do: 'change', rule: { ...eingabe(nurGefuellte), account: '' } })

/** The folders as the account of the rule calls them; for all accounts as in the rules, unless there is only one */
const ziele = () => [...(imOrdner() || ort() ? [] : [POSTEINGANG]), ...kontoZiele($('#re-konto').value || einziges)]
const ziel = () => ziele().find(o => o.key === $('#re-ordner').value)

function fuelleZiele(key) {
  $('#re-ordner').replaceChildren(el('option', { value: '' }, 'Ordner wählen …'), ...ziele().map(o => el('option', { value: o.key }, o.name)))
  $('#re-ordner').value = ziele().find(o => o.keys.includes(key))?.key ?? ''
  zeigeZiel()
}

/** The folder's icon, and the words before it: into the inbox nothing is moved, so there is nothing to suggest either */
function zeigeZiel() {
  $('#re-vorschlag-feld').hidden = ziel() === POSTEINGANG || !!ort()
  $('#re-ordner-bild').replaceChildren(ordnerSymbol(ziel()?.name ?? '', null))
  $('#re-ordner-wort').textContent = ziel() === POSTEINGANG ? 'Dann bleibt sie im' : 'Dann verschieben nach'
}
$('#re-ordner').addEventListener('change', () => {
  feldOk($('#re-ordner'))
  zeigeZiel()
  if (imOrdner()) ladeVorschau()
  else if (treffer || ohne) zeigeVorschau() // the warnings depend on it
})
$('#re-vorschlag').addEventListener('change', () => {
  if (imOrdner()) ladeVorschau()
  else if (treffer || ohne) zeigeVorschau()
})
$('#re-konto').addEventListener('change', () => {
  feldOk($('#re-konto'))
  const da = orte?.folders.find(f => gleicherOrt(f.name, ort()))
  fuelleOrte(da && regelKonto() && !da.accounts.includes(regelKonto()) ? '' : ort()) // that account has no such folder
  fuelleZiele($('#re-ordner').value)
  ladeVorschau()
  zaehleVorhandene()
})

// --- Preview
let warten = null
let abfrage = null // AbortController of the question under way
let treffer = null // the answer shown
let ohne = '' // or why there is none

function planeVorschau() {
  clearTimeout(warten)
  warten = setTimeout(ladeVorschau, 350)
}

async function ladeVorschau() {
  clearTimeout(warten)
  abfrage?.abort()
  const box = $('#re-vorschau')
  const e = eingabe(true)
  treffer = null
  ohne = ''
  if (!e.conditions.length) {
    box.removeAttribute('aria-busy')
    box.hidden = !!e.in && !zeilen[0].wert // every mail in that folder, there is nothing to look for
    box.replaceChildren(el('p', { className: 'hinweis' }, 'Hier steht, welche Mails im Archiv die Regel trifft, sobald die Bedingung ausgefüllt ist.'))
    return
  }
  const ich = abfrage = new AbortController()
  box.hidden = false
  box.setAttribute('aria-busy', 'true')
  if (!box.hasChildNodes()) box.replaceChildren(el('p', { className: 'hinweis' }, 'Suche passende Mails im Archiv …'))
  try {
    const v = alsWirkung() ? await api('/api/regeln/aenderung/vorschau', { method: 'POST', signal: ich.signal, body: aenderung(true) })
      : await api('/api/regeln/vorschau', { method: 'POST', signal: ich.signal, body: { id: regel?.id ?? '', ...e, ...(imOrdner() && { account: regel.account }) } })
    if (ich !== abfrage) return
    treffer = v
  } catch (err) {
    if (err.name === 'AbortError' || ich !== abfrage) return
    ohne = err.status === 409 ? `Keine Vorschau: ${err.message} Speichern geht trotzdem.` : `Keine Vorschau: ${err.message}`
  } finally {
    if (ich === abfrage) box.removeAttribute('aria-busy')
  }
  zeigeVorschau()
}

/** Does the preview say what changes, and not what the rule catches? Of the mails that pass a folder the backup knows only which lie there */
const alsWirkung = () => imOrdner() && !ort()

function zeigeVorschau() {
  const rule = eingabe(true)
  if (treffer && alsWirkung()) {
    const anders = rule.suggest === !!regel.suggest ? '' // the mails in the backup lie where they did, so the preview does not say it
      : rule.suggest ? 'Künftig bleiben ihre Mails liegen, bis du sie auf der Übersicht wegsortierst.' : 'Künftig verschiebt jeder Lauf ihre Mails von selbst.'
    return $('#re-vorschau').replaceChildren(...anders && treffer.effect && !treffer.effect.moves?.length ? [] : wirkungTeile(treffer, regel.account), anders ? el('p', {}, anders) : '', gelesen(rule.conditions) ? el('p', { className: 'hinweis' }, UNBEKANNT.read) : '',
      nachAlter(rule.conditions) ? el('p', { className: 'hinweis' }, 'Das Archiv weiß nicht, wann eine Mail ankam: Hier zählen alle Mails als alt genug.') : '')
  }
  $('#re-vorschau').replaceChildren(...(treffer ? trefferTeile(treffer, rule, nurBestaetigte) : [el('p', { className: 'hinweis' }, ohne), ...warnungen(rule, null, nurBestaetigte)]))
}

/** What the warning about a kind of mail offers */
function nurBestaetigte() {
  neueZeile('origin', 'confirmed').wert.focus()
  ladeVorschau()
}

const istSpam = pfad => /^spam\b/i.test(pfad)
const SPAMSCHUTZ = 'gilt vor dem Spam-Schutz'

/** Does the rule ask for mails that were read ('read') or not ('unread')? */
const gelesen = conditions => conditions.find(c => c.field === 'read')?.value
const UNBEKANNT = { // what the preview does about that, by the same words
  read: 'Das Archiv weiß nicht, was du gelesen hast: Hier zählen alle Mails als gelesen.',
  unread: 'Das Archiv weiß nicht, was du gelesen hast: Hier zählen alle Mails als ungelesen.',
}

/** Does the rule ask how old a mail is? */
const nachAlter = conditions => conditions.some(c => c.field === 'older')

/** The one weak sign a rule rests on: 'kind', 'notKind', 'confirmed', 'unconfirmed', 'older' or 'read', else ''. As rules.Weak on the server, by which agents are refused */
function schwach(conditions) {
  const art = conditions.filter(c => c.field === 'kind')
  const echt = conditions.find(c => c.field === 'origin')
  if (conditions.some(c => c.field in GETIPPT || c.field === 'dated') || art.length && echt) return ''
  return echt ? echt.value : art.some(c => !c.not) ? 'kind' : art.length ? 'notKind' : nachAlter(conditions) ? 'older' : gelesen(conditions) ? 'read' : ''
}

/** What to know before saving such a rule. v: the preview, null if there is none. nurEchte: what the button does, on the approval page there is none */
function warnungen({ conditions, folder, in: hier, account }, v, nurEchte) {
  if (hier) return [] // they are about the spam protection of the default folder, and that a mail stays there
  const spam = istSpam(regelOrdner(folder)) // an account may call that folder something else
  const inSpam = spam ? 0 : (v?.other ?? []).filter(o => istSpam(o.folderPath)).reduce((s, o) => s + o.n, 0) // of the hits, now
  const bisher = inSpam ? `Bisher ${inSpam === 1 ? 'landet' : 'landen'} ${mails(inSpam)} davon im Spam.` : ''
  const nur = schwach(conditions)
  const satz = (...teile) => el('p', { className: 'warnung' }, ...teile)
  const herkunft = conditions.find(c => c.field === 'origin')?.value
  const out = []
  if (nachAlter(conditions) && (nur === 'older' || nur === 'notKind' || nur === 'kind' && !spam)) { // the spam protection has had its turn before the mail is old enough
    if (nur !== 'kind' && folder && folder !== POSTEINGANG.key) out.push(satz(`Das trifft irgendwann auf fast jede Mail zu, die ${imEingang(account ? [account] : null)} liegen bleibt.`))
  } else if (nur === 'kind' && folder) {
    const [artikel, ...rest] = (mailArten.find(a => a.key === conditions.find(c => c.field === 'kind' && !c.not).value)?.name ?? 'eine Mail dieser Art').split(' ')
    const wort = rest.join(' ')
    if (spam) out.push(satz(`Auch eine echte Mail kann ${artikel} ${wort} sein. Diese Regel verschiebt alle in den Spam.`))
    else {
      out.push(satz(`„${wort}“ sagt nur, was die Mail behauptet. Diese Regel ${SPAMSCHUTZ}, also `,
        ['eine', 'a', 'an'].includes(artikel) ? `käme auch eine gefälschte ${wort} hierher.` : 'kämen auch Fälschungen hierher.', bisher && ` ${bisher}`))
      if (nurEchte) out.push(knopf('Nur bestätigte Absender', nurEchte, ''))
    }
  } else if (nur === 'notKind' && folder) {
    out.push(satz(spam ? 'Das trifft auf fast jede Mail zu. Diese Regel verschiebt sie alle in den Spam.' : `Das trifft auf fast jede Mail zu, und diese Regel ${SPAMSCHUTZ}.`, bisher && ` ${bisher}`))
  } else if (nur === 'read' && folder) {
    out.push(satz(folder === POSTEINGANG.key || gelesen(conditions) === 'read' ? `Damit bleibt jede Mail ${imEingang(account ? [account] : null)}, bis du sie gelesen hast, auch Spam.` : `Das trifft auf jede neue Mail zu, und diese Regel ${SPAMSCHUTZ}.`, bisher && ` ${bisher}`))
  } else {
    if (nur === 'unconfirmed') out.push(satz('Auch echte Post von Museen, Behörden und kleinen Firmen ist oft nicht bestätigt.'))
    if (nur === 'confirmed') out.push(satz('Bestätigt heißt nur, dass die Adresse echt ist. Das gilt auch für viel Werbung.'))
    if (spam && !nur && herkunft === 'unconfirmed' && v?.known) out.push(satz(`${bekannte(v)} Auch echte Post ist oft nicht bestätigt.`))
    if (bisher) out.push(satz(`${bisher} Eigene Regeln gelten vor dem Spam-Schutz: `, herkunft === 'confirmed' ? 'Sie kämen dann durch.' : 'Auch gefälschte Mails, auf die diese passt, kämen dann durch.'))
  }
  return out
}

/** How many of the hits come from known senders */
function bekannte({ total, known }) {
  if (total === 1) return known ? 'Sie kommt von einem Absender, den du kennst.' : 'Sie kommt von einem Absender, den du noch nicht kennst.'
  if (known === 1) return '1 davon kommt von einem Absender, den du kennst.'
  return known ? `${zahl(known)} davon kommen von Absendern, die du kennst.` : 'Keine davon kommt von einem Absender, den du kennst.'
}

/** For a rule that asks whether a mail was read: that its hits wait for it, and that the backup does not know it */
function lesestand({ conditions, folder, in: hier, account }, v) {
  const wie = gelesen(conditions)
  if (!wie) return []
  const wo = hier ? 'im Ordner' : imEingang(account ? [account] : null)
  const wartet = !v.held || folder === POSTEINGANG.key ? ''
    : v.held < v.checked ? `Ungelesen ${v.held === 1 ? 'wartet' : 'warten'} ${zahl(v.held)} davon ${wo}. `
    : v.total === 1 ? `Ungelesen wartet sie ${wo}. ` : `Ungelesen warten sie ${wo}. `
  return [el('p', { className: 'hinweis' }, wartet, UNBEKANNT[wie])]
}

/** For a rule that asks for old mails: those it never gets, those not old enough yet, and that the backup does not know the arrival */
function alter({ conditions }, v) {
  if (!nachAlter(conditions)) return []
  const vorher = (v.sooner ?? []).reduce((s, o) => s + o.n, 0)
  return [
    vorher ? el('p', {}, `${vorher < v.checked ? `${zahl(vorher)} davon bekommt sie nicht` : 'Sie bekommt aber keine davon'}: Andere Regeln sortieren sie schon vorher.`) : '',
    vorher ? andereRegeln(v.sooner) : '',
    el('p', { className: 'hinweis' }, v.young ? `${zahl(v.young)} ${v.young === 1 ? 'weitere ist' : 'weitere sind'} noch nicht alt genug. ` : '', 'Hier zählt das Datum der Mail: Das Archiv weiß nicht, wann sie ankam.'),
  ]
}

/** Which rules sort mails now, with how many */
const andereRegeln = liste => el('ul', { className: 're-andere' }, liste.slice(0, 4).map(o => el('li', {}, el('span', { className: 'zahl' }, zahl(o.n)), ordnerMarke(o.folderPath),
  el('span', { className: 'unterzeile' }, 'Regel: ', regelWort(o.rule)))), liste.length > 4 ? el('li', { className: 'hinweis' }, `und ${zahl(liste.length - 4)} weitere Regeln`) : '')

/** What a rule ({ conditions, folder, in, account }) would catch, in words with examples (regelVorschau on the server); the approval page shows it too */
export function trefferTeile(v, { conditions = [], folder, in: hier = '', account = '' }, nurEchte = null) {
  const andere = v.other.reduce((s, o) => s + o.n, 0)
  const alle = v.checked >= v.total // else only the newest were compared with the other rules
  const dazu = andere && andere === v.total
    ? (v.other.length === 1 ? '. Bisher sortiert sie eine andere Regel.' : '. Bisher sortieren sie andere Regeln.')
    : andere
    ? (alle ? `, ${zahl(andere)} davon sortiert bisher eine andere Regel.` : `. Von den neuesten ${zahl(v.checked)} sortiert ${zahl(andere)} bisher eine andere Regel.`)
    : v.sooner?.length ? '.' // said below
    : (alle ? '. Bisher sortiert sie keine andere Regel.' : `. Die neuesten ${zahl(v.checked)} sortiert bisher keine andere Regel.`)
  const vonDen = v.newest ? `Von den neuesten ${zahl(v.newest)} passenden Mails trifft sie ` : '' // more than were looked at
  const kopf = v.total ? [el('strong', {}, vonDen ? `${vonDen}${zahl(v.total)}` : hier ? `Trifft ${mails(v.total)} in diesem Ordner im Archiv` : `Trifft ${mails(v.total)} im Archiv`), dazu]
    : [el('strong', {}, vonDen ? `${vonDen}keine.` : hier ? 'Trifft keine Mail in diesem Ordner im Archiv.' : 'Trifft keine Mail im Archiv.'), ' Für neue Mails gilt die Regel trotzdem.']
  const warnen = warnungen({ conditions, folder, in: hier, account }, v, nurEchte)
  const bekannt = v.total && v.known !== undefined ? bekannte(v) : ''
  return [
    el('p', {}, kopf),
    v.other.length ? andereRegeln(v.other) : '',
    ...alter({ conditions }, v),
    bekannt && !warnen.some(w => w.textContent.startsWith(bekannt)) ? el('p', {}, bekannt) : '', // or a warning begins with it
    ...warnen,
    ...lesestand({ conditions, folder, in: hier, account }, v),
    v.earlier ? el('p', { className: 'hinweis' }, `${mails(v.earlier)} davon sortiert eine eigene Regel, die vor dieser steht.`) : '',
    v.examples.length ? el('ul', { className: 're-beispiele', attrs: { 'aria-label': v.total > v.examples.length ? 'Die neuesten' : 'Die Mails' } }, v.examples.map((m) => {
      const [name, adresse] = absender(m.from)
      return el('li', { title: `${m.from}\n${kontoName(m.account)}` }, el('span', { className: 're-von' }, name || adresse), el('span', { className: 're-betreff' }, m.subject || '(ohne Betreff)'),
        el('span', { className: 'zahl' }, m.date ? tagLang(m.date) : ''))
    })) : '',
  ].filter(Boolean)
}

// --- Saving
function zeigeFehler(text) {
  $('#re-fehler').textContent = text
  $('#re-fehler').hidden = !text
}

$('#re-form').addEventListener('submit', async (e) => {
  e.preventDefault()
  zeigeFehler('')
  try {
    const speichern = fn => beschaeftigt($('#re-speichern'), 'Speichere …', fn)
    const alle = !!ort() && $('#re-alle').checked // also the mails that lie in the folder already
    if (imOrdner()) {
      if (await aendere({ ...aenderung(), all: alle }, 'Anpassen und speichern', speichern)) schliesse(regel)
      return
    }
    const neu = await speichern(() => api(regel ? `/api/regeln/eigene/${encodeURIComponent(regel.id)}` : '/api/regeln/eigene',
      { method: regel ? 'PUT' : 'POST', body: { ...eingabe(), all: alle } }))
    schliesse(neu)
  } catch (err) {
    const [feld, nr] = (err.field ?? '').split('.')
    const ziel = { folder: $('#re-ordner'), account: $('#re-konto'), in: $('#re-in'), conditions: zeilen[nr ?? 0]?.wert }[feld]
    if (ziel) feldFehler(ziel, err.message); else zeigeFehler(err.message)
  }
})

function schliesse(ergebnis) {
  const fn = nachher
  nachher = null
  clearTimeout(warten)
  abfrage?.abort()
  if (dlg.open) dlg.close()
  fn?.(ergebnis)
}
$('#re-abbrechen').addEventListener('click', () => schliesse(null))
dlg.addEventListener('close', () => schliesse(null)) // Escape

/** Would this rule sort the mail, at the latest once it is read and old enough? As far as the page knows the mail: { from, subject }. A rule for a folder sees it only there */
export const regelTrifft = (r, m, konto) => !r.in && (!r.account || r.account === konto) && r.conditions.every(c => c.field === 'read' || c.field === 'older' ||
  c.field === 'domain' && `.${domainAus(absender(m.from)[1])}`.toLowerCase().endsWith(`.${c.value.toLowerCase()}`) ||
  (c.field === 'from' || c.field === 'subject') && (m[c.field] ?? '').toLowerCase().includes(c.value.toLowerCase()))
