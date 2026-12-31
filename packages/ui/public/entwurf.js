// View „Regel-Entwurf“: a copy of the rule folder (internal/server/entwurf.go), as folders with their mails and rules. The numbers are those of a dry run
// with it over the whole inbox of all accounts (entwurfsicht.go), never the assistant's; of what the assistant wrote only the reasons appear, as text.
// Here it is changed by hand, talked about with the assistant (gespraech.js), taken over or thrown away, and afterwards the mails are moved.
// In the sidebar only while there is a draft. Its files can be edited in another program, too, so the page looks again whenever somebody comes back to it.
import {
  $, el, api, guard, aktion, beschaeftigt, belegt, beiStand, bestaetige, feldFehler, fokusRetten, knopf, kontoName, mails, melde, nichtSortiert, nurImBackup, ohneMessageId, ordnerWeg, setzeStand, stand,
  dauer, tresorHinweis, wann, zahl,
} from './gemeinsam.js'
import { ladeOrdnerBilder, laufBalken, mehrMenue, merkeEntwurfOrdner, ordnerMarke, ordnerSymbol, regelMit, regelSatz, regelSeite, testfallFrage, zielOrdner } from './bausteine.js'
import { beimZeigen, geheZu, sichtbar } from './navigation.js'
import { mailListen, nachOrdner } from './mailliste.js'
import { ladeKonten } from './konten.js'
import { oeffneOrdnerwahl } from './ordnerwahl.js'
import { gruppenGeaendert, zeigeLaeufe } from './sortieren.js'
import { ERST_BACKUP, einrichtungMitKI, einrichtungNachsehen, einrichtungStand, ohneVerschieben, weiterVonHand } from './einrichtung.js'
import { arbeitet, beiGespraech, enterSendet, folgeGespraech, fragen, gespraech, ladeGespraech, sende, setzeGespraech, text } from './gespraech.js'
import { beiSeite, seiteKnopf, zeigeSeite } from './entwurfseite.js'
import { hinweisVeraltet, neueRegelnBlatt } from './neueregeln.js'

const HIER = 'sortieren/entwurf'
const BEISPIELE = 3 // mails of a folder in an account, before „Weitere“
const GEAENDERT = 6 // so many differences are shown, the others fold

let st = null // GET /api/entwurf
let fehler = '' // why there is none, though there should be
let listen = null // { dryRunId, konten } of GET /api/entwurf/mails
let gezeichnet = '' // which lists the page shows
let weg = {} // account -> Set of the mails unticked before moving
let laufend = null // { job, felder } while this page follows one
let danach = null // what a job left to say: { art: 'verschoben' | 'zurueck' | 'uebernommen' | 'gelassen', … }
let notiz = '' // why the last dry run ended without numbers
const auf = new Set() // what is folded out, so that it stays so when the page draws itself anew

/** There is a draft, for the page of the rules */
export const entwurfOffen = () => !!st?.open || !!fehler

async function lade(options) {
  try {
    setze(await api('/api/entwurf', options))
    fehler = ''
  } catch (e) {
    if (!e.status || e.status === 401) throw e // not about the draft
    fehler = e.message
    st = null
  }
  zeigeLeiste()
}
function setze(neu) {
  st = neu
  merkeEntwurfOrdner(st.plan?.targets ?? [])
}
const zeigeLeiste = () => { $('#leiste-entwurf').hidden = !(entwurfOffen() || st?.plan?.taken || danach) }

/** At the start: is there a draft, and does something run for it? */
export async function starteEntwurf() {
  await lade()
  const job = await api('/api/sorter/job')
  if (!job.draft) return
  if (job.status === 'running') return folge(job)
  if (job.kind === 'apply' && !entwurfOffen()) danach = { art: 'verschoben', job }
  zeigeLeiste()
  if (sichtbar(HIER)) await zeige()
}

/** The assistant has worked on the draft (assistent.js). Its dry run may have left out accounts, or it wrote something after it */
export async function entwurfNachsehen() {
  await lade()
  if (!sichtbar(HIER)) return
  await zeige()
  if (gespraech()?.talk?.state === 'done' && anders() && !st.problems.length && (!st.plan || st.plan.stale)) await probe()
}

/** Begins a draft and shows it. k: the button that asked for it; newer: with the newer supplied rules in it, which is tried at once */
export async function beginneEntwurf(k, newer = false) {
  setze(await beschaeftigt(k, newer ? 'Vergleiche …' : 'Beginne …', () => api('/api/entwurf', { method: 'POST', body: { newer } })))
  hinweisVeraltet()
  danach = null
  notiz = ''
  zeigeLeiste()
  if (sichtbar(HIER)) { await zeige(); fokusRetten($('#t-entwurf')) } else geheZu(HIER)
  if (newer && anders() && !st.problems.length && !belegt()) await probe()
}

beimZeigen(HIER, guard(async () => {
  await Promise.all([lade(), ladeGespraech()])
  await zeige()
  if (arbeitet()) folgeGespraech()
}))
const nochmal = guard(async () => {
  if (document.hidden || !sichtbar(HIER) || laufend || arbeitet() || !entwurfOffen() || document.querySelector('dialog[open]')) return
  const vorher = JSON.stringify(st)
  await lade({ abfrage: true })
  if (JSON.stringify(st) !== vorher) await zeige()
})
document.addEventListener('visibilitychange', nochmal)
window.addEventListener('focus', nochmal) // the editor may lie beside the browser
beiStand(() => { if (sichtbar(HIER) && (st || fehler)) zeigeKnoepfe() })
beiSeite(async () => {
  await lade({ abfrage: true })
  await zeige()
})

// --- The page
async function zeige() {
  if (!sichtbar(HIER)) return
  const offen = !!st?.open
  const plan = offen ? st.plan : null
  $('#ent-mehr').replaceChildren(entwurfOffen() ? mehrMenue('Mehr zum Entwurf', () => [
    { text: 'Entwurf verwerfen', hinweis: 'Deine Regeln bleiben, wie sie sind.', gefahr: true, aus: belegt() || arbeitet(), tun: verwerfen }]) : '')
  $('#ent-oben').replaceChildren(...oben().filter(Boolean))
  $('#ent-probe').hidden = !offen || !anders()
  if (offen) zeigeZahlen()
  $('#ent-fragen').replaceChildren(offen && st.questions.length ? fragenBlatt() : '')
  $('#ent-regeln').replaceChildren(plan?.rules ? regelnBlatt(plan) : '')
  $('#ent-ordner').replaceChildren(plan ? ordnerBlatt(plan) : '')
  $('#ent-gruppen').replaceChildren(plan && (plan.groups.length || st.newSenders) ? gruppenBlatt(plan) : '')
  zeigeSeite(st, !!plan && !plan.stale && !st.problems.length, offen && anders())
  zeigeReden()
  $('#ent-einzelheiten').replaceChildren(offen && anders() ? einzelheiten() : '')
  await zeigeMails()
  zeigeKnoepfe()
}

const anders = () => !!(st?.changes.length || st?.folders.length)
/** It changes nothing and can be finished all the same: the supplied rules of today count as seen then */
const nurGesehen = () => !!st?.open && !anders() && !!st.supplied && !einrichtungMitKI()
const gestoert = (...inhalt) => el('div', { className: 'ergebnis fehler', attrs: { role: 'alert' } }, inhalt)
const liste = zeilen => el('ul', { className: 'geaendert-liste' }, zeilen.map(z => el('li', {}, ...[].concat(z))))
/** Something that folds out and stays so when the page draws itself anew */
function klapp(id, props, kopf, inhalt) {
  const d = el('details', { id, open: auf.has(id), ...props }, el('summary', {}, kopf))
  const fuelle = () => { if (d.open && d.children.length === 1) d.append(...[].concat(inhalt()).filter(Boolean)) }
  d.addEventListener('toggle', () => { if (d.open) auf.add(id); else auf.delete(id); fuelle() })
  fuelle()
  return d
}
/** An entry by what it is and its name, a rule in words with its ID in the tooltip. One that is new and has a mistake cannot be said */
const inWorten = a => regelMit(a.name, a.text || 'lässt sich noch nicht lesen')
const eintrag = a => (a.rule ? [`${a.what}: `, inWorten(a)] : a.what === a.name ? a.what : `${a.what} „${a.name}“`)
const benannt = a => (a.rule ? [`${a.what} ${a.how}: `, inWorten(a)] : `${eintrag(a)} ${a.how}`)

function oben() {
  if (fehler) return [gestoert(el('p', {}, el('strong', {}, 'Der Entwurf lässt sich nicht lesen')), el('p', {}, fehler))]
  if (!st) return []
  if (st.open) return [anders() ? '' : nurGesehen() ? gesehenBlatt() : leererEntwurf(), stoerung(), st.supplied?.offers.length ? neueRegelnBlatt(st.supplied.offers, (id, on, k) => aendere({ do: 'supplied', id, on }, k), klapp) : '']
  if (danach?.art === 'verschoben') return [verschobenBlatt(danach.job)]
  if (danach?.art === 'zurueck') return [zurueckBlatt(danach.job)]
  if (danach?.art === 'gelassen') return [gelassenBlatt()]
  if (st.plan?.taken) return [uebernommenBlatt(st.plan)]
  if (danach?.art === 'uebernommen') return [uebernommenBlatt({ version: danach.version })]
  return [el('div', { className: 'blatt' },
    el('h3', {}, 'Es gibt gerade keinen Entwurf'),
    el('p', { className: 'lesebreite' }, 'Er beginnt als Kopie der Regeln, die jetzt gelten. Ändere darin, was du willst, und sieh dir im Probelauf an, was es mit deinen Mails macht. Danach übernimmst oder verwirfst du ihn.'),
    st.possible ? el('div', { className: 'aktion-block' }, knopf('Entwurf beginnen', aktion(e => beginneEntwurf(e.currentTarget)), 'primaer'),
      gespraech()?.possible ? el('a', { className: 'knopf', href: '#assistent' }, 'Vom Assistenten schreiben lassen') : '')
      : el('p', { className: 'hinweis' }, 'Das geht mit einem eigenen Regelordner. Diese Regeln haben keinen.'))]
}

const seinOrdner = () => el('p', { className: 'hinweis' }, `Begonnen ${wann(st.createdAt)}. Sein Ordner: `, el('code', { className: 'umbruch' }, st.dir), '. Die Anleitung darin erklärt, wie die Dateien aufgebaut sind.')

const leererEntwurf = () => (einrichtungMitKI() ? nichtsVorgeschlagen() : el('div', { className: 'blatt' },
  el('h3', {}, 'Noch ist der Entwurf wie deine Regeln'),
  el('p', { className: 'lesebreite' }, 'Ändere die Dateien in seinem Ordner, von Hand oder mit einem KI-Agenten. Kommst du dann hierher zurück, steht hier, was anders ist.'),
  st.meanwhile.length ? [el('p', { className: 'lesebreite' }, 'Seit er begann, haben sich deine Regeln geändert. Das gilt im Entwurf mit:'), liste(st.meanwhile.map(benannt))] : '',
  seinOrdner(),
  gespraech()?.possible && !redetMit() ? el('div', { className: 'aktion-block' }, el('a', { className: 'knopf', href: '#assistent' }, 'Vom Assistenten schreiben lassen')) : ''))

/** With the newer supplied rules, but the user keeps their own everywhere */
const gesehenBlatt = () => el('div', { className: 'blatt' },
  el('h3', {}, 'An deinen Regeln ändert sich nichts'),
  el('p', { className: 'lesebreite' }, 'Du behältst überall deine. Mit „Abschließen“ verschwindet auch der Hinweis auf die neuen Regeln, bis es wieder etwas Besseres gibt.'))

/** In the setup: the rules that came with Mail-Tools are enough, or the AI has not written anything yet */
function nichtsVorgeschlagen() {
  if (arbeitet()) return ''
  const weiter = knopf('Weiter ohne Vorschlag', aktion(() => weiterVonHand(weiter)), 'primaer')
  return el('div', { className: 'blatt' }, el('h3', {}, 'Der Vorschlag ändert nichts an den mitgelieferten Regeln'),
    el('p', { className: 'lesebreite' }, 'Als Nächstes siehst du, was sie in deinen Postfächern sortieren, und wählst aus.'), el('div', { className: 'aktion-block' }, weiter))
}

/** What keeps the draft from being taken over */
function stoerung() {
  if (!st.problems.length && !st.conflicts.length) return ''
  return el('div', { className: 'blatt' },
    st.problems.length ? gestoert(el('p', {}, el('strong', {}, 'So lässt sich der Entwurf weder ausprobieren noch übernehmen:')), liste(st.problems)) : '',
    st.conflicts.length ? konflikte() : '')
}

/** Both sides read the same: a pattern can be written differently and still be said in the same words */
const gleichInWorten = k => !!k.draftRule && JSON.stringify(k.draftRule) === JSON.stringify(k.nowRule)

/** Changed in the draft and in the rules, both the same entry: the owner says which one counts */
function konflikte() {
  const offen = st.conflicts.filter(k => !k.take).length
  return el('div', { className: `ergebnis${offen ? ' teil' : ''}` },
    el('p', {}, el('strong', {}, st.conflicts.length === 1 ? 'Eine Stelle wurde hier und in deinen Regeln geändert' : `${st.conflicts.length} Stellen wurden hier und in deinen Regeln geändert`)),
    el('p', {}, 'Was soll nach dem Übernehmen gelten? Bis du es sagst, rechnet der Probelauf mit dem Entwurf.'),
    st.conflicts.map((k) => {
      const wahl = (take, wort, wert, regel, andere) => {
        const id = `ent-k-${k.id}-${take}`
        const punkt = el('input', { type: 'radio', name: `ent-k-${k.id}`, id, checked: k.take === take })
        punkt.addEventListener('change', aktion(async () => {
          setze(await api('/api/entwurf', { method: 'PUT', body: { decide: { [k.id]: take } } }))
          await zeige()
          document.getElementById(id)?.focus()
        }))
        return el('label', { className: 'haken' }, punkt, el('span', {}, wort, regel ? el('span', { className: 'ent-regel' }, regelSeite(regel, andere)) : el('span', { className: 'unterzeile ent-wert' }, wert || 'gelöscht')))
      }
      return el('fieldset', { className: 'ent-konflikt' }, el('legend', {}, eintrag(k)),
        wahl('draft', 'Wie im Entwurf', k.draft, k.draftRule, k.nowRule), wahl('now', 'Wie jetzt in den Regeln', k.now, k.nowRule, k.draftRule),
        gleichInWorten(k) ? el('p', { className: 'hinweis' }, `In Worten sind beide gleich. Anders ist nur, wie die Bedingung in der Datei ${k.file} geschrieben ist.`) : '')
    }))
}

/** What is behind the folders: every change by its name, and the files */
const einzelheiten = () => klapp('ent-alles', { className: 'bereich' }, ['Einzelheiten ', el('span', { className: 'hinweis' }, 'jede Änderung und die Dateien')], () => {
  const faelle = st.changes.filter(a => a.case) // newer supplied rules bring them by the hundred
  const viele = faelle.length > REGELN
  const alle = [...(viele ? st.changes.filter(a => !a.case) : st.changes).map(benannt), ...st.folders.map(o => `${kontoName(o.account)}: „${o.target}“ kommt in ${o.new ? 'den neuen Ordner ' : ''}„${o.folder}“${o.now === o.target ? '' : ` statt „${o.now}“`}`)]
  return [el('p', { className: 'lesebreite' }, 'Das ändert der Entwurf:'), liste(alle),
    viele ? klapp('ent-faelle', { className: 'zahlen' }, `Dazu ${zahl(faelle.length)} Testfälle`, () => liste(faelle.map(benannt))) : '',
    st.edited ? el('p', { className: 'hinweis lesebreite' }, 'Er begann mit den Dateien, die du im Regelordner von Hand geändert hast. Dort stehen sie weiter, bis du ihn übernimmst. Verwirfst du ihn, bleiben sie dort.') : '',
    st.meanwhile.length ? el('p', { className: 'lesebreite' }, 'Seit er begann, haben sich auch deine Regeln geändert. Das gilt im Entwurf mit und geht nicht verloren:') : '',
    st.meanwhile.length ? liste(st.meanwhile.map(benannt)) : '',
    ...(st.cases.length ? [el('p', {}, el('strong', {}, st.cases.length === 1 ? 'Ein Testfall kommt woanders hin' : `${st.cases.length} Testfälle kommen woanders hin`)),
      ...testfallFrage(st).zeilen.map(z => (z instanceof Node ? z : el('p', { className: 'hinweis lesebreite' }, z)))] : []),
    seinOrdner()]
})

// --- The numbers
const SPALTEN = [['total', 'Posteingang'], ['new', 'Neu einsortiert'], ['other', 'Woandershin'], ['stay', 'Bleibt jetzt liegen'], ['same', 'Wie heute']]
const summe = (konten, feld) => konten.reduce((s, k) => s + (k[feld] ?? 0), 0)
const einsortiert = konten => summe(konten, 'new') + summe(konten, 'other') + summe(konten, 'same')

function zeigeZahlen() {
  const p = st.plan
  const heute = p ? summe(p.accounts, 'other') + summe(p.accounts, 'stay') + summe(p.accounts, 'same') : 0
  const n = p ? einsortiert(p.accounts) : 0
  $('#t-ent-probe').textContent = p ? `${zahl(n)} von ${mails(summe(p.accounts, 'total'))} ${n === 1 ? 'bekäme' : 'bekämen'} einen Ordner` : 'Was macht der Entwurf mit deinen Mails?'
  const erste = p?.accounts.every(k => k.first) // nothing has sorted them yet, so there is nothing to compare with
  $('#ent-probe-text').textContent = erste ? `${n === 1 ? 'Alles andere bleibt' : 'Alle anderen bleiben'} im Posteingang. Du kannst alles ändern, noch ist nichts verschoben.`
    : p ? `Mit deinen Regeln von heute ${heute === n ? 'sind es genauso viele' : `${heute === 1 ? 'ist' : 'sind'} es ${zahl(heute)}`}. Noch ist nichts verschoben.`
    : 'Ein Probelauf vergleicht für jeden Posteingang, ganz ohne Datumsgrenze, was er anders macht als deine Regeln von heute. Verschoben wird nichts.'
  $('#ent-zahlen').replaceChildren(p ? klapp('ent-konten', { className: 'zahlen' }, 'Zahlen und Ordner je Postfach', () => tabelle(p)) : '')
  $('#ent-seit').replaceChildren(p?.since && !p.stale ? seit(p.since) : '')
  if (laufend) return
  $('#ent-stand').replaceChildren(...[
    notiz ? gestoert(el('p', {}, notiz)) : '',
    p?.stale ? el('div', { className: 'ergebnis teil' }, el('p', {}, `Seit dem Probelauf ${wann(p.at)} hat sich etwas geändert. Die Zahlen passen nicht mehr, starte ihn noch einmal.`)) : '',
    p?.partly && !p.stale ? el('div', { className: 'ergebnis teil' }, el('p', {}, 'Hier fehlen Postfächer, die der Assistent nicht sehen durfte. Übernommene Regeln gelten für alle. Starte den Probelauf, um auch diese Postfächer zu vergleichen.')) : '',
  ].filter(Boolean))
}

function tabelle(p) {
  const zeilen = stand.konten?.accounts.filter(k => k.rules) ?? []
  return el('div', { className: 'tabelle' }, el('table', { className: 'stapel ent-tabelle' },
    el('thead', {}, el('tr', {}, el('th', { scope: 'col' }, 'Postfach'), SPALTEN.map(([, wort]) => el('th', { scope: 'col', className: 'zahl' }, wort)), el('th', { scope: 'col' }, el('span', { className: 'sr-only' }, 'Ordner')))),
    el('tbody', {}, zeilen.map((k) => {
      const z = p.accounts.find(a => a.account === k.name)
      const ordner = aendern('Ordner wählen …', () => waehleOrdner({ konto: k.name, titel: `Ordner für ${k.display} im Entwurf` }))
      ordner.id = `ent-ordner-${k.name}`
      ordner.setAttribute('aria-label', `Ordner für ${k.display} wählen`)
      return el('tr', {}, el('th', { scope: 'row' }, el('span', { className: 'konto-name' }, k.display)),
        SPALTEN.map(([feld, wort]) => el('td', { className: `zahl${z && feld !== 'total' && feld !== 'same' && z[feld] ? ' ent-anders' : ''}`, attrs: { 'data-label': wort } }, z ? zahl(z[feld]) : '–')),
        el('td', { className: 'aktionen' }, ordner))
    }))))
}

/** What the last message or the last change by hand made different */
function seit(s) {
  if (!s.changes.length && s.cause === 'hand') return ''
  const saetze = s.changes.map((c) => {
    const name = `„${c.name}“`
    return {
      new: () => `${name} ist neu: ${mails(c.n)}`, gone: () => `${name} ist weg${c.was ? `, vorher ${mails(c.was)}` : ''}`, renamed: () => `„${c.from}“ heißt jetzt „${c.to}“`,
      count: () => `${name}: ${mails(c.n)} statt ${zahl(c.was)}`, folder: () => `${name} kommt in „${kontoName(c.account)}“ nach „${c.to}“ statt „${c.from}“`,
      group: () => `Regelgruppe ${name} ist jetzt ${c.to === 'on' ? 'an' : 'aus'}`, inbox: () => `Im Posteingang ${c.n === 1 ? 'bleibt' : 'bleiben'} ${mails(c.n)} statt ${zahl(c.was)}`,
    }[c.what]()
  })
  return el('div', { className: 'ergebnis ent-geaendert' },
    el('p', {}, el('strong', {}, s.cause === 'hand' ? 'Deine Änderung' : 'Nach deiner Nachricht'), s.cause === 'message' && s.text ? ` „${s.text}“` : ''),
    saetze.length ? liste(saetze.slice(0, GEAENDERT)) : el('p', {}, 'An den Zahlen hat sich nichts geändert.'),
    saetze.length > GEAENDERT ? klapp('ent-seit-mehr', {}, `${zahl(saetze.length - GEAENDERT)} weitere`, () => liste(saetze.slice(GEAENDERT))) : '')
}

// --- What becomes of the rules of today: which go, change or are put right, and what is known of each
const REGELN = 8 // before the others fold

/** „31 Tagen“, „13 Monaten“: how far back the log of sorted mails goes */
function zeitraum(seit) {
  const tage = Math.max(1, Math.round((Date.now() - new Date(seit)) / 864e5))
  return tage < 60 ? (tage === 1 ? '1 Tag' : `${zahl(tage)} Tagen`) : `${zahl(Math.round(tage / 30.4))} Monaten`
}

let behalten = { lauf: '', regeln: new Set() } // rules kept since this dry run, which still lists them
const regelOrt = z => `${z.at}|${z.id}`

function regelnBlatt(p) {
  if (behalten.lauf !== p.dryRunId) behalten = { lauf: p.dryRunId, regeln: new Set() }
  const r = { ...p.rules, rules: p.rules.rules.filter(z => !behalten.regeln.has(regelOrt(z))) }
  const weg = r.rules.filter(z => ['gelöscht', 'ausgeschaltet'].includes(z.what)).length
  const anders = r.rules.filter(z => z.what === 'geändert').length
  const teile = [weg ? `${zahl(weg)} ${weg === 1 ? 'fällt' : 'fallen'} weg` : '', anders ? `${zahl(anders)} ${anders === 1 ? 'ändert' : 'ändern'} sich` : ''].filter(Boolean)
  const heute = summe(p.accounts, 'other') + summe(p.accounts, 'stay') + summe(p.accounts, 'same')
  const zeilen = r.rules.map(z => alteRegel(z, r))
  return el('div', { className: `blatt${p.stale ? ' ent-alt' : ''}` },
    el('h3', { id: 't-ent-regeln', tabIndex: -1 }, `Deine Regeln von heute${teile.length ? `: ${teile.join(', ')}` : ''}`),
    el('div', { className: 'tabelle' }, el('table', { className: 'ent-vergleich' },
      el('thead', {}, el('tr', {}, el('td'), el('th', { scope: 'col', className: 'zahl' }, 'Heute'), el('th', { scope: 'col', className: 'zahl' }, 'Mit dem Entwurf'))),
      el('tbody', {}, [
        ['Regeln', r.was, r.now],
        ['Mails im Posteingang, die einen Ordner bekommen', heute, einsortiert(p.accounts)],
        r.hand ? [`Von ${mails(r.hand.n)}, die du von Hand verschoben hast, kommen gleich richtig an`, r.hand.was, r.hand.now] : null,
      ].filter(Boolean).map(([wort, a, b]) => el('tr', {}, el('th', { scope: 'row' }, wort), el('td', { className: 'zahl' }, zahl(a)), el('td', { className: `zahl${a === b ? '' : ' ent-anders'}` }, zahl(b))))))),
    el('ul', { className: 'ent-teile ent-alte' }, zeilen.slice(0, REGELN)),
    zeilen.length > REGELN ? klapp('ent-regeln-mehr', { className: 'zahlen' }, `${zahl(zeilen.length - REGELN)} weitere Regeln`, () => el('ul', { className: 'ent-teile ent-alte' }, zeilen.slice(REGELN))) : '',
    r.since ? el('p', { className: 'hinweis lesebreite' }, `Gezählt seit ${wann(r.since)}, so weit reicht das Protokoll. Was du im Mailprogramm verschiebst, steht nicht darin.`) : '')
}

/** A rule of today: what happens to it, then what is known of it. No hits alone say little, so the line tells how long and since when */
function alteRegel(z, r) {
  const wort = { gelöscht: 'Fällt weg', ausgeschaltet: 'Wird ausgeschaltet', geändert: 'Ändert sich' }[z.what] ?? 'Bleibt, bekommt aber weniger Mails'
  const nach = z.movedTo?.map(m => (z.movedTo.length > 1 ? `${zahl(m.n)} nach „${m.name}“` : `nach „${m.name}“`)).join(', ')
  const saetze = [
    !z.logged ? '' : z.sorted ? `${mails(z.sorted)} sortiert, zuletzt ${wann(z.last)}.` : r.since ? `Keine Mail sortiert in ${zeitraum(r.since)}.` : 'Ob sie etwas sortiert hat, steht nirgends: Das Protokoll ist leer.',
    z.new && !z.sorted ? 'Sie ist jünger als zwei Monate, das sagt also wenig.' : '',
    z.spam && !z.sorted && !z.same ? 'Sie ist gegen Spam oder Betrug: Dass sie still ist, spricht nicht gegen sie.' : '',
    z.corrected ? `${mails(z.corrected)} davon hast du danach verschoben, ${nach}.` : '',
    z.hand && z.hand.now !== z.hand.was ? `${z.hand.n === z.corrected ? 'Davon' : `Von den ${zahl(z.hand.n)}, die im Backup sind,`} ${z.hand.now === 1 ? 'kommt' : 'kommen'} mit dem Entwurf ${z.hand.now ? zahl(z.hand.now) : 'keine'} gleich dort an, heute ${z.hand.was ? zahl(z.hand.was) : 'keine'}.` : '',
    z.same ? 'Eine Regel vor ihr sagt dasselbe:' : z.taken ? `${z.fits === 1 ? 'Eine Mail im Backup passt' : `${z.more ? 'Mindestens ' : ''}${mails(z.fits)} im Backup passen`} zu ihr, aber jede nimmt eine Regel vor ihr:`
      : z.fits === 0 && !z.more && !z.sorted ? 'Auch im Backup passt keine Mail zu ihr.' : '',
  ].filter(Boolean)
  const k = z.what ? aendern(z.what === 'gelöscht' ? 'Behalten' : 'Wie heute lassen', k => behalte(z, k)) : ''
  if (k) k.setAttribute('aria-label', z.what === 'gelöscht' ? `Behalten: Regel ${z.text}` : `Wie heute lassen: Regel ${z.text}`)
  return el('li', {}, el('div', {}, el('strong', { className: 'ent-was' }, wort), regelSatz(z.sentence), ' ', ordnerMarke(z.folder),
    z.account ? el('span', { className: 'hinweis' }, ` nur für ${kontoName(z.account)}`) : '',
    el('p', {}, saetze.join(' '), z.same ? [' ', regelSatz(z.same.sentence), ' ', ordnerMarke(z.same.folder)] : z.taken ? [' ', ...z.taken.flatMap((t, i) => [i ? '; ' : '', regelMit(t.id, t.text)]), '.'] : ''),
    z.sentenceNow || z.folderNow ? el('p', {}, 'Künftig: ', regelSatz(z.sentenceNow ?? z.sentence), ' ', ordnerMarke(z.folderNow ?? z.folder)) : '',
    z.note ? el('span', { className: 'ent-grund' }, z.note) : ''), k)
}

/** Puts a rule of today back into the draft. The sheet leaves it out at once, not only after the next dry run */
const behalte = (z, k) => nachAendern(async () => {
  const neu = await beschaeftigt(k, 'Moment …', () => api('/api/entwurf/aendern', { method: 'POST', body: { do: 'keep', at: z.at, id: z.id } }))
  behalten.regeln.add(regelOrt(z))
  return neu
})

// --- The folders
const mitName = namen => namen.map(kontoName).map(n => `„${n}“`).join(namen.length === 2 ? ' und ' : ', ')

/** Where its mails go: „Dein Ordner in „Arbeit“, neu in „Privat““ */
function wohin(z) {
  if (z.new && !z.more && !z.rules.some(r => r.what !== 'gelöscht')) return 'Keine Regel sortiert dorthin'
  const dran = z.accounts.some(a => a.new + a.other + a.same) ? z.accounts.filter(a => a.new + a.other + a.same) : z.accounts
  const nach = new Map()
  for (const a of dran) {
    const wort = { new: a.folder === z.name ? 'neu' : `neu als „${a.folder}“`, gone: `„${a.folder}“ fehlt`, several: 'mehrfach vorhanden' }[a.state] ?? (a.folder === z.name ? 'dein Ordner' : `dein Ordner „${a.folder}“`)
    nach.set(wort, [...nach.get(wort) ?? [], a.account])
  }
  const satz = [...nach].map(([wort, konten]) => `${wort} in ${mitName(konten)}`).join(', ')
  return satz.charAt(0).toUpperCase() + satz.slice(1)
}

const alle = z => summe(z.accounts, 'new') + summe(z.accounts, 'other') + summe(z.accounts, 'same')
const betroffen = z => summe(z.accounts, 'new') + summe(z.accounts, 'other')
const wieHeute = z => !z.new && !z.was && !z.rules.length && !betroffen(z)

function ordnerBlatt(p) {
  const zeilen = [...p.targets].sort((a, b) => alle(b) - alle(a))
  const [neu, ruhig] = [zeilen.filter(z => !wieHeute(z)), zeilen.filter(wieHeute)]
  const bleibt = summe(p.accounts, 'stay')
  return el('div', { className: `blatt${p.stale ? ' ent-alt' : ''}` },
    el('h3', { id: 't-ent-ordner', tabIndex: -1 }, 'Ordner'),
    neu.length || bleibt ? el('ul', { className: 'ent-ordner', attrs: { 'aria-labelledby': 't-ent-ordner' } }, neu.map(z => ordnerZeile(z, p)), bleibt ? bleibtZeile(bleibt, p) : '')
      : el('p', {}, 'Für keine Mail in den Posteingängen macht der Entwurf einen Unterschied.'),
    ruhig.length ? klapp('ent-ruhig', { className: 'zahlen' }, ruhig.length === 1 ? 'Ein Ordner bleibt wie heute' : `${zahl(ruhig.length)} Ordner bleiben wie heute`, () =>
      el('ul', { className: 'ent-ordner' }, ruhig.map(z => ordnerZeile(z, p)))) : '')
}

/** Why there is this rule. The notes of the rules that came with Mail-Tools are for those who maintain them */
const grundVon = r => (r.what === 'neu' || r.what === 'geändert' ? r.note : '')

function ordnerZeile(z, p) {
  const grund = z.rules.map(grundVon).find(Boolean)
  const kopf = el('span', { className: 'ent-kopf' }, ordnerMarke(z.name), el('span', { className: 'zahl' }, mails(alle(z))),
    el('span', { className: 'unterzeile' }, z.was ? `Hieß „${z.was}“. ${wohin(z)}` : wohin(z), grund ? `. ${grund}` : ''))
  const menue = mehrMenue(`Mehr zum Ordner ${z.name}`, () => [
    { text: 'Umbenennen …', aus: gesperrt(), tun: () => benenneUm(z) },
    { text: 'Ordner herausnehmen …', aus: gesperrt() || z.keep, hinweis: z.keep ? 'Mail-Tools braucht diesen Ordner selbst' : '', tun: () => nimmHeraus(z, p) }])
  return el('li', {}, klapp(`ent-z-${z.key}`, {}, kopf, () => ordnerInhalt(z, p)), menue)
}

/** The folder on every account, the rules with their reasons, and example mails */
const ordnerInhalt = (z, p) => [
  el('h4', {}, 'Je Postfach'),
  el('ul', { className: 'ent-teile' }, z.accounts.map((a) => {
    const k = aendern('Anderer Ordner …', () => waehleOrdner({ konto: a.account, titel: `Ordner für „${z.name}“ in ${kontoName(a.account)}`, ziel: z.key }))
    k.id = `ent-w-${z.key}-${a.account}`
    k.setAttribute('aria-label', `Anderer Ordner für ${z.name} in ${kontoName(a.account)}`)
    const teile = [a.new ? `${zahl(a.new)} neu einsortiert` : '', a.other ? `${zahl(a.other)} bisher woanders` : '', a.same ? `${zahl(a.same)} wie heute` : ''].filter(Boolean)
    return el('li', {}, el('div', {}, el('strong', {}, kontoName(a.account)), ` ${{ new: 'neuer Ordner', gone: 'fehlender Ordner', several: 'mehrfach vorhanden:' }[a.state] ?? 'dein Ordner'} „${a.folder}“`,
      el('span', { className: 'unterzeile' }, teile.length ? teile.join(', ') : 'Keine Mail im Posteingang')), k)
  })),
  el('h4', {}, 'Regeln'),
  el('ul', { className: 'ent-teile' }, z.rules.map(regelZeile),
    z.more ? el('li', { className: 'hinweis' }, `${z.rules.length ? 'Dazu ' : ''}${z.more === 1 ? 'eine Regel' : `${zahl(z.more)} Regeln`} wie heute`) : !z.rules.length ? el('li', { className: 'hinweis' }, 'Keine Regel sortiert dorthin.') : ''),
  mailBox(m => m.key === z.key, z.name, p),
]

function regelZeile(r) {
  const k = r.what === 'gelöscht' ? '' : aendern('Herausnehmen', k => aendere({ do: 'rule', at: r.at, id: r.id }, k))
  if (k) k.setAttribute('aria-label', `Herausnehmen: Regel ${r.text}`)
  return el('li', {}, el('div', {}, regelSatz(r.sentence), grundVon(r) ? el('span', { className: 'ent-grund' }, r.note) : '',
    el('span', { className: 'unterzeile' }, [r.what ? { neu: 'Neue Regel', geändert: 'Geänderte Regel', gelöscht: 'Regel gelöscht' }[r.what] : 'Regel wie heute', r.account ? `nur für ${kontoName(r.account)}` : '',
      r.off ? 'ausgeschaltet' : '', r.what === 'gelöscht' ? '' : mails(r.n)].filter(Boolean).join(' · '))), k)
}

const bleibtZeile = (n, p) => el('li', {}, klapp('ent-z-bleibt', {}, el('span', { className: 'ent-kopf' }, el('span', { className: 'ordner' }, ordnerSymbol('INBOX'), el('span', { className: 'ordner-name' }, 'Bleibt jetzt im Posteingang')),
  el('span', { className: 'zahl' }, mails(n)), el('span', { className: 'unterzeile' }, 'Heute sortiert eine Regel sie ein.')), () => [mailBox(m => m.id < 0, 'INBOX', p)]))

/** The mails of the dry run for which this holds, by account. They are read once somebody looks */
function mailBox(passt, ordner, p) {
  const box = el('div', { className: 'ent-mails' }, el('p', { className: 'hinweis', attrs: { role: 'status' } }, 'Lade Mails …'))
  guard(async () => {
    if (!await ladeMails(p)) return
    const ml = mailListen()
    const konten = listen.konten.map(k => ({ konto: k.account, mails: k.mails.filter(passt) })).filter(k => k.mails.length)
    box.replaceChildren(...konten.map(k => ml.gruppe({ titel: `Beispiele aus ${kontoName(k.konto)}`, ordner, zuerst: BEISPIELE,
      konto: k.konto, mails: k.mails.map(m => ({ ...m, hinweis: m.was ? `${m.folder ? 'statt' : 'bisher'} „${m.was}“` : undefined })) })))
  })()
  return box
}

/** The mails of the dry run, unless it has run out: then the page draws itself anew */
async function ladeMails(p) {
  if (listen?.dryRunId === p.dryRunId) return true
  try {
    listen = { dryRunId: p.dryRunId, konten: await api(`/api/entwurf/mails?dryRunId=${encodeURIComponent(p.dryRunId)}`) }
    weg = {}
    return true
  } catch (e) {
    if (e.status !== 410) throw e
    await lade()
    await zeige()
    return false
  }
}

// --- Rule groups that are off, spam above all, and in the setup the switch for new senders nothing confirms, last as by hand
function gruppenBlatt(p) {
  const zeile = (g, ...inhalt) => {
    const id = `ent-g-${g.key}`
    const box = el('input', { type: 'checkbox', className: 'schalter ent-aendert', id, checked: g.on, attrs: { role: 'switch', 'aria-describedby': `${id}-text` } })
    box.addEventListener('change', aktion(async () => {
      const an = box.checked
      try { await aendere({ do: 'group', key: g.key, on: an }) } catch (e) { box.checked = !an; throw e }
    }))
    return el('li', {}, box, el('div', {}, el('label', { htmlFor: id }, g.name), inhalt))
  }
  const neue = st.newSenders
  return el('div', { className: `blatt${p.stale ? ' ent-alt' : ''}` }, el('h3', { id: 't-ent-gruppen', tabIndex: -1 }, p.groups.some(g => g.on) || neue?.on ? 'Regelgruppen' : 'Ausgeschaltete Regelgruppen'),
    el('ul', { className: 'ent-gruppen' }, p.groups.map((g) => {
      const satz = g.on ? `Im Entwurf an: ${g.n === 1 ? 'Sie sortiert' : 'Sie sortieren'} ${mails(g.n)}.` : !g.n ? 'Zu keiner Mail in den Posteingängen passt eine davon.'
        : g.unsure ? `${mails(g.n)} ${g.n === 1 ? 'käme' : 'kämen'} damit in den Spam-Ordner. Sieh sie dir genau an, bevor du sie einschaltest.`
        : g.key === 'spam' ? `${mails(g.n)} ${g.n === 1 ? 'käme' : 'kämen'} damit in den Spam-Ordner. Sieh sie dir an: Ist nichts Wichtiges dabei, lohnt es sich, sie einzuschalten.` : `Sie nähmen ${mails(g.n)}.`
      return zeile(g, el('p', { id: `ent-g-${g.key}-text`, className: 'lesebreite' }, satz), el('p', { className: 'hinweis lesebreite' }, g.text),
        g.mails.length ? klapp(`ent-gm-${g.key}`, { className: 'zahlen' }, g.mails.length < g.n ? `Die neuesten ${zahl(g.mails.length)} ansehen` : g.n === 1 ? 'Diese Mail ansehen' : `Diese ${mails(g.n)} ansehen`, () => {
          const ml = mailListen()
          return [...new Set(g.mails.map(m => m.account))].map(k => ml.gruppe({ titel: kontoName(k), ordner: g.key === 'spam' ? 'Spam' : 'INBOX', zuerst: BEISPIELE, mails: g.mails.filter(m => m.account === k) }))
        }) : '')
    }), neue ? zeile(neue, el('p', { id: `ent-g-${neue.key}-text`, className: 'hinweis lesebreite' }, neue.text, ERST_BACKUP)) : ''))
}

// --- Questions about the accounts, from Mail-Tools
const fragenBlatt = () => el('div', { className: 'blatt' }, el('h3', { id: 't-ent-fragen', tabIndex: -1 }, st.questions.length === 1 ? 'Eine Frage zu deinen Ordnern' : `${zahl(st.questions.length)} Fragen zu deinen Ordnern`),
  st.questions.map(q => el('div', { className: 'ent-frage', attrs: { role: 'group', 'aria-label': q.title } }, el('p', {}, el('strong', {}, q.title)), el('p', { className: 'lesebreite' }, q.text),
    el('div', { className: 'as-antworten' }, q.options.map(o => aendern(o.text, k => (o.choose ? waehleOrdner({ konto: o.choose, titel: `Ordner in ${kontoName(o.choose)}`, ziel: q.key })
      : nachAendern(() => beschaeftigt(k, 'Moment …', () => api('/api/entwurf/frage', { method: 'POST', body: { id: q.id, take: o.take } })))), ''))))))

// --- Changing the draft by hand. The numbers follow: the dry run starts again by itself
let aendert = false // a change is on its way, or the dry run after it
const gesperrt = () => aendert || belegt() || !!laufend || arbeitet()

/** A button that changes the draft; locked while something works on it */
function aendern(wort, tun, klasse = 'leise') {
  const k = knopf(wort, aktion(() => tun(k)), klasse)
  k.classList.add('ent-aendert')
  return k
}

const aendere = (body, k) => nachAendern(() => {
  const schicke = () => api('/api/entwurf/aendern', { method: 'POST', body })
  return k ? beschaeftigt(k, 'Moment …', schicke) : schicke()
})

async function nachAendern(fn) {
  const ort = document.activeElement?.closest('details, fieldset')?.id
  aendert = true
  try {
    const neu = fn() // first: it may show on the button that it works
    zeigeKnoepfe()
    setze(await neu)
    await zeige()
    const da = ort && document.getElementById(ort)
    fokusRetten(da && (da.matches('fieldset') ? da : da.querySelector('summary')) || $(anders() ? '#t-ent-probe' : '#t-entwurf'))
    if (st.plan?.stale && !st.problems.length && !belegt()) await probe()
  } finally {
    aendert = false
    zeigeKnoepfe()
  }
}

async function waehleOrdner(was) {
  if (await oeffneOrdnerwahl({ ...was, entwurf: true })) await nachAendern(() => api('/api/entwurf'))
}

const benenneUm = aktion(async (z) => {
  const feld = el('input', { type: 'text', id: 'ent-name', value: z.name, maxLength: 200, autocomplete: 'off' })
  feld.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); $('#dlg-ok').click() } })
  for (let falsch = ''; ;) {
    const frage = bestaetige({ titel: 'Ordner umbenennen', ok: 'Umbenennen', zeilen: [el('div', { className: 'dialog-felder' }, el('label', {}, 'Name', feld)),
      'Ein „/“ trennt die Ebenen. Der Name gilt für alle Postfächer, in denen du keinen eigenen Ordner dafür gewählt hast.'] })
    feld.focus()
    feld.select()
    if (falsch) feldFehler(feld, falsch)
    if (!await frage || feld.value.trim() === z.name) return
    try {
      return await aendere({ do: 'rename', key: z.key, name: feld.value })
    } catch (e) {
      if (e.field !== 'name') throw e
      falsch = e.message
    }
  }
})

const nimmHeraus = aktion(async (z, p) => {
  const n = z.rules.filter(r => r.what !== 'gelöscht').length + z.more
  const andere = new Map([...zielOrdner, ...p.targets].filter(o => o.key !== z.key && o.key !== 'unbestaetigt').map(o => [o.key, o.name]))
  for (const o of p.targets) if (o.key !== z.key) andere.set(o.key, o.name) // as the draft calls them
  const wahl = el('select', { id: 'ent-nach' }, el('option', { value: '' }, 'Bleiben im Posteingang'), [...andere].map(([key, name]) => el('option', { value: key }, `Kommen nach „${name}“`)))
  if (!await bestaetige({
    titel: 'Ordner herausnehmen?', ok: 'Herausnehmen',
    zeilen: [el('p', {}, ordnerMarke(z.name), z.new ? ' kommt dann nicht dazu.' : ' verschwindet dann aus deinen Regeln. Am Mailserver bleibt er mit allen Mails darin.'),
      n ? el('div', { className: 'dialog-felder' }, el('label', {}, 'Was wird aus den Mails, die dorthin kämen?', wahl)) : ''],
  })) return
  await aendere({ do: 'folder', key: z.key, to: wahl.value })
})

// --- „Was soll anders sein?“: the conversation goes on here
const redetMit = () => { const t = gespraech()?.talk; return !!t && !t.draftGone }

function zeigeReden() {
  const t = gespraech()?.talk
  $('#ent-reden').hidden = !st?.open || !redetMit()
  if ($('#ent-reden').hidden) {
    $('#ent-antwort').replaceChildren()
    return
  }
  const laeuft = arbeitet()
  const letzte = t.messages.findLast(m => m.from === 'assistant')
  $('#t-ent-reden').textContent = t.state === 'asks' ? 'Der Assistent hat eine Frage' : 'Was soll anders sein?'
  $('#ent-antwort').replaceChildren(...(laeuft ? [] : t.state === 'asks' ? [fragen(t.open, (k, answers) => rede(k, { answers }), 'ent-frage')]
    : t.state === 'stopped' ? [el('div', { className: 'ergebnis teil' }, el('p', {}, t.problem?.text ?? 'Der Assistent wurde unterbrochen.'), el('p', {}, 'Weitermachen kannst du auf der Seite ', el('a', { href: '#assistent' }, 'Assistent'), '.'))]
      : letzte ? [klapp('ent-letzte', { className: 'zahlen' }, 'Seine letzte Antwort', () => el('div', { className: 'as-er' }, text(letzte.text)))] : []))
  $('#ent-arbeitet').hidden = !laeuft
  const schritte = t.messages.at(-1)
  $('#ent-schritt').textContent = schritte?.from === 'steps' ? schritte.steps.at(-1) : 'Der Assistent denkt nach'
  $('#ent-schreiben').hidden = laeuft
  $('#ent-text-hinweis').hidden = laeuft
  $('#ent-text-hinweis').replaceChildren('Der Assistent ändert dann den Entwurf. Was du hier selbst geändert hast, weiß er. ', el('a', { href: '#assistent' }, 'Ganzes Gespräch'))
}

async function rede(k, body) {
  await sende(k, 'nachricht', body)
  $('#ent-text').value = ''
  fokusRetten($('#ent-arbeitet'))
}
$('#ent-schreiben').addEventListener('submit', (e) => {
  e.preventDefault()
  aktion(async () => {
    const t = $('#ent-text').value.trim()
    if (!t) return $('#ent-text').focus()
    await rede($('#ent-btn-senden'), { text: t })
  })()
})
enterSendet('#ent-text', '#ent-btn-senden')
$('#ent-btn-abbrechen').addEventListener('click', aktion(async () => {
  setzeGespraech(await beschaeftigt($('#ent-btn-abbrechen'), 'Breche ab …', () => api('/api/assistent/abbrechen', { method: 'POST' })))
}))
beiGespraech(async (fertig) => {
  if (!sichtbar(HIER)) return
  if (!fertig) {
    zeigeReden()
    return zeigeKnoepfe()
  }
  if (!laufend) await zeige() // assistent.js has asked for the draft anew
  $('#ent-ansage').textContent = gespraech().talk?.state === 'asks' ? 'Der Assistent hat eine Frage.' : 'Der Assistent ist fertig.'
  fokusRetten($('#t-ent-probe'))
})

// --- After taking over: the mails by account and folder, with ticks
async function zeigeMails() {
  const p = !st?.open && st?.plan?.taken && !st.plan.stale && !danachGezeigt() ? st.plan : null
  const art = p?.dryRunId ?? ''
  if (art === gezeichnet) return
  const box = $('#ent-mails')
  gezeichnet = art
  if (!p) return box.replaceChildren()
  if (!await ladeMails(p)) return
  weg = {}
  const ml = mailListen({
    an: m => !weg[m.konto]?.has(m.id),
    setze(welche, an) {
      for (const m of welche) { const w = weg[m.konto] ??= new Set(); if (an) w.delete(m.id); else w.add(m.id) }
      zeigeKnoepfe()
    },
  })
  const konten = listen.konten.filter(k => k.mails.length && !nichtSortiert(k.account))
  const n = konten.reduce((s, k) => s + k.mails.length, 0)
  box.replaceChildren(...[n ? ml.filter(n) : '',
    ...konten.map((k) => {
      const hier = k.mails.map(m => ({ ...m, konto: k.account, hinweis: m.folder && m.was ? `statt „${m.was}“` : m.was ? `bisher „${m.was}“` : undefined }))
      const bleibt = hier.filter(m => !m.folder)
      return el('div', { className: 'konto-block' },
        el('div', { className: 'konto-kopf' }, el('h3', {}, kontoName(k.account)), el('span', { className: 'zahl' }, p.accounts.find(a => a.account === k.account)?.first ? mails(hier.length) : `${mails(hier.length)} anders als bisher`)),
        nachOrdner(hier.filter(m => m.folder)).map(([ordner, x]) => ml.gruppe({ titel: ordner, ordner, konto: k.account, mails: x, hinweis: x[0].newFolder ? 'neuer Ordner' : '', waehlbar: true })),
        bleibt.length ? ml.gruppe({ titel: 'Bleibt jetzt im Posteingang', ordner: 'INBOX', mails: bleibt }) : '')
    })].filter(Boolean))
}

// --- The dry run
async function probe(k = $('#ent-btn-probe')) {
  notiz = ''
  let id
  try {
    ({ id } = await beschaeftigt(k, 'Starte …', () => api('/api/entwurf/probelauf', { method: 'POST' })))
  } finally { zeigeKnoepfe() }
  await folge({ id, kind: 'dryrun', draft: true, status: 'running' })
}
$('#ent-btn-probe').addEventListener('click', aktion(() => probe()))

// --- Taking over, throwing away
const uebernehmen = aktion(async () => {
  if (st.cases.length && !await bestaetige(testfallFrage(st))) return
  const gesehen = nurGesehen()
  let r
  try {
    r = await beschaeftigt($('#ent-btn-weiter'), gesehen ? 'Schließe ab …' : 'Übernehme …', () => api('/api/entwurf/uebernehmen', { method: 'POST', body: { token: st.token } }))
  } catch (e) {
    await lade() // the rules or the draft changed while the page was open: show what it is about now
    await zeige()
    fokusRetten($('#t-ent-probe'))
    throw e
  }
  setze(r.stand)
  hinweisVeraltet()
  if (gesehen) {
    zeigeLeiste()
    geheZu('sortieren/regeln')
    return melde('Abgeschlossen. Deine Regeln sind, wie sie waren.')
  }
  danach = { art: 'uebernommen', version: r.title }
  await nachEinrichtung()
  gruppenGeaendert()
  await ladeOrdnerBilder().catch(() => {})
  await Promise.all([lade(), ladeGespraech()])
  await zeige()
  window.scrollTo(0, 0)
  fokusRetten($('#ent-oben h3'))
})

// --- In the setup of a new installation (einrichtung.js): where it goes on from here
/** After taking over and after moving: the setup may be done now. For danach.weiter, which a page shows as its button */
async function nachEinrichtung() {
  const mit = einrichtungMitKI()
  await einrichtungNachsehen()
  if (mit) danach.weiter = !einrichtungStand().open ? 'fertig' : einrichtungStand().ai === 'move' ? '' : 'rest'
}
function weiterMit(was) {
  if (!was) return ''
  return el('div', { className: 'aktion-block' }, el('p', { className: 'lesebreite' }, was === 'fertig' ? 'Damit ist alles eingerichtet. Was als Nächstes sinnvoll ist, steht auf der Übersicht.' : 'Ein Teil der Mails liegt noch im Posteingang. Du siehst sie als Nächstes und entscheidest.'),
    el('a', { className: 'knopf primaer', href: was === 'fertig' ? '#uebersicht' : '#einrichtung' }, was === 'fertig' ? 'Zur Übersicht' : 'Weiter einrichten'))
}

const verwerfen = aktion(async () => {
  if (fehler || anders() || st.problems.length) {
    const ja = await bestaetige({
      titel: 'Entwurf verwerfen?', art: 'gefahr', ok: 'Entwurf verwerfen',
      zeilen: ['Sein Ordner wird mit allem darin gelöscht. Das lässt sich nicht zurücknehmen.',
        st?.edited ? 'Deine Regeln bleiben, wie sie sind. Die Dateien, die du dort von Hand geändert hattest, warten weiter darauf, übernommen zu werden.' : 'Deine Regeln bleiben, wie sie sind.'],
    })
    if (!ja) return
  }
  await api('/api/entwurf', { method: 'DELETE' })
  hinweisVeraltet()
  danach = null
  notiz = ''
  await lade()
  geheZu(einrichtungMitKI() ? 'einrichtung' : 'sortieren/regeln')
  melde('Entwurf verworfen. An deinen Regeln hat sich nichts geändert.')
})

const verlauf = () => el('a', { href: '#sortieren/regeln?verlauf' }, 'Verlauf der Regeln')

/** Mails of the dry run that can move on the server: only where „Postfach sortieren“ is chosen */
const zumVerschieben = p => (p.accounts ?? []).filter(k => !nichtSortiert(k.account)).reduce((s, k) => s + (k.new ?? 0) + (k.other ?? 0), 0)
/** What the rules do in the other mailboxes, which stay as they are */
function sonstwo() {
  const namen = liste => new Intl.ListFormat('de').format(liste.map(k => k.display))
  const da = (stand.konten?.accounts ?? []).filter(k => !k.paused)
  const imBackup = da.filter(k => nurImBackup(k.name))
  const nur = da.filter(k => k.method === 'backup')
  return [
    imBackup.length ? el('p', { className: 'lesebreite' }, `Bei ${namen(imBackup)} sortieren sie neue Mails im Backup, sobald Mail-Tools sie sichert. Das Postfach bleibt, wie es ist.`) : '',
    nur.length ? el('p', { className: 'lesebreite' }, `${namen(nur)} ${nur.length === 1 ? 'wird' : 'werden'} nur gesichert, dort ändert sich nichts.`) : '',
  ]
}

function uebernommenBlatt(p) {
  const n = p.stale ? 0 : zumVerschieben(p)
  const server = (stand.konten?.accounts ?? []).some(k => !k.paused && !nichtSortiert(k.name))
  return el('div', { className: 'blatt' },
    el('h3', { tabIndex: -1 }, 'Die Regeln gelten jetzt'),
    el('p', { className: 'lesebreite' }, 'Im ', verlauf(), ` stehen sie als „${p.version}“. Dort holst du auch den Stand davor zurück.`),
    n ? el('p', { className: 'lesebreite' }, el('strong', {}, `${mails(n)} aus dem Probelauf ${n === 1 ? 'kann' : 'können'} jetzt umziehen.`), ' Ohne Haken bleibt eine Mail liegen.')
      : !server ? ''
      : p.stale ? el('p', { className: 'lesebreite' }, 'Seit dem Probelauf haben sich Regeln oder Ordner noch einmal geändert. Was jetzt zu sortieren ist, zeigt ', el('a', { href: '#postfaecher?sortieren' }, 'Neu sortieren'), '.')
        : p.accounts ? el('p', { className: 'lesebreite' }, 'Im Posteingang liegt keine Mail, die deshalb umziehen müsste.')
          : danach?.weiter ? '' : el('p', { className: 'lesebreite' }, 'Was im Posteingang liegt, sortiert ', el('a', { href: '#postfaecher?sortieren' }, 'Neu sortieren'), ', mit einem Vergleich vorher.'),
    sonstwo(),
    weiterMit(danach?.weiter))
}

/** Moving was left out */
function gelassenBlatt() {
  const doch = knopf('Doch verschieben', aktion(async () => {
    danach = null
    await lade()
    await zeige()
    fokusRetten($('#ent-oben h3'))
  }), einrichtungMitKI() ? 'primaer' : '')
  return el('div', { className: 'blatt' }, el('h3', { tabIndex: -1 }, 'Die Regeln gelten, verschoben ist nichts'),
    einrichtungMitKI() ? el('p', { className: 'lesebreite' }, 'Die Mails liegen weiter im Posteingang. Soll es dabei bleiben, auch bei neuen Mails, dann wähl „Doch nur sichern“. Ändern kannst du das jederzeit unter „Postfächer“.')
    : el('p', { className: 'lesebreite' }, 'Die Mails liegen weiter im Posteingang. ', el('a', { href: '#postfaecher?sortieren' }, 'Neu sortieren'), ' sortiert sie ein, soweit sie nicht vor „Nur Mails ab“ des Postfachs liegen. Der Vergleich dort zeigt es vorher.'),
    st.plan?.taken && !st.plan.stale || einrichtungMitKI() ? el('div', { className: 'aktion-block' }, st.plan?.taken && !st.plan.stale ? doch : '', einrichtungMitKI() ? ohneVerschieben() : '') : '')
}

// --- Moving, and back again
const auswahl = () => (listen?.konten ?? []).filter(k => !nichtSortiert(k.account)).flatMap(k => k.mails.filter(m => m.id >= 0 && !weg[k.account]?.has(m.id)))

const verschieben = aktion(async () => {
  const exclude = Object.fromEntries(Object.entries(weg).filter(([, ids]) => ids.size).map(([k, ids]) => [k, [...ids]]))
  let id
  try {
    ({ id } = await beschaeftigt($('#ent-btn-weiter'), 'Verschiebe …', () => api('/api/entwurf/verschieben', { method: 'POST', body: { dryRunId: st.plan.dryRunId, exclude } })))
  } catch (e) {
    await lade()
    await zeige()
    throw e
  }
  await folge({ id, kind: 'apply', draft: true, status: 'running' })
})
$('#ent-btn-lassen').addEventListener('click', aktion(async () => {
  danach = { art: 'gelassen' }
  await zeige()
  window.scrollTo(0, 0)
  fokusRetten($('#ent-oben h3'))
}))

function verschobenBlatt(job) {
  const r = job.results ?? []
  const laeufe = r.filter(k => k.runId && k.moved).map(k => ({ account: k.account, runId: k.runId }))
  const [n, uebersprungen] = [summe(r, 'moved'), summe(r, 'skipped')]
  const neu = new Set(r.flatMap(k => k.createdFolders ?? [])).size
  const grund = job.status === 'error' ? `Das Verschieben ist nicht fertig geworden: ${job.error}` : job.status === 'cancelled' ? 'Das Verschieben wurde abgebrochen.' : ''
  const zurueck = knopf('Rückgängig', aktion(async () => {
    const { id } = await beschaeftigt(zurueck, 'Mache rückgängig …', () => api('/api/sorter/undo', { method: 'POST', body: { runs: [...laeufe].reverse() } }))
    await folge({ id, kind: 'undo', status: 'running' })
  }), '')
  zurueck.id = 'ent-zurueck'
  return el('div', { className: 'blatt' },
    el('h3', { tabIndex: -1 }, n ? `${mails(n)} verschoben` : 'Verschoben ist nichts'),
    grund ? el('div', { className: 'ergebnis teil' }, danach.weiter ? el('p', {}, grund) : el('p', {}, `${grund} Den Rest zeigt `, el('a', { href: '#postfaecher?sortieren' }, 'Neu sortieren'), '.')) : '',
    n ? liste(r.filter(k => k.moved).map(k => `${kontoName(k.account)}: ${mails(k.moved)}${k.createdFolders?.length ? `, neu angelegt: ${k.createdFolders.join(', ')}` : ''}`)) : '',
    uebersprungen ? el('p', { className: 'hinweis lesebreite' }, `${mails(uebersprungen)} ${uebersprungen === 1 ? 'war' : 'waren'} nicht mehr im Posteingang oder ${uebersprungen === 1 ? 'hat' : 'haben'} inzwischen einen Stern.`) : '',
    n ? el('p', { className: 'hinweis lesebreite' }, `Rückgängig geht es auch später noch, unter „Postfächer“.${neu ? ' Neue Ordner bleiben dabei bestehen.' : ''}`) : '',
    n ? el('div', { className: 'aktion-block' }, knopf('Mails ansehen', guard(() => zeigeLaeufe(laeufe)), ''), zurueck) : '',
    weiterMit(danach.weiter))
}

function zurueckBlatt(job) {
  const r = job.results ?? []
  const [n, gesamt, ohneId, inbox] = ['restored', 'total', 'noId', 'inbox'].map(f => summe(r, f))
  const fehlt = gesamt - n - ohneId
  return el('div', { className: 'blatt' },
    el('h3', { tabIndex: -1 }, job.status === 'done' ? 'Rückgängig gemacht' : 'Nicht alles ist zurück'),
    job.status === 'done' ? '' : el('div', { className: 'ergebnis teil' }, el('p', {}, `${job.error ?? 'Der Vorgang wurde abgebrochen.'} Unter „Postfächer“ holst du den Rest.`)),
    el('p', {}, `${zahl(n)} von ${mails(gesamt)} ${n === 1 ? 'liegt' : 'liegen'} wieder, wo sie ${n === 1 ? 'war' : 'waren'}.${inbox ? ` ${ordnerWeg(inbox)}` : ''}`),
    fehlt > 0 && job.status === 'done' ? el('p', {}, `${mails(fehlt)} ${fehlt === 1 ? 'lag' : 'lagen'} inzwischen woanders und ${fehlt === 1 ? 'bleibt' : 'bleiben'} dort.`) : '',
    ohneId ? el('p', {}, ohneMessageId(ohneId)) : '',
    el('p', { className: 'lesebreite' }, r.length && r.every(k => nichtSortiert(k.account)) ? 'Die neuen Regeln gelten weiter. Damit die Mails liegen bleiben, wird das Postfach jetzt nur gesichert. Den Stand davor holst du im '
      : 'Die neuen Regeln gelten weiter, der nächste Lauf würde die Mails wieder einsortieren. Den Stand davor holst du im ', verlauf(), ' zurück.'))
}

// --- The jobs
const LAUF = {
  dryrun: { start: 'Melde mich beim Mailserver an', phase: { known: ['Sehe nach, wen du schon kennst'], read: ['Lese den Posteingang', 'gelesen'], text: ['Prüfe den Text der Mails, zu denen keine Regel passt', 'geprüft'] }, zurueck: 'Der Probelauf wurde abgebrochen.' },
  apply: { start: 'Verschiebe die Mails', phase: { move: ['Verschiebe die Mails', 'verschoben'] } },
  undo: { start: 'Hole die Mails zurück', phase: { undo: ['Hole die Mails zurück', 'zurückgeholt'] } },
}

async function folge(job) {
  laufend = { job: { startedAt: new Date().toISOString(), ...job } }
  if (sichtbar(HIER)) zeigeLauf()
  try {
    while (laufend.job.status === 'running') {
      setzeStand('sortieren', laufend.job) // the other pages see that something runs
      if (sichtbar(HIER)) zeigeLauf()
      await new Promise(r => setTimeout(r, 600))
      laufend.job = await api('/api/sorter/job', { abfrage: true })
    }
    job = laufend.job
  } finally {
    laufend = null
    $('#ent-lauf').replaceChildren()
    $('#ent-stand').replaceChildren()
    setzeStand('sortieren', { ...stand.sortieren, status: job.status === 'running' ? 'unbekannt' : job.status })
  }
  notiz = job.kind !== 'dryrun' || job.status === 'done' ? '' : job.status === 'error' ? `Der Probelauf ist nicht fertig geworden: ${job.error}` : LAUF.dryrun.zurueck
  if (job.kind !== 'dryrun') await ladeKonten() // taking back can set the method
  if (job.kind === 'apply') {
    danach = { art: 'verschoben', job }
    await nachEinrichtung()
  }
  if (job.kind === 'undo') danach = { art: 'zurueck', job }
  await lade()
  if (!sichtbar(HIER)) return
  await zeige()
  if (job.kind === 'dryrun') {
    fokusRetten($('#t-ent-probe'))
    if (st?.plan && job.status === 'done') $('#ent-ansage').textContent = `Probelauf fertig: ${$('#t-ent-probe').textContent}.`
  } else fokusRetten($('#ent-oben h3'))
}

function zeigeLauf() {
  const { job } = laufend
  const l = LAUF[job.kind]
  const f = laufend.felder ??= baueLauf(job)
  const ort = job.kind === 'dryrun' ? $('#ent-stand') : $('#ent-lauf')
  if (f.element.parentNode !== ort) ort.replaceChildren(f.element)
  const p = job.progress
  const [was, getan] = l.phase[p?.phase] ?? [l.start]
  const titel = job.currentAccount ? `${was}: ${kontoName(job.currentAccount)}` : was
  if (f.titel.textContent !== titel) f.titel.textContent = titel // read aloud, so only once
  f.balken.zeige(job)
  const s = Math.max(0, Math.floor((Date.now() - new Date(job.startedAt).getTime()) / 1000))
  f.zeit.textContent = `Seit ${dauer(s)}.${p?.total && getan ? ` ${zahl(p.done)} von ${mails(p.total)} ${getan}.` : ''}`
  f.tresor.textContent = tresorHinweis(job)
  f.tresor.hidden = !f.tresor.textContent
}

function baueLauf(job) {
  const f = {
    titel: el('p', { id: 'ent-lauf-titel', attrs: { 'aria-live': 'polite' } }),
    balken: laufBalken('ent-lauf-titel'),
    zeit: el('p', { className: 'laufzeit' }), tresor: el('p', { className: 'warnung', hidden: true }),
  }
  const abbrechen = job.kind === 'undo' ? '' : knopf('Abbrechen', guard(async () => {
    await beschaeftigt(abbrechen, 'Breche ab …', () => api('/api/sorter/cancel', { method: 'POST' }))
    Object.assign(abbrechen, { disabled: true, textContent: 'Wird abgebrochen …' })
  }), '')
  f.element = el('div', { className: 'fortschritt' }, el('div', { className: 'fortschritt-kopf' }, f.titel, abbrechen), f.balken.element, f.zeit, f.tresor)
  return f
}

// --- The buttons: one of them is the step that is due
function zeigeKnoepfe() {
  const start = $('#ent-btn-probe')
  const weiter = $('#ent-btn-weiter')
  const satz = $('#ent-satz')
  const gilt = st?.plan && !st.plan.stale
  const frei = !gesperrt()
  let fertig = false
  if (st?.open) {
    const offen = st.conflicts.some(k => !k.take)
    fertig = (anders() || nurGesehen()) && !st.problems.length && !offen
    weiter.textContent = nurGesehen() ? 'Abschließen' : 'Regeln übernehmen'
    satz.textContent = st.problems.length ? 'Erst müssen die Fehler oben behoben sein.' : offen ? 'Erst oben entscheiden, was gelten soll.' : nurGesehen() ? 'Deine Regeln bleiben, wie sie sind.'
      : laufend ? 'Der Probelauf rechnet noch.' : aendert ? 'Ändere den Entwurf …' : arbeitet() ? 'Der Assistent arbeitet noch am Entwurf.' : !gilt ? 'Mit diesem Stand gibt es noch keinen Probelauf.'
        : st.questions.length ? `${st.questions.length === 1 ? 'Eine Frage ist' : `${zahl(st.questions.length)} Fragen sind`} noch offen. Übernehmen kannst du trotzdem, verschoben wird erst danach.`
        : stand.konten?.accounts.some(k => !k.paused && !nichtSortiert(k.name)) ? 'Danach entscheidest du, ob die Mails gleich umziehen.' : 'In deinem Postfach ändert sich dadurch nichts.'
    start.disabled = !frei || !!st.problems.length
    start.textContent = st.plan ? 'Probelauf wiederholen' : 'Probelauf starten'
    start.className = fertig && gilt ? '' : 'primaer'
    $('#ent-probe-knopf').hidden = aendert || !!gilt && !st.plan.partly // it starts by itself, or the numbers fit
    weiter.className = fertig && (gilt || nurGesehen()) ? 'primaer' : ''
  }
  const zuVerschieben = !st?.open && gilt && st.plan.taken && !danachGezeigt() ? zumVerschieben(st.plan) : 0
  if (zuVerschieben) {
    const n = auswahl().length
    fertig = n > 0
    weiter.className = 'primaer'
    weiter.textContent = n ? `${mails(n)} verschieben` : 'Keine Mail ausgewählt'
    satz.textContent = n < zuVerschieben ? `${zahl(zuVerschieben - n)} abgewählt. Danach mit einem Klick rückgängig zu machen.` : 'Genau diese Mails. Danach mit einem Klick rückgängig zu machen.'
  }
  weiter.disabled = !fertig || !frei
  $('#ent-btn-lassen').hidden = !zuVerschieben
  $('#ent-btn-lassen').disabled = !frei
  $('#ent-aktion').hidden = !zuVerschieben && !(st?.open && (anders() || nurGesehen()))
  for (const k of document.querySelectorAll('.ent-aendert')) k.disabled = !frei
  seiteKnopf(frei)
}
const danachGezeigt = () => ['verschoben', 'zurueck', 'gelassen'].includes(danach?.art)

$('#ent-btn-weiter').addEventListener('click', () => (st.open ? uebernehmen() : verschieben()))
