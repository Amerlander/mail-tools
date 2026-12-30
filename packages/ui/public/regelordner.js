// View „Regeln“: the user's rule folder. A notice while files in it were edited by hand and do not apply yet, and the versions, with what
// each changed and a way back to it. Rules without versions (a folder put there by hand) show neither.
import { $, el, api, guard, aktion, beschaeftigt, bestaetige, fokusRetten, melde, knopf, wann, zahl } from './gemeinsam.js'
import { ordnerMarke, regelSatz, testfallFrage } from './bausteine.js'
import { geheZu, sichtbar } from './navigation.js'
import { gruppenGeaendert } from './sortieren.js'
import { beginneEntwurf, entwurfOffen } from './entwurf.js'
import { zeigeNeueRegeln } from './neueregeln.js'

const ZUERST = 8 // versions shown at first

let ordner = null
let alle = false // all versions are shown
let neuLaden = async () => {}

/** laden: draws the rules of the page anew, after other ones apply */
export const beiNeuenRegeln = (laden) => { neuLaden = laden }

export async function ladeRegelOrdner() {
  try {
    ordner = await api('/api/regeln/ordner')
  } catch { // the rules cannot be read, which the page says already
    ordner = null
  }
  zeigeNeueRegeln(ordner?.supplied, k => (ordner.supplied.state === 'here' ? geheZu('sortieren/entwurf') : beginneEntwurf(k, true)))
  zeigeHinweis()
  zeigeVerlauf()
}

const dateien = n => `${n} ${n === 1 ? 'Datei wurde' : 'Dateien wurden'} von Hand geändert`
const liste = texte => el('ul', {}, texte.map(t => el('li', {}, t)))
const REST = 12 // more would not be read

/** probleme: why the last try took nothing over */
function zeigeHinweis(probleme = null) {
  const box = $('#regel-geaendert')
  const o = ordner
  const offen = !!(o?.edits.length || o?.refused)
  box.hidden = !(offen || o?.branch || o?.error)
  $('#btn-regel-neu').className = offen ? '' : 'primaer' // one filled button: the step that is due
  if (box.hidden) return box.replaceChildren()
  if (o.error) return box.replaceChildren(el('h3', {}, 'Noch kein eigener Regelordner'), el('p', {}, o.error), el('p', { className: 'hinweis' }, 'Bis dahin gilt alles wie bisher. Beim nächsten Start versucht Mail-Tools es noch einmal.'))
  const kopf = o.edits.length ? dateien(o.edits.length) : o.refused ? 'Der neueste Commit gilt nicht' : `Im Regelordner ist „${o.branch}“ ausgecheckt`
  box.replaceChildren(
    el('h3', { id: 't-geaendert', tabIndex: -1 }, kopf),
    el('p', { className: 'lesebreite' }, o.branch ? `Sortiert wird nach „${o.mainBranch}“. Übernehmen lässt sich hier erst wieder etwas, wenn dieser Zweig ausgecheckt ist.` : 'Bis du es übernimmst, wird weiter nach der letzten Version sortiert.'),
    o.edits.length ? el('ul', { className: 'geaendert-liste' }, o.edits.slice(0, REST).map(e => el('li', {}, el('code', {}, e.file), e.what === 'geändert' ? '' : ` ${WAS[e.what] ?? e.what}`)),
      o.edits.length > REST ? el('li', {}, `und ${o.edits.length - REST} weitere`) : '') : '',
    probleme ? el('div', { className: 'ergebnis fehler', attrs: { role: 'alert' } }, el('p', {}, el('strong', {}, 'So lässt es sich nicht übernehmen, es gilt weiter die letzte Version:')), liste(probleme.slice(0, REST)))
      : o.refused ? el('div', { className: 'ergebnis teil' }, el('p', {}, 'Der neueste Commit besteht die Prüfung nicht:'), liste(o.refused.slice(0, REST))) : '',
    o.branch ? '' : el('div', { className: 'aktion-block' }, knopf('Prüfen und übernehmen', uebernehmen, 'primaer'),
      o.edits.length && !entwurfOffen() ? knopf('Erst ausprobieren', aktion(e => beginneEntwurf(e.currentTarget)), '') : ''))
}

const uebernehmen = aktion(async (e) => {
  const k = e.currentTarget ?? $('#regel-geaendert .primaer')
  const frage = token => beschaeftigt(k, 'Prüfe …', () => api('/api/regeln/ordner/uebernehmen', { method: 'POST', body: { token } }))
  let r = await frage('')
  while (r.cases) { // again if the files changed while the question was open
    if (!await bestaetige(testfallFrage(r))) return fokusRetten($('#regel-geaendert .primaer'))
    r = await frage(r.token)
  }
  if (r.problems) {
    await ladeRegelOrdner()
    zeigeHinweis(r.problems)
    return fokusRetten($('#regel-geaendert .primaer'))
  }
  await neueRegeln()
  melde(r.title ? 'Übernommen.' : 'Es gibt nichts mehr zu übernehmen.')
})

async function neueRegeln() {
  gruppenGeaendert()
  await neuLaden()
  fokusRetten($('#t-verlauf'))
}

// --- The versions
function zeigeVerlauf() {
  const box = $('#regel-verlauf')
  box.hidden = !ordner?.dir
  if (box.hidden) return
  $('#regel-ordner').textContent = ordner.dir
  $('#btn-entwurf').textContent = entwurfOffen() ? 'Zum Regel-Entwurf' : 'Regel-Entwurf beginnen'
  const v = ordner.versions
  const offen = new Set([...$('#verlauf-zeilen').querySelectorAll('details[open]')].map(d => d.closest('li').dataset.version))
  $('#verlauf-zeilen').replaceChildren(...v.slice(0, alle ? v.length : ZUERST).map((x) => {
    const inhalt = versionInhalt(x)
    inhalt.open = offen.has(x.id)
    return el('li', { className: 'version', attrs: { 'data-version': x.id } }, el('span', { className: 'version-zeit' }, wann(x.at)), inhalt,
      x.applies ? el('span', { className: 'pille ok' }, 'gilt') : knopfZurueck(x))
  }))
  const rest = v.length - ZUERST
  $('#verlauf-mehr').replaceChildren(!alle && rest > 0 ? knopf(rest === 1 ? 'Eine ältere zeigen' : `${rest} ältere zeigen`, () => {
    alle = true
    zeigeVerlauf()
    fokusRetten($('#verlauf-zeilen').children[ZUERST]?.querySelector('button'))
  }) : '')
}

const DINGE = { rule: ['Regel', 'Regeln'], list: ['Liste', 'Listen'], kind: ['Mail-Art', 'Mail-Arten'], folder: ['Ordner', 'Ordner'], group: ['Regelgruppe', 'Regelgruppen'], case: ['Testfall', 'Testfälle'], file: ['Datei', 'Dateien'] }
/** What happened to it, as the server names it */
const WAS = { neu: 'neu', geändert: 'geändert', gelöscht: 'gelöscht', verschoben: 'verschoben', ausgeschaltet: 'ausgeschaltet', eingeschaltet: 'eingeschaltet' }
const inhalte = new Map() // versions never change: id -> what it changed

/** The title of a version, and folded in what it changed in the one before */
function versionInhalt(x) {
  const box = el('div', { className: 'version-inhalt' })
  const d = el('details', { className: 'version-titel' }, el('summary', {}, x.title), box)
  d.addEventListener('toggle', async () => {
    if (!d.open || box.hasChildNodes()) return
    box.append(el('p', { className: 'hinweis', attrs: { role: 'status' } }, 'Vergleiche …'))
    try {
      if (!inhalte.has(x.id)) inhalte.set(x.id, await api(`/api/regeln/versionen/${x.id}`))
      box.replaceChildren(...teile(inhalte.get(x.id)))
    } catch (e) {
      box.replaceChildren()
      d.open = false // opening it again tries again
      melde(e.message, true)
    }
  })
  return d
}

function teile(v) {
  if (v.first) return [el('p', {}, `Der Anfang: ${zahl(v.rules)} Regeln und ${zahl(v.folders)} Ordner.`)]
  if (!v.changes.length) return [el('p', {}, 'An den Regeln ändert diese Version nichts.')]
  const testfaelle = v.changes.filter(c => c.thing === 'case')
  const faelle = [...new Set(testfaelle.map(c => c.what))].map(was => [WAS[was] ?? was, testfaelle.filter(c => c.what === was)])
  return [el('ul', { className: 'aenderungen' }, v.changes.filter(c => c.thing !== 'case').map(stueck),
    faelle.map(([was, liste]) => el('li', {}, el('strong', {}, `${zahl(liste.length)} ${DINGE.case[liste.length === 1 ? 0 : 1]} ${was}`),
      el('span', { className: 'unterzeile' }, liste.slice(0, 3).map(c => c.name).join(' · '), liste.length > 3 ? ` und ${zahl(liste.length - 3)} weitere` : ''))),
    v.more ? el('li', {}, `und ${zahl(v.more)} weitere Änderungen`) : '')]
}

function stueck(c) {
  const [eins, viele] = DINGE[c.thing]
  const rand = Math.min(...(c.lines ?? []).filter(l => l.op !== '…' && l.text.trim()).map(l => l.text.search(/\S/))) // indentation all have
  const weg = c.from && c.to ? el('p', {}, ordnerMarke(c.from), ' → ', ordnerMarke(c.to)) : ''
  if (!c.name) return el('li', {}, el('strong', {}, `${viele} ${WAS[c.what] ?? c.what}`), el('span', { className: 'unterzeile' }, c.file))
  return el('li', {}, el('strong', {}, `${eins} ${WAS[c.what] ?? c.what}: `), c.thing === 'rule' && c.sentence ? regelSatz(c.sentence) : c.name,
    weg || (c.folder ? [' → ', ordnerMarke(c.folder)] : ''),
    el('span', { className: 'unterzeile' }, [c.thing === 'rule' ? c.name : '', c.file].filter(Boolean).filter((x, i, a) => a.indexOf(x) === i).join(' · ')),
    c.lines?.length ? el('pre', { className: 'vergleich' }, c.lines.map(l => el({ '+': 'ins', '-': 'del' }[l.op] ?? 'span', {},
      el('span', { attrs: { 'aria-hidden': 'true' } }, `${l.op === '…' ? '…' : l.op} `), `${l.text.slice(rand)}\n`))) : '')
}

function knopfZurueck(x) {
  const k = knopf('Zurückholen', () => zurueckholen(x))
  k.setAttribute('aria-label', `Zurückholen: ${x.title}, ${wann(x.at)}`)
  return k
}

const zurueckholen = aktion(async (x) => {
  await api(`/api/regeln/versionen/${x.id}/zurueckholen`, { method: 'POST' })
  await neueRegeln()
  melde(`Der Stand von ${wann(x.at)} gilt wieder. Auch das lässt sich im Verlauf zurücknehmen.`)
})

$('#btn-entwurf').addEventListener('click', aktion(e => (entwurfOffen() ? geheZu('sortieren/entwurf') : beginneEntwurf(e.currentTarget))))

// Files are edited in another program: whoever comes back sees it
document.addEventListener('visibilitychange', () => {
  if (!document.hidden && ordner && sichtbar('sortieren/regeln') && !$('#regel-geaendert .ergebnis.fehler')) guard(ladeRegelOrdner)()
})
