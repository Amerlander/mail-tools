// „Einstellungen › Programm“, version: which one this is and its updates. Only a release looks for newer ones; a build of
// one's own just says what it is. What an update is doing at the moment is told by the bar at the top (fassung.js).
import { $, api, melde, guard, aktion, wann, SPRACHE, sprich, beschaeftigt, fokusRetten } from './gemeinsam.js'
import { beimZeigen, sichtbar } from './navigation.js'
import { spiele } from './auftakt.js'

export const versionText = v => (v ?? '').replace(/^v/, '')

const STAND = {
  available: v => `${v}, noch nicht installiert`,
  downloading: v => `${v}, wird gerade geladen`,
  installed: v => `${v}, installiert ab dem nächsten Neustart`,
  failed: v => `${v}, noch nicht installiert`, // why is below (#up-grund)
}

function zeige(u) {
  $('#up-version').textContent = u.version ? versionText(u.version) : `Eigener Build${u.build ? ` (${u.build})` : ''}`
  for (const e of document.querySelectorAll('.up-sucht')) e.hidden = !u.checks
  $('#up-auto-zeile').hidden = !u.checks
  $('#up-auto').checked = u.auto
  $('#up-hinweis').textContent = u.checks
    ? 'Mail-Tools fragt beim Start und einmal am Tag bei GitHub nach einer neuen Version. Gewechselt wird erst, wenn nichts läuft. '
      + 'Postfächer, Regeln und Backup bleiben, wie sie sind.'
    : u.version ? 'Unter diesem System sucht Mail-Tools nicht nach Updates.' : 'Nach Updates suchen nur die Versionen, die auf GitHub veröffentlicht sind.'
  $('#up-neueste').textContent = STAND[u.state]?.(versionText(u.latest))
    ?? (u.state === 'current' ? 'Du hast die neueste.' : 'noch nicht bekannt')
  $('#up-grund').textContent = u.state === 'failed' ? u.error : ''
  $('#up-grund').hidden = u.state !== 'failed'
  $('#up-neues').hidden = !u.page || u.state === 'current'
  $('#up-neues').href = u.page ?? ''
  $('#up-gesucht').textContent = u.checked ? wann(u.checked) : 'noch nie'
}

$('#up-sprache').value = SPRACHE
$('#up-sprache').addEventListener('change', aktion(() => sprich($('#up-sprache').value)))

const lade = async () => zeige(await api('/api/update', { abfrage: true }))
beimZeigen('einstellungen/programm', guard(lade))
setInterval(() => { if (sichtbar('einstellungen/programm')&& !document.hidden) lade().catch(() => {}) }, 2000)

$('#up-auto').addEventListener('change', aktion(async () => {
  const an = $('#up-auto').checked
  try {
    await api('/api/update', { method: 'PUT', body: { auto: an } })
  } finally {
    await lade()
  }
  melde(an ? 'Neue Versionen installieren sich ab jetzt von selbst.' : 'Neue Versionen werden ab jetzt nur noch angezeigt.')
}))

$('#up-suchen').addEventListener('click', aktion(async () => {
  const u = await beschaeftigt($('#up-suchen'), 'Suche …', () => api('/api/update/check', { method: 'POST' }))
  zeige(u)
  fokusRetten($('#up-suchen'))
  if (u.state === 'current') melde('Du hast die neueste Version.')
}))

// The opening film again, whoever asks for it waits a little longer for it; it ends on the sheet the link is on
$('#up-auftakt').addEventListener('click', async () => {
  const knopf = $('#up-auftakt')
  try {
    await spiele({ ziel: () => knopf.closest('.blatt'), fokus: () => knopf, frist: 8000 })
  } catch (e) {
    console.info('Mail-Tools: no opening film.', e.message)
    melde('Der Auftakt lässt sich hier nicht abspielen. Er braucht einen Browser mit 3D-Grafik.')
  }
})
