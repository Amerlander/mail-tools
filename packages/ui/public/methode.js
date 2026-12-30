// What a sync does with a mailbox (internal/accounts/method.go): the dialog to choose the method, of which only the chosen one unfolds its settings, and what the
// row of the mailbox says after a change (postfaecher.js). Changing the method moves nothing by itself.
import { $, el, api, beschaeftigt, feldFehler, guard, melde, speicher } from './gemeinsam.js'
import { backupStand, ladeBackup } from './sichern.js'
import { ladeKonten } from './konten.js'
import { laeufeNeu } from './sortieren.js'
import { FRISTEN, frageFrist, jahre, letzte, zaehleAlte } from './loeschfrist.js'

export const METHODEN = {
  backup: { name: 'Nur sichern', text: 'Dein Postfach bleibt, wie es ist. Das Backup hat dieselben Ordner.' },
  'sort-backup': { name: 'Backup sortieren', text: 'Dein Postfach bleibt, wie es ist. Neue Mails werden im Backup nach deinen Regeln sortiert.' },
  'sort-server': { name: 'Postfach sortieren', text: 'Neue Mails kommen auch auf dem Server in ihre Ordner. Das Backup folgt.' },
}

// --- After a change
const MERKER = 'mt-methode-neu' // account -> { von, nach }, until the owner has looked or puts it away
function gemerkt() {
  try { return JSON.parse(speicher.get(MERKER)) ?? {} } catch { return {} }
}
function merke(name, w) {
  const alle = gemerkt()
  if (w) alle[name] = w; else delete alle[name]
  speicher.set(MERKER, Object.keys(alle).length ? JSON.stringify(alle) : null)
}
/** The change of this account that still offers to tidy up, null without one */
export function gewechselt(k) {
  const w = gemerkt()[k.name]
  return w?.nach === k.method && !k.paused ? w : null
}
export const vergissWechsel = name => merke(name, null)

/** What holds now, and what tidying up would do */
export const folgeText = ({ von, nach }) => (nach === 'sort-server'
  ? von === 'sort-backup' ? 'Neue Mails kommen ab dem nächsten Lauf auch auf dem Server in ihre Ordner. Was im Backup schon sortiert ist, kannst du auch im Postfach so sortieren lassen.'
    : 'Neue Mails kommen ab dem nächsten Lauf auch auf dem Server in ihre Ordner. Vorher kannst du dir ansehen, was aus dem Posteingang umzieht.'
  : nach === 'sort-backup' ? 'Neue Mails kommen ab dem nächsten Lauf im Backup in ihre Ordner. Was schon gesichert ist, liegt dort noch wie im Postfach. Auch das kannst du sortieren lassen.'
    : 'Dein Postfach bleibt ab jetzt, wie es ist. Das Backup ist noch nach deinen Regeln sortiert. Mail-Tools kann es wieder ordnen wie dein Postfach und fragt vorher.')

/** Is there anything to tidy up after this change? Without a backup there is nothing sorted, and whoever only backs up a sorted mailbox keeps its order. */
function aufzuraeumen(k, von, nach) {
  if (!k.inVault || k.paused) return false
  if (nach === 'sort-server') return true
  return backupStand()?.accounts.find(x => x.name === k.name)?.anzeige !== 'nie' && (nach === 'sort-backup' || von === 'sort-backup')
}

// --- The dialog
const dlg = $('#methode-dialog')
let was = null // { k, ausloeser }

const wahl = (id, eintraege) => el('select', { id, autocomplete: 'off' }, eintraege.map(([value, text]) => el('option', { value }, text)))
const abgleich = wahl('me-match', [['week', 'jede Woche'], ['month', 'jeden Monat'], ['never', 'nie']])
const bleiben = wahl('me-stay', [['', 'in den Ordner „Auf dem Server gelöscht“'], ['1', 'bleiben, wo sie sind']])
const abWann = wahl('me-ab', [['', 'kein Datum, alle Mails'], ['ab', 'diesem Datum']])
const datumFeld = el('input', { id: 'me-datum', type: 'date', autocomplete: 'off', attrs: { 'aria-label': 'Nur Mails ab diesem Datum' } })
const zeileAb = el('div', { className: 'me-zeile' }, el('label', { htmlFor: abWann.id }, 'Nur Mails ab'), el('span', {}, abWann, datumFeld))
const zeileMatch = el('div', { className: 'me-zeile' }, el('label', { htmlFor: abgleich.id }, 'Alles abgleichen'), el('span', {}, abgleich, el('span', { className: 'feld-hinweis' }, 'Findet auch Mails, die vom Server verschwunden sind.')))
const zeileStay = el('div', { className: 'me-zeile' }, el('label', { htmlFor: bleiben.id }, 'Diese im Backup'), el('span', {}, bleiben))
const frist = wahl('me-frist', [['0', 'alle Mails'], ...FRISTEN.map(m => [String(m), letzte(m)])])
const fristHinweis = el('span', { className: 'feld-hinweis', id: 'me-frist-text' })
frist.setAttribute('aria-describedby', fristHinweis.id)
const zeileFrist = el('div', { className: 'me-zeile' }, el('label', { htmlFor: frist.id }, 'Auf dem Server behalten'), el('span', {}, frist, fristHinweis))
const gmail = el('p', { className: 'warnung' }, 'Gmail nutzt Labels statt Ordner. Sieh dir vor dem ersten Lauf an, was umzieht.')

const radios = Object.entries(METHODEN).map(([m, { name, text }]) => {
  const radio = el('input', { type: 'radio', name: 'me-methode', id: `me-${m}`, value: m, autocomplete: 'off', attrs: { 'aria-describedby': `me-${m}-text` } })
  const mehr = el('div', { className: 'me-mehr' })
  radio.addEventListener('change', () => { // the period was chosen for the method there is (accounts.setMethod)
    frist.value = String(m === was.k.method ? was.k.backup.serverMonths : 0)
    falte()
  })
  return { m, radio, mehr, element: el('div', { className: 'me-methode' }, el('label', { className: 'haken' }, radio, el('span', {}, el('strong', {}, name), el('span', { className: 'unterzeile', id: `me-${m}-text` }, text))), mehr) }
})
$('#me-wahl').append(...radios.map(r => r.element))
const gewaehlt = () => radios.find(r => r.radio.checked)

/** Only the chosen method shows its settings; they are the same fields, so what was set moves along */
function falte() {
  const { m } = gewaehlt()
  for (const r of radios) {
    r.mehr.hidden = r.m !== m
    if (r.m !== m) continue
    // With „Backup sortieren“ the backup does not follow the mailbox (internal/backup/match.go)
    r.mehr.append(...(m === 'sort-server' ? [gmail, zeileAb] : []), ...(m === 'sort-backup' ? [] : [zeileMatch, zeileStay]), zeileFrist)
  }
  const geht = was.k.backup.mayClear
  frist.disabled = !geht
  fristHinweis.textContent = !geht ? 'Bei Gmail löscht Mail-Tools nichts: Jede Mail liegt dort zugleich in „Alle Nachrichten“.'
    : frist.value === '0' ? '' : `${m !== 'sort-backup' && was.k.backup.match === 'never' ? 'Dafür wird jetzt regelmäßig alles abgeglichen. ' : ''}Ältere löscht Mail-Tools dort endgültig. Im Backup bleiben sie.`
  fristHinweis.hidden = !fristHinweis.textContent
  gmail.hidden = !/(^|\.)(gmail|googlemail)\.com$/i.test(was.k.imap.host)
  datumFeld.hidden = abWann.value !== 'ab'
  zeileStay.hidden = abgleich.value === 'never' // then no vanished mail is ever found
}
// The old mails go with the full match (internal/backup/clear.go), so there is no period without it
abgleich.addEventListener('change', () => { if (abgleich.value === 'never') frist.value = '0' })
frist.addEventListener('change', () => { if (frist.value !== '0' && abgleich.value === 'never') abgleich.value = 'week' })
for (const s of [abgleich, abWann, frist]) s.addEventListener('change', falte)

export function oeffneMethode(k, ausloeser) {
  was = { k, ausloeser }
  $('#me-titel').textContent = `Methode für ${k.display}`
  for (const r of radios) r.radio.checked = r.m === k.method
  abgleich.value = k.backup.match
  bleiben.value = k.backup.stay ? '1' : ''
  frist.value = String(k.backup.serverMonths)
  abWann.value = k.since ? 'ab' : ''
  datumFeld.value = k.since
  zeigeFehler('')
  falte()
  dlg.showModal()
  gewaehlt().radio.focus()
}
const zeigeFehler = (text) => { $('#me-fehler').textContent = text; $('#me-fehler').hidden = !text }

$('#me-abbrechen').addEventListener('click', () => dlg.close())
let zaehlt = null // AbortController of the count for the question
dlg.addEventListener('close', () => { zaehlt?.abort(); if (was?.ausloeser?.isConnected) was.ausloeser.focus() })

$('#me-form').addEventListener('submit', async (e) => {
  e.preventDefault()
  const { k } = was
  const nach = gewaehlt().m
  const body = {}
  if (nach !== k.method) body.method = nach
  if (nach === 'sort-server') {
    if (abWann.value && (datumFeld.validity.badInput || !datumFeld.value)) return feldFehler(datumFeld, 'Bitte ein ganzes Datum eingeben.')
    const seit = abWann.value ? datumFeld.value : ''
    if (seit !== k.since) body.since = seit
  }
  if (nach !== 'sort-backup') {
    if (abgleich.value !== k.backup.match) body.match = abgleich.value
    if (!!bleiben.value !== k.backup.stay) body.stay = !!bleiben.value
  }
  const months = Number(frist.value)
  const galt = nach === k.method ? k.backup.serverMonths : 0 // another method switches it off
  if (months !== galt) body.serverMonths = months
  if (!Object.keys(body).length) return dlg.close()
  zeigeFehler('')
  if (months && (!galt || months < galt)) { // a longer one deletes less
    zaehlt = new AbortController()
    try {
      const alte = await beschaeftigt($('#me-ok'), 'Zähle alte Mails …', () => zaehleAlte(k, months, zaehlt.signal))
      if (!await frageFrist(k, months, alte)) return $('#me-ok').focus()
      body.confirmDelete = true
    } catch (err) {
      return err.name === 'AbortError' ? null : zeigeFehler(err.message)
    } finally { zaehlt = null }
  }
  try {
    await beschaeftigt($('#me-ok'), 'Speichere …', () => api(`/api/konten/${encodeURIComponent(k.name)}`, { method: 'PATCH', body }))
  } catch (err) {
    return err.field === 'since' ? feldFehler(datumFeld, err.message) : zeigeFehler(err.message) // the page behind the dialog cannot be read now
  }
  if (body.method) merke(k.name, aufzuraeumen(k, k.method, nach) ? { von: k.method, nach } : null)
  melde(body.confirmDelete && !k.paused ? `${k.display}: Was älter als ${jahre(months)} ist, löscht der nächste Lauf vom Server.`
    : !body.method ? `${k.display}: Einstellungen gespeichert.` : k.paused ? `${k.display}: „${METHODEN[nach].name}“ gilt, sobald du das Postfach fortsetzt.` : `${k.display}: „${METHODEN[nach].name}“ gilt ab dem nächsten Lauf.`)
  await ladeKonten().catch(err => melde(err.message, true)) // draws the rows anew; the focus goes to the same button
  dlg.close()
  document.querySelector(`#pf-liste [data-konto="${CSS.escape(k.name)}"] .pf-wahl`)?.focus()
  await guard(ladeBackup)() // when everything was matched
  if (body.method) await laeufeNeu() // which of them can be undone depends on the method
})
