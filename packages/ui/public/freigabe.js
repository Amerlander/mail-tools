// What agents ask for: the page to approve it (#freigabe, opened by the notification too) and the note on every other page.
// The questions and details come from the agent and out of mails; like all data they only go in as text.
import { $, el, api, aktion, guard, knopf, kontoName, mails, vorWann, uhrzeit, belegt, fokusRetten, zahl, ohneMessageId } from './gemeinsam.js'
import { ladeOrdnerBilder, ordnerMarke, regelSatz } from './bausteine.js'
import { mailListen, nachOrdner } from './mailliste.js'
import { beimZeigen, sichtbar } from './navigation.js'
import { apiMitPasskey, keinPasskeyHier, nachLocalhost } from './passkey.js'
import { symbol } from './symbole.js'
import { trefferTeile } from './regeleditor.js'
import { verfolgeSortieren } from './sortieren.js'
import { verfolgeSichern } from './sichern.js'

const HIER = 'freigabe'
const FREI = { '15m': '15 Minuten lang frei', '1h': '1 Stunde lang frei', '4h': '4 Stunden lang frei', open: 'frei, bis Mail-Tools endet' }
const DAUER = { '15m': 15, '1h': 60, '4h': 240 }

let offen = [] // GET /api/anfragen
const blaetter = new Map() // id -> { q, blatt, knoepfe, fertig }: an answered one stays until the page is left
let fragtGerade = false // the browser shows the passkey
let stoerung = false

const liste = namen => new Intl.ListFormat('de').format(namen)

/** What „Mit Passkey freigeben“ opens, for how long and in which mailboxes: those of the request, which stand above if they are more than two */
function satz(q) {
  if (!q.opens.length) return 'Die Freigabe gilt nur für diese eine Anfrage. Beim nächsten Mal fragt der Agent wieder.'
  const teile = Object.entries(FREI).map(([stufe, text]) => [q.opens.filter(o => o.level === stufe), text]).filter(([l]) => l.length)
    .map(([l, text]) => `${liste(l.map(o => `„${o.label}“`))} ${text}`)
  const konten = q.accounts.map(kontoName)
  const wo = konten.length === 1 ? `im Postfach ${konten[0]}` : konten.length === 2 ? `in den Postfächern ${liste(konten)}`
    : q.all ? `in allen ${zahl(konten.length)} Postfächern dieses Agenten` : `in den ${zahl(konten.length)} Postfächern oben`
  const einmal = '„Nur dieses Mal“ gilt allein für diese Anfrage.'
  return q.all ? `„Mit Passkey freigeben“ macht für ${q.agent} ${liste(teile)}, ${wo}. ${einmal}`
    : `„Mit Passkey freigeben“ macht für ${q.agent} ${liste(teile)}, aber nur ${wo}. Für jedes andere fragt ${q.agent} neu. ${einmal}`
}

/**
 * The value of a line: a text, or several things (mailboxes, searches), each for itself so that they are seen at a glance. Mailboxes that are
 * closed to the agent come with the way to open them.
 */
const wertVon = (q, d) => (d.values ? el('ul', { className: `fg-werte${d.locked ? ' gesperrt' : ''}` },
  d.values.map((w, i) => el('li', {}, d.or && i ? el('span', { className: 'hinweis' }, 'oder') : '', el('span', { className: 'fg-wert' }, d.locked ? symbol('gesperrt') : '', w))),
  d.locked ? el('li', {}, el('a', { href: `#einstellungen/programm?agenten&agent=${q.agentId}` }, 'Postfächer ändern')) : '',
  d.note ? el('li', { className: 'hinweis' }, d.note) : '') : d.value || el('span', { className: 'hinweis' }, d.note))

function frei(q) {
  if (!q.opens.length) return 'Freigegeben, nur dieses eine Mal.'
  const min = DAUER[q.opens[0].level]
  return min ? `Freigegeben bis ${uhrzeit(Date.now() + min * 60_000)}.` : 'Freigegeben, bis Mail-Tools endet.'
}

function beantworte(id, antwort) {
  return aktion(async () => {
    const b = blaetter.get(id)
    if (!b || b.fertig || fragtGerade) return
    fragtGerade = true
    setzeKnoepfe()
    try {
      await apiMitPasskey(`/api/anfragen/${id}`, { method: 'POST', body: { antwort } })
      const weiter = b.q.waiting ? `${b.q.agent} macht weiter.` : `${b.q.agent} wartet nicht mehr, kann es aber jetzt noch einmal versuchen.`
      schliesse(b, `${antwort === 'once' ? 'Freigegeben, nur dieses eine Mal.' : frei(b.q)} ${weiter}`, true)
    } finally {
      fragtGerade = false
      setzeKnoepfe()
    }
    await lade()
  })
}

// --- „Ablehnen“ asks what the agent should know, and whether its other requests are declined as well
const andere = b => [...blaetter.values()].filter(x => x !== b && !x.fertig && x.q.agent === b.q.agent)

function lehneAb(b) {
  return aktion(async (e) => {
    e.preventDefault()
    if (b.fertig || fragtGerade) return
    const hinweis = b.nein.text.value.trim()
    const alle = b.nein.alle.checked && andere(b).length > 0
    fragtGerade = true
    setzeKnoepfe()
    try {
      await api(`/api/anfragen/${b.q.id}`, { method: 'POST', body: { antwort: 'deny', hinweis, alle } })
      for (const x of alle ? [b, ...andere(b)] : [b]) {
        schliesse(x, !hinweis ? 'Abgelehnt.' : x.q.waiting ? `Abgelehnt. ${x.q.agent} hat deinen Hinweis bekommen.`
          : `Abgelehnt. ${x.q.agent} wartet nicht mehr und bekommt deinen Hinweis beim nächsten Versuch.`, false)
      }
    } finally {
      fragtGerade = false
      setzeKnoepfe()
    }
    fokusRetten([...blaetter.values()].find(x => !x.fertig)?.titel ?? b.titel)
    await lade()
  })
}

function neinFeld(b) {
  const text = el('textarea', { rows: 2, maxLength: 500, placeholder: 'Zum Beispiel: Die Mails vom Verein sind nicht in diesen Postfächern.', attrs: { autocomplete: 'off' } })
  const alle = el('input', { type: 'checkbox' })
  const alleText = el('span')
  const ja = el('button', { type: 'submit' }, 'Ablehnen')
  const zurueck = knopf('Zurück', () => { b.nein.form.hidden = true; b.zeile.hidden = false; b.knoepfe.at(-1).focus() })
  const form = el('form', { className: 'fg-nein', hidden: true, noValidate: true },
    el('label', {}, `Was soll ${b.q.agent} wissen? (freiwillig)`, text),
    el('label', { className: 'haken' }, alle, alleText),
    el('div', { className: 'knopf-zeile' }, ja, zurueck))
  form.addEventListener('submit', lehneAb(b))
  return { form, text, alle, alleText, ja }
}

function neuesBlatt(q) {
  const frage = knopf('Mit Passkey freigeben', beantworte(q.id, q.opens.length ? 'free' : 'once'), '')
  const einmal = q.opens.length ? knopf('Nur dieses Mal', beantworte(q.id, 'once'), '') : ''
  const nein = knopf('Ablehnen …', () => { b.zeile.hidden = true; b.nein.form.hidden = false; b.nein.text.focus() }, '')
  const knoepfe = [frage, einmal, nein].filter(Boolean)
  const zeile = el('div', { className: 'knopf-zeile' }, knoepfe)
  const titel = el('h3', { id: `fg-${q.id}`, tabIndex: -1 }, q.title)
  const zeit = el('p', { className: 'hinweis fg-wer' })
  const inhalt = el('div', {}) // what exactly would change; long lists of mails stand below the buttons
  const listen = el('div', {})
  const unten = el('div', {},
    q.reason ? el('p', { className: 'fg-grund lesebreite' }, `${q.agent} sagt dazu: „${q.reason}“`) : '',
    q.details.length ? el('dl', { className: 'fg-angaben' }, q.details.flatMap(d => [el('dt', {}, d.label), el('dd', {}, wertVon(q, d))])) : '',
    inhalt,
    el('p', { className: 'lesebreite' }, satz(q)),
    q.vault ? el('p', { className: 'hinweis lesebreite' }, `Danach fragt ${q.vault}, weil Mail-Tools dafür das Passwort des Postfachs braucht.`) : '',
    zeile,
    listen)
  const blatt = el('article', { className: `blatt${q.subject ? ' breit' : ''}`, attrs: { 'aria-labelledby': titel.id } }, zeit, titel, unten)
  const b = { q, blatt, titel, zeit, inhalt, listen, unten, frage, knoepfe, zeile, fertig: false, gesehen: !q.subject }
  b.nein = neinFeld(b)
  zeile.after(b.nein.form)
  if (q.subject) ladeInhalt(b)
  return b
}

// --- What exactly would change. Nobody approves it before it is on the page.
async function ladeInhalt(b) {
  b.inhalt.replaceChildren(el('p', { className: 'hinweis' }, 'Lade, was sich ändern würde …'))
  try {
    const [x] = await Promise.all([api(`/api/anfragen/${b.q.id}/inhalt`), ladeOrdnerBilder().catch(() => {})]) // the call before may have made a folder
    if (b.fertig) return
    if (x.verschieben) zeigeMails(b, x.verschieben, { neu: true })
    else if (x.zurueck) zeigeMails(b, [x.zurueck], { zurueck: true })
    else if (x.entwurf) b.inhalt.replaceChildren(...entwurfTeile(x.entwurf, b.q.agent))
    else b.inhalt.replaceChildren(...regelTeile(x))
    b.gesehen = true
  } catch (e) {
    if (b.fertig) return
    if (e.status === 404 || e.status === 410) schliesse(b, e.message, false)
    else {
      b.inhalt.replaceChildren(el('p', { className: 'warnung' }, `Was sich ändern würde, lässt sich gerade nicht zeigen: ${e.message} `,
        knopf('Noch einmal versuchen', () => { ladeInhalt(b); fokusRetten(b.titel) })))
    }
  }
  setzeKnoepfe()
}

/** Of a rule for a folder: how many mails lie there already, and what becomes of them */
function ortTeile({ name, mails: n, backup, for: gilt }) {
  const da = n === undefined ? `Wie viele Mails schon in „${name}“ liegen, lässt sich gerade nicht sagen.`
    : backup ? (n === 0 ? `In „${name}“ liegt im Archiv noch keine Mail.` : n === 1 ? `In „${name}“ liegt im Archiv schon eine Mail.` : `In „${name}“ liegen im Archiv schon ${zahl(n)} Mails.`)
    : n === 0 ? `In „${name}“ liegt noch keine Mail.` : n === 1 ? `In „${name}“ liegt schon eine Mail.` : `In „${name}“ liegen schon ${zahl(n)} Mails.`
  const dann = gilt === 'all' ? 'Auch was schon darin liegt, sortiert der nächste Lauf, soweit die Regel darauf passt.'
    : gilt === 'new' ? (n === 0 ? '' : 'Was schon darin liegt, bleibt dort. Die Regel gilt für Mails, die ab jetzt hineinkommen.')
    : ''
  return el('p', { className: 'lesebreite' }, el('strong', {}, da), dann && ` ${dann}`)
}

/** The target folder that is made with the rule */
const ordnerTeil = o => el('p', { className: 'fg-neu' }, el('strong', {}, 'Neuer Ordner:'), ordnerMarke(o.name, { neu: o }),
  o.group ? el('span', { className: 'hinweis' }, `Regelgruppe „${o.group}“`) : '')

function regelTeile({ vorher, nachher, treffer, trefferFehler, ort, ordner }) {
  const zeile = (r, wort) => el('li', { className: 'regel' },
    wort ? el('span', { className: 'fg-wort' }, wort) : '',
    el('div', { className: 'regel-text' }, regelSatz(r.sentence), el('span', { className: 'unterzeile' }, [r.account ? `nur ${kontoName(r.account)}` : 'alle Postfächer', r.suggest && 'schlägt nur vor'].filter(Boolean).join(' · '))),
    ordnerMarke(r.folderPath, { konto: r.account, neu: r === nachher ? ordner : null }))
  const beide = vorher && nachher
  const regeln = el('ul', { className: `regel-liste fg-regeln${beide ? ' beide' : ''}` },
    vorher ? zeile(vorher, beide ? 'Bisher' : '') : '', nachher ? zeile(nachher, beide ? 'Neu' : '') : '')
  if (!nachher) return [regeln, el('p', { className: 'hinweis lesebreite' }, 'Was sie schon verschoben hat, bleibt, wo es ist. Über „Einstellungen › Programm“ lässt sie sich zurückholen.')]
  return [regeln,
    ...(ordner ? [ordnerTeil(ordner)] : []),
    ...(ort ? [ortTeile(ort)] : []),
    el('div', { className: 're-vorschau' }, treffer ? trefferTeile(treffer, nachher) : el('p', { className: 'hinweis' }, `Keine Vorschau: ${trefferFehler}`)),
    el('p', { className: 'hinweis lesebreite' }, 'Jetzt wird nichts verschoben. Die Regel gilt ab dem nächsten Lauf.',
      ordner ? ' Ordner und Regel entstehen zusammen oder gar nicht, am Mailserver kommt der Ordner mit der ersten Mail dazu.' : '')]
}

/** The whole mail as it will lie in the drafts folder. The address always stands beside the name, which anybody can choose */
function entwurfTeile({ konto, von, an, cc, betreff, text, zitat, hinweise, ersetzt, aus }, wer) {
  const adressen = l => l.map(a => el('div', {}, a.name ? `${a.name} <${a.address}>` : a.address))
  const angabe = (wort, wert) => [el('dt', {}, wort), el('dd', {}, wert)]
  return [
    el('dl', { className: 'fg-angaben' },
      angabe('Postfach', kontoName(konto)),
      angabe('Von', adressen([von])),
      angabe('An', an.length ? adressen(an) : 'noch niemand, das trägst du im Mailprogramm ein'),
      cc.length ? angabe('Kopie an', adressen(cc)) : [],
      angabe('Betreff', el('b', {}, betreff))),
    ersetzt ? el('p', { className: 'lesebreite' }, `So sieht er danach aus. Das ersetzt den Entwurf, den ${wer} ${vorWann(ersetzt)} geschrieben hat${aus ? `, bisher in ${kontoName(aus)}` : ''}. Die bisherige Fassung kommt in den Papierkorb. Hast du ihn inzwischen selbst geändert, bleibt er, wie er ist.`) : '',
    ...hinweise.map(h => el('p', { className: 'warnung lesebreite' }, h)),
    el('div', { className: 'fg-text lesebreite' }, text),
    zitat ? el('details', { className: 'fg-zitat' }, el('summary', {}, 'Darunter: die Mail, auf die er antwortet'), el('div', { className: 'fg-text lesebreite' }, zitat)) : '',
    el('p', { className: 'hinweis lesebreite' }, 'Das kommt in den Entwurfsordner des Postfachs, verschickt wird nichts. Prüfen, ändern und abschicken kannst du es im Mailprogramm.')]
}

/** The mails to move ([{ account, mails }]): how many go where above the buttons, each of them below */
function zeigeMails(b, konten, { neu = false, zurueck = false }) {
  const alle = nachOrdner(konten.flatMap(k => k.mails))
  const neue = liste => neu && liste.some(m => m.newFolder)
  const neuIn = (ordner) => { // the folder may be there in one account and not in another
    const ziele = konten.filter(k => k.mails.some(m => m.folder === ordner))
    const ohne = neu ? ziele.filter(k => k.mails.some(m => m.folder === ordner && m.newFolder)) : []
    return !ohne.length ? '' : ohne.length === ziele.length ? 'neuer Ordner' : `neuer Ordner in ${liste(ohne.map(k => kontoName(k.account)))}`
  }
  const verloren = zurueck ? konten.flatMap(k => k.mails).filter(m => !m.messageId).length : 0 // cannot be found again
  const name = ordner => (ordner === 'INBOX' ? 'Posteingang' : ordner)
  b.inhalt.replaceChildren(
    el('p', { className: 'fg-was' }, zurueck ? 'Diese Mails kommen an ihren alten Platz zurück, aus:' : 'Genau diese Mails, nach:'),
    el('ul', { className: 'fg-ordner' }, alle.map(([ordner, x]) => el('li', {}, el('span', { className: 'zahl' }, zahl(x.length)), ordnerMarke(ordner, { text: name(ordner) }),
      el('span', { className: 'hinweis' }, neuIn(ordner))))),
    el('p', { className: 'hinweis lesebreite' }, zurueck ? 'Was inzwischen woanders liegt, bleibt dort.' : 'Der Lauf lässt sich danach rückgängig machen.',
      verloren ? ` ${ohneMessageId(verloren)}` : ''),
    // The same sentence as in the dialog of „Rückgängig machen“ (sortieren.js)
    zurueck ? el('p', { className: 'hinweis lesebreite' }, 'Die Regeln gelten weiter: Was in den Posteingang zurückkommt, kann der nächste Lauf wieder verschieben.') : '')
  const listen = mailListen()
  b.listen.className = 'fg-mails'
  b.listen.replaceChildren(
    listen.filter(konten.reduce((s, k) => s + k.mails.length, 0)) || '',
    ...konten.map(k => el('div', { className: 'fg-konto' },
      konten.length > 1 ? el('div', { className: 'konto-kopf' }, el('h4', {}, kontoName(k.account)), el('span', { className: 'zahl' }, mails(k.mails.length))) : '',
      nachOrdner(k.mails).map(([ordner, x]) => listen.gruppe({
        titel: name(ordner), ordner, konto: k.account, mails: x, hinweis: neue(x) ? 'neuer Ordner' : '',
      })))))
}

function schliesse(b, text, ok) {
  b.fertig = true
  b.unten.replaceChildren(el('p', { className: ok ? 'ok' : 'hinweis', attrs: { role: 'status' } }, text))
}

function setzeKnoepfe() {
  const geht = !keinPasskeyHier()
  let erste = true // the filled button is that of the oldest request
  for (const b of blaetter.values()) {
    if (b.fertig) continue
    for (const k of b.knoepfe) k.disabled = fragtGerade || (!geht || !b.gesehen) && k !== b.knoepfe.at(-1)
    b.frage.className = b.nein.ja.className = erste ? 'primaer' : ''
    erste = false
    b.nein.ja.disabled = fragtGerade
    const n = andere(b).length
    b.nein.alle.parentElement.hidden = !n
    b.nein.alleText.textContent = n === 1 ? `Auch die andere Anfrage von ${b.q.agent} ablehnen` : `Auch die ${zahl(n)} anderen Anfragen von ${b.q.agent} ablehnen`
  }
}

function zeigeSeite() {
  for (const q of offen) {
    if (blaetter.has(q.id)) { blaetter.get(q.id).q = q; continue }
    const b = neuesBlatt(q)
    blaetter.set(q.id, b)
    $('#fg-liste').append(b.blatt) // new ones go below, so that no button moves under the pointer
  }
  const ids = new Set(offen.map(q => q.id))
  for (const [id, b] of blaetter) {
    b.zeit.textContent = `${b.q.agent} fragt, ${vorWann(b.q.at)}${b.fertig || b.q.waiting ? '' : ' · wartet nicht mehr, die Freigabe gilt für den nächsten Versuch'}`
    if (!b.fertig && !ids.has(id)) schliesse(b, 'Erledigt oder abgelaufen: Diese Anfrage braucht keine Antwort mehr.', false)
  }
  setzeKnoepfe()
  $('#fg-leer').hidden = blaetter.size > 0
}

function zeigeHinweis() {
  const box = $('#anfragen')
  box.hidden = !offen.length || sichtbar(HIER)
  if (box.hidden) return
  const text = offen.length === 1 ? `${offen[0].agent} fragt: ${offen[0].title}` : `${offen.length} Anfragen von Agenten warten auf dich.`
  if ($('#anfragen-text').textContent !== text) $('#anfragen-text').textContent = text // read aloud, so only once
}

async function lade() {
  const { anfragen, vorgang } = await api('/api/anfragen', { abfrage: true })
  offen = anfragen
  zeigeHinweis()
  if (sichtbar(HIER)) zeigeSeite()
  return vorgang
}

/** A dry run, a moving, an undo or a backup that an agent started while the page is open is shown like an own one */
async function uebernimm(vorgang) {
  if (!vorgang || belegt()) return
  const job = await api(vorgang.art === 'sichern' ? '/api/backup/job' : '/api/sorter/job', { abfrage: true })
  if (job.status !== 'running' || belegt()) return
  await ladeOrdnerBilder().catch(() => {}) // the agent may have made a folder with a rule
  if (belegt()) return
  guard(vorgang.art === 'sichern' ? verfolgeSichern : verfolgeSortieren)(job)
}

beimZeigen(HIER, () => {
  if (nachLocalhost(HIER)) return
  $('#fg-liste').replaceChildren()
  blaetter.clear()
  $('#fg-ort').textContent = keinPasskeyHier(location.port ? `http://localhost:${location.port}` : undefined)
  $('#fg-ort').hidden = !$('#fg-ort').textContent
  zeigeHinweis()
  guard(async () => {
    await lade()
    fokusRetten([...blaetter.values()][0]?.titel ?? $('#t-freigabe'))
  })()
})

/** Asks every few seconds from now on; the first time without taking up a job, which the areas do themselves at the start */
export function starteAnfragen() {
  let erstes = true
  const runde = async () => {
    try {
      if (!document.hidden && !fragtGerade) {
        const vorgang = await lade()
        if (!erstes) await uebernimm(vorgang)
        erstes = false
        stoerung = false
      }
    } catch (e) {
      if (e.status === 404) return // no access for agents in this Mail-Tools
      stoerung = true // the next action says so; the note must not promise anything meanwhile
      $('#anfragen').hidden = true
    }
    setTimeout(runde, stoerung ? 5000 : sichtbar(HIER) ? 1500 : 3000)
  }
  document.addEventListener('visibilitychange', () => { if (!document.hidden) lade().catch(() => {}) })
  runde()
}
// To or from the page: the note goes or comes, once the navigation has changed the view
window.addEventListener('hashchange', () => setTimeout(zeigeHinweis))
