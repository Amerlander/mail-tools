// View „Regeln“: the target folders of the rules, for all accounts (internal/rules/folderedit.go): a new one, another name, icon, colour or
// group, and deleting one with what becomes of its rules. Mails that are sorted already stay where they are.
import { $, el, api, aktion, beschaeftigt, bestaetige, feldFehler, feldOk, knopf, melde, zahl } from './gemeinsam.js'
import { mehrMenue, ordnerMarke } from './bausteine.js'
import { fuehreAus } from './regelaendern.js'
import { symbol } from './symbole.js'

const FARBEN = { rot: 'Rot', gelb: 'Gelb', gruen: 'Grün', tuerkis: 'Türkis', blau: 'Blau', violett: 'Violett', pink: 'Pink', braun: 'Braun', grau: 'Grau' } // as in style.css
const SYMBOLE = { // of symbole.js, those that can mean a folder
  ordner: 'Ordner', buch: 'Buch', newsletter: 'Zeitung', brief: 'Brief', gespraech: 'Gespräch', glocke: 'Glocke', blitz: 'Blitz', herz: 'Herz', konto: 'Person', projekt: 'Aktentasche',
  zeitplan: 'Uhr', sanduhr: 'Sanduhr', euro: 'Euro', beleg: 'Beleg', paket: 'Paket', archiv: 'Archiv', sicherung: 'Ablage', code: 'Code', server: 'Server', schluessel: 'Schlüssel',
  pille: 'Pille', megafon: 'Megafon', schild: 'Schild', gesperrt: 'Gesperrt',
}

const dlg = $('#zielordner-dialog')
let daten = { folders: [], groups: [], editable: false }
let ordner = null // the one being changed, null: a new one
let nachher = null
let neuLaden = async () => {}

/** laden: draws the page anew after a change */
export const beiNeuenOrdnern = (laden) => { neuLaden = laden }

export async function ladeZielordner() {
  const box = $('#regel-ordnerliste')
  try {
    daten = await api('/api/regeln/zielordner')
  } catch { // the rules cannot be read, which the page says already
    daten = { folders: [], groups: [], editable: false }
  }
  box.hidden = !daten.folders.length
  $('#btn-ordner-neu').hidden = !daten.editable
  $('#ordner-zeilen').replaceChildren(...daten.folders.map(zeile))
}

const gruppenName = key => daten.groups.find(g => g.key === key)?.name ?? key
const anzahl = n => (n ? `${zahl(n)} ${n === 1 ? 'Regel' : 'Regeln'}` : 'keine Regel')

function zeile(f) {
  return el('li', { className: 'zielordner', attrs: { 'data-ordner': f.key } }, ordnerMarke(f.name),
    el('span', { className: 'unterzeile' }, f.key === 'unbestaetigt' ? 'unbestätigte und gefälschte Absender' : [f.groups.map(gruppenName).join(', '), anzahl(f.rules)].filter(Boolean).join(' · ')),
    daten.editable && !f.fixed ? el('div', { className: 'aktion-liste' }, knopf('Bearbeiten', bearbeite(f)),
      mehrMenue(`Mehr zum Ordner ${f.name}`, () => [{ text: 'Löschen …', gefahr: true, aus: f.needed, hinweis: f.needed ? 'Mail-Tools braucht diesen Ordner selbst' : '', tun: loesche(f) }])) : '')
}

const bearbeite = f => aktion(async () => {
  if (!await oeffne(f)) return
  await neuLaden()
  melde(f ? 'Ordner geändert.' : 'Ordner angelegt. In einer Regel steht er jetzt zur Wahl, am Mailserver entsteht er mit der ersten Mail.')
})
$('#btn-ordner-neu').addEventListener('click', bearbeite(null))

// --- The dialog
const oben = name => name.split('/')[0].trim().toLowerCase()
/** Another folder under the same top one: they share a colour */
const nachbar = name => daten.folders.find(f => f !== ordner && oben(f.name) === oben(name) && oben(name) !== oben(ordner?.name ?? ''))

function wahl(box, name, eintraege, gewaehlt, inhalt) {
  box.replaceChildren(...Object.entries(eintraege).map(([wert, text]) => el('label', { title: text },
    el('input', { type: 'radio', name, value: wert, checked: wert === gewaehlt, className: 'sr-only', attrs: { 'aria-label': text } }), inhalt(wert))))
}
const gewaehlt = name => dlg.querySelector(`input[name="${name}"]:checked`)?.value ?? ''

function zeigeFarbe() {
  const n = nachbar($('#zo-name').value)
  const farbe = n?.color ?? gewaehlt('zo-farbe')
  $('#zo-symbole').className = `f-${farbe}`
  $('#zo-farben').hidden = !!n
  $('#zo-farbe-hinweis').hidden = !n
  if (n) $('#zo-farbe-hinweis').textContent = `${FARBEN[farbe] ?? farbe}, wie alles unter „${n.name.split(' / ')[0]}“.`
}

function oeffne(f) {
  ordner = f
  $('#zo-titel').textContent = f ? 'Ordner bearbeiten' : 'Neuer Ordner'
  for (const x of [$('#zo-name'), $('#zo-gruppe')]) feldOk(x)
  zeigeFehler('')
  $('#zo-name').value = f?.name ?? ''
  const symbole = f && !SYMBOLE[f.icon] ? { [f.icon]: f.icon, ...SYMBOLE } : SYMBOLE
  wahl($('#zo-symbole'), 'zo-symbol', symbole, f?.icon ?? 'ordner', wert => symbol(wert, 'ordner-symbol'))
  wahl($('#zo-farben'), 'zo-farbe', FARBEN, f?.color ?? 'blau', wert => el('span', { className: `zo-farbe f-${wert}` }))
  const mehrere = f?.groups.length > 1 // each of its keys may be in another one
  $('#zo-gruppenfeld').hidden = !daten.groups.length || f?.key === 'unbestaetigt'
  $('#zo-gruppe').replaceChildren(f && !mehrere ? '' : el('option', { value: '' }, mehrere ? `Bleibt: ${f.groups.map(gruppenName).join(', ')}` : 'Gruppe wählen …'),
    ...daten.groups.map(g => el('option', { value: g.key }, g.on ? g.name : `${g.name} (ausgeschaltet)`)))
  $('#zo-gruppe').value = f && !mehrere ? f.groups[0] ?? '' : ''
  $('#zo-hinweis').textContent = f ? 'Am Mailserver ändert sich dadurch nichts: Schon einsortierte Mails bleiben, wo sie sind. Mit neuem Namen sortieren die Regeln ab dem nächsten Lauf in den neuen Ordner.' : ''
  zeigeFarbe()
  dlg.showModal()
  $('#zo-name').focus()
  return new Promise((resolve) => { nachher = resolve })
}

$('#zo-name').addEventListener('input', zeigeFarbe)
$('#zo-farben').addEventListener('change', zeigeFarbe)

function zeigeFehler(text) {
  $('#zo-fehler').textContent = text
  $('#zo-fehler').hidden = !text
}

$('#zo-form').addEventListener('submit', async (e) => {
  e.preventDefault()
  zeigeFehler('')
  const body = { do: ordner ? 'change' : 'new', key: ordner?.key, name: $('#zo-name').value, icon: gewaehlt('zo-symbol'), color: gewaehlt('zo-farbe'), group: $('#zo-gruppe').value }
  try {
    if (await fuehreAus('/api/regeln/zielordner', body, 'Anpassen und speichern', fn => beschaeftigt($('#zo-speichern'), 'Speichere …', fn))) schliesse(true)
  } catch (err) {
    const feld = { name: $('#zo-name'), group: $('#zo-gruppe') }[err.field]
    if (feld) feldFehler(feld, err.message); else zeigeFehler(err.message)
  }
})

function schliesse(ergebnis) {
  const fn = nachher
  nachher = null
  if (dlg.open) dlg.close()
  fn?.(ergebnis)
}
$('#zo-abbrechen').addEventListener('click', () => schliesse(false))
dlg.addEventListener('close', () => schliesse(false)) // Escape

// --- Deleting one
const loesche = f => aktion(async () => {
  const wahl = el('select', { id: 'zo-regeln' }, el('option', { value: '' }, 'Bitte wählen …'), el('option', { value: '-' }, 'Mit dem Ordner löschen'),
    daten.folders.filter(x => x !== f && !x.fixed && x.key !== 'unbestaetigt').map(x => el('option', { value: x.key }, `Sortieren künftig nach „${x.name}“`)))
  const ok = $('#dlg-ok')
  const frage = bestaetige({
    titel: 'Ordner löschen?',
    zeilen: [el('p', {}, ordnerMarke(f.name), ' verschwindet aus den Regeln. Am Mailserver bleibt der Ordner mit allen Mails darin.'),
      f.rules ? el('div', { className: 'dialog-felder' }, el('label', {}, f.rules === 1 ? 'Was wird aus der Regel, die dorthin sortiert?' : `Was wird aus den ${zahl(f.rules)} Regeln, die dorthin sortieren?`, wahl)) : 'Keine Regel sortiert dorthin.',
      'Der Verlauf holt Ordner und Regeln bei Bedarf zurück.'],
    ok: 'Ordner löschen',
  })
  if (f.rules) {
    ok.disabled = true
    wahl.addEventListener('change', () => { ok.disabled = !wahl.value })
  }
  const ja = await frage
  ok.disabled = false
  if (!ja) return
  const to = wahl.value === '-' ? '' : wahl.value
  if (!await fuehreAus('/api/regeln/zielordner', { do: 'delete', key: f.key, to }, to ? 'Anpassen und Ordner löschen' : 'Ordner und Testfälle löschen')) return
  await neuLaden()
  melde('Ordner gelöscht.')
})
