// „Falscher Ordner“: the dialog that moves one sorted mail to another folder or back to the inbox, takes that back, and
// offers a rule for the next ones. One click moves; what happened stands in the same dialog, with „Rückgängig“.
import { $, el, api, melde, guard, knopf, nichtSortiert } from './gemeinsam.js'
import { absender, avatar, istBeiseite, kontoZiele, ordnerFarbe, ordnerMarke, POSTEINGANG, regelWort } from './bausteine.js'
import { oeffneRegel } from './regeleditor.js'

const HAND = 'von-hand' // rule ID of a move by the owner (sorter.ManualRule)
const ZURUECK = 'zurueck-ohne-regel' // of a mail no rule matched any more (sorter.BackRule)
const LESBAR = pfad => (pfad === 'INBOX' ? POSTEINGANG.name : pfad)

const dlg = $('#korrektur-dialog')
let mail = null // { account, runId, messageId, from, subject, folder, rule, byHand } as the lists have it
let davor = [] // where it was before each move made in this dialog, for „Rückgängig“
let geaendert = false
let laufend = null // the move under way
let nachher = null // resolves what oeffneKorrektur returned

const vonRegel = m => !!m.rule && m.rule !== HAND && m.rule !== ZURUECK && !istBeiseite(m.rule)
const istEigene = m => !!m.rule?.startsWith('eigene:')
const seineRegel = m => el('strong', {}, regelWort(m.rule))
const liegtIn = () => mail.byHand?.folder ?? mail.folder
/** Where a mail can go, by the path the lists have */
const ziele = () => [{ ...POSTEINGANG, name: 'INBOX' }, ...kontoZiele(mail.account)]
const marke = pfad => ordnerMarke(pfad, { konto: mail.account, text: LESBAR(pfad) })
/** Two lines: the folder the mail lies in (wo: „Liegt“), and what there is to say about it */
const ort = (wo, pfad, ...dazu) => el('div', { className: 'ko-ort' },
  el('p', { className: 'ko-ordner' }, el('span', {}, `${wo} ${pfad === 'INBOX' ? 'im' : 'in'} `), marke(pfad)), el('p', {}, dazu))

/** Opens the dialog for a mail of a list; mail.byHand follows what happens. Resolves to whether anything was moved. */
export function oeffneKorrektur(m) {
  mail = m
  davor = []
  geaendert = false
  zeigeWahl()
  dlg.showModal()
  $('#ko-titel').focus()
  return new Promise((resolve) => { nachher = resolve })
}

/**
 * What stands behind a mail in a list: the rule that moved it, where the owner has put it since, and the button (not where the server is left alone).
 * danach runs after a move, for a page that has more to draw anew; wer stands there instead of the rule.
 */
export function korrekturFeld(m, danach = null, wer = regelWort(m.rule)) {
  const box = el('span', { className: 'ml-korrektur' })
  const zeige = () => box.replaceChildren(
    el('span', { className: 'ml-wer' }, el('span', {}, wer),
      m.byHand && m.rule !== HAND ? el('span', { className: 'ml-hand' }, 'von dir nach ', ordnerMarke(m.byHand.folder, { konto: m.account, text: LESBAR(m.byHand.folder), kurz: true })) : ''),
    nichtSortiert(m.account) ? '' : korrekturKnopf(m, () => {
      zeige()
      box.querySelector('button').focus()
      return danach?.(m)
    }))
  zeige()
  return box
}

/** The button alone, below the open mail (imFenster in mailliste.js) */
export const korrekturImFenster = (m, neu) => (nichtSortiert(m.account) ? null : korrekturKnopf(m, neu))

export function korrekturKnopf(m, danach) {
  const text = m.byHand ? 'Ändern' : 'Falscher Ordner'
  const k = knopf(text, guard(async () => { if (await oeffneKorrektur(m)) await danach() }))
  k.setAttribute('aria-label', `${text}: ${m.subject || 'Mail ohne Betreff'}`)
  return k
}

// --- What the dialog shows
function zeige(titel, inhalt, knoepfe) {
  const [name, adresse] = absender(mail.from)
  $('#ko-titel').textContent = titel
  $('#ko-inhalt').replaceChildren(...[
    el('div', { className: 'ko-mail' }, avatar(name || adresse, ordnerFarbe(liegtIn(), mail.account)),
      el('div', {}, el('strong', {}, name || adresse || '(ohne Absender)'), el('span', { className: 'ko-betreff' }, mail.subject || '(ohne Betreff)'))),
    ...inhalt].filter(Boolean))
  $('#ko-knoepfe').replaceChildren(...knoepfe)
}

const regelKnopf = klasse => knopf(istEigene(mail) ? 'Eigene Regel ändern …' : 'Regel anlegen …', guard(regelFuerNaechste), klasse)
const zuKnopf = (text, klasse = '') => knopf(text, () => dlg.close(), klasse)

/** Where the mail is and who put it there */
function herkunft() {
  const wer = mail.byHand || mail.rule === HAND ?['Von dir dorthin verschoben. ', mail.byHand?.runId ? knopf('Rückgängig', () => zurueck()) : '']
    : vonRegel(mail) ? ['Sortiert von der ', istEigene(mail) ? 'eigenen ' : '', 'Regel ', seineRegel(mail), '.']
      : istBeiseite(mail.rule) ? [mail.rule === 'unbestaetigt' ? 'Beiseitegelegt: Der Absender ist neu, und seine Herkunft ist nicht bestätigt.' : 'Beiseitegelegt: Der Absender ist neu oder du selbst, und die Prüfung seiner Herkunft ist fehlgeschlagen.']
      : ['Dorthin zurückgelegt, weil keine Regel mehr passte.']
  return ort('Liegt', liegtIn(), ...wer)
}

/** The first state: one click on a folder moves the mail. hinweis: what just happened, art its colour. */
function zeigeWahl(hinweis = '', art = 'ok') {
  const meldung = hinweis ? el('p', { className: `ergebnis ${art}`, attrs: { role: art === 'fehler' ? 'alert' : 'status' } }, hinweis) : ''
  if (!mail.messageId) {
    return zeige('Falscher Ordner', [herkunft(),
      el('p', { className: 'ergebnis teil' }, 'Diese Mail kann Mail-Tools nicht verschieben: Ihr fehlt die Message-ID, an der es sie im Ordner wiederfinden würde. Verschieb sie im Mailprogramm. Eine Regel für die nächsten geht trotzdem.')],
    [zuKnopf('Schließen'), regelKnopf('primaer')])
  }
  zeige('Falscher Ordner', [meldung, herkunft(),
    el('h3', { id: 'ko-frage' }, 'Wohin gehört sie?'),
    el('div', { className: 'ko-ziele', attrs: { role: 'group', 'aria-labelledby': 'ko-frage' } }, ziele().filter(o => o.name !== liegtIn()).map((o) => {
      const k = knopf('', () => verschiebe(o))
      k.append(marke(o.name))
      return k
    })),
    el('p', { id: 'ko-lauf', className: 'hinweis', attrs: { role: 'status' } }, 'Ein Klick verschiebt die Mail sofort auf dem Server. Das lässt sich rückgängig machen.')],
  [zuKnopf('Schließen')])
}

/** The mail is not where the log says: nothing can be moved, the rule for the next ones still can be made */
function zeigeWeg(text) {
  zeige('Mail nicht gefunden', [el('p', { className: 'ergebnis teil', attrs: { role: 'alert' } }, text)], [zuKnopf('Schließen'), regelKnopf('primaer')])
}

/** When the backup did not follow: the search goes by it */
const IM_BACKUP = {
  open: 'Im Backup zieht sie noch um, das geschieht von selbst. Auf dem Server ist alles richtig.',
  failed: 'Im Backup liegt sie noch im bisherigen Ordner, die Suche zeigt sie dort. Auf dem Server ist alles richtig.',
  cold: 'Im Backup liegt sie nur noch in der zweiten Kopie und bleibt dort im bisherigen Ordner, die Suche zeigt sie dort. Auf dem Server ist alles richtig.',
}

function zeigeVerschoben(backup) {
  const weiter = !vonRegel(mail) ? ['Für die nächsten Mails dieser Art kannst du eine Regel anlegen.']
    : [`Die nächsten ${mail.folder === 'INBOX' ? 'lässt' : 'sortiert'} die ${istEigene(mail) ? 'eigene ' : ''}Regel `, seineRegel(mail),
        ` weiter ${mail.folder === 'INBOX' ? 'im Posteingang' : `nach „${mail.folder}“`}. `,
        istEigene(mail) ? 'Soll das anders werden, ändere sie.'
          : mail.byHand.folder === 'INBOX' ? 'Mit einer eigenen Regel bleiben auch sie im Posteingang.'
            : 'Mit einer eigenen Regel kommen auch sie gleich hierher.']
  zeige('Verschoben', [
    ort('Liegt jetzt', mail.byHand.folder, 'Dort bleibt sie auch bei späteren Läufen. ', knopf('Rückgängig', () => zurueck())),
    IM_BACKUP[backup] ? el('p', { className: 'ergebnis teil' }, IM_BACKUP[backup]) : '',
    el('h3', {}, 'Und die nächsten?'),
    el('p', {}, weiter)],
  [zuKnopf('Fertig'), regelKnopf('primaer')])
}

/** Taken back, but the folder it came from is gone: the log does not know the mail in the inbox, so it cannot be moved from here */
function zeigeImPosteingang(k) {
  zeige('Rückgängig gemacht', [
    ort('Liegt jetzt', 'INBOX', `Ihren ursprünglichen Ordner „${LESBAR(k.folder)}“ gibt es nicht mehr.`),
    IM_BACKUP[k.backup] ? el('p', { className: 'ergebnis teil' }, IM_BACKUP[k.backup]) : ''],
  [zuKnopf('Schließen'), regelKnopf('primaer')])
}

// --- What it does
/** Runs a move with everything locked; the title takes the focus the buttons lose */
async function mache(text, fn) {
  for (const b of dlg.querySelectorAll('button')) b.disabled = true
  const lauf = $('#ko-lauf')
  if (lauf) lauf.textContent = text
  $('#ko-titel').focus()
  dlg.setAttribute('aria-busy', 'true')
  laufend = fn()
  try { await laufend } catch (e) {
    if (!dlg.open) melde(e.message, true)
    else if (e.status === 404) zeigeWeg(e.message)
    else zeigeWahl(e.message, 'fehler')
  } finally {
    laufend = null
    dlg.removeAttribute('aria-busy')
    if (dlg.open) $('#ko-titel').focus()
  }
}

const verschiebe = o => mache(`Verschiebe nach „${LESBAR(o.name)}“ …`, async () => {
  const k = await api('/api/sorter/korrektur', { method: 'POST', body: { account: mail.account, runId: mail.runId, messageId: mail.messageId, folder: o.key } })
  davor.push(mail.byHand ?? null)
  mail.byHand = { folder: k.folder, runId: k.runId }
  geaendert = true
  zeigeVerschoben(k.backup)
})

const zurueck = () => mache('Mache rückgängig …', async () => {
  const k = await api('/api/sorter/korrektur/zurueck', { method: 'POST', body: { account: mail.account, runId: mail.byHand.runId } })
  geaendert = true
  const war = liegtIn()
  // An earlier move of the owner may be behind it; of one from before this dialog only the folder is known
  mail.byHand = davor.length ? davor.pop() : k.folder === mail.folder ? null : { folder: k.folder }
  if (!k.restored) return zeigeWeg(`Die Mail liegt nicht mehr in „${LESBAR(war)}“. Du hast sie wohl schon selbst verschoben oder gelöscht, sie bleibt, wo sie ist.`)
  if (k.inbox) return zeigeImPosteingang(k)
  if (mail.rule === HAND && !davor.length) { // the list was about this very move, which is gone
    melde(`Rückgängig gemacht. Die Mail liegt wieder in „${LESBAR(k.folder)}“.`)
    return dlg.close()
  }
  if (IM_BACKUP[k.backup]) zeigeWahl(`Rückgängig gemacht. ${IM_BACKUP[k.backup]}`, 'teil'); else zeigeWahl('Rückgängig gemacht.')
})

/** The rule for the next ones, filled in from the mail; of an own rule that sorted it, that rule: it would come first */
async function regelFuerNaechste() {
  const { from, subject, rule, byHand } = mail
  const folder = ziele().find(o => o.name === byHand?.folder)?.key ?? ''
  const fertig = nachher
  nachher = null // the list hears of it when the editor is closed too
  const verschoben = geaendert
  dlg.close()
  try {
    const eigene = istEigene({ rule }) ? (await api('/api/regeln/eigene')).find(r => r.id === rule) : null
    if (await oeffneRegel({ rule: eigene && { ...eigene, folder: folder || eigene.folder }, from, subject, folder })) {
      melde('Regel gespeichert. Sie gilt ab dem nächsten Lauf.')
      document.dispatchEvent(new Event('regel-gespeichert')) // the view „Regeln“ may lie behind the dialog
    }
  } finally {
    fertig?.(verschoben)
  }
}

dlg.addEventListener('cancel', (e) => { if (laufend) e.preventDefault() })
dlg.addEventListener('close', () => {
  const fertig = nachher
  nachher = null
  if (fertig) Promise.resolve(laufend).catch(() => {}).then(() => fertig(geaendert)) // Escape twice closes it while a move is under way
})
