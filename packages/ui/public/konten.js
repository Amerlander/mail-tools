// The accounts of the page „Postfächer“ (postfaecher.js draws the list): the vault, adding an account, password, name and server, testing the connection,
// pausing and removing, and the folders it sorts into.
import {
  $, el, api, melde, guard, aktion, feldFehler, feldOk, beschaeftigt, bestaetige, stand, setzeStand, beiStand, fokusRetten, tresorModus, zahl, nurImBackup,
} from './gemeinsam.js'
import { ordnerWort } from './bausteine.js'
import { geheZu } from './navigation.js'
import { pruefungZeile } from './absenderpruefung.js'
import { oeffneOrdnerwahl } from './ordnerwahl.js'
import { oeffneStandardordner } from './standardordner.js'
import { ordnerGeaendert } from './sortieren.js'
import { MAC } from './system.js'

const MODUS = { hello: 'Windows Hello', master: 'Master-Passwort', dpapi: 'Windows-Konto, ohne Abfrage', touchid: 'Touch ID oder Mac-Passwort', keychain: 'Schlüsselbund, ohne Abfrage' }
const pfad = k => `/api/konten/${encodeURIComponent(k.name)}`
const istGmail = host => /(^|\.)(gmail|googlemail)\.com$/i.test(host.trim())

export async function ladeKonten() {
  setzeStand('konten', await api('/api/konten'))
  zeigeTresor()
}

// --- Vault: creating it is the first thing on this page, how it is protected stands under „Programm“
function zeigeTresor() {
  const status = $('#tresor-status')
  const da = stand.konten.vault
  status.hidden = !!da
  $('#tresor-teil').hidden = !da
  if (da) {
    $('#tresor-schutz').textContent = MODUS[da.mode] ?? da.mode
    return status.replaceChildren()
  }
  const wahl = el('select', { id: 'tresor-modus' },
    el('option', { value: MAC ? 'touchid' : 'hello' }, MAC ? 'Touch ID oder Mac-Passwort (empfohlen)' : 'Windows Hello (empfohlen)'),
    el('option', { value: 'master' }, 'Master-Passwort'),
    el('option', { value: MAC ? 'keychain' : 'dpapi' }, MAC ? 'Schlüsselbund (ohne Abfrage)' : 'Windows-Konto (ohne Abfrage)'))
  const hinweis = el('p', { className: 'hinweis' })
  const HINWEIS = {
    hello: 'Windows fragt einmal pro Programmstart nach PIN oder Gesicht.',
    master: 'Mail-Tools fragt das Master-Passwort einmal pro Programmstart in einem eigenen Fenster ab, nicht im Browser. Im Hintergrund geht das nicht.',
    dpapi: 'Mail-Tools fragt nie. Wer an diesem Windows-Konto angemeldet ist, kommt an die Passwörter.',
    touchid: 'Der Mac fragt einmal pro Programmstart nach Touch ID oder dem Passwort.',
    keychain: 'Mail-Tools fragt nie. Wer an diesem Mac angemeldet ist, kommt über Mail-Tools an die Postfächer.',
  }
  const zeigeHinweis = () => { hinweis.textContent = HINWEIS[wahl.value] }
  wahl.addEventListener('change', zeigeHinweis)
  zeigeHinweis()
  const anlegen = el('button', { type: 'submit', className: 'primaer' }, 'Tresor anlegen')
  const form = el('form', { className: 'zeile' }, el('label', {}, 'Schutz', wahl), anlegen)
  form.addEventListener('submit', aktion(async (e) => {
    e.preventDefault()
    const { message } = await beschaeftigt(anlegen, 'Lege an …', () => api('/api/vault/init', { method: 'POST', body: { mode: wahl.value } }))
    melde(message)
    await ladeKonten()
    $('#neu-user').focus()
  }))
  status.replaceChildren(el('p', {}, 'Zuerst einen Tresor anlegen. Er speichert die Passwörter der Postfächer verschlüsselt.'), form, hinweis)
}

// --- What the menu of a mailbox does
const ergebnisse = new Map() // account -> { ok, text, zeit } or { laeuft, text }
/** What the last test of this connection said, while the page is open */
export const testErgebnis = name => ergebnisse.get(name)

/** zeige draws the row anew */
export async function testeVerbindung(k, zeige) {
  if (ergebnisse.get(k.name)?.laeuft) return
  ergebnisse.set(k.name, { laeuft: true, text: { hello: 'Teste Verbindung … (ggf. Windows Hello)', touchid: 'Teste Verbindung … (ggf. Touch ID)' }[tresorModus()] ?? 'Teste Verbindung …' })
  zeige()
  let r = null
  try {
    r = await api(`${pfad(k)}/test`, { method: 'POST' })
  } finally {
    if (r) ergebnisse.set(k.name, { ok: r.ok, zeit: Date.now(), text: r.ok ? `Verbindung ok, ${zahl(r.folders)} Ordner.` : r.error })
    else ergebnisse.delete(k.name)
    zeige()
  }
}

export async function pausiere(k, paused) {
  await api(pfad(k), { method: 'PATCH', body: { paused } })
  melde(paused ? `${k.display} ist pausiert und wird weder gesichert noch sortiert.` : `${k.display} läuft wieder mit.`)
  await ladeKonten()
}

export async function entferne(k) {
  const ja = await bestaetige({
    titel: `Postfach ${k.display} entfernen?`,
    zeilen: ['Entfernt den Eintrag und das gespeicherte Passwort. Mails und Backups bleiben.'],
    ok: 'Postfach entfernen', art: 'gefahr',
  })
  if (!ja) return
  await api(pfad(k), { method: 'DELETE' })
  ergebnisse.delete(k.name)
  melde(`Postfach ${k.display} entfernt.`)
  await ladeKonten()
}

/** Back to the button that opened the dialog. Its row may have been drawn anew meanwhile: then to the menu of the same account. */
const zurueckZu = (ausloeser, k) => {
  if (ausloeser?.isConnected) return ausloeser.focus()
  document.querySelector(`#pf-liste [data-konto="${CSS.escape(k.name)}"] .mehr-knopf`)?.focus()
}

// --- The folders it sorts into (ordnerwahl.js)
export async function waehleOrdner(k, ausloeser) {
  if (await oeffneOrdnerwahl({ konto: k.name, titel: `Ordner von ${k.display}` })) {
    melde(nurImBackup(k.name) ? `${k.display}: Ordner gespeichert. Neue Mails kommen ab dem nächsten Lauf im Backup dorthin.`
      : `${k.display}: Ordner gespeichert. Sie gelten ab dem nächsten Lauf. Das Backup folgt von selbst.`)
    ordnerGeaendert(k.name)
  }
  zurueckZu(ausloeser, k)
}
/** Where its rules sort (standardordner.js) */
export async function waehleStandardordner(k, ausloeser) {
  const ordner = await oeffneStandardordner(k)
  if (ordner) {
    melde(`${k.display}: Die Regeln sortieren ab dem nächsten Lauf im Ordner „${ordner}“.`)
    ordnerGeaendert(k.name)
    await ladeKonten()
  }
  zurueckZu(ausloeser, k)
}

// --- Passwort (nur auf Wunsch, im Dialog)
let passwortFuer = null
export function oeffnePasswort(k, ausloeser) {
  passwortFuer = { k, ausloeser }
  $('#pd-titel').textContent = `Passwort für ${k.display}`
  $('#pd-user').value = k.imap.user
  $('#pd-gmail').hidden = !istGmail(k.imap.host)
  $('#pd-pw').value = ''
  feldOk($('#pd-pw'))
  $('#passwort-dialog').showModal()
  $('#pd-pw').focus()
}
$('#pd-abbrechen').addEventListener('click', () => $('#passwort-dialog').close())
$('#passwort-dialog').addEventListener('close', () => { $('#pd-pw').value = ''; if (passwortFuer) zurueckZu(passwortFuer.ausloeser, passwortFuer.k) })
$('#pd-form').addEventListener('submit', async (e) => {
  e.preventDefault()
  const pw = $('#pd-pw')
  if (!pw.value) return feldFehler(pw, 'Bitte ein Passwort eingeben.')
  const { k } = passwortFuer
  try {
    await beschaeftigt($('#pd-ok'), 'Speichere …', () => api(`${pfad(k)}/passwort`, { method: 'POST', body: { password: pw.value } }))
  } catch (err) {
    return feldFehler(pw, err.message) // the page behind the dialog cannot be read now
  }
  ergebnisse.delete(k.name)
  $('#passwort-dialog').close()
  melde(`Passwort für ${k.display} gespeichert.`)
  guard(ladeKonten)()
})

// --- Editing, in a dialog: name and description, what has a dialog of its own, and the server
let bearbeitet = null // { k, ausloeser, zeige (draws its row on the page anew), notiz (the description as saved, null until it is known) }
const SERVER = { user: '#kd-user', host: '#kd-host', port: '#kd-port' }
const serverGeaendert = k => Object.entries(SERVER).some(([f, id]) => $(id).value.trim() !== String(k.imap[f]))

export function oeffneBearbeiten(k, ausloeser, zeige) {
  const dieses = bearbeitet = { k, ausloeser, zeige, notiz: null }
  $('#kd-titel').textContent = `${k.display} bearbeiten`
  $('#kd-name').textContent = k.name
  $('#kd-pruefung').replaceChildren(pruefungZeile(k.senders))
  for (const [id, v] of [['#kd-label', k.label], ['#kd-notiz', ''], ['#kd-user', k.imap.user], ['#kd-host', k.imap.host], ['#kd-port', String(k.imap.port)]]) {
    feldOk($(id))
    $(id).value = v ?? ''
  }
  $('#kd-server').open = false
  $('#kd-notiz').disabled = true // until it is read
  zeigeMehr()
  $('#konto-dialog').showModal()
  $('#kd-label').focus()
  api('/api/agenten', { abfrage: true }).then(({ accountNotes }) => {
    if (bearbeitet !== dieses) return
    $('#kd-notiz').value = dieses.notiz = accountNotes?.[k.name] ?? ''
    $('#kd-notiz').disabled = false
  }).catch(() => {}) // then it stays as it is
  // Who checks the senders is found out by backing up, which may have happened since the page read the accounts
  api('/api/konten', { abfrage: true }).then(({ accounts }) => {
    const jetzt = accounts.find(x => x.name === k.name)
    if (jetzt && bearbeitet?.k === k) $('#kd-pruefung').replaceChildren(pruefungZeile(jetzt.senders))
  }).catch(() => {})
}
/** Password, connection and folders: each with how it stands and a button */
function zeigeMehr() {
  if (!bearbeitet) return
  const k = stand.konten.accounts.find(x => x.name === bearbeitet.k.name) ?? bearbeitet.k
  const t = testErgebnis(k.name)
  const zeile = (name, text, knopfText, tun, { klasse = 'hinweis', aus = false } = {}) => {
    const b = el('button', { type: 'button', disabled: aus, attrs: { 'aria-label': `${name}: ${knopfText}`, 'data-was': name } }, knopfText)
    b.addEventListener('click', aktion(() => tun(b)))
    return el('li', {}, el('span', {}, name), el('span', { className: klasse }, text), b)
  }
  const dran = document.activeElement?.closest?.('#kd-mehr [data-was]')?.dataset.was
  $('#kd-mehr').replaceChildren(...[
    zeile('Passwort', k.inVault ? 'im Tresor gespeichert' : 'fehlt', k.inVault ? 'Ändern …' : 'Setzen …', b => oeffnePasswort(k, b), { klasse: k.inVault ? 'hinweis' : 'warnung', aus: !stand.konten.vault }),
    k.inVault && zeile('Verbindung', serverGeaendert(k) ? 'Erst speichern, dann testen.' : t ? t.text : '', 'Testen', () => testeVerbindung(k, () => { zeigeMehr(); bearbeitet?.zeige?.() }),
      { klasse: !t || t.laeuft || serverGeaendert(k) ? 'hinweis' : t.ok ? 'ok' : 'warnung', aus: !!t?.laeuft || serverGeaendert(k) }),
    k.inVault && (k.sorter.enabled || nurImBackup(k.name)) && zeile('Zielordner', k.sorter.enabled ? 'wohin die Regeln sortieren' : 'wohin die Regeln im Backup sortieren', 'Wählen …', b => waehleOrdner(k, b)),
    // Not with „Backup sortieren“: there the rules see new mails of every folder (internal/backup/byrules.go), so a default folder would change nothing
    k.inVault && k.sorter.enabled && zeile('Standardordner', `sortiert wird: ${ordnerWort(k.sorter.folder ?? 'INBOX')}`, 'Ändern …', b => waehleStandardordner(k, b)),
  ].filter(Boolean))
  if (dran) fokusRetten($(`#kd-mehr [data-was="${dran}"]`))
}
$('#kd-server').addEventListener('input', zeigeMehr)
beiStand((teil) => { if (teil === 'konten') zeigeMehr() })

$('#kd-abbrechen').addEventListener('click', () => $('#konto-dialog').close())
$('#konto-dialog').addEventListener('close', () => {
  if (!bearbeitet) return
  const { ausloeser, k } = bearbeitet
  bearbeitet = null
  zurueckZu(ausloeser, k)
})
$('#kd-form').addEventListener('submit', async (e) => {
  e.preventDefault()
  if (!bearbeitet) return
  const felder = { user: $('#kd-user'), host: $('#kd-host'), port: $('#kd-port') }
  const LEER = { user: 'Bitte den Benutzer angeben.', host: 'Bitte den Server angeben.', port: 'Bitte den Port angeben (meist 993).' }
  const falsch = (input, text) => {
    if ($('#kd-server').contains(input)) $('#kd-server').open = true
    feldFehler(input, text)
  }
  for (const [f, input] of Object.entries(felder)) if (!input.value.trim()) return falsch(input, LEER[f])
  const { k, notiz } = bearbeitet
  const neueNotiz = $('#kd-notiz').value.trim()
  const server = serverGeaendert(k)
  try {
    await beschaeftigt($('#kd-ok'), 'Speichere …', async () => {
      if (notiz !== null && neueNotiz !== notiz) await api('/api/agenten', { method: 'PUT', body: { accountNotes: { [k.name]: neueNotiz } } })
      await api(pfad(k), {
        method: 'PATCH',
        body: { label: $('#kd-label').value, imap: { user: felder.user.value.trim(), host: felder.host.value.trim(), port: Number(felder.port.value) } },
      })
    })
  } catch (err) {
    return falsch(err.field?.startsWith('note:') ? $('#kd-notiz') : felder[err.field] ?? $('#kd-label'), err.message)
  }
  if (server) ergebnisse.delete(k.name)
  $('#konto-dialog').close()
  melde('Änderungen gespeichert.')
  guard(ladeKonten)()
})

// --- Konto hinzufuegen
const neu = { user: $('#neu-user'), host: $('#neu-host'), port: $('#neu-port'), password: $('#neu-pw'), label: $('#neu-label') }
const istAdresse = s => /^[^\s@]+@[^\s@]+$/.test(s)

// Server and port come from the address, unless the owner typed the server in
let vonHand = false
let suche = null // the last search that is running or found something: { user, abbruch, ende: Promise<found?> }
const GEFUNDEN = {
  provider: 'Gefunden in den Angaben des Anbieters.',
  dns: 'Gefunden in den Angaben des Anbieters.',
  mozilla: 'Gefunden in Mozillas Anbieterliste.',
  tried: 'Gefunden: Hier antwortet ein IMAP-Server.',
}
/** What stands under the server, and the notes that depend on it */
function zeigeServer(text = 'Wird zur E-Mail-Adresse gesucht.', klasse = '', oauth = false) {
  const hinweis = $('#neu-server-hinweis')
  hinweis.textContent = text
  hinweis.className = `feld-hinweis ${klasse}`
  const host = neu.host.value.trim()
  $('#neu-gmail').hidden = !istGmail(host)
  $('#neu-oauth').hidden = !oauth
  $('#neu-oauth').textContent = /(^|\.)(office365|outlook)\.com$/i.test(host)
    ? 'Microsoft lässt hier nur noch die Anmeldung über OAuth zu. Das kann Mail-Tools nicht, ein Passwort wird abgelehnt.'
    : 'Der Anbieter nennt nur die Anmeldung über OAuth, die Mail-Tools nicht kann. Vielleicht geht ein App-Passwort.'
}
function vergissSuche() {
  suche?.abbruch.abort()
  suche = null
}
/** Fills in server and port for the address. Resolves to: found? */
function sucheServer() {
  const user = neu.user.value.trim()
  if (suche?.user === user) return suche.ende
  vergissSuche()
  const diese = { user, abbruch: new AbortController() }
  suche = diese
  neu.host.value = ''
  neu.port.value = '993'
  zeigeServer('Suche den Server …')
  const fertig = r => {
    if (suche !== diese) return false // another address by now, or typed in
    if (!r.ok) {
      suche = null // the next try asks again
      zeigeServer(r.error, 'warnung')
      return false
    }
    for (const f of [neu.host, neu.port]) feldOk(f)
    neu.host.value = r.host
    neu.port.value = String(r.port)
    zeigeServer(GEFUNDEN[r.source], 'ok', r.oauth)
    return true
  }
  diese.ende = api('/api/konten/server', { method: 'POST', body: { user }, signal: diese.abbruch.signal })
    .then(fertig, e => fertig({ ok: false, error: e.message }))
  return diese.ende
}
neu.host.addEventListener('input', () => {
  vergissSuche()
  vonHand = !!neu.host.value.trim()
  zeigeServer(vonHand ? '' : undefined)
})
neu.user.addEventListener('change', () => {
  if (vonHand) return
  if (istAdresse(neu.user.value.trim())) return sucheServer()
  vergissSuche()
  neu.host.value = ''
  zeigeServer()
})
zeigeServer()

$('#konto-form').addEventListener('submit', aktion(async (e) => {
  e.preventDefault()
  const absenden = e.submitter ?? $('#konto-form [data-test="1"]')
  const test = absenden.dataset.test === '1'
  const user = neu.user.value.trim()
  if (!user) return feldFehler(neu.user, 'Bitte die E-Mail-Adresse angeben.')
  if (!istAdresse(user)) return feldFehler(neu.user, 'Das sieht nicht nach einer E-Mail-Adresse aus (name@beispiel.de).')
  if (!neu.host.value.trim()) {
    const name = absenden.textContent
    if (!await beschaeftigt(absenden, 'Suche den Server …', sucheServer)) return feldFehler(neu.host, 'Bitte den IMAP-Server angeben, z. B. imap.beispiel.de.')
    // The password only goes to a server the owner has seen
    $('#neu-server-hinweis').append(` Bitte ansehen, dann noch einmal „${name}“.`)
    return absenden.focus()
  }
  const port = Number(neu.port.value)
  if (!Number.isInteger(port) || port < 1 || port > 65535) return feldFehler(neu.port, 'Port als Zahl angeben (meist 993).')
  if (test && !neu.password.value) return feldFehler(neu.password, 'Zum Testen das Passwort eingeben (oder nur „Speichern“).')
  const body = {
    user, host: neu.host.value.trim(), port, password: neu.password.value, label: neu.label.value.trim(),
    method: $('#neu-methode').value, test,
  }
  const senden = b => api('/api/konten', { method: 'POST', body: b })
  let r
  try {
    r = await beschaeftigt(absenden, test ? 'Teste und speichere …' : 'Speichere …', () => senden(body))
  } catch (err) {
    if (err.field && neu[err.field]) return feldFehler(neu[err.field], err.message)
    if (err.status !== 422) throw err
    const trotzdem = await bestaetige({
      titel: 'Verbindung fehlgeschlagen',
      zeilen: [err.message, 'Trotzdem speichern? Die Angaben lassen sich danach in der Liste ändern und erneut testen.'],
      ok: 'Trotzdem speichern',
    })
    if (!trotzdem) return melde('Nicht gespeichert. Eingaben prüfen und erneut testen.')
    r = await beschaeftigt(absenden, 'Speichere …', () => senden({ ...body, test: false }))
  }
  const { name } = r.account
  if (r.test?.ok) ergebnisse.set(name, { ok: true, zeit: Date.now(), text: `Verbindung ok, ${zahl(r.test.folders)} Ordner.` })
  for (const input of Object.values(neu)) { feldOk(input); input.value = '' }
  neu.port.value = '993'
  $('#neu-methode').value = 'backup'
  vergissSuche()
  vonHand = false
  zeigeServer()
  $('#konto-neu').open = false
  await ladeKonten()
  geheZu('postfaecher', new URLSearchParams({ konto: name }).toString()) // up to its row
  melde(r.warnung ?? `Postfach ${body.label || user} gespeichert${r.test?.ok ? `, Verbindung ok (${zahl(r.test.folders)} Ordner)` : ''}.`, !!r.warnung)
}))
