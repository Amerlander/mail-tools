// „Ansehen“ beside a new sender on the overview: a dialog with the mails of one new sender as the backup has them, and the decision
// below, so that nobody has to look for the mail in the archive and then come back. One that is not backed up yet comes from the mail server.
// The same dialog leafs through the mails of „Zum Durchgehen“ (durchgehen.js). It is the mail window (mailfenster.js) with something to decide.
import { $, api, beschaeftigt, fokusRetten, guard, knopf, mails as mailsText } from './gemeinsam.js'
import { ordnerMarke } from './bausteine.js'
import { blaettern, mailLeser, oeffneVonAbsender, seitenliste } from './mailfenster.js'
import { suchen } from './suche.js'

const dlg = $('#unbestaetigt-dialog')
let absender = null // as the overview has it
let mails = [] // GET /api/unbestaetigt/mails of each account, the newest first there, with their account
let stelle = 0 // the one shown
let dran = 0 // the mails of a sender that is no longer the one here are dropped
let laufend = false // the decision is under way
let entschieden = null
let durchgehen = null // instead of absender: { weg, lassen } for the mails of „Zum Durchgehen“

const leser = mailLeser({
  box: $('#un-mail'), titel: $('#un-titel'),
  hole: async (m) => {
    // The overview does not know whether a mail to go through is backed up
    if (durchgehen) m.id ??= (await api(`/api/suche/stelle?${new URLSearchParams({ account: m.account, messageId: m.messageId })}`)).id
    return m.id ? api(`/api/suche/mail/${m.id}`) : null
  },
  vomServer: m => () => api('/api/unbestaetigt/mail', { method: 'POST', body: { account: m.account, messageId: m.messageId, ...(durchgehen ? { suggested: true } : { spam: !!absender.spam }) } }),
})
const liste = seitenliste(i => zeigeMail(i))
$('#un-flaeche').prepend(liste.element)

/** What the button for „genuine“ is called: one's own address makes no rule, so there is no sender to vouch for */
export const echtText = a => (a.spam ? 'Ist echt' : a.own ? 'In den Posteingang' : 'Absender ist echt')
const spamText = a => (a.spam ? 'Ist Spam' : 'Spam')

/** a.spam: a sender of „Vielleicht kein Spam“, whose mails lie in spam. beiWort(genuine) carries the decision out and throws if that fails; what it returns runs once the dialog is closed. */
export async function oeffneUnbestaetigt(a, beiWort) {
  absender = a
  durchgehen = null
  entschieden = beiWort
  mails = []
  stelle = 0
  fehler('')
  zeigeFuss()
  setzeListe()
  $('#un-titel').textContent = a.subject || '(ohne Betreff)'
  leser.warte()
  dlg.showModal()
  $('#un-titel').focus()
  const nr = ++dran
  const wer = { from: a.name ? `${a.name} <${a.address}>` : a.address, konten: a.accounts }
  try {
    const listen = await Promise.all(a.accounts.map(async account =>
      (await api(`/api/unbestaetigt/mails?${new URLSearchParams({ account, address: a.address, ...(a.spam ? { spam: 1 } : {}) })}`)).map(m => ({ from: wer.from, ...m, account }))))
    if (nr !== dran) return
    mails = listen.flat()
    zeigeFuss()
    setzeListe()
    if (mails.length) zeigeMail(0)
    else leser.hinweis(wer, 'Von diesem Absender ist nichts mehr offen.')
  } catch (e) {
    if (nr === dran) leser.hinweis(wer, e.message, true)
  }
}

/** The mails at the side; one alone needs no list */
function setzeListe() {
  dlg.classList.toggle('einzeln', mails.length < 2)
  if (mails.length < 2) return
  const oben = liste.element.scrollTop
  liste.setze([{ titel: durchgehen ? 'Zum Durchgehen' : absender.name || absender.address, mails: mails.map(m => ({ ...m, date: m.date ?? m.at })) }], stelle)
  liste.element.scrollTop = oben // without the mail that was dealt with, it stays where it was
}

/** The mails of a group of „Zum Durchgehen“ (durchgehen.js), from the one at i on. Each word on a mail goes on to the next; weg(mail) and
    lassen(mail) carry it out meanwhile and throw if that fails. */
export function oeffneDurchgehen(dort, i, { weg, lassen }) {
  absender = null
  durchgehen = { weg, lassen }
  mails = dort.map(m => ({ ...m, von: m }))
  stelle = i
  fehler('')
  setzeListe()
  dlg.showModal()
  zeigeMail(i)
  $('#un-titel').focus()
}

/** Carries the word out and shows the next mail, the button stays under the pointer and keeps the focus */
function weiter(tun, nr) {
  const [m] = mails.splice(stelle, 1)
  fehler('')
  tun(m.von).catch((e) => { if (dlg.open && durchgehen) fehler(`${m.subject || '(ohne Betreff)'}: ${e.message}`) })
  if (!mails.length) return dlg.close()
  stelle = Math.min(stelle, mails.length - 1)
  setzeListe()
  zeigeMail(stelle)
  $('#un-knoepfe').children[nr].focus()
}

function fehler(text) {
  $('#un-fehler').textContent = text
  $('#un-fehler').hidden = !text
}

function zeigeMail(i) {
  stelle = i
  if (durchgehen) zeigeFuss() // it names the folder of this one
  else zeigeBlaettern()
  if (mails.length > 1) liste.markiere(i)
  return leser.zeige(mails[i])
}

/** Without room for the list at the side */
const zeigeBlaettern = () => blaettern($('#un-blaettern'), stelle, mails.length, zeigeMail)

function zeigeFuss() {
  zeigeBlaettern()
  if (durchgehen) {
    const { folder, account } = mails[stelle]
    $('#un-frage').replaceChildren('„Wegsortieren“ markiert die Mail als gelesen und verschiebt sie nach ', ordnerMarke(folder, { konto: account }), '.')
    return $('#un-knoepfe').replaceChildren(
      knopf('Schließen', () => dlg.close()),
      knopf('Im Posteingang lassen', () => weiter(durchgehen.lassen, 1), ''),
      knopf('Wegsortieren', () => weiter(durchgehen.weg, 2), 'primaer'))
  }
  const n = mails.length || absender.n
  $('#un-frage').textContent = absender.spam
    ? `${absender.network ? 'Die Mail kommt von einem Gerät aus deinem Netz, prüfen lässt sich das nicht. ' : ''}„Ist echt“ holt ${n > 1 ? `alle ${mailsText(n)} dieses Absenders` : 'die Mail'} aus dem Spam, und Mail-Tools sortiert den Absender nicht mehr dorthin. „Ist Spam“ lässt alles liegen, und Mail-Tools fragt nicht mehr nach.`
    : `„${echtText(absender)}“ legt ${n > 1 ? `alle ${mailsText(n)} dieses Absenders` : 'die Mail'} in den Posteingang${absender.own ? '' : ', neue bleiben auch dort'}. „Spam“ verschiebt sie in den Spam.`
  // Neither is the filled button: which one is right is what the owner is here to find out
  const wort = (text, genuine) => {
    const k = knopf(text, guard(() => entscheide(genuine, k)), '')
    return k
  }
  $('#un-knoepfe').replaceChildren(
    knopf('Alle Mails des Absenders', guard(() => oeffneVonAbsender(absender.address, (address) => { dlg.close(); suchen(address) }))),
    knopf('Schließen', () => dlg.close()),
    wort(echtText(absender), true), wort(spamText(absender), false))
}

async function entscheide(genuine, k) {
  const alle = [...dlg.querySelectorAll('#un-knoepfe button')]
  fehler('')
  laufend = true
  for (const b of alle) b.disabled = true
  $('#un-titel').focus() // the button loses it
  let danach
  try {
    danach = await beschaeftigt(k, absender.spam && !genuine ? 'Merke …' : 'Verschiebe …',() => entschieden(genuine))
  } catch (e) {
    if (!dlg.open) throw e // Escape twice closes it while the move is under way
    fehler(e.message)
    return
  } finally {
    laufend = false
    for (const b of alle) b.disabled = false
  }
  dlg.close()
  await danach()
}

dlg.addEventListener('cancel', (e) => { if (laufend) e.preventDefault() })
dlg.addEventListener('close', () => {
  dran++
  leser.leere()
  if (durchgehen) fokusRetten($('#vo-titel') ?? $('#ue-titel')) // the row it was opened from may be gone
})
