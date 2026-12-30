// „Einstellungen › Programm“, images in the backup: whether it loads those a mail has on the internet (internal/backup/images.go).
import { $, api, melde, guard, aktion } from './gemeinsam.js'
import { beimZeigen } from './navigation.js'

const schalter = $('#bi-an')

const lade = async () => {
  schalter.checked = (await api('/api/backup/images')).load
  schalter.disabled = false
}
beimZeigen('einstellungen/programm', guard(lade))

schalter.addEventListener('change', aktion(async () => {
  const load = schalter.checked
  try {
    await api('/api/backup/images', { method: 'PUT', body: { load } })
  } finally {
    await lade()
  }
  melde(load ? 'Ab der nächsten Sicherung lädt Mail-Tools die Bilder neuer Mails.' : 'Mail-Tools lädt beim Sichern keine Bilder mehr aus dem Internet.')
}))
