// While the vault waits for the owner (Windows Hello, Touch ID, the master password), every page says so at the top: the window of the system may lie behind
// the browser, and until it is answered nothing goes on that needs a mailbox. stand.tresor holds what is asked, null while nothing is.
import { $, api, aktion, beschaeftigt, setzeStand, stand, tresorFrage } from './gemeinsam.js'

const AB = 4 // seconds: whoever answers at once is not told that something waits
let nichtVorn = false // bringing the window to the front did not work

function zeige() {
  const box = $('#tresor-frage')
  box.hidden = !stand.tresor
  if (box.hidden) return
  const text = tresorFrage() + (nichtVorn ? ' Nach vorn holen hat nicht geklappt. Öffne es mit Alt+Tab.' : '')
  if ($('#tresor-frage-text').textContent !== text) $('#tresor-frage-text').textContent = text // read aloud, so only once
  $('#tresor-vorn').hidden = !stand.tresor.front
}

async function lade() {
  const q = await api('/api/tresor', { abfrage: true }).catch(() => null) // whatever else is asked says that Mail-Tools does not answer
  const neu = q?.asks && q.seconds >= AB ? q : null
  if (!neu) nichtVorn = false
  if (neu?.asks !== stand.tresor?.asks) setzeStand('tresor', neu)
  zeige()
}

$('#tresor-vorn').addEventListener('click', aktion(async () => {
  const { ok } = await beschaeftigt($('#tresor-vorn'), 'Hole nach vorn …', () => api('/api/tresor/vorn', { method: 'POST' }))
  nichtVorn = !ok
  await lade() // it may have been answered meanwhile
}))

document.addEventListener('visibilitychange', () => { if (!document.hidden) lade() })
;(async function schleife() {
  if (!document.hidden) await lade()
  setTimeout(schleife, 2000)
})()
