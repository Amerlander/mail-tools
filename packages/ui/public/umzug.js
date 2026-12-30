// A home for the program: started from the downloads folder or a temporary one (straight out of a ZIP too) and still without
// data, Mail-Tools asks where to live, before anything else is loaded. Then it copies itself there, starts and ends here;
// the page waits until the new one answers at the same address. If there is a Mail-Tools already, that one is opened, or
// brought up to date first if this one is newer.
import { $, api, beschaeftigt, feldFehler, feldOk, melde } from './gemeinsam.js'

const NACHRICHT = 'mt-umzug' // for the page after the move

export async function umzugAngebot() {
  return api('/api/umzug')
}

/** After the move, or after „Hier lassen“: says where Mail-Tools is now */
export function umzugNachricht() {
  const text = sessionStorage.getItem(NACHRICHT)
  sessionStorage.removeItem(NACHRICHT)
  if (text) melde(text)
}

/** Shows the offer and ends once the owner wants to stay. After a move the page loads anew. */
export async function umzugFragen({ home, offer }) {
  $('#ansichten').innerHTML = await (await fetch('umzug.html')).text() // our own file, never data
  document.body.classList.add('nur-frage')
  const [ordner, ok, bleiben] = [$('#um-ordner'), $('#um-ok'), $('#um-bleiben')]

  let ziel // what is known of the folder typed in: { eingabe, exists, update: { from, to } }
  function zeigeZiel(z) {
    ziel = z
    ok.textContent = z.update ? 'Aktualisieren' : z.exists ? 'Öffnen' : 'Umziehen'
    bleiben.textContent = z.update ? 'Bisherige öffnen' : 'Hier lassen' // „Hier lassen“ would start an empty second one
    $('#um-hinweis').textContent = z.update
      ? `In diesem Ordner: ${z.update.from}. Heruntergeladen: ${z.update.to}. Ersetzt wird nur das Programm; Postfächer, Regeln und Mails bleiben, wie sie sind.`
      : z.exists ? 'In diesem Ordner liegt schon ein Mail-Tools. Es wird geöffnet, überschrieben wird nichts.'
        : 'Mit gesicherten Mails kann der Ordner viele Gigabyte groß werden. Er sollte deshalb nicht in einer Cloud wie OneDrive liegen.'
  }
  $('#um-titel').textContent = offer.update ? 'Neue Version von Mail-Tools' : offer.exists ? 'Mail-Tools gibt es hier schon' : 'Mail-Tools braucht einen festen Platz'
  $('#um-lage').textContent = `Gerade läuft es ${offer.temp ? 'aus einem temporären Ordner, den Windows jederzeit leeren kann' : 'aus dem Downloads-Ordner'}. `
    + (offer.update ? 'Deine Postfächer und Mails liegen bei dem bisherigen Mail-Tools, das sich damit aktualisieren lässt.'
      : offer.exists ? 'Deine Postfächer und Mails liegen bei dem anderen.'
        : 'Postfächer, Passwörter und gesicherte Mails legt Mail-Tools neben sich ab. Zieh es deshalb zuerst um: Es kopiert sich in den neuen Ordner, macht dort weiter und steht im Startmenü.')
  ordner.value = offer.dir
  zeigeZiel({ ...offer, eingabe: offer.dir })
  if (offer.problem) feldFehler(ordner, offer.problem)
  else $('#um-titel').focus({ preventScroll: true })

  // Another folder: say at once whether it works
  async function pruefe() {
    const eingabe = ordner.value
    try {
      const z = await api('/api/umzug/pruefen', { method: 'POST', body: { dir: eingabe } })
      feldOk(ordner)
      zeigeZiel({ ...z, eingabe })
    } catch (e) {
      zeigeZiel({ eingabe })
      if (e.field) feldFehler(ordner, e.message)
    }
  }
  ordner.addEventListener('change', pruefe)

  const fehler = (e) => {
    if (e.field) return feldFehler(ordner, e.message)
    $('#um-fehler').textContent = e.message
    $('#um-fehler').hidden = false
  }
  async function versuche(knopf, text, fn) {
    $('#um-fehler').hidden = true
    ordner.disabled = ok.disabled = bleiben.disabled = true
    try {
      return await beschaeftigt(knopf, text, fn)
    } catch (e) {
      ordner.disabled = false
      fehler(e)
    } finally {
      ordner.disabled = ok.disabled = bleiben.disabled = false
    }
  }

  const umziehen = (knopf, text, update) => versuche(knopf, text, async () => {
    const r = await api('/api/umzug', { method: 'POST', body: { dir: ordner.value, update } })
    if (r.url) return bleibtGesperrt(location.replace(r.url)) // the one there runs already, at its own address
    await neuesAntwortet(home)
    sessionStorage.setItem(NACHRICHT, [r.updated ? `Mail-Tools in ${r.dir} ist aktualisiert: ${r.update.to}. Die heruntergeladene Datei kannst du löschen.`
      : r.exists ? `Mail-Tools aus ${r.dir} ist geöffnet.`
        : `Mail-Tools liegt jetzt in ${r.dir} und steht im Startmenü. Die heruntergeladene Datei kannst du löschen.`, r.note].filter(Boolean).join(' '))
    return bleibtGesperrt(location.reload())
  })

  $('#um-form').addEventListener('submit', async (ev) => {
    ev.preventDefault()
    if (ordner.value !== ziel.eingabe) { // Enter in the field: the button may say something else for this folder
      const gelesen = ok.textContent
      await pruefe()
      if (ok.textContent !== gelesen) return
    }
    umziehen(ok, ziel.update ? 'Aktualisiere …' : ziel.exists ? 'Öffne …' : 'Ziehe um …', !!ziel.update)
  })

  await new Promise((fertig) => {
    bleiben.addEventListener('click', () => {
      if (ziel.update) return umziehen(bleiben, 'Öffne …', false)
      return versuche(bleiben, 'Einen Moment …', async () => {
        await api('/api/umzug/bleiben', { method: 'POST' })
        fertig()
      })
    })
  })
  sessionStorage.setItem(NACHRICHT, `Mail-Tools bleibt in ${offer.from}. Dort liegen auch seine Daten, also dort nicht aufräumen.`)
  document.body.classList.remove('nur-frage')
}

const bleibtGesperrt = () => new Promise(() => {}) // until the browser has loaded the other page

/** Until the program in the new folder answers here. An older version in that folder does not know the question, that is an answer too. */
async function neuesAntwortet(alt) {
  for (const ende = Date.now() + 45_000; Date.now() < ende;) {
    await new Promise(r => setTimeout(r, 400))
    try {
      const res = await fetch('/api/umzug', { headers: { 'X-Mail-Abfrage': '1' }, signal: AbortSignal.timeout(3000) })
      if ((await res.json().catch(() => ({}))).home !== alt) return
    } catch { /* the old one has ended or is about to, the new one is not there yet */ }
  }
  throw new Error('Mail-Tools meldet sich im neuen Ordner nicht. Es steht im Startmenü unter „Mail-Tools“, starte es dort.')
}
