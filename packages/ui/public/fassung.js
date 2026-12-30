// The bar at the top: a new version is there to be installed, is on its way, or lies in place of the program file already
// (a release, or after a landing on main a build of one's own). The restart waits until nothing runs; the new version comes
// back with the same port and token, then the page reloads.
import { $, api, aktion, melde, speicher, tresorModus } from './gemeinsam.js'
import { versionText } from './ueber.js'
import { SYSTEM } from './system.js'

const NACHFRAGE = {
  hello: ' Danach fragt Windows Hello beim ersten Zugriff auf die Passwörter erneut nach PIN oder Gesicht.',
  touchid: ' Danach fragt der Mac beim ersten Zugriff auf die Passwörter erneut nach Touch ID oder dem Passwort.',
  master: ' Danach fragt Mail-Tools beim ersten Zugriff auf die Passwörter erneut nach dem Master-Passwort.',
}
let fassung = {} // zuletzt vom Server
let neuGesehen = false
let neustartSeit = 0 // seit wann die alte Fassung beendet wird (0: kein Neustart)

/** What a release has to say before its file is in place: nothing while it installs by itself and all goes well */
function updateText(u) {
  if (u?.state === 'failed') return u.error
  if (u?.state === 'downloading' && u.byHand) return `Mail-Tools ${versionText(u.latest)} wird geladen … ${Math.floor((u.progress ?? 0) * 100)} %`
  if (u?.state === 'available' && !u.auto) return `Mail-Tools ${versionText(u.latest)} ist da.`
  return ''
}

function zeigeFassung() {
  const f = fassung
  const u = f.update
  const laeuft = neustartSeit > 0
  const update = f.neu || laeuft || f.neustart ? '' : updateText(u)
  $('#fassung').hidden = !f.neu && !laeuft && !update
  $('#fassung').classList.toggle('fehler', !laeuft && (!!f.fehler || (!!update && u.state === 'failed')))
  const was = u?.state === 'installed' ? `Mail-Tools ${versionText(u.latest)}` : 'Eine neue Fassung von Mail-Tools'
  const vonHand = u?.byHand && (u.state === 'installed' || u.state === 'downloading') // asked for: it restarts by itself in a moment
  let text = update || `${was} ist installiert. Mail-Tools wechselt von selbst, sobald nichts läuft und hier `
    + `5 Minuten lang nichts bedient wurde, oder jetzt mit „Neu starten“.${NACHFRAGE[tresorModus()] ?? ''}`
  if (vonHand && f.neu) text = `Mail-Tools ${versionText(u.latest)} ist installiert. Mail-Tools startet gleich neu …`
  if (f.fehler) text = `${f.fehler} Mail-Tools läuft mit der bisherigen Fassung weiter.`
  if (f.neustart === 'wartet') text = 'Mail-Tools startet neu, sobald der laufende Vorgang fertig ist.'
  if (laeuft) {
    text = Date.now() - neustartSeit < 60_000 ? 'Mail-Tools startet neu …'
      : `Mail-Tools meldet sich nach dem Neustart nicht. Über ${SYSTEM.symbol} öffnen oder ${SYSTEM.neuOeffnen}.`
  }
  if ($('#fassung-text').textContent !== text) $('#fassung-text').textContent = text
  $('#fassung-neues').hidden = laeuft || !u?.page || !(update || (f.neu && u.state === 'installed'))
  $('#fassung-neues').href = u?.page ?? ''
  $('#btn-neustart').hidden = laeuft || !!f.neustart || !f.neu || (vonHand && !f.fehler)
  $('#btn-update').hidden = !update || u.state === 'downloading'
  $('#btn-update').textContent = u?.state === 'failed' ? 'Erneut versuchen' : 'Jetzt aktualisieren'
}

/** After an update the page says once that it happened: it may have been at night, by itself */
function versionMerken(version) {
  if (!version) return
  const vorher = speicher.get('mt-version')
  if (vorher === version) return
  speicher.set('mt-version', version)
  if (vorher) melde(`Mail-Tools ist jetzt auf Version ${versionText(version)}.`)
}

async function pruefeFassung() {
  try {
    fassung = await api('/api/fassung', { abfrage: true })
  } catch {
    if (fassung.neustart) neustartSeit ||= Date.now() // alte Fassung beendet, neue noch nicht da
    return zeigeFassung()
  }
  if ((neustartSeit || neuGesehen) && !fassung.neu) return location.reload() // die neue Fassung antwortet
  neuGesehen ||= fassung.neu
  if (fassung.neustart === 'laeuft') neustartSeit ||= Date.now()
  versionMerken(fassung.update?.version)
  zeigeFassung()
}

;(async function schleife() {
  if (!document.hidden || neustartSeit) await pruefeFassung()
  setTimeout(schleife, fassung.neustart || neustartSeit || fassung.update?.state === 'downloading' ? 1000 : 5000)
})()

$('#btn-neustart').addEventListener('click', aktion(async () => {
  fassung = await api('/api/neustart', { method: 'POST' })
  zeigeFassung()
}))

$('#btn-update').addEventListener('click', aktion(async () => {
  await api('/api/update/install', { method: 'POST' })
  await pruefeFassung()
}))
