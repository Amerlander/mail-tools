// Changing any rule of the rule folder (internal/server/regelaendern.go): switching it off, deleting it, and the dialog for what the simple one
// cannot say, with the rule as text. Each says before what becomes of the mails in the backup. Nothing here moves a mail.
import { $, el, api, bestaetige, beschaeftigt, feldFehler, feldOk, kontoName, mails, tagLang, zahl } from './gemeinsam.js'
import { absender, ordnerMarke, regelMit, regelSatz, testfallFrage } from './bausteine.js'

/** Carries out a change at path and asks about its cases first. Resolves to its title, or null if the answer was no. senden: runs each request */
export async function fuehreAus(path, body, ok, senden = fn => fn()) {
  let r = await senden(() => api(path, { method: 'POST', body }))
  while (!r.title) { // again if the rules changed while the question was open
    if (!await bestaetige(testfallFrage(r, ok))) return null
    r = await senden(() => api(path, { method: 'POST', body: { ...body, token: r.token } }))
  }
  return r.title
}

export const aendere = (edit, ok, senden) => fuehreAus('/api/regeln/aenderung', edit, ok, senden)

// --- What becomes of the mails
const pfeil = () => el('span', { attrs: { 'aria-hidden': 'true' } }, '→')
const ort = (name, konto) => ordnerMarke(name || 'Posteingang', { konto })

/** v: { effect, noEffect } of the preview */
export function wirkungTeile({ effect: v, noEffect }, konto = '') {
  const satz = (...t) => el('p', {}, ...t)
  if (!v) return [el('p', { className: 'hinweis' }, `Keine Vorschau: ${noEffect}`)]
  if (v.unchanged) return [el('p', { className: 'hinweis' }, 'Noch ändert sich nichts: Die Regel bedeutet dasselbe wie vorher.')]
  if (!v.total) return [satz(el('strong', {}, v.newest ? `Unter den neuesten ${mails(v.newest)}, die in Frage kommen, passt keine.` : 'Auf keine Mail im Archiv passt diese Regel.'))]
  const weg = v.moves.reduce((s, m) => s + m.n, 0)
  const alle = v.checked >= v.total && !v.newest
  const basis = alle ? `${v.total === 1 ? 'Eine Mail' : mails(v.total)} im Archiv ${v.total === 1 ? 'passt' : 'passen'}` : `Unter den neuesten ${mails(v.newest || v.checked)}, die in Frage kommen`
  const out = []
  if (!weg) out.push(satz(el('strong', {}, alle ? `${basis}, für ${v.total === 1 ? 'sie' : 'keine'} ändert sich ${v.total === 1 ? 'nichts' : 'etwas'}.` : `${basis}, ändert sich für keine etwas.`)))
  else {
    out.push(satz(el('strong', {}, alle ? `${basis}, ${weg === v.total ? (weg === 1 ? 'sie kommt' : 'alle kommen') : `${zahl(weg)} davon ${weg === 1 ? 'kommt' : 'kommen'}`} künftig woanders hin:`
      : `${basis}, ${weg === 1 ? 'kommt eine' : `kommen ${zahl(weg)}`} künftig woanders hin:`)))
    out.push(el('ul', { className: 'wechsel' }, v.moves.slice(0, 6).map(m => el('li', {}, el('span', { className: 'zahl' }, zahl(m.n)), ort(m.from, konto), pfeil(), ort(m.to, konto),
      m.rule ? el('span', { className: 'unterzeile' }, m.self ? 'durch diese Regel' : ['Regel: ', regelMit(m.rule, m.text)]) : '')), v.moves.length > 6 ? el('li', { className: 'hinweis' }, `und ${zahl(v.moves.length - 6)} weitere Wege`) : ''))
  }
  if (v.same) out.push(el('p', { className: 'hinweis' }, `${mails(v.same)} ${v.same === 1 ? 'kommt' : 'kommen'} in denselben Ordner wie bisher, durch eine andere Regel.`))
  if (v.examples.length) {
    out.push(el('ul', { className: 're-beispiele', attrs: { 'aria-label': weg > v.examples.length ? 'Die neuesten davon' : 'Diese Mails' } }, v.examples.map((m) => {
      const [name, adresse] = absender(m.sender)
      return el('li', { title: `${m.sender}\n${kontoName(m.account)}` }, el('span', { className: 're-von' }, name || adresse), el('span', { className: 're-betreff' }, m.subject || '(ohne Betreff)'),
        el('span', { className: 'zahl' }, m.date ? tagLang(m.date) : ''))
    })))
  }
  return out
}

/** The preview of a change, in a box that fills once it is there */
function vorschauBox(edit, konto) {
  const box = el('div', { className: 're-vorschau', attrs: { 'aria-live': 'polite', 'aria-busy': 'true' } }, el('p', { className: 'hinweis' }, 'Suche passende Mails im Archiv …'))
  api('/api/regeln/aenderung/vorschau', { method: 'POST', body: edit }).then(v => wirkungTeile(v, konto), e => [el('p', { className: 'hinweis' }, `Keine Vorschau: ${e.message}`)])
    .then((teile) => { box.removeAttribute('aria-busy'); box.replaceChildren(...teile) })
  return box
}

const satzVon = r => el('p', {}, regelSatz(r.sentence), ', dann ', r.folder === 'posteingang' ? 'bleibt sie im ' : 'nach ', ordnerMarke(r.folderPath, { konto: r.account }), r.suggest ? ', nur als Vorschlag.' : '.')

/** Asks and switches a rule off. Resolves to whether it did */
export async function schalteAus(r) {
  const edit = { at: r.at, id: r.id, do: 'off' }
  const ja = await bestaetige({
    titel: 'Regel ausschalten?',
    zeilen: [satzVon(r), vorschauBox(edit, r.account), 'Sie gilt dann als nicht vorhanden. Was sie schon einsortiert hat, bleibt, wo es ist.'],
    ok: 'Ausschalten',
  })
  return ja && !!await aendere(edit, 'Ausschalten')
}

/** verlauf: the rules have versions, so deleting can be taken back */
export async function loescheRegel(r, verlauf) {
  const edit = { at: r.at, id: r.id, do: 'delete' }
  const ja = await bestaetige({
    titel: 'Regel löschen?',
    zeilen: [satzVon(r), r.disabled ? 'Sie ist ausgeschaltet, für die Mails ändert sich nichts.' : vorschauBox(edit, r.account),
      `Was sie schon einsortiert hat, bleibt, wo es ist.${verlauf ? ' Der Verlauf holt die Regel bei Bedarf zurück.' : ''}`],
    ok: 'Regel löschen', art: verlauf ? 'primaer' : 'gefahr',
  })
  return ja && !!await aendere(edit, 'Regel und Testfälle löschen')
}

// --- A rule as text
const dlg = $('#regeltext-dialog')
let regel = null
let nachher = null
let warten = null
let abfrage = null

const eingabe = () => ({ at: regel.at, id: regel.id, do: 'text', text: $('#rt-text').value, lists: $('#rt-listen-feld').hidden ? '' : $('#rt-listen').value })

/** Opens the editor for a rule of GET /api/regeln/alle. Resolves to whether it was saved */
export async function oeffneText(r) {
  const t = await api(`/api/regeln/text?${new URLSearchParams({ at: r.at, id: r.id })}`)
  regel = r
  zeigeFehler('')
  for (const [feld, text, hoch] of [[$('#rt-text'), t.text, t.lists ? 16 : 22], [$('#rt-listen'), t.lists, 9]]) {
    feldOk(feld)
    feld.value = text
    feld.rows = Math.min(hoch, Math.max(6, text.split('\n').length + 1))
  }
  $('#rt-listen-feld').hidden = !t.lists
  const geteilt = $('#rt-geteilt')
  geteilt.hidden = !t.shared.length
  geteilt.textContent = t.shared.map(l => `„${l.name}“ ${l.rules === 1 ? 'verwendet noch eine andere Regel' : `verwenden noch ${zahl(l.rules)} andere Regeln`}.`).join(' ') + ' Eine Änderung an der Liste gilt auch dort.'
  $('#rt-satz').replaceChildren()
  $('#rt-wirkung').replaceChildren()
  dlg.showModal()
  $('#rt-text').focus()
  $('#rt-text').setSelectionRange(0, 0)
  $('#rt-text').scrollTop = 0
  ladeVorschau()
  return new Promise((resolve) => { nachher = resolve })
}

function zeigeFehler(text) {
  $('#rt-fehler').textContent = text
  $('#rt-fehler').hidden = !text
}

const felder = { text: '#rt-text', lists: '#rt-listen' }

async function ladeVorschau() {
  clearTimeout(warten)
  abfrage?.abort()
  const ich = abfrage = new AbortController()
  const boxen = [$('#rt-satz'), $('#rt-wirkung')]
  for (const b of boxen) b.setAttribute('aria-busy', 'true')
  if (!$('#rt-wirkung').hasChildNodes()) $('#rt-wirkung').replaceChildren(el('p', { className: 'hinweis' }, 'Suche passende Mails im Archiv …'))
  try {
    const v = await api('/api/regeln/aenderung/vorschau', { method: 'POST', signal: ich.signal, body: eingabe() })
    if (ich !== abfrage) return
    $('#rt-satz').replaceChildren(satzVon(v.rule), v.rule.disabled ? el('p', { className: 'hinweis' }, 'Die Regel ist ausgeschaltet.') : '',
      ...(v.rule.kinds ?? []).map(k => el('p', { className: 'unterzeile' }, `„${k.name}“: `, regelSatz(k.sentence), k.note ? `. ${k.note}` : '')))
    $('#rt-wirkung').replaceChildren(...wirkungTeile(v, regel.account))
  } catch (e) {
    if (e.name === 'AbortError' || ich !== abfrage) return
    const wo = e.field === 'lists' ? 'In den Listen: ' : ''
    $('#rt-satz').replaceChildren(el('p', { className: 'warnung' }, `So lässt es sich noch nicht lesen. ${wo}${e.message}`))
    $('#rt-wirkung').replaceChildren(el('p', { className: 'hinweis' }, 'Die Vorschau kommt, sobald der Text stimmt.'))
  } finally {
    if (ich === abfrage) for (const b of boxen) b.removeAttribute('aria-busy')
  }
}

for (const id of Object.values(felder)) $(id).addEventListener('input', () => { clearTimeout(warten); warten = setTimeout(ladeVorschau, 500) })

$('#rt-form').addEventListener('submit', async (e) => {
  e.preventDefault()
  zeigeFehler('')
  try {
    if (await aendere(eingabe(), 'Anpassen und speichern', fn => beschaeftigt($('#rt-speichern'), 'Speichere …', fn))) schliesse(true)
  } catch (err) {
    if (felder[err.field]) feldFehler($(felder[err.field]), err.message); else zeigeFehler(err.message)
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
$('#rt-abbrechen').addEventListener('click', () => schliesse(false))
dlg.addEventListener('close', () => schliesse(false)) // Escape
