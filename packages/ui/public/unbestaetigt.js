// „Ansehen“ beside a new sender on the overview: a dialog with the mails of one new sender as the backup has them, and the decision
// below, so that nobody has to look for the mail in the archive and then come back. One that is not backed up yet comes from the mail server.
// The same dialog leafs through the mails of „Zum Durchgehen“ (durchgehen.js).
import { $, el, api, beschaeftigt, fokusRetten, guard, knopf, kontoName, mails as mailsText, tresorHinweis, zahl } from './gemeinsam.js'
import { anhaenge, darstellung, ersteDarstellung, inhalt, kopfzeilen } from './mailvorschau.js'
import { ordnerMarke } from './bausteine.js'
import { suchen } from './suche.js'

const dlg = $('#unbestaetigt-dialog')
let absender = null // as the overview has it
let mails = [] // GET /api/unbestaetigt/mails of each account, the newest first there, with their account
let stelle = 0 // the one shown
let dran = 0 // an answer for another mail than the one wanted by now is dropped
let laufend = false // the decision is under way
let entschieden = null
let durchgehen = null // instead of absender: { weg, lassen } for the mails of „Zum Durchgehen“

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
  $('#un-titel').textContent = a.subject || '(ohne Betreff)'
  warte()
  dlg.showModal()
  $('#un-titel').focus()
  const nr = ++dran
  try {
    const listen = await Promise.all(a.accounts.map(async account =>
      (await api(`/api/unbestaetigt/mails?${new URLSearchParams({ account, address: a.address, ...(a.spam ? { spam: 1 } : {}) })}`)).map(m => ({ ...m, account }))))
    if (nr !== dran) return
    mails = listen.flat()
    zeigeFuss()
    if (mails.length) await zeigeMail(0)
    else hinweis('Von diesem Absender ist nichts mehr offen.')
  } catch (e) {
    if (nr === dran) hinweis(e.message, true)
  }
}

/** The mails of a group of „Zum Durchgehen“ (durchgehen.js), from the one at i on. Each word on a mail goes on to the next; weg(mail) and
    lassen(mail) carry it out meanwhile and throw if that fails. */
export function oeffneDurchgehen(liste, i, { weg, lassen }) {
  absender = null
  durchgehen = { weg, lassen }
  mails = liste.map(m => ({ ...m, von: m }))
  fehler('')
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
  zeigeMail(Math.min(stelle, mails.length - 1))
  $('#un-knoepfe').children[nr].focus()
}

const warte = () => $('#un-mail').replaceChildren(el('p', { className: 'hinweis', attrs: { role: 'status' } }, 'Lade Mail …'))

/** What stands where the mail would, mehr below the text */
function hinweis(text, istFehler = false, ...mehr) {
  const wer = durchgehen ? mails[stelle].from : absender.name ? `${absender.name} <${absender.address}>` : absender.address
  const konten = mails.length ? [mails[stelle].account] : absender.accounts
  $('#un-mail').replaceChildren(
    el('dl', { className: 'su-kopfzeilen' }, el('dt', {}, 'Von'), el('dd', {}, wer), el('dt', {}, 'Postfach'), el('dd', {}, konten.map(kontoName).join(', '))),
    el('p', { className: `ergebnis ${istFehler ? 'fehler' : 'teil'}`, attrs: { role: istFehler ? 'alert' : 'status' } }, text), ...mehr)
}

function fehler(text) {
  $('#un-fehler').textContent = text
  $('#un-fehler').hidden = !text
}

async function zeigeMail(i) {
  const nr = ++dran
  stelle = i
  if (durchgehen) zeigeFuss() // it names the folder of this one
  else zeigeBlaettern()
  const mail = mails[i]
  $('#un-titel').textContent = mail.subject || '(ohne Betreff)'
  if (mail.geladen) return zeichneMail(mail.geladen)
  warte()
  try {
    // The overview does not know whether a mail to go through is backed up
    if (durchgehen) mail.id ??= (await api(`/api/vorschlaege/mail?${new URLSearchParams({ account: mail.account, messageId: mail.messageId })}`)).id
    if (nr !== dran) return
    if (!mail.id) return bieteLaden(mail, 'Diese Mail ist noch nicht im Backup. Mail-Tools kann sie vom Mailserver holen, dort bleibt sie ungelesen.')
    const m = await api(`/api/suche/mail/${mail.id}`)
    if (nr === dran) zeichneMail(m)
  } catch (e) {
    if (nr === dran) hinweis(e.message, true)
  }
}

function zeichneMail(m) {
  const st = ersteDarstellung(m)
  const zeichne = () => $('#un-mail').replaceChildren(...[
    kopfzeilen(m, { ordner: false }), darstellung(m, st, () => { zeichne(); fokusRetten($('#un-mail .su-umschalter [aria-pressed="true"]')) }), inhalt(m, st), anhaenge(m, 'un-anhaenge'),
  ].filter(Boolean))
  zeichne()
  $('#un-mail').scrollTop = 0
}

/** A mail that is not backed up yet: from the mail server, but only on a click, because the vault may ask for Windows Hello */
function bieteLaden(mail, text, istFehler = false) {
  const nr = dran
  const tresor = el('p', { className: 'hinweis', attrs: { role: 'status' } })
  const k = knopf('Vom Mailserver laden', async () => {
    const seit = new Date().toISOString()
    const uhr = setInterval(() => { tresor.textContent = tresorHinweis({ phase: 'passwort', startedAt: seit }) }, 1000)
    $('#un-mail').focus() // the button loses it
    try {
      mail.geladen = await beschaeftigt(k, 'Lade Mail …', () => api('/api/unbestaetigt/mail', { method: 'POST', body: { account: mail.account, messageId: mail.messageId, ...(durchgehen ? { suggested: true } : { spam: !!absender.spam }) } }))
      if (dlg.open && mails[stelle] === mail) zeichneMail(mail.geladen) // also if the owner leafed on and came back meanwhile
    } catch (e) {
      if (nr !== dran) return
      bieteLaden(mail, e.message, true)
      if (document.activeElement === $('#un-mail')) $('#un-mail .un-laden button').focus()
    } finally {
      clearInterval(uhr)
    }
  }, '')
  hinweis(text, istFehler, el('div', { className: 'un-laden' }, k, tresor))
}

/** Several mails: one after the other */
function zeigeBlaettern() {
  const box = $('#un-blaettern')
  box.hidden = mails.length < 2
  if (box.hidden) return box.replaceChildren()
  const zu = (text, i) => {
    const k = knopf(text, () => { zeigeMail(i); fokusRetten([...box.querySelectorAll('button')].find(x => !x.disabled)) })
    k.disabled = !mails[i]
    return k
  }
  box.replaceChildren(el('span', { className: 'zahl', attrs: { role: 'status' } }, `Mail ${zahl(stelle + 1)} von ${zahl(mails.length)}`), zu('Vorige', stelle - 1), zu('Nächste', stelle + 1))
}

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
    knopf('Im Archiv suchen', () => { dlg.close(); suchen(absender.address) }),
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
  $('#un-mail').replaceChildren() // the frame of the mail goes too
  if (durchgehen) fokusRetten($('#vo-titel') ?? $('#ue-titel')) // the row it was opened from may be gone
})
