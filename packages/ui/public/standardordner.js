// The default folder of an account: where the rules without a folder of their own sort. Opened under „Postfächer“
// (internal/server/regelorte.go). Saving moves nothing, it holds from the next run on.
import { $, el, api, beschaeftigt, feldFehler, feldOk, zahl } from './gemeinsam.js'
import { ordnerSymbol, ordnerWort } from './bausteine.js'

const dlg = $('#standard-dialog')
let konto = null // the account as oeffneStandardordner got it
let stand = null // { now, gone, folders } of GET /api/konten/{name}/standardordner
let speichert = false // then the dialog stays open until the answer is there
let nachher = null // resolves what oeffneStandardordner returned

const pfad = () => `/api/konten/${encodeURIComponent(konto.name)}/standardordner`

/** Resolves to the name of the folder chosen, or null if nothing changed */
export function oeffneStandardordner(k) {
  konto = k
  stand = null
  $('#so-konto').textContent = `Postfach ${k.display}. Regeln ohne eigenen Ordner sortieren hier.`
  $('#so-wahl').disabled = true
  $('#so-wahl').replaceChildren(el('option', { value: '' }, 'Lese die Ordner auf dem Mailserver …'))
  feldOk($('#so-wahl'))
  zeigeFehler('')
  zeige()
  dlg.showModal()
  $('#so-titel').focus()
  lade()
  return new Promise((resolve) => { nachher = resolve })
}

async function lade() {
  const diese = konto
  try {
    const r = await api(pfad())
    if (konto !== diese) return // closed or another account by now
    stand = r
  } catch (e) {
    if (konto === diese) {
      $('#so-wahl').replaceChildren()
      zeigeFehler(e.message)
    }
    return
  }
  $('#so-wahl').replaceChildren(
    stand.gone ? el('option', { value: '' }, `${ordnerWort(stand.now)} (nicht mehr da)`) : '',
    ...stand.folders.map(f => el('option', { value: f.path, disabled: !!f.taken }, f.taken ? `${ordnerWort(f.name)} (eine Regel dort nimmt alle Mails)` : ordnerWort(f.name))))
  $('#so-wahl').value = stand.gone ? '' : stand.now
  $('#so-wahl').disabled = false
  $('#so-wahl').focus()
  zeige()
}

const gewaehlt = () => stand?.folders.find(f => f.path === $('#so-wahl').value)

/** What the folder chosen means: the one before is left alone, and what of the mails that lie there already */
function zeige() {
  const f = gewaehlt()
  const neu = f && (stand.gone || f.path !== stand.now) ? f : null
  $('#so-bild').replaceChildren(ordnerSymbol(f?.name ?? 'INBOX', konto.name))
  $('#so-ok').disabled = !neu
  $('#so-folge').hidden = !neu
  if (!neu) return
  const vorher = stand.folders.find(x => x.path === stand.now)
  $('#so-vorher').hidden = !vorher
  $('#so-vorher').textContent = !vorher ? '' : /^inbox$/i.test(vorher.path) ? 'Der Posteingang wird dann nicht mehr sortiert.' : `„${ordnerWort(vorher.name)}“ wird dann nicht mehr sortiert.`
  $('#so-alle').checked = false
  $('#so-alle-feld').hidden = !neu.mails
  $('#so-alle-text').textContent = neu.mails === 1 ? 'Auch die Mail sortieren, die schon im Ordner liegt' : `Auch die ${zahl(neu.mails)} Mails sortieren, die schon im Ordner liegen`
  $('#so-ohne').hidden = !!neu.mails
}
$('#so-wahl').addEventListener('change', () => { feldOk($('#so-wahl')); zeigeFehler(''); zeige() })

function zeigeFehler(text) {
  $('#so-fehler').textContent = text
  $('#so-fehler').hidden = !text
}

$('#so-form').addEventListener('submit', async (e) => {
  e.preventDefault()
  zeigeFehler('')
  const f = gewaehlt()
  if (!f) return
  speichert = $('#so-abbrechen').disabled = true
  try {
    await beschaeftigt($('#so-ok'), 'Speichere …', () => api(pfad(), { method: 'PUT', body: { path: f.path, all: $('#so-alle').checked } }))
  } catch (err) {
    return err.field ? feldFehler($('#so-wahl'), err.message) : zeigeFehler(err.message)
  } finally {
    speichert = $('#so-abbrechen').disabled = false
  }
  schliesse(ordnerWort(f.name))
})

function schliesse(ergebnis) {
  const fn = nachher
  nachher = konto = null
  if (dlg.open) dlg.close()
  fn?.(ergebnis)
}
$('#so-abbrechen').addEventListener('click', () => schliesse(null))
dlg.addEventListener('cancel', (e) => { if (speichert) e.preventDefault() })
dlg.addEventListener('close', () => schliesse(null))
