// Which folder of an account the mails of a target go to: one the account has, or a new one. The same dialog in the assistant and
// under „Postfächer“ (internal/server/kontoordner.go). Saving changes nothing on the mail server: a new folder is
// created with the first mail, and mails that are somewhere already stay there.
import { $, el, api, beschaeftigt, feldFehler, feldOk, knopf } from './gemeinsam.js'
import { ladeOrdnerBilder, ordnerMarke } from './bausteine.js'

const ANDERER = 'anderer' // value of „Anderer Name …“; the others are path:<path> and neu:<name>

const dlg = $('#ordner-dialog')
let was = null // { konto, gruppe, dryRunId } as oeffneOrdnerwahl got them
let speichert = false // then the dialog stays open until the answer is there
let zeilen = [] // [{ platz, wahl (select), name (input), vorher (value when it opened) }]
let nachher = null // resolves what oeffneOrdnerwahl returned

const pfad = () => `/api/konten/${encodeURIComponent(was.konto)}/ordner${was.entwurf ? '?entwurf' : ''}`

/** Opens the choice for an account. gruppe: only the targets of this rule group; ziel: only the target with this key; entwurf: for the draft of the rules (entwurf.js), the
    account gets it when that is taken over. Resolves to: was anything saved? */
export function oeffneOrdnerwahl({ konto, titel, gruppe = '', ziel = '', dryRunId = '', entwurf = false }) {
  was = { konto, gruppe, ziel, dryRunId, entwurf }
  zeilen = []
  $('#ow-titel').textContent = titel
  dlg.showModal()
  $('#ow-titel').focus()
  lade()
  return new Promise((resolve) => { nachher = resolve })
}

async function lade() {
  const diese = was
  zeigeFehler('')
  $('#ow-ok').disabled = true
  $('#ow-zeilen').replaceChildren(el('p', { className: 'hinweis', attrs: { role: 'status' } }, 'Lese die Ordner auf dem Mailserver …'))
  try {
    const r = await api(`${pfad()}${was.dryRunId ? `?dryRunId=${encodeURIComponent(was.dryRunId)}` : ''}`)
    if (was !== diese) return // closed or another account by now
    zeige(r)
  } catch (e) {
    if (was !== diese) return
    $('#ow-zeilen').replaceChildren(el('p', { className: 'ergebnis fehler', attrs: { role: 'alert' } }, e.message),
      el('p', {}, knopf('Noch einmal versuchen', lade, '')))
  }
}

function zeige({ places, folders }) {
  const dran = places.filter(p => (!was.gruppe || p.groups.includes(was.gruppe)) && (!was.ziel || p.key === was.ziel))
  zeilen = dran.map(p => neueZeile(p, folders))
  $('#ow-zeilen').replaceChildren(...zeilen.map(z => z.element))
  $('#ow-ok').disabled = false
  const erste = zeilen.find(z => z.platz.state === 'gone' || z.platz.state === 'several') ?? zeilen[0]
  erste?.wahl.focus()
}

function neueZeile(platz, folders) {
  const { state, now } = platz
  const id = `ow-${platz.key}`
  const option = (value, text) => el('option', { value }, text)
  const z = { platz }
  z.wahl = el('select', { id })
  if (state === 'gone') z.wahl.append(option('', `${now.name} (nicht mehr da)`))
  if (state === 'several') z.wahl.append(option('', 'Bitte wählen …'))
  if (folders.length) z.wahl.append(el('optgroup', { label: 'Deine Ordner' }, folders.map(f => option(`path:${f.path}`, f.name))))
  const neu = [...new Set([state === 'new' ? now.name : '', platz.new])].filter(Boolean)
  z.wahl.append(el('optgroup', { label: 'Neu anlegen' }, neu.map(n => option(`neu:${n}`, n)), option(ANDERER, 'Anderer Name …')))
  if (state === 'there' && !folders.some(f => f.path === now.path)) z.wahl.prepend(option(`path:${now.path}`, now.name)) // chosen by hand in accounts.json
  z.vorher = state === 'there' ? `path:${now.path}` : state === 'new' ? `neu:${now.name}` : ''
  z.wahl.value = z.vorher

  z.name = el('input', { id: `${id}-name`, type: 'text', autocomplete: 'off', maxLength: 200, placeholder: 'z. B. Belege / 2026', attrs: { 'aria-label': `Name des neuen Ordners für ${platz.target}` } })
  const nameBox = el('div', { hidden: true }, z.name)
  const passt = folders.find(f => f.path === platz.fits)
  const hinweis = el('p', { className: 'hinweis', id: `${id}-text` })
  const zeigeHinweis = () => {
    const v = z.wahl.value
    nameBox.hidden = v !== ANDERER
    hinweis.className = v ? 'hinweis' : 'warnung'
    hinweis.replaceChildren(...(!v ? [state === 'gone' ? 'Mails dafür bleiben liegen, bis du einen anderen wählst.' : 'Diesen Ordner gibt es mehrfach. Vorher sortiert Mail-Tools in diesem Postfach nichts.']
      : v === ANDERER ? ['Ein „/“ trennt die Ebenen. Angelegt wird er mit der ersten Mail.']
        : v.startsWith('neu:') ? ['Neu, wird mit der ersten Mail angelegt. ', passt ? knopf(`„${passt.name}“ gibt es schon, den nehmen`, () => { setze(`path:${passt.path}`); z.wahl.focus() }) : '']
          : []))
    hinweis.hidden = !hinweis.textContent
  }
  const setze = (v) => { z.wahl.value = v; feldOk(z.wahl); zeigeHinweis() }
  z.wahl.setAttribute('aria-describedby', hinweis.id)
  z.wahl.addEventListener('change', () => { feldOk(z.wahl); zeigeHinweis(); if (z.wahl.value === ANDERER) z.name.focus() })
  zeigeHinweis()
  z.element = el('div', { className: 'ow-zeile' },
    el('label', { htmlFor: id }, ordnerMarke(platz.target)),
    el('div', { className: 'ow-wahl' }, z.wahl, nameBox, hinweis))
  return z
}

function zeigeFehler(text) {
  $('#ow-fehler').textContent = text
  $('#ow-fehler').hidden = !text
}

$('#ow-form').addEventListener('submit', async (e) => {
  e.preventDefault()
  zeigeFehler('')
  const places = []
  for (const z of zeilen) {
    const v = z.wahl.value
    if (v === z.vorher) continue
    if (v === ANDERER && !z.name.value.trim()) return feldFehler(z.name, 'Bitte einen Namen eingeben.')
    places.push({ key: z.platz.key, ...(v === ANDERER ? { name: z.name.value.trim() } : v.startsWith('neu:') ? { name: v.slice(4) } : { path: v.slice(5) }) })
  }
  if (!places.length) return dlg.close()
  speichert = $('#ow-abbrechen').disabled = true
  try {
    await beschaeftigt($('#ow-ok'), 'Speichere …', async () => {
      await api(pfad(), { method: 'PUT', body: { places } })
      await ladeOrdnerBilder()
    })
  } catch (err) {
    const z = err.field && zeilen.find(x => x.platz.key === err.field)
    if (z) return feldFehler(z.wahl.value === ANDERER ? z.name : z.wahl, err.message)
    return zeigeFehler(err.message)
  } finally {
    speichert = $('#ow-abbrechen').disabled = false
  }
  const fertig = nachher
  nachher = null
  dlg.close()
  fertig?.(true)
})
$('#ow-abbrechen').addEventListener('click', () => dlg.close())
dlg.addEventListener('cancel', (e) => { if (speichert) e.preventDefault() })
dlg.addEventListener('close', () => {
  was = null
  const fertig = nachher
  nachher = null
  fertig?.(false)
})
