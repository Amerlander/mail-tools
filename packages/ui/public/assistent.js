// View „Assistent“: the conversation with the AI program that works on the draft of the rules (internal/server/assistent.go). It says what it may see
// before it starts, shows what the program does in plain words, puts its questions as answers to click, and leads to the draft.
// What the page of the draft shows of the conversation, too, is in gespraech.js.
import { $, el, aktion, api, beiStand, beschaeftigt, bestaetige, dauer, fokusRetten, guard, knopf, kontoName, mails, stand, wann } from './gemeinsam.js'
import { mehrMenue } from './bausteine.js'
import { beimZeigen, sichtbar } from './navigation.js'
import { entwurfNachsehen } from './entwurf.js'
import { einrichtungMitKI, weiterVonHand } from './einrichtung.js'
import {
  abhilfe, arbeitet, beiGespraech, bereitschaft, enterSendet, folgeGespraech, fragen, gespraech, hindernisText, hindernisTitel, ladeGespraech, legeBeiseite, merkeHindernis, programm, programmWahl, pruefeBereitschaft,
  sende, setzeGespraech, text, texteHinweis, vergissBereitschaft, wasWohin,
} from './gespraech.js'

const HIER = 'assistent'

let entwurf = null // GET /api/entwurf, for the numbers at the end
let gezeichnet = '' // which conversation it shows
let neues = false // a link led here to begin something („Posteingang ansehen lassen“): then an ended conversation makes room

beimZeigen(HIER, guard(async (params) => {
  neues = params.has('was')
  await lade()
  if (!arbeitet()) await ladeEntwurf()
  zeige()
  if (arbeitet()) return folgeGespraech()
  if (!gespraech().talk && gespraech().program) {
    await pruefe()
    if (bereitschaft()?.ok) $({ posteingang: '#as-btn-posteingang', regeln: '#as-btn-regeln', ordner: '#as-btn-ordner' }[params.get('was')] ?? '#none')?.focus() // from „Übersicht“, „Neu sortieren“ or „Regeln“
  }
}))
for (const seite of ['postfaecher', 'sortieren/regeln']) beimZeigen(seite, () => { if (!arbeitet()) ladeGespraech({ abfrage: true }).catch(() => {}) }) // the links there
beiStand((teil) => { if (teil === 'konten' && sichtbar(HIER) && gespraech()) zeigeKonten() })

async function lade() {
  await ladeGespraech()
  if (neues) legeBeiseite()
}

/** The draft and its page know what the assistant has done */
async function ladeEntwurf() {
  const st = gespraech()
  entwurf = st.draft && st.talk && !st.talk.draftGone ? await api('/api/entwurf') : null
}

// --- Can it start?
async function pruefe() {
  vergissBereitschaft()
  zeige()
  await pruefeBereitschaft()
  if (sichtbar(HIER)) zeige()
}
const wahl = () => programmWahl('as-programm', zeige)

function hindernis() {
  const st = gespraech()
  if (!st.program) return el('div', { className: 'blatt' }, el('h3', {}, 'Den Assistenten gibt es hier nicht'), el('p', { className: 'lesebreite' }, 'Dieses Mail-Tools wurde ohne ihn gestartet.'))
  if (!st.possible) {
    return el('div', { className: 'blatt' }, el('h3', {}, 'Der Assistent braucht einen eigenen Regelordner'),
      el('p', { className: 'lesebreite' }, 'Diese Regeln haben keinen, darum gibt es für sie auch keinen Entwurf.'))
  }
  const bereit = bereitschaft()
  if (!bereit) return el('p', { className: 'hinweis', attrs: { role: 'status' } }, `Sehe nach, ob ${programm().name} bereit ist …`)
  if (bereit.ok) return null
  const nochmal = knopf('Noch einmal prüfen', aktion(async () => {
    await beschaeftigt(nochmal, 'Prüfe …', async () => { await lade(); await pruefeBereitschaft() }) // it may have been installed meanwhile
    zeige()
    fokusRetten(bereitschaft()?.ok ? $('#as-btn-posteingang') : $('#as-hindernis h3'))
  }), 'primaer')
  return el('div', { className: 'blatt' }, wahl(),
    el('h3', {}, hindernisTitel(bereit)),
    el('p', { className: 'lesebreite' }, hindernisText(bereit)), abhilfe(bereit.kind),
    el('div', { className: 'aktion-block' }, nochmal))
}

// --- The page
function zeige() {
  if (!sichtbar(HIER)) return
  const im = !!gespraech().talk
  const weg = im ? null : hindernis()
  $('#as-hindernis').hidden = !weg
  $('#as-hindernis').replaceChildren(weg ?? '')
  $('#as-start').hidden = im || !!weg
  $('#as-gespraech').hidden = !im
  $('#as-mehr').replaceChildren(im && !einrichtungMitKI() ? mehrMenue('Mehr zum Gespräch', () => [
    { text: 'Neues Gespräch', hinweis: 'Dieses verschwindet, der Entwurf bleibt.', tun: neuesGespraech }]) : '')
  if (im) zeigeGespraech()
  else if (!weg) zeigeStart()
}

function zeigeStart() {
  const st = gespraech()
  const { name, vendor } = programm()
  $('#as-programme').replaceChildren(wahl())
  $('#as-programm').textContent = vendor ? `${name}, mit deiner eigenen Anmeldung dort` : name
  $('#as-anbieter').textContent = wasWohin()
  $('#as-texte-hinweis').textContent = texteHinweis()
  $('#as-entwurf-da').hidden = !st.draft
  zeigeNeu()
  zeigeKonten()
}

/** „Neu einrichten“: with which rules it begins. A draft that is there is not thrown away for that */
function zeigeNeu() {
  const { draft, supplied } = gespraech()
  $('#as-neu-wahl').hidden = !supplied
  $('#as-neu-mitgeliefert').disabled = draft
  if (draft) $('#as-neu-jetzige').checked = true
  $('#as-neu-ohne').hidden = !!supplied
  $('#as-neu-gesperrt').hidden = !draft || !supplied
}

function zeigeKonten() {
  const box = $('#as-konten')
  const vorher = new Map([...box.querySelectorAll('input')].map(x => [x.value, x.checked]))
  box.replaceChildren(...(stand.konten?.accounts ?? []).filter(k => k.rules).map(k => el('label', { className: 'haken' },
    el('input', { type: 'checkbox', value: k.name, checked: vorher.get(k.name) ?? true }), k.display)))
}

async function beginne(k, body) {
  const accounts = [...$('#as-konten').querySelectorAll('input:checked')].map(x => x.value)
  try {
    setzeGespraech(await beschaeftigt(k, 'Beginne …', () => api('/api/assistent', { method: 'POST', body: { ...body, program: programm().name, accounts, texts: $('#as-texte').checked } })))
  } catch (e) {
    if (!e.antwort?.kind) throw e
    merkeHindernis({ kind: e.antwort.kind, text: e.message })
    zeige()
    return fokusRetten($('#as-hindernis h3'))
  }
  $('#as-wunsch').value = ''
  folgeGespraech()
  fokusRetten($('#as-lauf'))
}
$('#as-start').addEventListener('submit', (e) => {
  e.preventDefault()
  aktion(() => beginne($('#as-btn-posteingang'), { action: 'inbox' }))()
})
$('#as-btn-regeln').addEventListener('click', aktion(() => beginne($('#as-btn-regeln'), { action: 'rules' })))
$('#as-btn-ordner').addEventListener('click', aktion(() => beginne($('#as-btn-ordner'), { action: 'folders' })))
$('#as-btn-neu').addEventListener('click', aktion(() => beginne($('#as-btn-neu'), { action: 'setup', supplied: $('#as-neu-mitgeliefert').checked })))
$('#as-btn-wunsch').addEventListener('click', aktion(async () => {
  const wunsch = $('#as-wunsch').value.trim()
  if (!wunsch) return $('#as-wunsch').focus()
  await beginne($('#as-btn-wunsch'), { text: wunsch })
}))

const neuesGespraech = aktion(async () => {
  if (arbeitet() && !await bestaetige({ titel: 'Neues Gespräch beginnen?', zeilen: ['Der Assistent arbeitet noch. Er hört dann auf. Was er schon in den Entwurf geschrieben hat, bleibt.'], ok: 'Aufhören und neu beginnen' })) return
  setzeGespraech(await api('/api/assistent', { method: 'DELETE' }))
  $('#as-text').value = ''
  gezeichnet = ''
  await pruefe()
  fokusRetten($('#t-assistent'))
})

// --- The conversation
function nachricht(m, letzte) {
  if (m.from === 'user') return el('div', { className: 'as-du' }, el('span', { className: 'sr-only' }, 'Du: '), m.text.split('\n').map(z => el('p', {}, z)))
  if (m.from === 'note') return el('div', { className: 'ergebnis teil' }, el('p', {}, m.text))
  if (m.from === 'steps') {
    if (letzte && arbeitet()) return '' // the progress block shows the newest, and folds the others
    return el('details', { className: 'as-schritte' }, el('summary', {}, m.steps.length === 1 ? 'Ein Schritt' : `${m.steps.length} Schritte`),
      el('ol', {}, m.steps.map(s => el('li', {}, s))))
  }
  return el('div', { className: 'as-er' }, el('span', { className: 'sr-only' }, 'Assistent: '), text(m.text))
}

function zeigeGespraech() {
  const g = gespraech().talk
  const stelle = JSON.stringify([g.messages, g.state, g.open, g.problem, entwurf?.token, entwurf?.plan?.dryRunId])
  if (stelle === gezeichnet) return
  const unten = innerHeight + scrollY >= document.documentElement.scrollHeight - 160
  const erstes = !gezeichnet
  gezeichnet = stelle
  $('#as-verlauf').replaceChildren(
    el('p', { className: 'hinweis' }, `${programm().vendor ? `${programm().name} · ` : ''}${g.accounts.map(kontoName).join(', ')} · ${g.texts ? 'mit Mailtexten' : 'ohne Mailtexte'} · begonnen ${wann(g.messages[0]?.at ?? Date.now())}`),
    ...g.messages.map((m, i) => nachricht(m, i === g.messages.length - 1)).filter(Boolean))
  const letzte = g.messages.at(-1)
  $('#as-lauf').hidden = !arbeitet()
  $('#as-schritt').textContent = letzte?.from === 'steps' ? letzte.steps.at(-1) : 'Denkt nach'
  $('#as-ende').replaceChildren(...(arbeitet() ? [] : ende(g)).filter(Boolean))
  $('#as-schreiben').hidden = arbeitet()
  $('#as-text-wort').textContent = g.state === 'asks' ? 'Oder antworte selbst' : g.state === 'done' ? 'Was soll anders sein?' : 'Oder schreib, wie es weitergehen soll'
  if (unten && !erstes) $('#as-gespraech').scrollIntoView({ block: 'end' })
}

function ende(g) {
  if (g.state === 'asks') return [fragen(g.open, (k, answers) => schicke(k, 'nachricht', { answers }), 'as-frage')]
  return [g.state === 'stopped' ? halt(g.problem) : '', ergebnis()]
}

/** It has stopped before it was done: why, and going on */
function halt(p) {
  const bis = p?.until && new Date(p.until) > new Date() ? `Es geht weiter ab ${wann(p.until)}.` : p?.kind === 'limit' && programm().name !== 'Codex' ? 'Es füllt sich nach einigen Stunden wieder auf.' : ''
  const weiter = knopf('Weitermachen', aktion(() => schicke(weiter, 'weiter')), entwurf?.changes.length ? '' : 'primaer')
  weiter.id = 'as-btn-weiter'
  return el('div', { className: `ergebnis ${['cancelled', 'restart'].includes(p?.kind) ? 'teil' : 'fehler'}` },
    el('p', {}, el('strong', {}, p?.text ?? 'Der Assistent wurde unterbrochen.')), bis ? el('p', {}, bis) : '', abhilfe(p?.kind),
    ['cancelled', 'restart'].includes(p?.kind) ? '' : el('p', {}, 'Das Gespräch und der Entwurf bleiben erhalten.'), el('p', {}, weiter))
}

/** The way to the draft, with the numbers of the dry run, not those of the assistant */
function ergebnis() {
  if (gespraech().talk.draftGone) return el('p', { className: 'hinweis' }, 'Den Entwurf aus diesem Gespräch hast du übernommen oder verworfen. Schreibst du weiter, beginnt ein neuer.')
  if (!entwurf?.open) return ''
  const erste = einrichtungMitKI()
  if (!(entwurf.changes.length || entwurf.folders.length)) {
    if (!erste || gespraech().talk.state !== 'done') return ''
    const weiter = knopf('Weiter', aktion(() => weiterVonHand(weiter)), 'primaer')
    return el('div', { className: 'aktion-block' }, el('p', {}, 'Die mitgelieferten Regeln genügen. Als Nächstes siehst du, was sie sortieren.'), weiter)
  }
  const p = entwurf.plan
  const n = (p?.accounts ?? []).reduce((s, k) => s + k.new + k.other + k.stay, 0)
  return el('div', { className: 'aktion-block' },
    el('p', {}, entwurf.problems.length ? 'Der Entwurf lässt sich so noch nicht übernehmen.' : !p ? 'Der Entwurf ist noch nicht ausprobiert.' : p.stale ? 'Seit dem letzten Probelauf hat sich der Entwurf geändert.'
      : erste ? `Laut Probelauf ${n === 1 ? 'bekommt' : 'bekommen'} damit ${mails(n)} einen Ordner. Noch ist nichts verschoben.` : `Laut Probelauf ${n === 1 ? 'kommt' : 'kommen'} mit dem Entwurf ${mails(n)} woandershin als heute.`),
    el('a', { className: 'knopf primaer', href: '#sortieren/entwurf' }, erste ? 'Vorschlag ansehen' : 'Entwurf prüfen'))
}

async function schicke(k, was, body) {
  await sende(k, was, body)
  $('#as-text').value = ''
  fokusRetten($('#as-lauf'))
}
$('#as-schreiben').addEventListener('submit', (e) => {
  e.preventDefault()
  aktion(async () => {
    const t = $('#as-text').value.trim()
    if (!t) return $('#as-text').focus()
    await schicke($('#as-btn-senden'), 'nachricht', { text: t })
  })()
})
enterSendet('#as-text', '#as-btn-senden')
enterSendet('#as-wunsch', '#as-btn-wunsch')
$('#as-btn-abbrechen').addEventListener('click', aktion(async () => {
  setzeGespraech(await beschaeftigt($('#as-btn-abbrechen'), 'Breche ab …', () => api('/api/assistent/abbrechen', { method: 'POST' })))
}))

beiGespraech(async (fertig) => {
  if (!fertig) {
    if (!sichtbar(HIER)) return
    zeige()
    const seit = gespraech().talk?.runningAt
    if (seit) $('#as-laufzeit').textContent = dauer(Math.max(0, Math.round((Date.now() - new Date(seit)) / 1000)))
    return
  }
  await ladeEntwurf()
  await entwurfNachsehen()
  if (!sichtbar(HIER)) return
  zeige()
  $('#as-ansage').textContent = gespraech().talk?.state === 'asks' ? 'Der Assistent hat eine Frage.' : 'Der Assistent ist fertig.'
  fokusRetten($('#as-ende').querySelector('button, a') ?? $('#as-text'))
})
