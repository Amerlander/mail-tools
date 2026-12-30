// The assistant for a new installation: connect one or several mailboxes and choose the method of each, then either the AI suggests folders and rules for all of
// them (it goes on on its page and on that of the draft, with a strip above them), or by hand for each: look at it, choose what is sorted, preview, move, undo.
// Where only the backup is sorted, it ends with the preview, and where nothing is, there is nothing to go through. The server (internal/server/einrichtung.go)
// knows how far it is, so it can be left after every step. By hand all numbers come from one count, a dry run with every rule group on; the ticks only decide
// which of its mails are shown and moved.
import {
  $, el, api, melde, guard, aktion, beschaeftigt, bestaetige, stand, setzeStand, tresorHinweis, knopf, speicher, zahl, mails, dauer, fokusRetten, ohneMessageId, SPRACHE, sprich,
} from './gemeinsam.js'
import { beimZeigen, geheZu, merkeAngaben, sichtbar } from './navigation.js'
import { KENNST_DU, absender, ausgeschaltet, avatar, inboxBalken, ladeOrdnerBilder, laufBalken, ordnerMarke, ordnerSymbol, vorgeschlagen, wartet, wartetNoch } from './bausteine.js'
import { mailListen, nachOrdner } from './mailliste.js'
import { korrekturFeld } from './korrektur.js'
import { oeffneOrdnerwahl } from './ordnerwahl.js'
import { ladeKonten } from './konten.js'
import { METHODEN } from './methode.js'
import { pruefungBlatt } from './absenderpruefung.js'
import { SYSTEM } from './system.js'
import {
  abhilfe, arbeitet, beiGespraech, bereitschaft, folgeGespraech, gespraech, hindernisText, hindernisTitel, ladeGespraech, merkeHindernis, programm, programmWahl, pruefeBereitschaft, setzeGespraech,
  texteHinweis, vergissBereitschaft, wasWohin,
} from './gespraech.js'

const ADRESSE = 'mt-einrichtung-adresse' // typed before the assistant was left
const WEG = 'mt-einrichtung-weg' // the mails unticked in the preview, with their count
const SCHRITTE = 4

let st = null // GET /api/einrichtung
let zahlen = null // GET /api/einrichtung/zahlen for st.dryRunId
let laufend = null // the job this page follows: { job, ziel (step after a count), felder (its elements) }
let rest = false // after a move that was broken off: sort what is left, instead of showing what was moved
let schutz = null // GET /api/einrichtung/schutz
let neuesKonto = false // connecting a further account (#einrichtung?konto=neu, or before the way is chosen); the server knows of it once it is connected

/** Where the assistant stands, for the overview; null before the start */
export const einrichtungStand = () => st
export async function ladeEinrichtung(options) {
  st = await api('/api/einrichtung', options)
  return st
}
const merke = async (was) => { st = await api('/api/einrichtung', { method: 'PUT', body: was }) }

/** Before the navigation starts: a new installation opens with the assistant, unless it was left */
export async function starteEinrichtung() {
  await ladeEinrichtung()
  if (st.open && !st.left && !location.hash) history.replaceState(null, '', '#einrichtung')
}

beimZeigen('einrichtung', guard(async (params) => {
  await ladeEinrichtung()
  neuesKonto = params.get('konto') === 'neu' && st.more
  if (!st.open && !neuesKonto) return location.replace('#uebersicht')
  if (st.left && !neuesKonto) await merke({ left: false })
  await zeige()
}))
// The way for a further account beside the form that asks for everything, for those who began with the assistant
beimZeigen('postfaecher', () => { $('#neu-assistent').hidden = !st?.more })

// Only at the very beginning; later under „Einstellungen › Programm“. The languages are keys here, because a quoted 'de' is the locale of
// lists and sorting: the English page gets 'en' in its place.
const SPRACHEN = { de: 'Deutsch', en: 'English' }
const ANDERE = Object.keys(SPRACHEN).find(s => s !== SPRACHE)
$('#er-sprache').lang = ANDERE
$('#er-sprache').textContent = SPRACHEN[ANDERE]
$('#er-sprache').addEventListener('click', aktion(() => sprich(ANDERE)))

$('#er-spaeter').addEventListener('click', aktion(async () => {
  if (neuesKonto) { // nothing is entered yet, so there is nothing to go on with
    $('#er-form')?.remove()
    speicher.set(ADRESSE, null)
    neuesKonto = false
    return st.open ? zeige() : geheZu('uebersicht')
  }
  if (vonHand() && st.step === 'moved' && !uebrig()) await merke({ done: true })
  if (st.open) await merke({ left: true })
  await ladeKonten()
  geheZu('uebersicht')
}))

/** From the overview, after undoing what the assistant moved: choose again */
export async function nochmalEinrichten(konto) {
  await merke({ again: konto })
  geheZu('einrichtung')
}

/** Mails the last move did not get to */
const uebrig = () => { const l = st.runs.at(-1); return l ? l.planned - l.moved : 0 }

const vonHand = () => !!st.account && st.way === 'self'
/** Of the current mailbox */
const methode = () => st.accounts.find(k => k.name === st.account.name)?.method ?? 'sort-server'
/** Mail-Tools files its mails in the backup only, so the assistant moves none */
const nurImBackup = () => methode() === 'sort-backup'

async function zeige() {
  if (neuesKonto) return zeigeVerbinden()
  if (laufend) return zeigeLauf()
  if (st.jobId && st.way !== 'ai') return folge(await api('/api/sorter/job'), st.step)
  if (!st.account) return zeigeVerbinden()
  const fragt = st.accounts.find(k => !k.asked)
  if (fragt && !st.jobId) return zeigeMethode(fragt)
  if (st.way === 'ai') return location.replace(st.ai === 'talk' ? '#assistent' : '#sortieren/entwurf')
  if (st.way === 'choose') return zeigeWahl()
  if (st.step === 'moved' && !rest) return zeigeVerschoben()
  if (st.undone && !st.dryRunId) return zeigeZurueck()
  if (methode() === 'backup') return fertig(GESICHERT)
  return mitZahlen(st.step === 'moved' ? 'suggest' : st.step)
}

/** Puts a page into the frame. schritt 1 to 4, 0: beside the way; breit: for lists of mails to choose from; ende: nothing is left to go on with */
function seite(titel, schritt, inhalt, { breit = false, ende = false } = {}) {
  const eins = !neuesKonto && vonHand() && st.accounts.every(k => k.asked) && (st.accounts.length > 1 || st.like) // of several: which one
  $('#er-schritt').textContent = [schritt ? `Schritt ${schritt} von ${SCHRITTE}` : '', eins ? st.account.display : ''].filter(Boolean).join(' · ')
  $('#er-titel').textContent = titel
  $('#er-spaeter').textContent = neuesKonto ? 'Abbrechen' : 'Später weiter'
  $('#er-spaeter').hidden = !neuesKonto && (ende || !st.open)
  $('#er-sprache').hidden = neuesKonto || !!st.accounts?.length || !!st.account
  $('#er-seite').className = breit ? 'breit' : ''
  $('#er-seite').replaceChildren(...inhalt.filter(Boolean))
  if (!sichtbar('einrichtung')) return
  $('#kopf-titel').textContent = 'Einrichtung'
  document.title = 'Einrichtung · Mail-Tools'
  window.scrollTo(0, 0)
  fokusRetten($('#er-titel'))
}

const absatz = (text, className = 'hinweis') => el('p', { className }, text)
/** What to do: one after the other, or ways to choose from */
const schritte = (liste, wahl = false) => el(wahl ? 'ul' : 'ol', {}, liste.map(s => el('li', {}, s)))
const nachAussen = (href, text) => el('a', { href, target: '_blank', rel: 'noopener noreferrer' }, text)

/** Done with this account: on to the next one, or to the overview with a sentence that says how it went */
async function fertig(text) {
  await merke({ done: true })
  await weiter(text)
}
async function weiter(text) {
  await ladeKonten()
  if (st.open) return zeige()
  geheZu('uebersicht')
  if (text) melde(text)
}
/** The button for it. gemerkt: the server knows already that this account is done */
const naechstes = (klasse, gemerkt = false) => {
  const n = st.accounts[gemerkt ? 0 : 1]
  return knopf(n ? `Weiter mit ${n.display}` : 'Zur Übersicht', aktion(() => (gemerkt ? weiter('') : fertig(''))), klasse)
}
const GESICHERT = 'Eingerichtet. Mail-Tools sichert dein Postfach und lässt es, wie es ist.'
/** The method was chosen before anything was to be seen, so there is a way back from it */
const dochNurSichern = () => knopf('Doch nur sichern', aktion(async () => {
  await merke({ method: 'backup', done: true })
  await weiter(GESICHERT)
}))
/** The same with the AI, which sets up all mailboxes at once: the rules apply already, the mails stay */
export const ohneVerschieben = () => knopf('Doch nur sichern', aktion(async () => {
  await merke({ method: 'backup', done: true, all: true })
  zeigeStreifen()
  await weiter(GESICHERT)
}), '')
/** After what the switch for new senders does, on both ways: without a backup nobody is known yet */
export const ERST_BACKUP = ' Los geht es nach dem ersten Backup, denn daraus lernt Mail-Tools, wen du schon kennst.'

// --- Step 1: connect
const SCHUTZ = {
  hello: { mit: 'Windows Hello', name: 'Windows Hello', text: 'Windows fragt einmal pro Programmstart nach PIN, Gesicht oder Finger.' },
  dpapi: { mit: 'deinem Windows-Konto', name: 'Windows-Konto', text: 'Mail-Tools fragt nie. Wer an diesem Windows-Konto angemeldet ist, kommt an das Passwort.' },
  touchid: { mit: 'Touch ID oder deinem Mac-Passwort', name: 'Touch ID oder Mac-Passwort', text: 'Der Mac fragt einmal pro Programmstart.' },
  keychain: { mit: 'deinem Schlüsselbund', name: 'Schlüsselbund', text: 'Mail-Tools fragt nie, nur nach einem Update fragt der Mac einmal. Wer an diesem Mac angemeldet ist, kommt an das Passwort.' },
  master: { mit: 'einem Master-Passwort', name: 'Master-Passwort', text: 'Du denkst dir eins aus. Mail-Tools fragt es einmal pro Programmstart in einem eigenen Fenster ab, nicht hier im Browser. Im Hintergrund geht das nicht.' },
}
const istAdresse = s => /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(s)

function zeigeVerbinden() {
  if ($('#er-form')) return // left and come back: what was typed is still there
  const user = el('input', { id: 'er-user', type: 'email', autocomplete: 'off', spellcheck: false, placeholder: 'name@beispiel.de', value: speicher.get(ADRESSE) ?? '', attrs: { 'aria-describedby': 'er-server' } })
  const gefunden = el('p', { id: 'er-server', className: 'feld-hinweis', attrs: { 'aria-live': 'polite' } })
  const anbieter = el('div', { id: 'er-anbieter', attrs: { 'aria-live': 'polite' } })
  const host = el('input', { id: 'er-host', type: 'text', autocomplete: 'off', spellcheck: false, placeholder: 'imap.beispiel.de' })
  const port = el('input', { id: 'er-port', type: 'number', value: '993', min: 1, max: 65535 })
  const server = el('details', { className: 'er-eigener' }, el('summary', {}, 'Mailserver selbst eintragen'),
    el('div', { className: 'zeile' }, el('label', { className: 'er-host' }, 'IMAP-Server', host), el('label', {}, 'Port', port)))
  const passwort = el('input', { id: 'er-passwort', type: 'password', autocomplete: 'off', attrs: { 'aria-describedby': 'er-schutz' } })
  const schutzZeile = el('p', { id: 'er-schutz', className: 'feld-hinweis' })
  const wahl = el('fieldset', { id: 'er-schutzwahl', hidden: true })
  const ok = el('button', { type: 'submit', className: 'primaer' }, 'Verbinden')
  const lage = el('p', { className: 'hinweis', attrs: { role: 'status' } })
  const fehler = el('div', { id: 'er-fehler', className: 'ergebnis fehler', hidden: true, attrs: { role: 'alert' } })
  const zugang = el('div', { className: 'er-zugang' },
    el('div', {}, el('label', {}, 'Passwort', passwort), schutzZeile, wahl), server, fehler, el('div', { className: 'knopf-zeile' }, ok, lage))
  const form = el('form', { id: 'er-form', className: 'blatt', noValidate: true },
    el('div', {}, el('label', {}, 'E-Mail-Adresse', user), gefunden), anbieter, zugang)

  seite(neuesKonto ? 'Weiteres Postfach verbinden' : 'Postfach verbinden', 1, [absatz(neuesKonto
    ? 'Es geht wie beim ersten. Auch hier wird nichts ohne deinen Klick verschoben oder gelöscht.'
    : 'Mail-Tools sieht sich zuerst nur um. Nichts wird ohne deinen Klick verschoben oder gelöscht.', ''), form])
  user.focus({ preventScroll: true })

  // --- The server and what its provider wants, before the password is typed
  let suche = null // { user, ende, abbruch }: the search for the address
  let vonHand = false
  const vergiss = () => { suche?.abbruch.abort(); suche = null }

  let anbieterVon = null // what is known of the provider of this address
  function zeigeAnbieter(p, oauth) {
    anbieterVon = p
    zugang.hidden = !!p?.blocked
    if (!p && !oauth) return anbieter.replaceChildren()
    if (!p) {
      return anbieter.replaceChildren(el('div', { className: 'ergebnis teil' }, el('p', {}, el('strong', {}, 'Dieser Anbieter lässt Programme vielleicht nur über eine eigene Anmeldung herein, die Mail-Tools nicht beherrscht.')),
        el('p', {}, 'Mit einem „App-Passwort“ aus seinen Sicherheitseinstellungen klappt es oft trotzdem.')))
    }
    anbieter.replaceChildren(el('div', { className: `ergebnis${p.blocked ? ' teil' : ''}` },
      el('p', {}, el('strong', {}, p.blocked ? `Mit ${p.name} geht es noch nicht. ` : '', p.need)),
      p.blocked ? el('p', {}, 'Was du tun kannst:') : '',
      schritte(p.steps, p.blocked),
      p.link ? el('p', {}, nachAussen(p.link, `Seite von ${p.name} öffnen`)) : '',
      p.blocked ? el('p', {}, knopf('Andere Adresse eintragen', () => user.select(), '')) : ''))
    if (p.blocked) fokusRetten(anbieter.querySelector('button')) // Tab had led to the password, which is gone
  }

  function sucheServer() {
    const adresse = user.value.trim()
    if (suche?.user === adresse) return suche.ende
    vergiss()
    const diese = suche = { user: adresse, abbruch: new AbortController() }
    gefunden.className = 'feld-hinweis'
    gefunden.textContent = 'Suche den Mailserver …'
    host.value = ''
    port.value = 993
    const fertigGesucht = (r) => {
      if (suche !== diese) return false
      if (!r.ok) {
        gefunden.className = 'feld-hinweis warnung'
        gefunden.textContent = `${r.error} Unten kannst du ihn selbst eintragen.`
        server.open = true
        zeigeAnbieter(null)
        suche = null // tried again with the next „Verbinden“
        return false
      }
      host.value = r.host
      port.value = r.port
      server.open = false
      gefunden.className = `feld-hinweis${r.provider?.blocked ? '' : ' ok'}`
      gefunden.textContent = r.provider?.blocked ? '' : `Mailserver gefunden: ${r.host}`
      zeigeAnbieter(r.provider, r.oauth)
      if (document.activeElement === document.body) fokusRetten(passwort) // Tab had led into the note of the address before
      return true
    }
    diese.ende = api('/api/einrichtung/server', { method: 'POST', body: { user: adresse }, signal: diese.abbruch.signal })
      .then(fertigGesucht, e => fertigGesucht({ ok: false, error: e.message }))
    return diese.ende
  }

  const falsch = (feld, text) => {
    fehler.replaceChildren(el('p', {}, el('strong', {}, text)))
    fehler.hidden = false
    zugang.hidden = false
    markiere(feld)
  }
  function markiere(feld) {
    feld.setAttribute('aria-invalid', 'true')
    feld.addEventListener('input', () => feld.removeAttribute('aria-invalid'), { once: true })
    if (server.contains(feld)) server.open = true
    feld.focus()
  }

  user.addEventListener('input', () => { fehler.hidden = true })
  user.addEventListener('change', () => {
    speicher.set(ADRESSE, user.value.trim() || null)
    if (istAdresse(user.value.trim()) && !vonHand) sucheServer()
  })
  host.addEventListener('input', () => { vergiss(); vonHand = !!host.value.trim(); gefunden.textContent = '' })
  if (istAdresse(user.value)) sucheServer()

  // --- How the password is kept
  let modus = null
  function zeigeSchutz() {
    if (!modus) { schutzZeile.textContent = `Bleibt verschlüsselt auf diesem ${SYSTEM.rechner}.`; return }
    const ohneHello = schutz.windows && !schutz.modes.includes('hello')
    schutzZeile.replaceChildren(`Bleibt verschlüsselt auf diesem ${SYSTEM.rechner}, geschützt mit ${SCHUTZ[modus].mit}${ohneHello && modus === 'dpapi' ? ', weil Windows Hello hier nicht eingerichtet ist' : ''}. `)
    if (schutz.exists) return
    const aendern = knopf('Ändern', () => { wahl.hidden = !wahl.hidden; aendern.setAttribute('aria-expanded', !wahl.hidden) })
    aendern.setAttribute('aria-expanded', !wahl.hidden)
    schutzZeile.append(aendern)
    const punkt = (m) => {
      const radio = el('input', { type: 'radio', name: 'er-schutzart', value: m, checked: m === modus })
      radio.addEventListener('change', () => { modus = m; zeigeSchutz(); wahl.querySelector(`[value=${m}]`).focus() })
      return el('label', { className: 'haken' }, radio, el('span', {}, el('strong', {}, SCHUTZ[m].name), m === schutz.modes[0] ? ' (empfohlen)' : '', el('span', { className: 'unterzeile' }, SCHUTZ[m].text)))
    }
    wahl.replaceChildren(el('legend', {}, 'Schutz für das Passwort'), ...schutz.modes.map(punkt),
      ohneHello ? el('p', { className: 'hinweis' }, 'Windows Hello fragt nach PIN, Gesicht oder Finger. Dafür braucht dieser PC zuerst eine PIN: in den Windows-Einstellungen unter „Konten › Anmeldeoptionen“. ',
        knopf('Noch einmal prüfen', guard(async () => { await ladeSchutz(); wahl.querySelector('input:checked')?.focus() }))) : '')
  }
  async function ladeSchutz(bevorzugt) {
    schutz = await api('/api/einrichtung/schutz')
    modus = schutz.modes.includes(bevorzugt) ? bevorzugt : schutz.mode
    zeigeSchutz()
  }
  zeigeSchutz()
  const schutzDa = ladeSchutz().catch(() => {}) // the server says it again when the password is saved

  function zeigeFehler(e) {
    const a = e.antwort ?? {}
    fehler.replaceChildren(el('p', {}, el('strong', {}, e.message)), a.steps?.length ? schritte(a.steps, a.reason.startsWith('hello') || a.reason === 'auth' && !anbieterVon) : '',
      a.reason === 'server' ? el('p', {}, `Prüfe Adresse, Server und Port, oder ob dieser ${SYSTEM.rechner} gerade im Internet ist.`) : '',
      a.link ? el('p', {}, nachAussen(a.link, 'Seite des Anbieters öffnen')) : '')
    fehler.hidden = false
    if (a.reason === 'blocked') return sucheServer()
    if (a.reason === 'hello-missing' || a.reason === 'hello-canceled' || a.reason === 'vault') {
      wahl.hidden = false
      if (a.reason === 'hello-missing' && schutz) { // Windows only says it now: from here on without it
        schutz.modes = schutz.modes.filter(m => m !== 'hello')
        modus = schutz.modes[0]
      }
      zeigeSchutz()
      return fokusRetten(ok)
    }
    const feld = { user, host, port, password: passwort }[e.field]
    if (feld) markiere(feld)
    else fokusRetten(ok)
  }

  form.addEventListener('submit', guard(async (ev) => {
    ev.preventDefault()
    if (ok.disabled) return
    melde('')
    fehler.hidden = true
    if (!istAdresse(user.value.trim())) return falsch(user, 'Bitte deine E-Mail-Adresse eintragen, zum Beispiel name@beispiel.de.')
    if (!host.value.trim()) await sucheServer()
    if (zugang.hidden) return
    if (!host.value.trim()) return falsch(host, 'Der Mailserver fehlt noch. Er steht in der Hilfe deines Anbieters, meist als „IMAP-Server“.')
    if (!passwort.value) return falsch(passwort, 'Bitte das Passwort eintragen.')
    await schutzDa
    const wartet = setTimeout(() => {
      lage.textContent = { hello: 'Windows Hello fragt vielleicht gerade. Das Fenster liegt evtl. hinter dem Browser (Alt+Tab).',
        touchid: 'Der Mac fragt vielleicht gerade nach Touch ID oder dem Passwort. Das Fenster liegt evtl. hinter dem Browser.',
        master: 'Das Master-Passwort legst du in einem eigenen Fenster fest. Es liegt evtl. hinter dem Browser (Alt+Tab).' }[modus] ?? 'Der Mailserver lässt sich Zeit …'
    }, 3000)
    try {
      st = await beschaeftigt(ok, 'Verbinde …', () => api('/api/einrichtung/verbinden', { method: 'POST',
        body: { user: user.value.trim(), host: host.value.trim(), port: port.value, password: passwort.value, mode: modus ?? SYSTEM.schutz, another: neuesKonto } }))
    } catch (e) {
      if (!e.status || e.status === 401 || e.status >= 500) throw e
      return zeigeFehler(e)
    } finally {
      clearTimeout(wartet)
      lage.textContent = ''
    }
    passwort.value = ''
    speicher.set(ADRESSE, null)
    form.remove()
    neuesKonto = false
    if (sichtbar('einrichtung')) merkeAngaben('') // without „konto=neu“: reloading goes on with this account
    await Promise.all([ladeKonten(), ladeOrdnerBilder().catch(() => {})])
    await zeige()
  }))
}

// --- Connected: what is to happen with this mailbox. k: one of st.accounts; the answer applies at once, but no run sorts there until the setup is done
function zeigeMethode(k) {
  const vor = k.asked ? k.method : st.suggest
  const radios = Object.entries(METHODEN).map(([m, { name, text }]) => {
    const radio = el('input', { type: 'radio', name: 'er-methode', id: `er-m-${m}`, value: m, checked: m === vor, autocomplete: 'off', attrs: { 'aria-describedby': `er-m-${m}-text` } })
    return { m, radio, element: el('div', { className: 'me-methode' }, el('label', { className: 'haken' }, radio, el('span', {}, el('strong', {}, name), el('span', { className: 'unterzeile', id: `er-m-${m}-text` }, text)))) }
  })
  const weiterKnopf = knopf('Weiter', aktion(async () => {
    const { m } = radios.find(r => r.radio.checked)
    const vorbei = m === 'backup' && vonHand() && k.name === st.account.name // asked in the middle of the setup: nothing is left to go through
    await merke({ method: m, account: k.name, ...(vorbei ? { done: true } : {}) })
    await weiter(vorbei ? GESICHERT : '')
  }), 'primaer')
  seite('Was soll mit diesem Postfach geschehen?', 1, [
    absatz([el('strong', {}, k.display), ' ist verbunden. Gesichert wird es in jedem Fall. Du entscheidest, ob es auch sortiert wird.'], ''),
    el('fieldset', { className: 'blatt er-methoden' }, el('legend', { className: 'sr-only' }, `Methode für ${k.display}`), radios.map(r => r.element)),
    absatz('Verschoben wird nichts, bevor du es gesehen hast. Unter „Postfächer“ kannst du es jederzeit ändern.'),
    el('div', { className: 'knopf-zeile' }, weiterKnopf, k.asked ? knopf('Abbrechen', aktion(zeige), '') : '')])
}

// --- One more, or how to go on
async function zeigeWahl() {
  const n = st.accounts.length
  const nurSichern = st.accounts.every(k => k.method === 'backup')
  const ki = el('div', { id: 'er-ki' })
  const texte = el('input', { type: 'checkbox', id: 'er-texte', attrs: { 'aria-describedby': 'er-texte-hinweis' } })
  const selbst = knopf(nurSichern ? 'Zur Übersicht' : 'Selbst einrichten', aktion(async () => { await merke({ way: 'self' }); await weiter('') }), '')
  const selbstBlatt = el('div', { className: 'blatt' }, el('h3', {}, nurSichern ? 'Fertig eingerichtet' : 'Selbst einrichten'),
    el('p', { className: 'lesebreite' }, nurSichern ? `Mail-Tools sichert ${n === 1 ? 'dein Postfach und lässt es, wie es ist' : 'deine Postfächer und lässt sie, wie sie sind'}. Die erste Sicherung startest du auf der Übersicht.`
      : `${n === 1 ? 'Mail-Tools zeigt dir' : 'Mail-Tools geht ein Postfach nach dem anderen mit dir durch und zeigt'}, was im Posteingang liegt. Du hakst an, was sortiert wird, und siehst jede Mail vorher. Ohne KI, alles bleibt auf diesem ${SYSTEM.rechner}.`),
    el('div', { className: 'aktion-block' }, selbst))
  const wege = el('div', { id: 'er-wege' }, ...(nurSichern ? [selbstBlatt, ki] : [ki, selbstBlatt]))

  seite(n === 1 ? 'Dein Postfach ist verbunden' : `${zahl(n)} Postfächer verbunden`, 1, [
    el('div', { className: 'blatt' },
      el('ul', { className: 'er-konten', attrs: { 'aria-label': 'Verbundene Postfächer' } }, st.accounts.map((k) => {
        const aendern = knopf('Ändern', () => zeigeMethode(k))
        aendern.setAttribute('aria-label', `Methode für ${k.display} ändern`)
        return el('li', {}, avatar(k.display), el('span', {}, k.display, k.mails === undefined ? '' : el('span', { className: 'unterzeile zahl' }, k.mails ? `${mails(k.mails)} im Posteingang` : 'Posteingang leer')),
          el('span', { className: 'er-methode' }, METHODEN[k.method].name, aendern))
      })),
      el('p', {}, knopf('Weiteres Postfach verbinden', aktion(() => { neuesKonto = true; return zeigeVerbinden() }), ''))),
    wege])

  const zeigeKI = () => {
    const g = gespraech()
    ki.hidden = !g?.possible
    if (ki.hidden) { selbst.className = 'primaer'; return }
    const bereit = bereitschaft()
    const fehlt = bereit && !bereit.ok
    wege.className = fehlt ? 'er-paar' : ''
    selbst.className = fehlt || nurSichern ? 'primaer' : ''
    const titel = el('h3', { tabIndex: -1 }, nurSichern ? 'Regeln von der KI vorschlagen lassen' : 'KI einrichten lassen')
    const wer = programm().vendor && bereit?.kind !== 'missing' ? programm().name : 'Der Assistent'
    const was = el('p', { className: 'lesebreite' }, nurSichern ? `${wer} schlägt Ordner und Regeln vor, falls du später sortieren willst. Bis dahin bleibt ${n === 1 ? 'dein Postfach, wie es ist' : 'in deinen Postfächern alles, wie es ist'}.`
      : `${wer} schlägt Ordner und Regeln für ${n === 1 ? 'dein Postfach' : 'alle Postfächer'} vor. Du prüfst alles, bevor etwas passiert.`)
    if (!bereit) return ki.replaceChildren(el('div', { className: 'blatt' }, titel, was, absatz(`Sehe nach, ob ${programm().name} bereit ist …`)))
    const wahl = programmWahl('er-programm', zeigeKI)
    if (fehlt) {
      const nochmal = knopf('Noch einmal prüfen', aktion(async () => {
        await beschaeftigt(nochmal, 'Prüfe …', async () => { await ladeGespraech(); await pruefeBereitschaft() }) // it may have been installed meanwhile
        zeigeKI()
        fokusRetten(ki.querySelector('h3'))
      }), '')
      return ki.replaceChildren(el('div', { className: 'blatt' }, titel, was, wahl, el('p', {}, el('strong', {}, `${hindernisTitel(bereit)}.`), ` ${hindernisText(bereit)}`), abhilfe(bereit.kind), el('div', { className: 'aktion-block' }, nochmal)))
    }
    const los = knopf('Vorschlag erstellen', aktion(async () => {
      try {
        setzeGespraech(await beschaeftigt(los, 'Beginne …', () => api('/api/assistent', { method: 'POST', body: { action: 'setup', first: true, program: programm().name, texts: texte.checked } })))
      } catch (e) {
        if (!e.antwort?.kind) throw e
        merkeHindernis({ kind: e.antwort.kind, text: e.message })
        zeigeKI()
        return fokusRetten(ki.querySelector('h3'))
      }
      await ladeEinrichtung()
      folgeGespraech()
      geheZu('assistent')
    }), nurSichern ? '' : 'primaer')
    ki.replaceChildren(el('div', { className: 'blatt' }, titel, was, wahl,
      el('p', { className: 'lesebreite' }, wasWohin()),
      el('label', { className: 'haken' }, texte, 'Darf auch Mailtexte lesen'),
      el('p', { id: 'er-texte-hinweis', className: 'hinweis lesebreite' }, texteHinweis()),
      g.draft ? absatz('Es gibt schon einen Regel-Entwurf. Die KI arbeitet darin weiter.', 'hinweis lesebreite') : '',
      el('div', { className: 'aktion-block' }, los)))
  }
  vergissBereitschaft()
  await ladeGespraech()
  zeigeKI()
  if (!gespraech().possible) return
  await pruefeBereitschaft()
  zeigeKI()
}

// --- The way with the AI: the pages „Assistent“ and „Regel-Entwurf“ under a strip that says where one is, without the sidebar
const KI_SEITEN = ['assistent', 'sortieren/entwurf']
/** The setup is on these pages right now */
export const einrichtungMitKI = () => !!st?.open && st.way === 'ai' && !st.left

/** After something that may have changed where the setup is */
export async function einrichtungNachsehen() {
  if (st?.open) await ladeEinrichtung()
  zeigeStreifen()
}
/** What the two pages are called as steps of the setup; before and after it their own words stand there again */
function benenne() {
  const verschiebt = st?.accounts.some(k => k.method === 'sort-server')
  const was = !einrichtungMitKI() ? {} : {
    't-assistent': ['Vorschlag der KI', 'Sie sieht sich alle Postfächer an und schreibt Ordner und Regeln als Entwurf. Dabei verschiebt sie nichts.'],
    't-entwurf': st.ai === 'move' ? ['Mails verschieben', 'Sieh durch, was wohin kommt. Danach ist alles eingerichtet.']
      : ['Vorschlag der KI', verschiebt ? 'Das sind ihre Ordner und Regeln für alle Postfächer. Sortiert wird erst, wenn du sie übernommen hast und die Mails verschiebst.'
        : st.accounts.some(k => k.method === 'sort-backup') ? 'Das sind ihre Ordner und Regeln für alle Postfächer. Übernimmst du sie, gelten sie im Backup. Auf dem Server ändert sich nichts.'
          : 'Das sind ihre Ordner und Regeln für alle Postfächer. Übernimmst du sie, liegen sie bereit, falls du später sortieren willst. Auf dem Server ändert sich nichts.'],
  }
  for (const id of ['t-assistent', 't-entwurf']) {
    const titel = document.getElementById(id)
    titel.dataset.sonst ??= JSON.stringify([titel.textContent, titel.nextElementSibling.textContent])
    const [t, text] = was[id] ?? JSON.parse(titel.dataset.sonst)
    titel.textContent = t
    titel.nextElementSibling.textContent = text
  }
}
function zeigeStreifen() {
  benenne()
  $('#er-streifen').hidden = !einrichtungMitKI()
  $('#er-streifen-schritt').textContent = `Einrichtung · Schritt ${sichtbar('assistent') ? 2 : st?.ai === 'move' ? 4 : 3} von ${SCHRITTE}`
}
for (const s of KI_SEITEN) beimZeigen(s, guard(einrichtungNachsehen))
beiGespraech(async (ende) => { if (ende) await einrichtungNachsehen() })

$('#er-streifen-spaeter').addEventListener('click', aktion(async () => {
  await merke({ left: true })
  zeigeStreifen()
  geheZu('uebersicht')
}))
$('#er-streifen-selbst').addEventListener('click', aktion(async () => {
  if (!await bestaetige({ titel: 'Selbst einrichten?', ok: 'Selbst einrichten', zeilen: [
    arbeitet() ? 'Die KI hört dann auf.' : '', st.ai === 'move' ? 'Die übernommenen Regeln gelten weiter, du wählst nur selbst, was verschoben wird.'
      : 'Was sie vorgeschlagen hat, geht nicht verloren: Es bleibt als „Regel-Entwurf“ liegen, bis du es übernimmst oder verwirfst.'].filter(Boolean) })) return
  if (arbeitet()) {
    await beschaeftigt($('#er-streifen-selbst'), 'Moment …', async () => {
      setzeGespraech(await api('/api/assistent/abbrechen', { method: 'POST' }))
      await beendeProbelauf()
    })
  }
  await merke({ way: 'self' })
  zeigeStreifen()
  geheZu('einrichtung')
}))

/** The dry run the AI had started goes on without it, and the count by hand would find the mailboxes taken */
async function beendeProbelauf() {
  let job = await api('/api/sorter/job')
  if (job.kind !== 'dryrun' || job.status !== 'running') return
  await api('/api/sorter/cancel', { method: 'POST' })
  for (let i = 0; i < 40 && job.status === 'running'; i++) {
    await new Promise(r => setTimeout(r, 250))
    job = await api('/api/sorter/job', { abfrage: true })
  }
}

/** The AI has nothing to add to the rules: its empty draft goes, and the count shows what they sort. k: the button */
export async function weiterVonHand(k) {
  await beschaeftigt(k, 'Moment …', async () => {
    await api('/api/entwurf', { method: 'DELETE' })
    await merke({ way: 'self' })
  })
  zeigeStreifen()
  geheZu('einrichtung')
}

// --- The count, moving and undoing: jobs on the server
/** Counts, then goes on to the step ziel */
async function zaehle(ziel) {
  let id
  try {
    id = (await api('/api/einrichtung/blick', { method: 'POST' })).id
  } catch (e) { // something else runs, or the program does not answer
    return zeigeAbgebrochen({ status: 'error', error: e.message }, ziel)
  }
  await folge({ id, kind: 'dryrun', status: 'running' }, ziel)
}

async function folge(job, ziel) {
  laufend = { job: { startedAt: new Date().toISOString(), ...job }, ziel }
  zeigeLauf()
  try {
    while (laufend.job.status === 'running') {
      setzeStand('sortieren', laufend.job) // the other pages see that something runs
      await new Promise(r => setTimeout(r, 600))
      laufend.job = await api('/api/sorter/job', { abfrage: true })
      zeigeStand()
    }
    job = laufend.job
  } finally {
    laufend = null
    setzeStand('sortieren', { ...stand.sortieren, status: job.status === 'running' ? 'unbekannt' : job.status })
  }
  await ladeEinrichtung()
  if (job.kind !== 'dryrun') await ladeKonten() // taking back can set the method
  if (sichtbar('einrichtung')) await nachLauf(job, ziel)
}

async function nachLauf(job, ziel) {
  const [ergebnis] = job.results ?? []
  if (job.kind === 'dryrun') {
    if (job.status === 'done') {
      await ladeOrdnerBilder().catch(() => {}) // the count may have found folders that fit
      return mitZahlen(ziel)
    }
    return zeigeAbgebrochen(job, ziel)
  }
  if (job.kind === 'undo') {
    if (job.status === 'done') return zeigeZurueck(job.results)
    return zeigeVerschoben(`Nicht alles ist zurück: ${job.error ?? 'Der Vorgang wurde abgebrochen.'} Noch einmal „Rückgängig“ holt den Rest.`)
  }
  rest = false
  speicher.set(WEG, null)
  const grund = job.status === 'error' ? `Das Verschieben ist nicht fertig geworden: ${job.error}` : job.status === 'cancelled' ? 'Das Verschieben wurde abgebrochen.' : ''
  if (st.step === 'moved') {
    return zeigeVerschoben([grund, ergebnis?.skipped ? `${mails(ergebnis.skipped)} ${ergebnis.skipped === 1 ? 'war' : 'waren'} nicht mehr im Posteingang oder ${ergebnis.skipped === 1 ? 'hat' : 'haben'} inzwischen einen Stern.` : ''].filter(Boolean).join(' '))
  }
  await mitZahlen('preview')
  melde(`${grund || 'Es ließ sich keine der Mails verschieben, sie liegen nicht mehr im Posteingang.'} Verschoben ist nichts.`, job.status === 'error')
}

// --- The bar of the inbox: the same one from the first look to the mails moved
const inbox = inboxBalken()
let inboxVon = '' // whose it is
/** Puts it on the page that is shown next; zeigeInbox says what is in it, once it is there */
function inboxHier() {
  if (inboxVon !== st.account.name) inbox.leere()
  inboxVon = st.account.name
  return inbox.element
}
/** ordner: as in inboxBalken; whatever else was counted stays */
const zeigeInbox = ordner => inbox.setze(ordner, Math.max(0, zahlen.total - ordner.reduce((s, o) => s + o.n, 0)))
/** The folders of these groups, and what own rules would move, wherever that is */
const plan = gruppen => [...gruppen.flatMap(g => g.places.map(p => ({ folder: p.name, n: p.n }))), { folder: '', n: zahlen.own }]
const jeOrdner = (liste, da = false) => nachOrdner(liste).map(([folder, m]) => ({ folder, n: m.length, moved: da ? m.length : 0 }))

const LAUF = {
  dryrun: {
    titel: 'Mail-Tools sieht sich um', text: 'Es liest von jeder Mail Absender und Betreff, von manchen auch den Text. Es verändert nichts, und ungelesene Mails bleiben ungelesen.',
    phase: { known: ['Sehe nach, wen du schon kennst'], read: ['Lese den Posteingang', 'gelesen'], text: ['Prüfe den Text der Mails, zu denen noch keine Regel passt', 'geprüft'], senders: ['Sehe nach, wer die Absender prüft'] }, start: 'Melde mich beim Mailserver an',
  },
  apply: { titel: 'Die Mails kommen in ihre Ordner', text: 'Auch danach lässt sich alles mit einem Klick rückgängig machen.', phase: { move: ['Verschiebe', 'verschoben'] }, start: 'Verschiebe' },
  undo: { titel: 'Die Mails kommen zurück', text: 'Jede geht wieder in den Posteingang. Du kannst die Seite verlassen, es läuft weiter.', phase: { undo: ['Hole die Mails zurück', 'zurückgeholt'] }, start: 'Hole die Mails zurück' },
}

function zeigeLauf() {
  const { job, ziel } = laufend
  const l = LAUF[job.kind]
  const f = laufend.felder = {
    titel: el('p', { id: 'er-lauf-titel', attrs: { 'aria-live': 'polite' } }),
    balken: laufBalken('er-lauf-titel', inbox),
    zeit: el('p', { className: 'laufzeit' }), tresor: absatz('', 'warnung'),
  }
  if (job.kind === 'apply') inboxHier() // of another account, if the page was left meanwhile
  const abbrechen = job.kind === 'undo' ? '' : knopf('Abbrechen', guard(async () => {
    await beschaeftigt(abbrechen, 'Breche ab …', () => api('/api/sorter/cancel', { method: 'POST' }))
    Object.assign(abbrechen, { disabled: true, textContent: 'Wird abgebrochen …' })
  }), '')
  const nochmal = job.kind === 'dryrun' && ziel !== 'look'
  seite(nochmal ? 'Mail-Tools zählt noch einmal' : l.titel, job.kind === 'dryrun' ? { suggest: 3, preview: 4 }[ziel] ?? 2 : 0, [
    absatz(nochmal ? 'Seit der letzten Zählung kann sich im Posteingang etwas geändert haben. Deine Auswahl bleibt.' : l.text, ''),
    el('div', { className: 'fortschritt' }, el('div', { className: 'fortschritt-kopf' }, f.titel, abbrechen), f.balken.element, f.zeit, f.tresor)])
  zeigeStand()
}

function zeigeStand() {
  const { job, felder: f } = laufend
  const l = LAUF[job.kind]
  const p = job.progress
  const [was, getan] = l.phase[p?.phase] ?? [l.start]
  if (f.titel.textContent !== was) f.titel.textContent = was // read aloud, so only once
  f.balken.zeige(job)
  const s = Math.max(0, Math.floor((Date.now() - new Date(job.startedAt).getTime()) / 1000))
  f.zeit.textContent = `Seit ${dauer(s)}.${p?.total && getan ? ` ${zahl(p.done)} von ${mails(p.total)} ${getan}.` : ''}`
  f.tresor.textContent = tresorHinweis(job)
  f.tresor.hidden = !f.tresor.textContent
}

function zeigeAbgebrochen(job, ziel) {
  const fehler = job.status === 'error'
  seite(fehler ? 'Das hat nicht geklappt' : 'Abgebrochen', 0, [
    fehler ? el('div', { className: 'ergebnis fehler', attrs: { role: 'alert' } }, el('p', {}, job.error)) : '',
    absatz('An deinem Postfach ist nichts verändert. Die Verbindung ist gespeichert, du kannst jederzeit weitermachen.', ''),
    el('div', { className: 'knopf-zeile' }, knopf(fehler ? 'Noch einmal versuchen' : 'Neu beginnen', aktion(() => zaehle(ziel)), 'primaer'))])
}

/** Shows a step that needs the numbers; without a count, or with one that has run out, it counts first */
async function mitZahlen(schritt) {
  if (!st.dryRunId) return zaehle(schritt)
  try {
    zahlen = await api(`/api/einrichtung/zahlen?dryRunId=${st.dryRunId}`)
  } catch (e) {
    if (e.status !== 410) throw e
    return zaehle(schritt)
  }
  if (!zahlen.groups.some(g => g.n) && !zahlen.own && !zahlen.gone) return nichtsZuSortieren()
  await { look: zeigeBlick, suggest: zeigeVorschlaege, preview: zeigeVorschau }[schritt]()
}

async function nichtsZuSortieren() {
  if (st.runs.length) {
    rest = false
    return zeigeVerschoben('Im Posteingang ist nichts mehr zu sortieren.')
  }
  const { senders } = st.account
  await merke({ done: true }) // whoever closes the page now is done as well
  await ladeKonten()
  seite('Hier ist nichts zu sortieren', 0, [
    absatz(`${!zahlen.total ? 'Der Posteingang ist leer, es gibt nichts zu sortieren.'
      : `Der Posteingang ist schon aufgeräumt: ${zahlen.total === 1 ? 'Die eine Mail darin gehört nicht' : `Von ${mails(zahlen.total)} gehört keine`} in einen anderen Ordner.`} ${nurImBackup() ? 'Neue Mails sortiert Mail-Tools im Backup, wenn es sie sichert.' : 'Neue Mails sortiert Mail-Tools bei jedem Lauf.'}`, ''),
    pruefungBlatt(senders),
    el('div', { className: 'knopf-zeile' }, naechstes('primaer', true)),
  ])
}

// --- Step 2: first look
const gruppenOrdner = g => g.places.find(p => p.n)?.name ?? g.places[0]?.name ?? g.folders[0]
const zeigeOrdner = 12 // folders named, the rest as a number

function zeigeBlick() {
  const da = zahlen.groups.filter(g => g.n)
  const n = zahlen.total
  const zeile = (zeichen, name, wie, klasse = '') => el('li', { className: klasse }, zeichen, el('span', {}, name), el('span', { className: 'zahl' }, zahl(wie)))
  const ordner = zahlen.folders
  seite(`${mails(n)} im Posteingang`, 2, [
    absatz(nurImBackup() ? 'So würde Mail-Tools sie im Backup aufteilen. Dein Postfach bleibt, wie es ist:' : 'So würde Mail-Tools sie aufteilen:', ''),
    el('div', { className: 'blatt' },
      inboxHier(),
      el('ul', { className: 'er-legende' },
        da.map(g => zeile(ordnerSymbol(gruppenOrdner(g)), g.name, g.n)),
        zahlen.own ? zeile(ordnerSymbol('INBOX'), 'Eigene Regeln', zahlen.own) : '',
        zeile(ordnerSymbol('INBOX'), 'Bleibt im Posteingang', zahlen.stay, 'bleibt'))),
    el('div', { className: 'er-paar' },
      el('div', { className: 'blatt' }, el('h3', {}, 'Wer am meisten schreibt'), el('ol', { className: 'er-absender' }, zahlen.senders.map(a => el('li', {},
        avatar(a.name || a.address), el('span', { title: a.address }, a.name || a.address, a.name ? el('span', { className: 'unterzeile' }, a.address) : ''), el('span', { className: 'zahl' }, zahl(a.n)))))),
      el('div', { className: 'blatt' }, el('h3', {}, 'Ordner, die es schon gibt'), ordner.length
        ? [el('ul', { className: 'er-ordner' }, ordner.slice(0, zeigeOrdner).map(o => el('li', {}, ordnerMarke(o)))),
          ordner.length > zeigeOrdner ? absatz(`und ${zahl(ordner.length - zeigeOrdner)} weitere`) : '',
          absatz('Was darin liegt, bleibt, wo es ist. Passt einer, schlägt Mail-Tools ihn gleich vor.')]
        : absatz('Noch keine. Mail-Tools legt an, was es braucht.'))),
    pruefungBlatt(st.account.senders),
    absatz('Nur angesehen, nichts verändert. Was ungelesen war, ist noch ungelesen.'),
    el('div', { className: 'knopf-zeile' }, knopf('Vorschläge ansehen', aktion(async () => { await merke({ step: 'suggest' }); await mitZahlen('suggest') }), 'primaer'),
      knopf('Zurück', aktion(async () => { await merke({ way: 'choose' }); await zeige() }), '')),
  ])
  zeigeInbox(plan(da))
}

// --- Step 3: suggestions. A tick is saved at once, so it is still there after leaving; it moves nothing.
function zeigeVorschlaege() {
  const summe = el('p', { className: 'er-summe', attrs: { 'aria-live': 'polite' } })
  const weiter = knopf('Vorschau zeigen', aktion(async () => { await merke({ step: 'preview' }); await mitZahlen('preview') }), 'primaer')
  const zeigeSumme = () => {
    const an = zahlen.groups.filter(g => g.on)
    const n = an.reduce((s, g) => s + g.n, zahlen.own)
    zeigeInbox(plan(an))
    weiter.disabled = !n
    summe.replaceChildren(el('strong', {}, !n ? 'Nichts angehakt, was Mails hat' : nurImBackup() ? `${mails(n)} ${n === 1 ? 'kommt' : 'kommen'} im Backup in ${n === 1 ? 'einen' : 'ihren'} Ordner` : `${mails(n)} ${n === 1 ? 'würde' : 'würden'} verschoben`), `, ${zahl(zahlen.total - n)} bleiben im Posteingang.`)
  }
  const hakenFuer = (g, id) => {
    const haken = el('input', { type: 'checkbox', id, checked: g.on, attrs: { 'aria-describedby': `${id}-text` } })
    haken.addEventListener('change', aktion(async () => {
      g.on = haken.checked
      zeigeSumme()
      try {
        await api('/api/regeln/gruppen', { method: 'PUT', body: { groups: { [g.key]: g.on } } })
      } catch (e) {
        haken.checked = g.on = !g.on
        zeigeSumme()
        throw e
      }
    }))
    return haken
  }
  const gruppenZeile = (g) => {
    const id = `er-g-${g.key}`
    const haken = hakenFuer(g, id)
    const liste = el('div', { id: `${id}-mails`, className: 'er-mails', hidden: true })
    const wort = g.on ? 'Ansehen' : 'Erst ansehen'
    const ansehen = knopf(wort, aktion(async () => {
      if (!liste.hasChildNodes()) {
        const r = await beschaeftigt(ansehen, 'Lade …', () => holeMails(g.key))
        if (!r) return
        const listen = mailListen()
        liste.append(listen.filter(r.mails.length) || '', ...nachOrdner(r.mails).map(([o, m]) => listen.gruppe({ titel: o, ordner: o, konto: st.account.name, mails: m })))
      }
      liste.hidden = !liste.hidden
      ansehen.textContent = liste.hidden ? wort : 'Zuklappen'
      ansehen.setAttribute('aria-expanded', !liste.hidden)
    }))
    ansehen.setAttribute('aria-expanded', 'false')
    ansehen.setAttribute('aria-controls', liste.id)
    ansehen.setAttribute('aria-describedby', id)
    const orte = g.places.some(p => p.n) ? g.places.filter(p => p.n || p.gone) : g.places
    const andere = knopf('Anderer Ordner …', aktion(async () => {
      if (!await oeffneOrdnerwahl({ konto: st.account.name, titel: `Ordner für „${g.name}“`, gruppe: g.key, dryRunId: zahlen.dryRunId })) return
      await ladeEinrichtung()
      await mitZahlen('suggest')
      document.getElementById(`${id}-ordner`)?.focus()
    }))
    andere.id = `${id}-ordner`
    andere.setAttribute('aria-describedby', id)
    return el('li', {}, haken,
      el('div', { className: 'er-gruppe' }, el('label', { htmlFor: id }, g.name), el('p', { id: `${id}-text`, className: 'hinweis' }, g.text,
        orte.some(p => !g.folders.includes(p.name)) && g.key === 'spam' ? ' Der Spam-Ordner deines Anbieters bleibt unberührt, weil viele Anbieter ihn nach einigen Wochen leeren.' : '')),
      el('div', { className: 'er-ziel' },
        el('ul', { className: 'er-orte' }, orte.map(p => el('li', {}, ordnerMarke(p.name, { konto: st.account.name, kurz: true }),
          el('span', { className: `pille ${p.gone ? 'warn' : p.new ? 'neutral' : 'ok'}` }, p.gone ? 'nicht mehr da' : p.new ? 'neu' : 'dein Ordner'),
          orte.length > 1 ? el('span', { className: 'zahl hinweis' }, zahl(p.n)) : ''))),
        andere),
      el('div', { className: 'er-anzahl' }, el('span', { className: 'zahl' }, mails(g.n)), g.n ? ansehen : ''),
      liste)
  }
  /** New senders nothing confirms: without a backup nobody is known yet, so it has no mails here to look at */
  const neueAbsender = (g) => {
    const id = `er-g-${g.key}`
    return el('li', {}, hakenFuer(g, id),
      el('div', { className: 'er-gruppe' }, el('label', { htmlFor: id }, g.name),
        el('p', { id: `${id}-text`, className: 'hinweis' }, g.text, ERST_BACKUP)),
      el('div', { className: 'er-ziel' }, el('ul', { className: 'er-orte' }, g.folders.map(f => el('li', {}, ordnerMarke(f))))),
      el('div', { className: 'er-anzahl' }))
  }
  seite('Was soll Mail-Tools sortieren?', 3, [
    absatz(nurImBackup() ? 'Was angehakt ist, kommt im Backup in seinen Ordner. In deinem Postfach ändert sich nichts. Beides kannst du später unter „Regeln“ ändern.'
      : 'Was angehakt ist, kommt in seinen Ordner. Alles andere bleibt im Posteingang. Beides kannst du später unter „Regeln“ ändern.', ''),
    st.like ? absatz(`Eingestellt ist es wie bei ${st.like}. Die Haken gelten für alle Postfächer, die Ordner nur für dieses.`, '') : '',
    inboxHier(),
    el('ul', { className: 'blatt er-gruppen' }, zahlen.groups.map(gruppenZeile), neueAbsender(zahlen.newSenders)),
    el('p', {}, dochNurSichern()),
    el('div', { className: 'aktion-block unten', id: 'er-aktion' }, summe,
      knopf('Zurück', aktion(async () => { await merke({ step: 'look' }); await mitZahlen('look') }), ''), weiter),
  ])
  zeigeSumme()
}

/** The mails of one group or, without one, of all ticked; null if the count has run out, then it counts again */
async function holeMails(gruppe = '') {
  try {
    const r = await api(`/api/einrichtung/mails?${new URLSearchParams({ dryRunId: zahlen.dryRunId, group: gruppe })}`)
    for (const m of r.mails) m.account = st.account.name
    return r
  } catch (e) {
    if (e.status !== 410) throw e
    await ladeEinrichtung()
    await zaehle(gruppe ? 'suggest' : 'preview')
    return null
  }
}

// --- Step 4: preview
async function zeigeVorschau() {
  const r = await holeMails()
  if (!r) return
  if (!r.mails.length) { // every tick taken away in another window
    await merke({ step: 'suggest' })
    return zeigeVorschlaege()
  }
  const imBackup = nurImBackup()
  const weg = new Set()
  try {
    const w = JSON.parse(speicher.get(WEG))
    if (w?.dryRunId === zahlen.dryRunId) for (const id of w.weg) weg.add(id)
  } catch { /* unreadable: nothing unticked */ }
  const verschieben = knopf('', aktion(async () => {
    const id = await beschaeftigt(verschieben, 'Verschiebe …', () => api('/api/einrichtung/verschieben', { method: 'POST', body: { dryRunId: zahlen.dryRunId, groups: r.groups, exclude: [...weg] } }).then(x => x.id, async (e) => {
      if (e.status !== 409 && e.status !== 410) throw e
      await ladeEinrichtung()
      await mitZahlen('preview')
      melde(e.message, true)
    }))
    if (id) await folge({ id, kind: 'apply', status: 'running' }, 'moved')
  }), 'primaer')
  const stand = el('p', { className: 'hinweis', attrs: { 'aria-live': 'polite' } })
  const zeigeZahl = () => {
    const an = r.mails.filter(m => imBackup || !weg.has(m.id))
    const n = an.length
    zeigeInbox(jeOrdner(an))
    if (imBackup) return
    verschieben.textContent = n ? `${mails(n)} verschieben` : 'Keine Mail ausgewählt'
    verschieben.disabled = !n
    stand.textContent = weg.size ? `${zahl(n)} ausgewählt, ${zahl(r.mails.length - n)} ${r.mails.length - n === 1 ? 'bleibt' : 'bleiben'} liegen. Danach mit einem Klick rückgängig zu machen.` : 'Genau diese Mails. Danach mit einem Klick rückgängig zu machen.'
  }
  const listen = mailListen(imBackup ? undefined : {
    an: m => !weg.has(m.id),
    setze(liste, an) {
      for (const m of liste) { if (an) weg.delete(m.id); else weg.add(m.id) }
      speicher.set(WEG, JSON.stringify({ dryRunId: zahlen.dryRunId, weg: [...weg] }))
      zeigeZahl()
    },
  })
  const name = key => zahlen.groups.find(g => g.key === key)?.name ?? key
  seite(imBackup ? `${mails(r.mails.length)} ${r.mails.length === 1 ? 'kommt' : 'kommen'} im Backup in ${r.mails.length === 1 ? 'einen' : 'ihren'} Ordner` : `${mails(r.mails.length)} ${r.mails.length === 1 ? 'würde' : 'würden'} verschoben`, 4, [
    absatz(imBackup ? 'Noch ist nichts passiert. Mit dem ersten Synchronisieren sichert Mail-Tools dein Postfach und legt diese Mails gleich in ihre Ordner. Im Postfach selbst bleibt jede, wo sie ist.'
      : 'Noch ist nichts passiert. Ohne Haken bleibt eine Mail diesmal liegen. Dauerhaft bleibt sie, wenn sie im Mailprogramm einen Stern bekommt.', 'lesebreite'),
    inboxHier(),
    el('div', { className: 'blatt' },
      listen.filter(r.mails.length + r.stay.length) || '',
      nachOrdner(r.mails).map(([o, m]) => listen.gruppe({ titel: o, ordner: o, konto: st.account.name, mails: m, hinweis: m[0].newFolder ? 'neuer Ordner' : '', waehlbar: !imBackup })),
      r.stay.length ? listen.gruppe({ titel: 'Bleibt im Posteingang', ordner: 'INBOX', mails: r.stay.map(m => ({ ...m, hinweis: wartetNoch(m) ? wartet(m, m.group && name(m.group)) : m.suggest ? vorgeschlagen(m) : m.known ? KENNST_DU : m.group ? ausgeschaltet(name(m.group)) : m.gone ? `Ordner „${m.gone}“ fehlt` : undefined })) }) : ''),
    el('div', { className: 'aktion-block unten', id: 'er-aktion' }, stand,
      knopf('Zurück', aktion(async () => { await merke({ step: 'suggest' }); await mitZahlen('suggest') }), ''), imBackup ? naechstes('primaer') : verschieben),
  ], { breit: true })
  zeigeZahl()
}

// --- Moved, and back again
async function zeigeVerschoben(hinweis = '') {
  const konto = st.account.name
  const laeufe = await api(`/api/sorter/runs/mails?${new URLSearchParams(st.runs.map(r => ['run', `${konto}|${r.runId}`]))}`)
  const liste = laeufe.flatMap(l => l.mails.map(m => ({ ...m, account: konto, runId: l.runId })))
  const n = st.runs.reduce((s, r) => s + r.moved, 0)
  const offen = uebrig()
  if (offen) hinweis = `${hinweis || 'Das Verschieben ist nicht fertig geworden.'} ${mails(offen)} ${offen === 1 ? 'liegt' : 'liegen'} noch im Posteingang.`
  const mailBox = el('div', { hidden: true, className: 'blatt', id: 'er-verschoben' })
  const ansehen = knopf('Ansehen', () => {
    if (!mailBox.hasChildNodes()) {
      const listen = mailListen()
      mailBox.append(listen.filter(liste.length) || '', ...nachOrdner(liste).map(([o, m]) => listen.gruppe({ titel: o, ordner: o, konto, mails: m, feld: korrekturFeld })))
    }
    mailBox.hidden = !mailBox.hidden
    ansehen.textContent = mailBox.hidden ? 'Ansehen' : 'Zuklappen'
    ansehen.setAttribute('aria-expanded', !mailBox.hidden)
  }, '')
  ansehen.setAttribute('aria-expanded', 'false')
  ansehen.setAttribute('aria-controls', mailBox.id)
  const zurueck = knopf('Rückgängig', aktion(async () => {
    const { id } = await beschaeftigt(zurueck, 'Mache rückgängig …', () => api('/api/sorter/undo', { method: 'POST', body: { runs: [...st.runs].reverse().map(r => ({ account: konto, runId: r.runId })) } }))
    await folge({ id, kind: 'undo', status: 'running' }, 'look')
  }), '')
  const weiter = offen ? knopf('Den Rest sortieren', aktion(async () => { rest = true; await mitZahlen('suggest') }), 'primaer') : ''
  seite(`${mails(n)} sortiert`, 0, [
    hinweis ? el('div', { className: 'ergebnis teil', attrs: { role: 'status' } }, el('p', {}, hinweis)) : '',
    el('div', { className: 'blatt' }, inboxHier(),
      el('ul', { className: 'ue-ordner', attrs: { 'aria-label': 'Nach Ordner' } }, nachOrdner(liste).map(([o, m]) => el('li', {}, ordnerMarke(o, { konto }), el('span', { className: 'zahl' }, zahl(m.length))))),
      el('div', { className: 'knopf-zeile' }, weiter, naechstes(offen ? '' : 'primaer'), ansehen, zurueck)),
    absatz(`Ab jetzt sortiert Mail-Tools neue Mails, wenn du synchronisierst, auf Wunsch auch von selbst. Rückgängig geht es später noch unter „Postfächer“, bei den früheren Läufen.${st.closed ? '' : ' Was als Nächstes sinnvoll ist, steht auf der Übersicht.'}`, 'lesebreite'),
    mailBox,
  ], { ende: !offen && st.accounts.length < 2 }) // with another account to set up there is something to come back to
  inbox.setze(jeOrdner(liste, true))
}

/** Everything is back in the inbox. results: of the undo that just ended */
function zeigeZurueck(results) {
  const summe = feld => results.reduce((s, r) => s + r[feld], 0)
  const ohneId = results ? summe('noId') : 0
  const fehlt = results ? summe('total') - summe('restored') - ohneId : 0
  seite('Rückgängig gemacht', 0, [
    absatz(results ? `${zahl(summe('restored'))} von ${mails(summe('total'))} ${summe('restored') === 1 ? 'liegt' : 'liegen'} wieder im Posteingang.` : 'Die Mails liegen wieder im Posteingang.', ''),
    fehlt ? absatz(`${mails(fehlt)} ${fehlt === 1 ? 'lag' : 'lagen'} nicht mehr im Ordner, in den Mail-Tools sie verschoben hatte. ${fehlt === 1 ? 'Sie bleibt' : 'Sie bleiben'}, wo ${fehlt === 1 ? 'sie ist' : 'sie sind'}.`, '') : '',
    ohneId ? absatz(ohneMessageId(ohneId), '') : '',
    absatz('Ordner, die dabei neu angelegt wurden, bleiben bestehen.'),
    el('div', { className: 'knopf-zeile' }, knopf('Anders sortieren', aktion(() => mitZahlen('suggest')), 'primaer'), dochNurSichern()),
  ])
}
