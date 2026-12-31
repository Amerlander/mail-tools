// The mail window: a mail of any list, open over the page, with the other mails of the list at its side, so that nobody has to leave the page to look at
// the mails something is about. A list names a mail by what it has of it: doc (its ID in the search index), path (its folder in the backup) or messageId.
// What is not backed up yet comes from the mail server, but only on a click.
import { el, api, beschaeftigt, fokusRetten, knopf, kontoName, melde, tagLang, tresorFrage, zahl } from './gemeinsam.js'
import { absender, avatar, ordnerFarbe, ordnerSymbol } from './bausteine.js'
import { anhaenge, darstellung, ersteDarstellung, inhalt, kopfzeilen } from './mailvorschau.js'

const SCHUB = 200 // rows of the side list at first and with every „Weitere“
const SCHMAL = matchMedia('(max-width: 900px)') // the list and the mail take turns, as in style.css

const betreff = m => m.subject || '(ohne Betreff)'
/** The account a mail is in, konto: that of its list */
const kontoVon = (m, konto) => m.account ?? m.konto ?? konto
/** Can the window find this mail? */
export const oeffenbar = (m, konto) => !!(m.hole || m.doc || kontoVon(m, konto) && (m.messageId || m.path))

// --- One open mail
/**
 * Shows one mail after the other in box, its subject in titel. A mail: { subject, from, account }; hole(mail, vorbei) resolves to the message (/api/suche/mail/{id}) or to
 * null if it is not backed up; vorbei() says that the owner has leafed on, so nobody needs it any more. vomServer(mail) loads it from the mail server (false: it cannot). ordner: say in which folder of the backup it lies.
 */
export function mailLeser({ box, titel, ordner = false, hole, vomServer }) {
  let dran = 0 // an answer for another mail than the one wanted by now is dropped
  let offen = null
  const geladen = new Map() // from the mail server: mail -> message

  const warte = () => box.replaceChildren(el('p', { className: 'hinweis', attrs: { role: 'status' } }, 'Lade Mail …'))

  /** What stands where the mail would, mehr below the text */
  function hinweis({ from, konten }, text, istFehler = false, ...mehr) {
    box.replaceChildren(
      el('dl', { className: 'su-kopfzeilen' }, el('dt', {}, 'Von'), el('dd', {}, from), el('dt', {}, 'Postfach'), el('dd', {}, konten.map(kontoName).join(', '))),
      el('p', { className: `ergebnis ${istFehler ? 'fehler' : 'teil'}`, attrs: { role: istFehler ? 'alert' : 'status' } }, text), ...mehr)
  }
  const zuMail = (mail, ...was) => hinweis({ from: mail.from, konten: [mail.account] }, ...was)

  function zeichne(m, notiz) {
    const st = ersteDarstellung(m)
    const male = () => box.replaceChildren(...[
      notiz ? el('p', { className: 'ergebnis' }, notiz) : '', kopfzeilen(m, { ordner }),
      darstellung(m, st, () => { male(); fokusRetten(box.querySelector('.su-umschalter [aria-pressed="true"]')) }), inhalt(m, st), anhaenge(m, `${box.id}-anhaenge`),
    ].filter(Boolean))
    male()
    box.scrollTop = 0
  }

  async function zeige(mail) {
    const nr = ++dran
    offen = mail
    titel.textContent = betreff(mail)
    if (geladen.has(mail)) return zeichne(geladen.get(mail), mail.notiz)
    const uhr = setTimeout(warte, box.children.length ? 200 : 0) // leafing on, the mail before stays until the next one is there
    try {
      const m = await hole(mail, () => nr !== dran)
      if (nr !== dran) return
      if (m) zeichne(m, mail.notiz)
      else if (vomServer(mail)) bieteLaden(mail, 'Diese Mail ist noch nicht im Backup. Mail-Tools kann sie vom Mailserver holen, dort bleibt sie ungelesen.')
      else zuMail(mail, 'Der Suchindex kennt diese Mail gerade nicht, deshalb lässt sie sich hier nicht zeigen.')
    } catch (e) {
      if (nr === dran) zuMail(mail, e.message, true)
    } finally {
      clearTimeout(uhr)
    }
  }

  /** A mail that is not backed up yet: from the mail server, but only on a click, because the vault may ask for Windows Hello */
  function bieteLaden(mail, text, istFehler = false) {
    const nr = dran
    const tresor = el('p', { className: 'hinweis', attrs: { role: 'status' } })
    const k = knopf('Vom Mailserver laden', async () => {
      const uhr = setInterval(() => { tresor.textContent = tresorFrage() }, 1000)
      box.focus() // the button loses it
      try {
        const m = await beschaeftigt(k, 'Lade Mail …', vomServer(mail))
        if (offen === mail) { geladen.set(mail, m); zeichne(m, mail.notiz) } // also if the owner leafed on and came back meanwhile
      } catch (e) {
        if (nr !== dran) return
        bieteLaden(mail, e.message, true)
        if (document.activeElement === box) box.querySelector('.un-laden button').focus()
      } finally {
        clearInterval(uhr)
      }
    }, '')
    zuMail(mail, text, istFehler, el('div', { className: 'un-laden' }, k, tresor))
  }

  /** The frame of the mail goes too, and what came from the mail server */
  function leere() {
    dran++
    offen = null
    geladen.clear()
    box.replaceChildren()
  }
  return { zeige, warte, hinweis, leere }
}

// --- The list at its side
/**
 * oeffne(i) shows the mail at this place, counted over all groups. setze(gruppen, i, …): [{ titel, ordner?, konto?, mails, wo? (whose, below the title), anzahl? (if not
 * all are loaded yet), wahl? (where mails have a tick: { an(mail) -> bool, setze(mail, an), angebot (unticked from the start) }) }], with rows at least up to i;
 * laden(offset) resolves to { mails, noch } for the last group, noch are left then. markiere(i): that one is open. zeigeWahl(i): its tick has changed.
 * leertaste(): the space bar on the open mail, where it has a tick.
 */
export function seitenliste(oeffne, leertaste = null) {
  const element = el('nav', { className: 'mf-liste', attrs: { 'aria-label': 'Mails' } })
  let alle = [] // { mail, gruppe }
  let zeilen = []
  const zahlen = new Map() // group -> where its number stands
  let offen = 0
  let ul = null
  let nachladen = null
  let rest = 0 // so many are still to be loaded

  const mehr = knopf('', async () => {
    const ab = zeilen.length
    if (ab === alle.length) await beschaeftigt(mehr, 'Lade …', ladeNach)
    zeichne(ab + SCHUB)
    zeilen[ab]?.focus()
  })

  async function ladeNach() {
    const gruppe = alle.at(-1).gruppe
    const { mails, noch } = await nachladen(alle.length)
    alle.push(...mails.map(mail => ({ mail, gruppe })))
    rest = mails.length ? noch : 0
  }

  function zeile({ mail, gruppe }, i) {
    const [name, adresse] = absender(mail.from)
    const k = el('button', { type: 'button', className: 'mf-zeile', tabIndex: -1, title: `${mail.from}\n${betreff(mail)}` },
      avatar(name || adresse, ordnerFarbe(gruppe.ordner ?? '', gruppe.konto)),
      el('span', { className: 'mf-von' }, name || adresse || '(ohne Absender)'), el('span', { className: 'mf-datum' }, mail.date ? tagLang(mail.date) : ''),
      el('span', { className: 'mf-betreff' }, betreff(mail)), gruppe.wahl ? el('span', { className: 'mf-wahl' }) : '')
    k.addEventListener('click', () => oeffne(i))
    return k
  }

  /** Only what the owner changed says so in its row: taken out, or added where nothing was ticked */
  function zeigeZeile(i) {
    const { mail, gruppe: { wahl } } = alle[i]
    if (!wahl) return
    const an = wahl.an(mail)
    zeilen[i].classList.toggle('abgewaehlt', !an && !wahl.angebot)
    zeilen[i].querySelector('.mf-wahl').textContent = an === !wahl.angebot ? '' : an ? 'kommt mit' : 'bleibt liegen'
  }

  function zeigeZahl({ mails, wahl, anzahl }) {
    const an = wahl ? mails.filter(wahl.an).length : mails.length
    return an < mails.length && (an || !wahl.angebot) ? `${zahl(an)} von ${zahl(mails.length)}` : zahl(anzahl ?? mails.length)
  }

  function zeigeWahl(i) {
    const { gruppe } = alle[i]
    zeigeZeile(i)
    zahlen.get(gruppe).textContent = zeigeZahl(gruppe)
  }

  /** Adds the rows that are missing up to bis */
  function zeichne(bis) {
    for (const x of alle.slice(zeilen.length, bis)) {
      const i = zeilen.length
      if (alle[i - 1]?.gruppe !== x.gruppe) {
        const { titel, ordner, konto, wo } = x.gruppe
        const n = el('span', { className: 'zahl' }, zeigeZahl(x.gruppe))
        zahlen.set(x.gruppe, n)
        ul = el('ul')
        mehr.before(el('div', { className: 'mf-gruppe' }, el('h3', {}, ordner === undefined ? '' : ordnerSymbol(ordner, konto), titel), n,
          wo ? el('span', { className: 'unterzeile' }, wo) : ''), ul)
      }
      zeilen.push(zeile(x, i))
      ul.append(el('li', {}, zeilen[i]))
      zeigeZeile(i)
    }
    const n = alle.length - zeilen.length || rest
    mehr.hidden = !n
    mehr.textContent = n === 1 ? 'Noch eine anzeigen' : `Weitere ${zahl(Math.min(n, SCHUB))} anzeigen`
  }

  function setze(gruppen, i = 0, { titel = '', hinweis = '', laden = null, noch = 0 } = {}) {
    alle = gruppen.flatMap(gruppe => gruppe.mails.map(mail => ({ mail, gruppe })))
    zeilen = []
    zahlen.clear()
    nachladen = laden
    rest = noch
    element.replaceChildren(titel ? el('p', { className: 'mf-titel' }, titel) : '', hinweis ? el('p', { className: 'hinweis' }, hinweis) : '', mehr)
    zeichne(i + SCHUB)
  }

  function markiere(i) {
    if (i >= zeilen.length) zeichne(i + SCHUB)
    zeilen[offen]?.removeAttribute('aria-current')
    if (zeilen[offen]) zeilen[offen].tabIndex = -1
    offen = i
    zeilen[i].setAttribute('aria-current', 'true')
    zeilen[i].tabIndex = 0 // one stop for Tab, inside the arrows go on
    zeilen[i].scrollIntoView({ block: 'nearest' })
  }

  /** The arrows, Home and End, also from what stands below the mail */
  function taste(e) {
    const nach = { ArrowDown: offen + 1, ArrowUp: offen - 1, Home: 0, End: zeilen.length - 1 }[e.key]
    if (nach === undefined || e.ctrlKey || e.altKey || e.metaKey) return
    e.preventDefault()
    if (nach < 0 || nach >= zeilen.length || nach === offen) return
    oeffne(nach)
    zeilen[nach].focus()
  }
  element.addEventListener('keydown', taste)

  // On the row that is open the space bar has nothing to open, so it ticks. A button is pressed when the key goes up, so that is held back, too
  const aufOffener = e => e.key === ' ' && leertaste && alle[offen]?.gruppe.wahl && e.target === zeilen[offen]
  element.addEventListener('keydown', (e) => {
    if (!aufOffener(e)) return
    e.preventDefault()
    if (!e.repeat) leertaste()
  })
  element.addEventListener('keyup', (e) => { if (aufOffener(e)) e.preventDefault() })

  return { element, setze, markiere, zeigeWahl, taste, mail: i => alle[i], anzahl: () => alle.length, zeile: i => zeilen[i] }
}

/** „Mail 3 von 12 · Vorige · Nächste“ in box, where there is no room for the list: oeffne(i) as in seitenliste, zurListe shows it there */
export function blaettern(box, i, n, oeffne, zurListe = null) {
  box.hidden = n < 2
  if (box.hidden) return box.replaceChildren()
  const zu = (text, j) => {
    const k = knopf(text, () => { oeffne(j); fokusRetten([...box.querySelectorAll('button')].find(x => !x.disabled)) })
    k.disabled = j < 0 || j >= n
    return k
  }
  box.replaceChildren(el('span', { className: 'zahl', attrs: { role: 'status' } }, `Mail ${zahl(i + 1)} von ${zahl(n)}`), zurListe ? knopf('Liste', zurListe) : '', zu('Vorige', i - 1), zu('Nächste', i + 1))
}

// --- The window
const titel = el('h2', { id: 'mf-titel', tabIndex: -1 })
const pager = el('div', { className: 'un-blaettern' })
const box = el('div', { id: 'mf-mail', className: 'mail-ansicht', tabIndex: 0, attrs: { role: 'region', 'aria-labelledby': 'mf-titel' } })
const knoepfe = el('div', { className: 'dialog-knoepfe' })
const liste = seitenliste((i) => { zeige(i); if (dlg.classList.contains('zeigt-liste')) { zeigeListe(false); titel.focus() } }, () => waehle())
const dlg = el('dialog', { className: 'mail-dialog mail-fenster', attrs: { 'aria-labelledby': 'mf-titel' } },
  el('div', { className: 'mf-flaeche' }, liste.element, el('div', { className: 'mf-offen' }, titel, pager, box)),
  el('div', { className: 'mail-dialog-fuss' }, knoepfe))
document.body.append(dlg)

const leser = mailLeser({
  box, titel, ordner: true,
  hole: async (m, vorbei) => {
    if (m.hole) return m.hole()
    m.doc ||= (await api(`/api/suche/stelle?${new URLSearchParams({ account: m.account, messageId: m.messageId ?? '', path: m.path ?? '' })}`)).id
    return m.doc && !vorbei() ? api(`/api/suche/mail/${m.doc}`) : null
  },
  vomServer: m => m.messageId && (() => api('/api/suche/holen', { method: 'POST', body: { account: m.account, messageId: m.messageId, folder: m.folder } })),
})
let stelle = 0
let auf = null // what oeffneMails was called with, and fertig: resolves it
const fuer = new Map() // mail of a list -> as the reader wants it

function zeigeListe(an) {
  dlg.classList.toggle('zeigt-liste', an)
  if (an) liste.zeile(stelle)?.focus()
}

function zeige(i) {
  stelle = i
  const { mail: m, gruppe } = liste.mail(i)
  // Where it lies on the server, as far as the list knows: it is looked for there first
  if (!fuer.has(m)) fuer.set(m, { hole: m.hole, doc: m.doc, messageId: m.messageId, path: m.path, notiz: m.notiz, subject: m.subject, from: m.from, account: kontoVon(m, gruppe.konto), folder: m.byHand?.folder ?? m.source ?? m.in ?? m.folder ?? '' })
  liste.markiere(i)
  blaettern(pager, i, liste.anzahl(), zeige, () => zeigeListe(true))
  zeigeKnoepfe()
  leser.zeige(fuer.get(m))
}

/** Ticks the open mail or takes its tick away, in the list behind the window, too */
function waehle() {
  const { mail, gruppe: { wahl } } = liste.mail(stelle)
  wahl.setze(mail, !wahl.an(mail))
  liste.zeigeWahl(stelle)
  knoepfe.querySelector('.mf-haken input').checked = wahl.an(mail)
}

function haken(mail, wahl) {
  const h = el('input', { type: 'checkbox', checked: wahl.an(mail) })
  h.addEventListener('change', waehle)
  h.addEventListener('keydown', (e) => { if (!SCHMAL.matches) liste.taste(e) }) // after a click here the arrows still go on
  return el('label', { className: 'haken mf-haken', title: 'In der Liste daneben auch mit der Leertaste' }, h, 'Mit verschieben')
}

function zeigeKnoepfe() {
  const { mail, gruppe } = liste.mail(stelle)
  knoepfe.replaceChildren(
    auf.seite ? knopf(auf.seite.text, () => { const { tun } = auf.seite; dlg.close(); tun() }) : el('span'),
    gruppe.wahl ? haken(mail, gruppe.wahl) : '',
    ...[gruppe.knoepfe?.(mail, zeigeKnoepfe) ?? []].flat().filter(Boolean),
    knopf('Schließen', schliesseMails, ''))
}

/**
 * Opens the mails of a list: gruppen as in seitenliste, there also knoepfe(mail, neu) -> what stands below a mail, neu draws it anew. start: the mail to begin with,
 * without one the first. titel and hinweis stand above the list, seite: { text, tun } the way to a page that has more. laden, noch: as in seitenliste.
 * Resolves to the mail that was open last, once the window is closed.
 */
export function oeffneMails({ gruppen, start = null, seite = null, ...mehr }) {
  auf = { seite }
  const alle = gruppen.flatMap(g => g.mails)
  const i = Math.max(0, alle.indexOf(start))
  liste.setze(gruppen, i, mehr)
  dlg.classList.toggle('einzeln', alle.length === 1 && !mehr.noch)
  dlg.classList.toggle('zeigt-liste', !start && alle.length > 1)
  dlg.showModal()
  liste.element.scrollTop = 0
  zeige(i)
  if (alle.length > 1 && (!SCHMAL.matches || !start)) liste.zeile(i).focus({ preventScroll: true }) // the arrows go on from there
  else titel.focus()
  return new Promise((fertig) => { auf.fertig = fertig })
}

export const schliesseMails = () => dlg.close()

dlg.addEventListener('close', () => {
  const zuletzt = liste.mail(stelle).mail
  leser.leere()
  fuer.clear()
  auf.fertig(zuletzt)
})

// --- Lists that open it
/** Examples of a rule ([{ id (in the search index), account, from, subject, date }]), text says what they are */
export function beispielListe(beispiele, text) {
  const liste = beispiele.map(m => ({ ...m, doc: m.id }))
  return el('ul', { className: 're-beispiele', attrs: { 'aria-label': text } }, liste.map((m) => {
    const [name, adresse] = absender(m.from)
    const k = el('button', { type: 'button', className: 'ml-oeffnen' }, betreff(m))
    k.addEventListener('click', () => oeffneMails({ gruppen: [{ titel: text, mails: liste }], start: m }))
    return el('li', { title: `${m.from}\n${kontoName(m.account)}` }, el('span', { className: 're-von' }, name || adresse), el('span', { className: 're-betreff' }, k), el('span', { className: 'zahl' }, m.date ? tagLang(m.date) : ''))
  }))
}

/** All mails of a sender that the archive has, the newest first. suchen(address) goes on in the archive */
export async function oeffneVonAbsender(address, suchen) {
  const laden = async (offset) => {
    const { mails, total } = await api(`/api/suche/absender?${new URLSearchParams({ address, offset })}`)
    return { mails: mails.map(m => ({ ...m, doc: m.id })), noch: Math.max(0, total - offset - mails.length), total }
  }
  const { mails, noch, total } = await laden(0)
  if (!mails.length) return melde('Von diesem Absender liegt noch keine Mail im Archiv.')
  await oeffneMails({ gruppen: [{ titel: address, mails, anzahl: total }], titel: 'Alle Mails im Archiv von', seite: { text: 'Im Archiv weitersuchen', tun: () => suchen(address) }, laden, noch })
}
