// Start page: what waits for the owner or does not run, then what was sorted since the last look, the button for a run (kurz.js) and
// how the run went. Every sender stands here once, the mails and the runs are under „Postfächer“.
import {
  $, el, api, melde, guard, aktion, beschaeftigt, stand, beiStand, laeuft, belegt, kontoName, nichtSortiert, NUR_SORTIERT, tresorHinweis, knopf,
  zahl, mails, dauer, wann, groesse, fokusRetten, sanft,
} from './gemeinsam.js'
import { beimZeigen, sichtbar } from './navigation.js'
import { einsortiert, macheLaeufeRueckgaengig,zeigeLaeufe, zeigeSeit } from './sortieren.js'
import { WENIG_FREI, sicherungText } from './sichern.js'
import { geloeschtText } from './loeschfrist.js'
import { starteKurz, nachKurz } from './kurz.js'
import { oeffneRegel } from './regeleditor.js'
import { suchen } from './suche.js'
import { oeffneVonAbsender } from './mailfenster.js'
import { echtText, oeffneUnbestaetigt } from './unbestaetigt.js'
import { zeigeVorschlaege } from './durchgehen.js'
import { zeigeAbgleichFragen } from './abgleichfrage.js'
import { vergissAbgelaufen, zeigeAbgelaufen } from './abgelaufen.js'
import { antwortLaeuft, beiAntworten, nachAntwort, offeneFragen, vergissFertige } from './abgleichantworten.js'
import { zeigeRegelHinweis } from './regelhinweis.js'
import { kommtLaufend, wasGeschieht, wieOft } from './zeitplan.js'
import { symbol } from './symbole.js'
import { avatar, bereichsBalken, laufBalken, mehrMenue, menueOffen, wieWeit } from './bausteine.js'
import { zeigePostfaecher } from './leiste.js'
import { einrichtungStand, ladeEinrichtung, nochmalEinrichten } from './einrichtung.js'
import { MAC, SYSTEM } from './system.js'

let daten = null // GET /api/uebersicht
let gezeigt = '' // as JSON, with the day: „heute“ is another one tomorrow
let eigener = null // the run that ended while the page was open

const kontenSatz = (n, von) => `${zahl(n)} von ${zahl(von)} ${von === 1 ? 'Postfach' : 'Postfächern'}`
const summe = (liste, feld) => (liste ?? []).reduce((s, x) => s + x[feld], 0)

async function lade(options = {}) {
  [daten] = await Promise.all([api('/api/uebersicht', options), einrichtungStand()?.open ? ladeEinrichtung(options) : null])
  const neu = JSON.stringify([daten, einrichtungStand(), eigener, new Date().toDateString()])
  if (neu === gezeigt) return
  gezeigt = neu
  zeige()
}

function zeige() {
  const eingerichtet = daten.vault && daten.accounts > 0
  zeigePostfaecher(daten)
  zeigeStatus(eingerichtet)
  zeigeEinrichtung(eingerichtet)
  zeigeAbgleichFragen(eingerichtet ? daten.matches : [], lade)
  zeigeAbgelaufen(eingerichtet ? daten.expiry : null, lade)
  zeigeRegelHinweis($('#ue-regelhinweis'), eingerichtet ? daten.hint : null, $('#ue-titel'))
  zeigeSchritte()
  zeigeBraucht(eingerichtet)
  zeigeSpam(eingerichtet)
  zeigeVorschlaege(eingerichtet ? daten.suggested : [], lade)
  zeigeSortiert()
  zeigeErgebnis()
  for (const id of ['#ue-sortiert', '#btn-kurz']) $(id).hidden = !eingerichtet
  $('#ue-plan').hidden = !eingerichtet || !nochNeu()
  aktualisiereKnopf()
}

/** The senders that wait for a decision: first whether a new one is genuine, then whom a rule would spare the inbox. Nobody is in both (uebersicht.go) */
const wartende = () => [...daten.unconfirmed.senders.map(a => ({ ...a, neu: true })), ...daten.senders]

// --- What waits, and does everything run?
function zeigeStatus(eingerichtet) {
  const box = $('#ue-status')
  const liste = $('#ue-probleme')
  const n = daten.problems.length
  liste.hidden = !eingerichtet || !n
  liste.replaceChildren(...(eingerichtet ? daten.problems : []).map(p => el('li', {}, symbol('achtung'), el('span', {}, p.text), el('a', { href: `#${p.area}`, attrs: { 'aria-label': `Ansehen: ${p.text}` } }, 'Ansehen'))))
  if (!eingerichtet) {
    box.className = 'ue-status'
    const assistent = einrichtungStand()
    if (assistent?.open) {
      return box.replaceChildren(el('h2', { id: 'ue-titel' }, 'Noch nicht eingerichtet'),
        el('p', {}, 'Ein Postfach verbinden und wählen, ob Mail-Tools es nur sichert oder auch sortiert.'),
        el('a', { className: 'knopf primaer', href: '#einrichtung' }, assistent.started ? 'Einrichtung fortsetzen' : 'Einrichten'))
    }
    return box.replaceChildren(el('h2', { id: 'ue-titel' }, 'Noch nicht eingerichtet'),
      el('p', {}, daten.vault ? 'Als Nächstes das erste Postfach eintragen.' : 'Zuerst einen Tresor für die Passwörter anlegen, dann das erste Postfach eintragen.'),
      el('a', { className: 'knopf primaer', href: '#postfaecher' }, 'Einrichten'))
  }
  if (!n && nochNeu()) { // nothing is wrong, but „Alles läuft“ would promise too much
    box.className = 'ue-status ok'
    return box.replaceChildren(el('span', { className: 'ue-zeichen' }, symbol('haken')),
      el('h2', { id: 'ue-titel' }, daten.accounts === 1 ? 'Dein Postfach ist verbunden' : `${zahl(daten.accounts)} Postfächer sind verbunden`),
      daten.next ? el('p', { className: 'hinweis' }, 'Was noch fehlt, steht unter „Nächste Schritte“.') : '')
  }
  const w = wartende().length + ausSpam().length
  const f = daten.matches.length + (daten.expiry?.question ? 1 : 0)
  const probleme = n === 1 ? 'Ein Problem' : `${n} Probleme`
  const titel = !w ? (n ? probleme : f ? (f === 1 ? 'Eine Frage an dich' : `${zahl(f)} Fragen an dich`) : 'Alles läuft')
    : n ? `${probleme}, dazu ${w === 1 ? 'wartet ein' : `warten ${zahl(w)}`} Absender auf dich`
      : w === 1 ? 'Ein Absender wartet auf dich' : `${zahl(w)} Absender warten auf dich`
  box.className = `ue-status ${n ? 'warn' : w || f ? 'wartet' : 'ok'}`
  box.replaceChildren(
    el('span', { className: 'ue-zeichen' }, symbol(n ? 'achtung' : w ? 'konto' : f ? 'sicherung' : 'haken')),
    el('h2', { id: 'ue-titel' }, titel),
    el('p', { className: 'hinweis' }, laufZeiten()))
}

/** When it ran last and runs next, in one line */
function laufZeiten() {
  const [letzter] = daten.runs
  const p = daten.schedule
  const war = !letzter ? 'Noch kein Lauf' : `Letzter Lauf ${wann(letzter.at)}${{ cancelled: ' (abgebrochen)', error: ' (nicht fertig geworden)' }[letzter.status] ?? ''}`
  if (kommtLaufend(p)) return `Neue Mails kommen von selbst. ${war}.`
  if (p.intervalHours) return `${war}, nächster ${p.nextRunAt && new Date(p.nextRunAt) > Date.now() ? wann(p.nextRunAt) : 'in Kürze'}.`
  return [`${war}. `, ...(daten.next ? [] : ['Kein Zeitplan: ', el('a', { href: '#postfaecher?automatik' }, 'einrichten')])] // else „Nächste Schritte“ says it
}

// --- The assistant was left after connecting (einrichtung.js): until it is done, going on is the main step
const WO = { look: 'Als Nächstes: ansehen, was im Posteingang liegt.', suggest: 'Als Nächstes: auswählen, was sortiert wird.', preview: 'Als Nächstes: die Vorschau ansehen.' }
const WO_KI = { talk: 'Als Nächstes: der Vorschlag der KI.', draft: 'Als Nächstes: den Vorschlag der KI ansehen und übernehmen.', move: 'Als Nächstes: die Mails verschieben, die Regeln gelten schon.' }
const wo = st => (st.accounts.some(k => !k.asked) ? 'Als Nächstes: wählen, ob Mail-Tools nur sichert oder auch sortiert.' : st.way === 'ai' ? WO_KI[st.ai]
  : st.way === 'choose' ? 'Als Nächstes: wählen, ob die KI Ordner und Regeln vorschlägt oder du selbst einrichtest.' : WO[st.step]) ?? ''

function zeigeEinrichtung(eingerichtet) {
  const st = einrichtungStand()
  const offen = eingerichtet && !!st?.open
  $('#ue-einrichtung').hidden = !offen
  $('#btn-kurz').className = offen || nochNeu() && daten.next?.backup.done ? '' : 'primaer' // as long as nothing is saved it is the step that is due
  if (!offen) return
  const offene = st.accounts.filter(k => k.method !== 'backup').map(k => k.display) // no run sorts these yet (setupWartet in internal/server/einrichtung.go)
  $('#ue-einrichtung-text').textContent = st.way === 'self' && st.step === 'moved' && st.accounts.length < 2 ? `Die Einrichtung ist fast fertig: ${mails(summe(st.runs, 'moved'))} sortiert.`
    : `Die Einrichtung ist noch nicht fertig. ${wo(st)}${offene.length ? ` Bis dahin ${offene.length === 1 ? 'wird' : 'werden'} ${und(offene)} nur gesichert.` : ''}`
}

// --- Nächste Schritte (internal/server/schritte.go): what the assistant moved and what is still open. A step is ticked off by what is
// set up, so a click only leads there.
/** A new installation that is not backed up, or does not sort by itself yet */
const nochNeu = () => (daten.next ? !(daten.next.backup.done && daten.next.schedule.done) : daten.states.some(k => k.new))
const mitWindows = MAC ? 'bei der Anmeldung' : 'mit Windows'

function zeigeSchritte() {
  const box = $('#ue-schritte')
  const n = daten.next
  box.hidden = !n
  if (!n) return box.replaceChildren()
  const wo = document.activeElement?.closest('#ue-schritte [data-schritt]')?.dataset.schritt // whose button was pressed
  const richtetEin = !!einrichtungStand()?.open // then going on there is the main step
  const liste = [ersterSchritt(), sichernSchritt(n.backup), zeitplanSchritt(n.schedule), zweiterSchritt(n.second, richtetEin), ...(n.look ? [assistentSchritt(n.look)] : [])]
  const fertig = liste.filter(s => s.done).length
  const dran = richtetEin || !nochNeu() ? null : liste.find(s => !s.done)
  if (dran?.knopf) dran.knopf.className = `${dran.knopf.tagName === 'A' ? 'knopf ' : ''}primaer`
  box.replaceChildren(
    ...n.results.map(ergebnisZeile),
    el('div', { className: 'abschnitt-kopf' }, el('h3', { id: 'ue-schritte-titel' }, 'Nächste Schritte'),
      el('div', { className: 'aktion-liste' }, el('span', { className: 'zahl hinweis' }, `${fertig} von ${liste.length} erledigt`),
        knopf('Liste schließen', aktion(schliesseSchritte)))),
    el('ol', { className: 'ue-schritte', attrs: { 'aria-labelledby': 'ue-schritte-titel' } }, liste.map(s => el('li', { className: s.done ? 'fertig' : '', attrs: { 'data-schritt': s.name } },
      s.done ? symbol('gut') : el('span', { className: 'ue-offen', attrs: { 'aria-hidden': 'true' } }),
      el('div', {}, el('strong', {}, s.name, el('span', { className: 'sr-only' }, s.done ? ' (erledigt)' : ' (offen)')), el('p', { className: 'hinweis' }, s.text)),
      s.knopf ?? ''))))
  if (wo) fokusRetten(box.querySelector(`[data-schritt="${CSS.escape(wo)}"] :is(a.knopf, button)`) ?? $('#ue-schritte-titel'))
}

/** What the assistant moved for one account, with the way back */
function ergebnisZeile(e) {
  const runs = e.runs.map(runId => ({ account: e.account, runId }))
  const nurSichern = stand.konten?.accounts.find(k => k.name === e.account)?.method === 'backup'
  const zurueck = nichtSortiert(e.account) ? el('span', { className: 'hinweis' }, NUR_SORTIERT) : knopf('Rückgängig', aktion(() => macheLaeufeRueckgaengig(runs)), '')
  const nochmal = knopf('Anders sortieren', aktion(() => nochmalEinrichten(e.account)), '')
  return el('div', { className: 'ue-sortiert', attrs: { 'data-schritt': e.account } },
    el('p', {}, el('strong', {}, e.undone ? 'Rückgängig gemacht' : `${mails(e.moved)} sortiert`),
      el('span', { className: 'hinweis' }, !e.undone ? `${kontoName(e.account)}, ${wann(e.runs[0])}`
        : nurSichern ? `${kontoName(e.account)}: Die Mails liegen wieder im Posteingang. Das Postfach wird jetzt nur gesichert, sonst kämen sie beim nächsten Lauf wieder in ihre Ordner.`
          : `${kontoName(e.account)}: Die Mails liegen wieder im Posteingang.`)),
    el('div', { className: 'aktion-liste' }, e.undone ? nochmal : [knopf('Ansehen', guard(() => zeigeLaeufe(runs)), ''), zurueck]))
}

const hin = (href, text) => el('a', { className: 'knopf', href }, text)
const kontenNamen = () => (stand.konten?.accounts ?? []).map(k => k.display)
const und = liste => new Intl.ListFormat('de').format(liste)

const ersterSchritt = () => ({ name: 'Erstes Postfach', done: true, text: kontenNamen()[0] ?? 'Verbunden' })

function sichernSchritt(b) {
  const s = { name: 'Sichern', done: b.done }
  if (b.done) return { ...s, text: `Alle Postfächer sind gesichert${daten.backup.oldest ? `, zuletzt ${wann(daten.backup.oldest)}` : ''}.` }
  const was = b.accounts.length < daten.backup.accounts ? `${und(b.accounts.map(kontoName))} ${b.accounts.length === 1 ? 'ist' : 'sind'} noch nicht gesichert. Die Kopien liegen in ` : `Eine Kopie jeder Mail auf diesem ${SYSTEM.rechner}, in `
  const frei = !b.free ? '' : b.free < WENIG_FREI ? `. Dort sind nur noch ${groesse(b.free)} frei` : ` (${groesse(b.free)} frei)`
  return { ...s, text: [was, el('code', {}, b.dir), `${frei}. Auf dem Server wird nichts gelöscht. Los geht es mit „Jetzt synchronisieren“ oben.`] }
}

function zeitplanSchritt(z) {
  const h = daten.schedule.intervalHours
  const takt = wieOft(daten.schedule)
  const was = wasGeschieht(daten.schedule.does)
  const s = { name: 'Automatisch wiederholen', done: z.done }
  const tresor = 'Im Hintergrund kann Mail-Tools dein Master-Passwort nicht abfragen und den Tresor nicht öffnen.'
  if (z.done) {
    return { ...s, text: z.master ? `${takt}, solange Mail-Tools offen ist und du das Master-Passwort eingegeben hast. ${was} ${tresor}`
      : z.autostart.enabled ? `${takt}. ${was} Mail-Tools startet ${mitWindows}.` : `${takt}, solange Mail-Tools läuft. ${was}` }
  }
  if (!h) {
    return { ...s, knopf: hin('#postfaecher?automatik', 'Zeitplan einrichten'), text: ['Dann synchronisiert Mail-Tools von selbst, neue Mails zum Beispiel sofort. ',
      z.master ? `${tresor} Es geht also nur, solange es offen ist und du das Passwort eingegeben hast.` : `Dafür muss Mail-Tools laufen, am besten startet es ${mitWindows}.`] }
  }
  const an = knopf(MAC ? 'Bei der Anmeldung starten' : 'Mit Windows starten', aktion(async () => {
    await beschaeftigt(an, 'Richte ein …', () => api('/api/autostart', { method: 'PUT', body: { enabled: true } }))
    await lade()
    fokusRetten($('#ue-schritte-titel')) // the step is done, and its button gone
  }), '')
  return { ...s, text: `${takt}, aber nur, solange Mail-Tools läuft. Nach einem Neustart des ${SYSTEM.rechner}s wäre es aus. ${was}`, knopf: an }
}

function zweiterSchritt(z, richtetEin) {
  const s = { name: 'Zweites Postfach', done: z.done }
  if (z.done) return { ...s, text: und(kontenNamen().slice(1)) }
  if (richtetEin) return { ...s, text: 'Die Einrichtung läuft noch.' }
  return { ...s, text: 'Falls du noch ein Postfach hast: gleiche Ordner, gleiche Regeln.', knopf: hin('#einrichtung?konto=neu', 'Postfach hinzufügen') }
}

/** The built-in assistant looks at what is left. An agent of the user's own does the same, so the step is done with one, too */
function assistentSchritt(a) {
  const s = { name: 'Posteingang ansehen lassen', done: a.done }
  if (a.looked) return { ...s, text: `Der Assistent hat ihn angesehen, zuletzt ${wann(a.looked)}.` }
  if (a.done) return { ...s, text: `${a.agent} ist verbunden, letzter Aufruf ${wann(a.last)}.` }
  const was = 'Der Assistent schlägt Regeln für das vor, was liegen bleibt.'
  if (!a.ready) return { ...s, text: `${was} Das lohnt sich, sobald gesichert ist.` }
  const rest = a.inbox ? `Im Posteingang ${a.inbox === 1 ? 'liegt' : 'liegen'} noch ${mails(a.inbox)}. ` : ''
  return { ...s, knopf: hin('#assistent?was=posteingang', 'Zum Assistenten'),
    text: [`${rest}${was} Er braucht Claude Code oder Codex. `, 'Einen eigenen KI-Agenten verbindest du unter ', el('a', { href: '#einstellungen/programm?erster' }, 'Einstellungen › Programm'), '.'] }
}

async function schliesseSchritte() {
  const ungesichert = !daten.next.backup.done
  await api('/api/einrichtung', { method: 'PUT', body: { closed: true } })
  await lade()
  fokusRetten($('#ue-titel'))
  melde(`Die Liste ist geschlossen. Links im Menü findest du deine Postfächer mit dem Zeitplan und das Backup.${ungesichert ? ' Solange eines nicht gesichert ist, erinnert dich die Übersicht daran.' : ''}`)
}

// --- Braucht dich: every sender that waits for a decision, once. New ones whose mails were set aside (internal/server/unbestaetigt.go) until the
// owner says what they are, then those who write often without a rule. Below them the ones the owner does not want to see here.
const ZUERST = 5
const WEITERE = 20 // with every click
/** So many of n are shown: a single one more takes no more room than the button that would show it */
const soViele = (n, grenze) => (n > grenze + 1 ? grenze : n)
let grenze = ZUERST
let ausgeblendeteOffen = false

function zeigeBraucht(eingerichtet) {
  const box = $('#ue-braucht')
  const { unconfirmed: u, hidden } = daten
  const alle = wartende()
  if (!hidden.length) ausgeblendeteOffen = false
  box.hidden = !eingerichtet || !alle.length && !hidden.length
  if (box.hidden) return box.replaceChildren()
  const n = soViele(alle.length, grenze)
  const rest = alle.length - n
  box.replaceChildren(...(alle.length ? [
    el('div', { className: 'abschnitt-kopf' }, el('h3', { id: 'ue-br-titel' }, 'Braucht dich'),
      u.count ? mehrMenue('Mehr zu „Braucht dich“', () => [
        { text: 'Nicht Bestätigte ausblenden', hinweis: `${u.count === 1 ? 'Die Mail bleibt' : `Die ${mails(u.count)} bleiben`} im Ordner „${u.folder}“.`, tun: aktion(() => blendeAus(u)) }]) : ''),
    u.count ? el('p', { className: 'hinweis' }, `Mails neuer Absender, deren Herkunft nicht bestätigt ist, liegen im Ordner „${u.folder}“, bis du entscheidest.`) : '',
    el('ul', { className: 'ue-absender' }, alle.slice(0, n).map(absenderZeile)),
    rest ? el('div', { className: 'ue-mehr' },knopf(`${zahl(rest)} weitere anzeigen`, () => {
      grenze += WEITERE
      zeigeBraucht(true)
      fokusRetten($(`#ue-braucht .ue-absender > li:nth-child(${n + 1}) button`))
    })) : ''] : []),
  hidden.length ? ausgeblendete(hidden) : '')
}

/** Who and what about, why it is here, and what to do: at most two buttons, the rest in the menu */
function absenderZeile(a) {
  const wer = a.name || a.address
  const [art, warum, beiwerk] = !a.neu ? ['regeln', `${mails(a.n)}, keine Regel`, '']
    : a.own ? ['achtung', 'Fremde Mail mit deiner Adresse', '']
      : [a.failed ? 'achtung' : 'schild', a.failed ? 'Prüfung fehlgeschlagen' : 'Nicht bestätigt', `${a.address.slice(a.address.lastIndexOf('@') + 1)} · `]
  const worum = a.neu ? `${a.subject || '(ohne Betreff)'}${a.n > 1 ? ` (${mails(a.n)})` : ''}` : a.name ? a.address : ''
  return el('li', { attrs: { 'data-absender': a.address } },
    avatar(wer),
    el('div', { className: 'ue-wer' }, el('strong', { title: a.address }, wer), worum ? el('span', { className: 'unterzeile' }, worum) : ''),
    el('div', { className: 'ue-warum' }, el('span', { className: art === 'achtung' ? 'gefahr-text' : '' }, symbol(art), warum),
      el('span', { className: 'unterzeile' }, `${beiwerk}${und(a.accounts.map(kontoName))}`)),
    el('div', { className: 'aktion-liste' }, a.neu ? neuKnoepfe(a, wer) : oftKnoepfe(a, wer)))
}

const benannt = (k, text) => { k.setAttribute('aria-label', text); return k }

/** „Absender ist echt“ makes a rule for good, so looking comes before it; it stands below the mail, and here in the menu */
function neuKnoepfe(a, wer) {
  const ansehen = benannt(knopf('Ansehen', aktion(() => oeffneUnbestaetigt(a, genuine => entscheide(a, genuine))), ''), `Ansehen: ${wer}`)
  const tu = (k, genuine) => aktion(async () => {
    const danach = await beschaeftigt(k, 'Verschiebe …', () => entscheide(a, genuine))
    await danach()
  })
  const spam = benannt(knopf('Spam', () => tu(spam, false)()), `Spam: ${wer}`)
  return [ansehen, spam, mehrMenue(`Mehr zu ${wer}`, () => [
    { text: echtText(a), hinweis: a.own ? 'Ohne Regel, weil es deine eigene Adresse ist.' : 'Die Mails kommen in den Posteingang, neue bleiben auch dort.', tun: tu(ansehen, true) },
    alleMails(a)])]
}

const alleMails = a => ({ text: 'Alle Mails des Absenders', tun: guard(() => oeffneVonAbsender(a.address, suchen)) })

const oftKnoepfe = (a, wer) => [
  benannt(knopf('Ansehen', guard(() => oeffneVonAbsender(a.address, suchen)), ''), `Ansehen: ${wer}`),
  benannt(knopf('Regel anlegen', aktion(() => regelFuer(a)), ''), `Regel anlegen: ${wer}`),
  mehrMenue(`Mehr zu ${wer}`, () => [
    { text: 'Nicht mehr melden', hinweis: 'Sortiert wird wie bisher.', tun: aktion(() => setzeAbsender('ausblenden', { address: a.address, name: a.name })) },
    { text: 'Als Spam markieren', hinweis: 'Alle Mails dieser Adresse kommen ab dem nächsten Lauf in den Spam.', tun: aktion(() => alsSpam(a)) }])]

/** Moves the mails, in one account after the other. What it returns shows the result on the page, once the dialog that may lie over it is closed. */
async function entscheide(a, genuine) {
  const fertig = []
  while (a.accounts.length) {
    fertig.push(await api('/api/unbestaetigt', { method: 'POST', body: { account: a.accounts[0], address: a.address, genuine } }))
    a.accounts.shift() // if the next one fails, trying again goes on there
  }
  return () => entschieden(a, genuine, { moved: summe(fertig, 'moved'), folder: fertig.find(r => r.folder)?.folder, rule: fertig.some(r => r.rule) })
}

// --- „Vielleicht kein Spam“ (internal/server/keinspam.go): mails in spam that look genuine. Mail-Tools only says so, nothing moves by itself.
const ausSpam = () => (daten.maybeGenuine?.senders ?? []).map(a => ({ ...a, spam: true }))
let spamGrenze = ZUERST

function zeigeSpam(eingerichtet) {
  const box = $('#ue-spam')
  const alle = ausSpam()
  box.hidden = !eingerichtet || !alle.length
  if (box.hidden) return box.replaceChildren()
  const n = soViele(alle.length, spamGrenze)
  const { count } = daten.maybeGenuine
  box.replaceChildren(
    el('div', { className: 'abschnitt-kopf' }, el('h3', { id: 'ue-spam-titel' }, 'Vielleicht kein Spam')),
    el('p', { className: 'hinweis' }, `${mails(count)} ${alle.length === 1 ? 'eines Absenders' : `von ${zahl(alle.length)} Absendern`} ${count === 1 ? 'liegt' : 'liegen'} im Spam, ${count === 1 ? 'sieht' : 'sehen'} aber echt aus.`),
    el('ul', { className: 'ue-absender' }, alle.slice(0, n).map(spamZeile)),
    alle.length > n ? el('div', { className: 'ue-mehr' }, knopf(`${zahl(alle.length - n)} weitere anzeigen`, () => {
      spamGrenze += WEITERE
      zeigeSpam(true)
      fokusRetten($(`#ue-spam .ue-absender > li:nth-child(${n + 1}) button`))
    })) : '')
}

function spamZeile(a) {
  const wer = a.name || a.address
  const tu = (k, genuine) => aktion(async () => {
    const danach = await beschaeftigt(k, genuine ? 'Verschiebe …' : 'Merke …', () => entscheideSpam(a, genuine))
    await danach()
  })
  const echt = benannt(knopf('Ist echt', () => tu(echt, true)(), ''), `Ist echt: ${wer}`)
  const spam = benannt(knopf('Ist Spam', () => tu(spam, false)(), ''), `Ist Spam: ${wer}`)
  const ansehen = benannt(knopf('Ansehen', aktion(() => oeffneUnbestaetigt(a, genuine => entscheideSpam(a, genuine)))), `Ansehen: ${wer}`)
  return el('li', { attrs: { 'data-absender': a.address } },
    avatar(wer),
    el('div', { className: 'ue-wer' }, el('strong', { title: a.address }, wer), a.n > 1 ? el('span', { className: 'hinweis' }, ` · ${mails(a.n)}`) : '', el('span', { className: 'unterzeile' }, a.subject || '(ohne Betreff)')),
    el('div', { className: 'ue-warum' }, el('span', {}, symbol(a.network ? 'achtung' : 'haken'), a.network ? 'Gerät aus deinem Netz, nicht prüfbar' : 'Absender bekannt und bestätigt'),
      el('span', { className: 'unterzeile' }, und(a.accounts.map(kontoName)))),
    el('div', { className: 'aktion-liste' }, echt, spam, ansehen))
}

/** „Ist echt“ moves the mails, in one account after the other; „Ist Spam“ holds for all. What it returns shows the result, once the dialog is closed. */
async function entscheideSpam(a, genuine) {
  const post = body => api('/api/keinspam', { method: 'POST', body: { address: a.address, genuine, ...body } })
  const fertig = []
  if (!genuine) await post({})
  while (genuine && a.accounts.length) {
    fertig.push(await post({ account: a.accounts[0] }))
    a.accounts.shift() // if the next one fails, trying again goes on there
  }
  return async () => {
    const wer = a.name || a.address
    await ladeOhne(a.address, '#ue-spam')
    fokusRetten($('#ue-spam-titel') ?? $('#ue-titel'))
    const sage = (text) => { // this list is further down, the message at the top of the page
      melde(text)
      $('#meldung').scrollIntoView({ block: 'nearest', behavior: sanft() })
    }
    if (!genuine) return sage(`${wer} bleibt im Spam. Mail-Tools fragt nicht mehr nach diesem Absender.`)
    const moved = summe(fertig, 'moved')
    const ziele = [...new Set(fertig.flatMap(r => r.runs.map(x => x.folder)))].map(f => (/^inbox$/i.test(f) ? 'im Posteingang' : `in „${f}“`))
    sage([moved ? `${mails(moved)} von ${wer} ${moved === 1 ? 'liegt' : 'liegen'} jetzt ${und(ziele)}.` : `Von ${wer} lag nichts mehr im Spam, verschoben wurde nichts.`,
      'Mail-Tools sortiert diesen Absender nicht mehr in den Spam.', moved ? 'Rückgängig geht es unter „Postfächer“.' : ''].filter(Boolean).join(' '))
  }
}

/** Loads anew after a sender was decided on: the row folds up first, so that everybody sees which one is gone */
async function ladeOhne(address, wo = '#ue-braucht') {
  const zeile = $(`${wo} [data-absender="${CSS.escape(address)}"]`)
  const zu = zeile && !matchMedia('(prefers-reduced-motion: reduce)').matches && zeile.animate(
    [{ height: `${zeile.offsetHeight}px`, opacity: 1, overflow: 'hidden' }, { height: 0, paddingBlock: 0, opacity: 0, overflow: 'hidden' }], { duration: 240, easing: 'ease', fill: 'forwards' })
  if (zu) await zu.finished
  try {
    await lade()
  } finally {
    if (zu) zu.cancel() // still there: something of this sender waits after all
  }
}

async function entschieden(a, genuine, r) {
  const wer = a.name || a.address
  await ladeOhne(a.address)
  fokusRetten($('#ue-br-titel') ?? $('#ue-titel'))
  const teile = [r.moved ? `${mails(r.moved)} von ${wer} ${r.moved === 1 ? 'liegt' : 'liegen'} jetzt ${genuine ? 'im Posteingang' : `in „${r.folder}“`}.` : `Von ${wer} lag nichts mehr im Ordner, verschoben wurde nichts.`]
  if (genuine && r.rule) teile.push('Neue Mails dieser Adresse bleiben dort (eigene Regel unter „Regeln“).')
  if (r.moved) teile.push('Rückgängig geht es unter „Postfächer“.')
  melde(teile.join(' '))
}

async function blendeAus(u) {
  await api('/api/unbestaetigt/fertig', { method: 'POST', body: { upTo: u.upTo } })
  await lade()
  fokusRetten($('#ue-titel'))
  melde(`Ausgeblendet. Die Mails bleiben im Ordner „${u.folder}“.`)
}

function ausgeblendete(hidden) {
  const schalter = knopf(ausgeblendeteOffen ? 'Zuklappen' : 'Ansehen', () => {
    ausgeblendeteOffen = !ausgeblendeteOffen
    zeigeBraucht(true)
    $('#ue-ausgeblendete').focus()
  })
  schalter.id = 'ue-ausgeblendete'
  schalter.setAttribute('aria-expanded', ausgeblendeteOffen)
  return el('div', { className: 'ue-ausgeblendet' },
    el('p', {}, hidden.length === 1 ? 'Ein Absender wird nicht gemeldet.' : `${zahl(hidden.length)} Absender werden nicht gemeldet.`, ' ', schalter),
    ausgeblendeteOffen ? el('ul', { className: 'ue-absender' }, hidden.map(a => el('li', { attrs: { 'data-absender': a.address } },
      avatar(a.name || a.address),
      el('div', { className: 'ue-wer' }, el('strong', {}, a.name || a.address), a.name ? el('span', { className: 'unterzeile' }, a.address) : ''),
      el('div', { className: 'aktion-liste' }, knopf('Wieder melden', aktion(() => setzeAbsender('melden', { address: a.address }))))))) : '')
}

// --- What was sorted since the last look: the number, and where it went as one bar in the colours of the areas. „Ansehen“ is that look: it opens the
// mails and counts them as seen (sortieren.js).
let gezeigterBalken = '' // it grows only when there is something new in it
function zeigeSortiert() {
  const s = daten.sorted
  const balken = s.count ? bereichsBalken(s.folders) : ''
  if (balken && gezeigterBalken !== JSON.stringify(s.folders)) balken.classList.add('neu')
  gezeigterBalken = JSON.stringify(s.folders)
  $('#ue-sortiert').replaceChildren(
    el('p', { className: 'ue-neu', attrs: { role: 'status' } }, el('strong', {}, s.count ? `${mails(s.count)} sortiert` : 'Nichts Neues sortiert'),
      el('span', { className: 'hinweis' }, s.seenAt ? `seit du zuletzt nachgesehen hast (${wann(s.seenAt)})` : 'heute')),
    s.count ? benannt(knopf('Ansehen', guard(async () => {
      await zeigeSeit(s)
      if (!sichtbar('uebersicht')) return
      await lade() // they are seen
      fokusRetten($('#ue-titel'))
    }), ''), `Ansehen: ${mails(s.count)}, die sortiert wurden`) : el('a', { className: 'knopf leise', href: '#postfaecher?laeufe' }, 'Alle Läufe'), balken)
}

async function regelFuer(a) {
  if (!await oeffneRegel({ from: `${a.name ?? ''} <${a.address}>` })) return
  await ladeOhne(a.address) // the sender is dealt with, and its button gone
  fokusRetten($('#ue-titel'))
  melde('Regel gespeichert. Sie gilt ab dem nächsten Lauf.')
}

async function alsSpam(a) {
  const regel = await api('/api/absender/spam', { method: 'POST', body: { address: a.address } })
  await ladeOhne(a.address)
  fokusRetten($('#ue-titel'))
  melde(`${a.name || a.address} ist als Spam markiert. Der nächste Lauf verschiebt die Mails nach „${regel.folderPath}“. Zurücknehmen: die Regel unter „Regeln“ löschen.`)
  $('#meldung').scrollIntoView({ block: 'nearest', behavior: sanft() }) // nobody was asked, so it has to be seen
}

async function setzeAbsender(was, body) {
  await api(`/api/absender/${was}`, { method: 'POST', body })
  await ladeOhne(body.address)
  $('#ue-ausgeblendete')?.focus() // the button just pressed is gone
}

// --- A run by hand. What it is doing right now, by its step (internal/server/ablauf.go):
const GERADE = {
  sichern: 'Neue Mails werden gesichert', sortieren: 'Der Posteingang wird durchgesehen', verschieben: 'Mails kommen in ihre Ordner',
  spam: 'Neuer Spam wird durchgesehen', match: 'Backup und Postfach werden ganz abgeglichen',
}

function aktualisiereKnopf() {
  const k = $('#btn-kurz')
  k.disabled = belegt()
  const p = daten?.schedule
  k.textContent = laeuft('kurz') ? 'Läuft …' : 'Jetzt synchronisieren'
  if (!p) return
  k.title = $('#ue-hinweis').textContent = wasGeschieht(p.does)
  $('#ue-naechster').hidden = !p.intervalHours && !!daten.next // „Nächste Schritte“ says it
  $('#ue-naechster').replaceChildren(
    p.intervalHours ? (p.nextRunAt && new Date(p.nextRunAt) > Date.now() ? `Nächster Lauf von selbst: ${wann(p.nextRunAt)}. ` : 'Nächster Lauf von selbst: in Kürze. ') : 'Kein Zeitplan: Läufe starten nur von Hand. ',
    el('a', { href: '#postfaecher?automatik' }, p.intervalHours ? 'Zeitplan ändern' : 'Zeitplan einrichten'))
}

$('#btn-kurz').addEventListener('click', aktion(async () => {
  eigener = null
  $('#ue-ergebnis').replaceChildren()
  await starteKurz()
}))

// --- Was gerade laeuft
const balken = laufBalken('ue-lauf-titel')
$('#ue-balken').append(balken.element)
let balkenVon // the ID of the job it shows
function zeigeLauf() {
  const box = $('#ue-lauf')
  box.hidden = !belegt()
  if (!box.hidden && antwortLaeuft()) box.hidden = true // it stands where the question was, and the next question does not move away from under the mouse
  if (box.hidden) return
  const kurz = laeuft('kurz') ? stand.kurz : null
  const sichert = laeuft('sichern')
  const sortiert = laeuft('sortieren')
  const job = sichert ? stand.sichern : sortiert ? stand.sortieren : laeuft('nachsortieren') ? stand.nachsortieren : laeuft('abgleichen') ? stand.abgleichen : laeuft('uebertragen') ? stand.uebertragen : stand.wiederherstellen
  $('#ue-lauf-titel').textContent = kurz ? GERADE[kurz.step] ?? GERADE.sichern
    : sichert ? (job.agent ? `${job.agent} holt neue Mails` : 'Sicherung läuft')
      : sortiert ? (job.agent ? `Probelauf für ${job.agent} läuft` : job.setup ? 'Die Einrichtung läuft weiter' : job.draft ? 'Der Regel-Entwurf ist in Arbeit' : 'Sortieren läuft') : laeuft('nachsortieren') ? 'Das Backup wird sortiert'
      : laeuft('abgleichen') ? 'Das Backup wird mit dem Postfach abgeglichen'
      : laeuft('uebertragen') ? job.kind === 'check' ? 'Zwei Postfächer werden verglichen' : 'Mails werden in ein anderes Postfach übertragen'
      : job?.kind === 'check' ? 'Es wird geprüft, welche Mails auf dem Server fehlen' : 'Mails werden auf dem Server wiederhergestellt'
  const c = job?.current
  if (balkenVon !== job?.id) balken.inbox.leere()
  balkenVon = job?.id
  balken.zeige(sortiert && !sichert ? job : { progress: sichert ? c?.mail && { total: c.mail.total, done: c.mail.index }
    : laeuft('wiederherstellen') || laeuft('uebertragen') || laeuft('abgleichen') && job.progress ? job : c })
  const s = Math.max(0, Math.floor((Date.now() - new Date((kurz ?? job).startedAt ?? Date.now()).getTime()) / 1000))
  $('#ue-lauf-text').textContent = `Läuft seit ${dauer(s)}. ${sichert ? `${sicherungText(job)}.` : !sortiert ? '' : job.folders?.some(o => o.moved) ? `${wieWeit(job.folders)}.` : job.log?.at(-1) ?? ''}`
  const hinweis = job && (sichert || sortiert || laeuft('abgleichen') && job.phase || laeuft('wiederherstellen') || laeuft('uebertragen')) ? tresorHinweis(job) : ''
  $('#ue-tresor').textContent = hinweis
  $('#ue-tresor').hidden = !hinweis
  $('#ue-abbrechen').hidden = !kurz
  $('#ue-lauf-ansehen').href = job?.setup ? '#einrichtung' : job?.draft ? '#sortieren/entwurf' : laeuft('uebertragen') ? '#postfaecher?uebertragen' : laeuft('abgleichen') ? '#postfaecher?abgleich' : laeuft('nachsortieren') ? '#postfaecher?laeufe' : laeuft('wiederherstellen') ? '#archiv/backup' : '#postfaecher'
}
setInterval(() => { if (sichtbar('uebersicht') && belegt()) zeigeLauf() }, 1000)

let warBelegt = false
beiStand((teil) => {
  if (teil === 'konten') { gezeigt = ''; if (daten && sichtbar('uebersicht')) guard(lade)(); return }
  if (belegt() && !warBelegt) Object.assign($('#ue-abbrechen'), { disabled: false, textContent: 'Abbrechen' })
  zeigeLauf()
  aktualisiereKnopf()
  if (warBelegt && !belegt() && sichtbar('uebersicht')) guard(lade)()
  warBelegt = belegt()
})
$('#ue-abbrechen').addEventListener('click', guard(async () => {
  await beschaeftigt($('#ue-abbrechen'), 'Breche ab …', () => api('/api/kurz/cancel', { method: 'POST' }))
  Object.assign($('#ue-abbrechen'), { disabled: true, textContent: 'Wird abgebrochen …' })
}))

// --- The run that just ended
const laufRuns = l => (l.sort ?? []).filter(k => k.runId).map(k => ({ account: k.account, runId: k.runId }))
const fehlerText = f => `${f.account ? `${kontoName(f.account)}: ` : ''}${f.text}`
/** How far the run was undone (each account on its own), empty if it was not */
function rueckgaengig(l) {
  const n = summe((l.sort ?? []).filter(k => k.undone), 'moved')
  return !n ? '' : n === summe(l.sort, 'moved') ? 'rückgängig gemacht' : `davon ${zahl(n)} rückgängig gemacht`
}

nachKurz((kj) => { eigener = kj; gezeigt = ''; if (sichtbar('uebersicht')) guard(lade)() })

/** The result of the run that just ended, with the way to undo it, until the owner puts it away or starts the next one */
function zeigeErgebnis() {
  const box = $('#ue-ergebnis')
  if (!eigener) return box.replaceChildren()
  const l = daten.runs.find(x => x.id === eigener.id)
  const zeile = (art, ...was) => box.replaceChildren(el('div', { className: `ergebnis hinweis-zeile ${art}` }, el('div', {}, was), knopf('Ausblenden', () => {
    eigener = null
    box.replaceChildren()
    fokusRetten($('#ue-titel'))
  }, 'leise')))
  if (!l) return zeile(eigener.problem ? 'fehler' : 'ok', el('p', {}, eigener.message ?? ''))
  const moved = summe(l.sort, 'moved')
  const imBackup = summe(l.resort, 'moved') // by the full match
  const sicher = (l.backup ?? []).filter(k => k.status === 'ok').length
  // What the steps did, in their order; what a cancelled run did not get to is not said
  const eines = l.only && (sicher ? `${kontoName(l.only)} gesichert` : `${kontoName(l.only)} nicht gesichert`)
  const teile = [l.backup?.length && (eines || `${kontenSatz(sicher, l.backup.length)} gesichert`), einsortiert(l.backup),
    l.sort && eigener.steps?.server && (moved ? `${mails(moved)} auf dem Server verschoben` : 'auf dem Server nichts zu verschieben'),
    imBackup && `beim Abgleich ${mails(imBackup)} im Backup verschoben`, geloeschtText(l.deleted)].filter(Boolean)
  const wort = { cancelled: 'Abgebrochen', error: 'Nicht fertig geworden' }[l.status] ?? 'Fertig'
  const art = l.status === 'error' ? 'fehler' : l.errors?.length || l.status === 'cancelled' ? 'teil' : 'ok'
  zeile(art,
    el('p', {}, el('strong', {}, `${wort}${teile.length ? `: ${teile.join(', ')}` : ''}.`)),
    l.errors?.length ? el('ul', {}, l.errors.map(f => el('li', {}, fehlerText(f)))) : '',
    moved ? el('p', {}, rueckgaengig(l) ? `Verschoben: ${rueckgaengig(l)}. ` : '',
      knopf(rueckgaengig(l) ? 'Mails ansehen' : 'Mails ansehen oder rückgängig machen', guard(() => zeigeLaeufe(laufRuns(l))))) : '')
}

// The answers to the questions of the full match turn into what becomes of them (abgleichfrage.js)
beiAntworten(() => {
  if (!daten) return
  daten.matches = offeneFragen(daten.matches)
  if (!sichtbar('uebersicht')) return
  const eingerichtet = daten.vault && daten.accounts > 0
  if (eingerichtet) zeigeStatus(true)
  zeigeAbgleichFragen(eingerichtet ? daten.matches : [], lade)
  zeigeLauf()
})
nachAntwort(() => { if (sichtbar('uebersicht')) guard(lade)() })

beimZeigen('uebersicht', () => { vergissFertige(); vergissAbgelaufen(); gezeigt = ''; zeigeLauf(); guard(lade)() })
// Tray, schedule and the search index change it too
setInterval(() => { if (sichtbar('uebersicht') && !document.hidden && !belegt() && !menueOffen()) lade({ abfrage: true }).catch(() => {}) }, 10_000)
