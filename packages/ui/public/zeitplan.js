// How often a run starts by itself, on the page „Postfächer“ above the list: the next run and a problem of the last one. And the start at sign-in, a setting of
// the program („Programm“).
import { $, el, api, melde, guard, aktion, wann, tresorModus } from './gemeinsam.js'
import { beimZeigen, sichtbar } from './navigation.js'
import { nachKurz } from './kurz.js'
import { MAC } from './system.js'

const SEITEN = ['postfaecher', 'einstellungen/programm']
const VON = { oberflaeche: 'von Hand', tray: 'aus dem Tray-Menü', zeitplan: 'nach Zeitplan' }

let zeitplan = null // GET /api/zeitplan
const hoerer = []
/** fn runs whenever the schedule was read anew */
export const beiZeitplan = fn => { hoerer.push(fn) }

/** What a run does, by hand or by itself. does: the method all mailboxes have, or „mixed“ (laufTut in internal/server/methode.go) */
export const wasGeschieht = does => ({
  'sort-server': 'Sichert neue Mails und sortiert dein Postfach, ohne Vorschau. Das Sortieren lässt sich rückgängig machen.',
  'sort-backup': 'Sichert neue Mails und sortiert sie im Backup. Dein Postfach bleibt, wie es ist.',
  mixed: 'Sichert neue Mails und macht in jedem Postfach, was du dafür gewählt hast.',
}[does] ?? 'Sichert neue Mails. Dein Postfach bleibt, wie es ist.')

// How soon mails are sorted that come in between two runs (internal/server/between.go), there to choose only where the schedule sorts a mailbox
const ZWISCHEN = {
  now: 'Auch in Ordnern mit eigenen Regeln. Je Postfach bleibt dafür eine Verbindung offen.',
  minutes: 'Auch in Ordnern mit eigenen Regeln. Es bleibt keine Verbindung offen.',
  hourly: 'Auch in Ordnern mit eigenen Regeln. Es bleibt keine Verbindung offen.',
  never: 'Bis dahin bleiben sie liegen, auch in Ordnern mit eigenen Regeln.',
}

function zeigeZwischen(z) {
  $('#zp-neu').hidden = !z.sorts
  if (document.activeElement !== $('#zp-zwischen')) $('#zp-zwischen').value = z.between
  $('#zp-zwischen-stand').textContent = ZWISCHEN[z.between] ?? ''
  const notizen = z.betweenNotes ?? []
  $('#zp-zwischen-notiz').hidden = !z.sorts || !notizen.length
  $('#zp-zwischen-notiz').replaceChildren(...notizen.map(n => el('p', {}, n)))
}

export async function ladeZeitplan() {
  zeigeZeitplan(await api('/api/zeitplan', { abfrage: true }))
  return zeitplan
}

function zeigeZeitplan(z) {
  zeitplan = z
  const abstand = $('#zp-abstand')
  if (document.activeElement !== abstand) abstand.value = String(z.intervalHours ?? 0)
  $('#zp-stand').textContent = !z.intervalHours ? 'Läuft nur, wenn du synchronisierst.'
    : z.running ? 'Läuft gerade.' : z.nextRunAt && new Date(z.nextRunAt) > Date.now() ? `Nächster Lauf ${wann(z.nextRunAt)}.` : 'Nächster Lauf in Kürze.'
  zeigeZwischen(z)
  const l = z.lastRun
  $('#zp-letzter').hidden = !l?.problem // one that went well shows at every mailbox
  $('#zp-letzter').textContent = l?.problem ? `Letzter Lauf ${wann(l.at)} (${VON[l.trigger] ?? l.trigger}): ${l.message}` : ''
  const a = z.autostart ?? {}
  $('#zp-autostart').checked = !!a.enabled
  $('#zp-autostart').disabled = !a.supported
  $('#zp-autostart-hinweis').textContent = a.hinweis ?? ''
  $('#zp-autostart-hinweis').hidden = !a.hinweis
  $('#zp-start').hidden = !z.intervalHours || !a.supported || !!a.enabled
  $('#zp-master').hidden = !z.intervalHours || tresorModus() !== 'master'
  for (const fn of hoerer) fn()
}

const offen = () => SEITEN.some(sichtbar)
for (const seite of SEITEN) beimZeigen(seite, guard(ladeZeitplan))
nachKurz(() => { if (offen()) guard(ladeZeitplan)() })
// Tray menu and schedule change this too; not while a change is on its way
let aendert = 0
setInterval(() => { if (offen() && !document.hidden && !aendert) ladeZeitplan().catch(() => {}) }, 3000)

/** What is chosen counts at once. If the server does not take it, the page shows again what counts. */
async function aendere(body) {
  aendert++
  try {
    zeigeZeitplan(await api('/api/zeitplan', { method: 'PUT', body }))
  } catch (e) {
    if (zeitplan) zeigeZeitplan(zeitplan)
    throw e
  } finally {
    aendert--
  }
}

$('#zp-abstand').addEventListener('change', aktion(() => aendere({ intervalHours: Number($('#zp-abstand').value) })))
$('#zp-zwischen').addEventListener('change', aktion(() => aendere({ between: $('#zp-zwischen').value })))

$('#zp-autostart').addEventListener('change', aktion(async () => {
  const box = $('#zp-autostart')
  try {
    await api('/api/autostart', { method: 'PUT', body: { enabled: box.checked } })
  } finally {
    await ladeZeitplan()
  }
  melde(box.checked ? 'Mail-Tools startet ab der nächsten Anmeldung im Hintergrund.' : `Mail-Tools startet nicht mehr ${MAC ? 'bei der Anmeldung' : 'mit Windows'}.`)
}))
