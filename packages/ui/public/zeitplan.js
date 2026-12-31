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

/** The same as wasGeschieht in a few words, beside how often it happens */
const kurzGesagt = does => ({
  'sort-server': 'Sichert neue Mails und sortiert den Posteingang.',
  'sort-backup': 'Sichert neue Mails und sortiert sie im Backup.',
  mixed: 'Sichert neue Mails und sortiert, wo du es eingestellt hast.',
}[does] ?? 'Sichert neue Mails.')

// One choice for the two things the server keeps: how often a whole run goes through everything (intervalHours), and whether new mails come in at once or every
// few minutes, without waiting for it (between, internal/server/between.go). With the second, a whole run once a day is enough.
const EINMAL_AM_TAG = 24
/** New mails do not wait for the next whole run */
export const kommtLaufend = z => !!z.intervalHours && z.between !== 'never'
const wahlVon = z => kommtLaufend(z) ? z.between : String(z.intervalHours ?? 0)
const alsPlan = wahl => wahl === '0' ? { intervalHours: 0 } // what was chosen before stays known to the server
  : Number(wahl) ? { intervalHours: Number(wahl), between: 'never' } : { intervalHours: EINMAL_AM_TAG, between: wahl }

/** How often a whole run starts, at the start of a sentence */
const ganzerLauf = h => h === 1 ? 'Jede Stunde' : h === 24 ? 'Einmal am Tag' : `Alle ${h} Stunden`
/** How often new mails come in by themselves, at the start of a sentence */
export const wieOft = z => !kommtLaufend(z) ? ganzerLauf(z.intervalHours) : z.between === 'now' ? 'Sobald neue Mails ankommen' : 'Alle paar Minuten'

/** The choice, with an entry of its own for hours that an earlier version offered or the file holds */
function zeigeWahl(z) {
  const feld = $('#zp-abstand')
  if (document.activeElement === feld) return
  const wahl = wahlVon(z)
  if (![...feld.options].some(o => o.value === wahl)) feld.lastElementChild.before(el('option', { value: wahl }, `alle ${wahl} Stunden`))
  feld.value = wahl
}

function standSatz(z) {
  if (!z.intervalHours) return 'Läuft nur, wenn du synchronisierst.'
  const bald = !(z.nextRunAt && new Date(z.nextRunAt) > Date.now())
  if (!kommtLaufend(z)) return `${kurzGesagt(z.does)} ${z.running ? 'Läuft gerade.' : bald ? 'Nächster Lauf in Kürze.' : `Nächster Lauf ${wann(z.nextRunAt)}.`}`
  const naechstes = z.running ? 'gerade jetzt' : bald ? 'nächstes Mal in Kürze' : `nächstes Mal ${wann(z.nextRunAt)}`
  return `${kurzGesagt(z.does)} ${ganzerLauf(z.intervalHours)} alle Ordner, ${naechstes}.`
}

export async function ladeZeitplan() {
  zeigeZeitplan(await api('/api/zeitplan', { abfrage: true }))
  return zeitplan
}

function zeigeZeitplan(z) {
  zeitplan = z
  zeigeWahl(z)
  $('#zp-stand').textContent = standSatz(z)
  const notizen = z.betweenNotes ?? []
  $('#zp-zwischen-notiz').hidden = !notizen.length
  $('#zp-zwischen-notiz').replaceChildren(...notizen.map(n => el('p', {}, n)))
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

$('#zp-abstand').addEventListener('change', aktion(() => aendere(alsPlan($('#zp-abstand').value))))

$('#zp-autostart').addEventListener('change', aktion(async () => {
  const box = $('#zp-autostart')
  try {
    await api('/api/autostart', { method: 'PUT', body: { enabled: box.checked } })
  } finally {
    await ladeZeitplan()
  }
  melde(box.checked ? 'Mail-Tools startet ab der nächsten Anmeldung im Hintergrund.' : `Mail-Tools startet nicht mehr ${MAC ? 'bei der Anmeldung' : 'mit Windows'}.`)
}))
