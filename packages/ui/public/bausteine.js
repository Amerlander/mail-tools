// What the look is made of, the same on every page: folders with their colour and icon, letter avatars, the „⋯“ menu.
import { el, api, knopf, kontoName, mails, stand, wann, zahl } from './gemeinsam.js'
import { symbol } from './symbole.js'

// --- Folders
// Colour and icon come with the folders of the rules (folders.json, internal/server/ordner.go). A page only knows a path or a name, so it is
// looked up here, in whatever spelling: „6 Benachrichtigungen / Community“, „INBOX.6 Benachrichtigungen.Community“, or
// the folded key of the folder tree in the search („6 benachrichtigungen/community“).
const UMLAUT = { ä: 'ae', ö: 'oe', ü: 'ue', ß: 'ss' }
const falte = s => s.toLowerCase().replace(/[äöüß]/g, c => UMLAUT[c]).normalize('NFKD').replace(/\p{M}/gu, '').replace(/[^\p{L}\p{N}]+/gu, ' ').trim()
const schluessel = pfad => pfad.split('/').map(falte).filter(Boolean).join('/').replace(/^(inbox|posteingang)\//, '')

const SYSTEM = {
  posteingang: ['inbox', 'posteingang'],
  gesendet: ['sent', 'sent items', 'sent messages', 'sent mail', 'gesendet', 'gesendete elemente', 'gesendete objekte', 'gesendete nachrichten'],
  entwurf: ['drafts', 'draft', 'entwuerfe', 'entwurf'],
  papierkorb: ['trash', 'deleted', 'deleted items', 'deleted messages', 'papierkorb', 'geloescht', 'geloeschte elemente', 'geloeschte objekte'],
  gesperrt: ['spam', 'junk', 'junk e mail', 'junk email', 'junk mail', 'unerwuenscht', 'junk e mails'],
  archiv: ['archive', 'archives', 'archiv', 'archiviert'],
}
const OHNE = { icon: 'ordner', color: '' }
let ziele = new Map() // folded path -> { icon, color }
let eigene = {} // account -> Map, for folders an account keeps elsewhere
const system = new Map(Object.entries(SYSTEM).flatMap(([icon, namen]) => namen.map(n => [n, { icon, color: '' }])))

/** The target folders, [{ key, keys, name }] in their order. Several keys of the rules may lead to one folder; key is the first of them. */
export let zielOrdner = []
/** Beside them the target of an own rule that leaves mails where they arrive (rules.InboxKey) */
export const POSTEINGANG = { key: 'posteingang', keys: ['posteingang'], name: 'Posteingang' }
/** The name of a target folder in the rules, for any of its keys, whatever it is called on an account; '' for the inbox */
export const regelOrdner = key => zielOrdner.find(o => o.keys.includes(key))?.name ?? ''
/** The kinds of mail a rule can ask for, [{ key, name }], name as „eine Rechnung“ */
export let mailArten = []
let eigeneNamen = {} // account -> key -> name of the folder the owner chose there
/** The target folders as they are called on an account, each folder once, also where several targets lead to it. Without an account: as in the rules. */
export function kontoZiele(konto) {
  const liste = new Map()
  for (const o of zielOrdner) {
    const name = eigeneNamen[konto]?.[o.key] ?? o.name
    const da = liste.get(name)
    liste.set(name, da ? { ...da, keys: [...da.keys, ...o.keys] } : { ...o, name })
  }
  return [...liste.values()]
}

export async function ladeOrdnerBilder() {
  const { kinds, folders, paths, own } = await api('/api/ordner', { abfrage: true })
  mailArten = kinds
  eigeneNamen = own
  zielOrdner = folders.map(f => ({ ...f, key: f.keys[0] }))
  const nachKey = Object.fromEntries(folders.flatMap(f => f.keys.map(k => [k, f])))
  ziele = new Map()
  for (const f of folders) {
    ziele.set(schluessel(f.name), f)
    const oben = schluessel(f.name).split('/')[0] // the top folder itself: its colour, a plain folder icon
    if (!ziele.has(oben)) ziele.set(oben, { icon: system.get(oben)?.icon ?? OHNE.icon, color: f.color })
  }
  eigene = Object.fromEntries(Object.entries(paths).map(([konto, pfade]) => [konto, new Map(Object.entries(pfade)
    .flatMap(([pfad, key]) => [[schluessel(pfad), nachKey[key]], [schluessel(pfad.replaceAll('.', '/')), nachKey[key]]]))]))
}

function bild(pfad, konto) {
  const k = schluessel(pfad)
  const eigen = konto ? eigene[konto] : Object.values(eigene).find(m => m.has(k)) // folders merged over all accounts
  return eigen?.get(k) ?? ziele.get(k) ?? neue.get(k) ?? system.get(k) ?? { ...OHNE, color: ziele.get(k.split('/')[0])?.color ?? '' }
}

let neue = new Map() // folded name -> { icon, color } of the folders only the draft of the rules has
/** targets: [{ name, icon, color }] (entwurf.js) */
export const merkeEntwurfOrdner = (targets) => { neue = new Map(targets.map(z => [schluessel(z.name), z])) }

/** The colour class of a folder, for whatever shall wear it */
export const ordnerFarbe = (pfad, konto) => { const c = bild(pfad, konto).color; return c ? `f-${c}` : 'f-ohne' }
export const ordnerSymbol = (pfad, konto) => symbol(bild(pfad, konto).icon, `ordner-symbol ${ordnerFarbe(pfad, konto)}`)
/** A folder of the server in words: „Posteingang“ for INBOX, and not how the server names what lies below it (ordnerText in backup.go) */
export const ordnerWort = pfad => (/^inbox$/i.test(pfad) ? 'Posteingang' : pfad.startsWith('INBOX.') ? pfad.slice(6).replaceAll('.', ' / ') : pfad.replace(/^INBOX\//, ''))
/** The default folder of these accounts (names; left out: all that are sorted), „INBOX“ at first; '' if they have different ones */
export function standardOrdner(konten = null) {
  const alle = (stand.konten?.accounts ?? []).filter(k => (konten ? konten.includes(k.name) : k.sorter.enabled))
  const ordner = [...new Set(alle.map(k => k.sorter.folder ?? 'INBOX'))]
  return ordner.length > 1 ? '' : ordner[0] ?? 'INBOX'
}
/** Where a mail lies that no rule has sorted, in words. ordner: that folder if it is known already */
export const imEingang = (konten = null, ordner = standardOrdner(konten)) => (ordner === 'INBOX' ? 'im Posteingang' : ordner ? `in „${ordnerWort(ordner)}“` : 'im Standardordner')
/**
 * Icon and name of a folder; text is what stands there instead of the path. kurz: for narrow columns, only the folder
 * itself, the ones above it are in the tooltip and read out. neu: { icon, color } of one that is not there yet.
 */
export function ordnerMarke(pfad, { konto, text = ordnerWort(pfad), kurz = false, klasse = '', neu = null } = {}) {
  const i = kurz ? text.lastIndexOf(' / ') + 1 : 0
  return el('span', { className: `ordner ${klasse}`.trim(), title: text }, neu ? symbol(neu.icon, `ordner-symbol f-${neu.color}`) : ordnerSymbol(pfad, konto),
    el('span', { className: 'ordner-name' }, i ? [el('span', { className: 'sr-only' }, text.slice(0, i + 2)), text.slice(i + 2)] : text))
}

// --- Areas: the top folders, each with the one colour all folders below it share. Whoever wants to see at a glance where the mails went, sees these.
/** The area a folder belongs to. One an account keeps elsewhere counts for the folder of the rules it stands for. */
function bereichVon(pfad) {
  const k = schluessel(pfad)
  const eigen = Object.values(eigene).find(m => m.has(k))?.get(k)
  return (eigen?.name ?? ordnerWort(pfad)).split(' / ')[0]
}

/** ordner: [{ folder, n, moved }], a folder may come several times -> [{ name, n, moved, farbe, ordner: Map folder -> n }], the largest first */
export function bereiche(ordner) {
  const liste = new Map()
  for (const { folder, n, moved = 0 } of ordner) {
    const name = bereichVon(folder)
    if (!liste.has(name)) liste.set(name, { name, n: 0, moved: 0, farbe: ordnerFarbe(name), ordner: new Map() })
    const b = liste.get(name)
    b.n += n
    b.moved += moved
    b.ordner.set(folder, (b.ordner.get(folder) ?? 0) + n)
  }
  return [...liste.values()].sort((a, b) => b.n - a.n || a.name.localeCompare(b.name, 'de'))
}

/** One bar for all mails, a piece for each part in the colour of its folder: teile [{ farbe, n }]. The names and numbers stand in a list beside it. */
const anteilsBalken = teile => el('div', { className: 'anteile', attrs: { 'aria-hidden': 'true' } },
  teile.filter(t => t.n).map(t => el('span', { className: t.farbe, attrs: { style: `flex-grow:${t.n}` } })))

/** The bar of the inbox: grey is what stays there, pale what would go to a folder, full colour what has gone. It stays one and the same from
    the first look through the preview to moving, so that everybody sees their mails take their places; the words stand beside it. */
export function inboxBalken() {
  const grau = el('span', { className: 'bleibt' })
  const element = el('div', { className: 'anteile inbox', attrs: { 'aria-hidden': 'true' } }, grau)
  const stuecke = new Map() // area -> its piece
  let bleibt = 0
  const breite = (e, n) => { e.style.flexGrow = n; e.classList.toggle('leer', !n) }
  return {
    element,
    /** Something else begins: all of it is grey again */
    leere() {
      for (const e of stuecke.values()) e.remove()
      stuecke.clear()
      bleibt = 0
    },
    /** ordner: [{ folder ('' : not known yet), n, moved }], stay: what stays (left out: as before). Call it with the bar on the page, it goes there softly. */
    setze(ordner, stay = bleibt) {
      bleibt = stay
      const teile = new Map(bereiche(ordner.filter(o => o.n)).map(b => [b.name, b]))
      const erstes = !stuecke.size
      element.classList.toggle('grau', erstes)
      for (const [name, b] of teile) {
        if (stuecke.has(name)) continue
        const e = el('span', { className: b.farbe })
        breite(e, erstes ? b.n : 0)
        stuecke.set(name, e)
        grau.before(e)
      }
      if (erstes) breite(grau, bleibt)
      void element.offsetWidth // so that it starts from what is there now
      element.classList.remove('grau')
      for (const [name, e] of stuecke) {
        const b = teile.get(name)
        breite(e, b?.n ?? 0)
        e.style.setProperty('--voll', b ? b.moved / b.n : 0)
      }
      breite(grau, bleibt)
    },
  }
}

/** How far a job is that sorts: while it moves mails, the bar of the inbox fills up; else an ordinary progress bar. titel: ID of what names it */
export function laufBalken(titel, inbox = inboxBalken()) {
  const balken = el('progress', { max: 1, attrs: { 'aria-labelledby': titel } })
  const feld = el('div', { hidden: true, attrs: { role: 'progressbar', 'aria-labelledby': titel, 'aria-valuemin': 0 } })
  return {
    element: el('div', {}, balken, feld),
    inbox,
    /** kind and folders of a job that moves, else progress: { done, total }, without which nobody knows how far it is */
    zeige({ kind, folders: ordner, progress: p }) {
      const zieht = kind === 'apply'
      balken.hidden = zieht
      feld.hidden = !zieht
      if (!zieht) {
        if (p?.total) { balken.max = p.total; balken.value = p.done } else balken.removeAttribute('value')
        return
      }
      if (inbox.element.parentNode !== feld) feld.replaceChildren(inbox.element)
      if (!ordner) return // just started: it stays as the preview left it
      feld.setAttribute('aria-valuemax', ordner.reduce((s, o) => s + o.n, 0))
      feld.setAttribute('aria-valuenow', ordner.reduce((s, o) => s + o.moved, 0))
      inbox.setze(ordner)
    },
  }
}
/** „312 von 1.200 Mails verschoben“ */
export const wieWeit = ordner => `${zahl(ordner.reduce((s, o) => s + o.moved, 0))} von ${mails(ordner.reduce((s, o) => s + o.n, 0))} verschoben`

/** The bar with its areas below: pointing at one, in the bar or in the list, picks it out in both. The folders of an area are in its tooltip. */
export function bereichsBalken(ordner) {
  const liste = bereiche(ordner)
  const summe = liste.reduce((s, b) => s + b.n, 0)
  const balken = anteilsBalken(liste)
  const namen = el('ul', { className: 'lauf-ordner', attrs: { 'aria-label': 'Nach Bereich' } }, liste.map(b => el('li', {}, ordnerMarke(b.name), el('span', { className: 'zahl' }, zahl(b.n)))))
  const box = el('div', { className: 'bereichs-balken' }, balken, namen)
  liste.forEach((b, i) => {
    const anteil = Math.round(b.n / summe * 100)
    const einzeln = b.ordner.size > 1 ? [...b.ordner].sort((x, y) => y[1] - x[1]).map(([f, n]) => `${f.includes(' / ') ? f.slice(f.indexOf(' / ') + 3) : f}: ${zahl(n)}`) : []
    const paar = [balken.children[i], namen.children[i]]
    for (const e of paar) {
      e.title = [`${b.name}: ${mails(b.n)}, ${anteil || 'unter 1'} %`, ...einzeln].join('\n')
      e.addEventListener('pointerenter', () => { box.classList.add('zeigt'); for (const p of paar) p.classList.add('an') })
      e.addEventListener('pointerleave', () => { box.classList.remove('zeigt'); for (const p of paar) p.classList.remove('an') })
    }
  })
  return box
}

// --- Avatars: the first letter of the sender, in the colour of the folder the mail goes to (grey: it goes nowhere)
export function avatar(name, farbe = '') {
  const b = /[\p{L}\p{N}]/u.exec(name ?? '')?.[0].toUpperCase() ?? '?'
  return el('span', { className: `avatar ${farbe}`.trim(), attrs: { 'aria-hidden': 'true' } }, b)
}

/** An account at the head of its table row: avatar, name and small lines below (empty ones are left out) */
export const kontoKopf = (name, ...zeilen) => el('th', { scope: 'row' }, el('div', { className: 'konto-zelle' }, avatar(name),
  el('div', {}, el('span', { className: 'konto-name' }, name), zeilen.filter(Boolean).map(z => el('span', { className: 'unterzeile' }, z)))))

/** „Name <address>“ -> [name, address], one of them may be empty */
export function absender(from) {
  const m = /^(.*?)\s*<([^<>]*)>\s*$/.exec(from ?? '')
  return m ? [m[1].replace(/^"(.*)"$/, '$1'), m[2]] : ['', (from ?? '').trim()]
}

// --- Rules
/** Moves in the log no rule made: by the owner, back to the inbox, new senders set aside (internal/sorter/unconfirmed.go), out of spam (rescue.go) */
const OHNE_REGEL = {
  'von-hand': 'Von dir verschoben', 'zurueck-ohne-regel': 'Keine Regel mehr, zurückgelegt',
  unbestaetigt: 'Neu, nicht bestätigt', 'pruefung-fehlgeschlagen': 'Prüfung fehlgeschlagen', 'kein-spam': 'Kein Spam',
  'wie-im-postfach': 'Wie im Postfach', 'vom-server-verschwunden': 'Nicht mehr im Postfach',
}
/** What such a move is called, '' for one a rule made */
export const ohneRegel = id => OHNE_REGEL[id] ?? ''
export const istBeiseite = id => id === 'unbestaetigt' || id === 'pruefung-fehlgeschlagen'

// Runs know a rule by its ID only. What it is called in words the server says (internal/rules/names.go), also of one that is gone; all IDs of
// a list are asked for together and kept until rules change here.
let genannt = new Map() // ID -> { text, gone }
let gefragt = null // { ids, da }: the request that is about to go out

function frageNach(ids) {
  const neu = ids.filter(id => id && !OHNE_REGEL[id] && !genannt.has(id))
  if (!neu.length) return gefragt?.da ?? Promise.resolve()
  if (!gefragt) {
    const [frage, merke] = [{ ids: new Set() }, genannt]
    frage.da = Promise.resolve().then(async () => {
      gefragt = null
      const namen = await api('/api/regeln/namen', { method: 'POST', body: { ids: [...frage.ids] } })
      for (const id of frage.ids) merke.set(id, namen[id] ?? { text: 'Eine Regel, die es nicht mehr gibt', gone: true })
    }).catch(() => {}) // the list then says „Regel“, with the ID in the tooltip
    gefragt = frage
  }
  for (const id of neu) gefragt.ids.add(id)
  return gefragt.da
}

export const regelnGeaendert = () => { genannt = new Map() }
document.addEventListener('regel-gespeichert', regelnGeaendert)

/** For a list that shows only some of its rows: the filter finds the words of all of them */
export const ladeRegelWorte = (ids) => { frageNach([...new Set(ids)]) }
/** The words, as far as they are known by now */
export const regelText = id => OHNE_REGEL[id] ?? genannt.get(id)?.text ?? ''

/** A rule in words, its ID in the tooltip: the search of „Regeln“ finds both. inhalt: what stands there instead of the words */
export function regelWort(id, inhalt = null) {
  if (!id || OHNE_REGEL[id]) return inhalt ?? OHNE_REGEL[id] ?? ''
  const wort = el('span', {}, inhalt ?? '…')
  const zeige = () => {
    const r = genannt.get(id)
    if (inhalt == null) wort.textContent = r?.text ?? 'Regel'
    wort.title = [r?.text, r?.gone ? `Regel ${id}, gibt es nicht mehr` : `Regel ${id}`].filter(Boolean).join('\n')
  }
  if (genannt.has(id)) zeige(); else frageNach([id]).then(zeige)
  return wort
}

/** The same where the server has said the words along with the ID */
export const regelMit = (id, text) => el('span', { title: `Regel ${id}` }, text)

const wohin = name => (name ? `„${name}“` : 'Posteingang')
const FAELLE = 12 // more would not be read
/** The question about cases (example mails) that go elsewhere now. gone: they are deleted, else adapted */
export const testfallFrage = ({ cases: faelle, gone }, ok = 'Anpassen und übernehmen') => ({
  titel: gone ? (faelle.length === 1 ? 'Ein Testfall geht mit' : `${faelle.length} Testfälle gehen mit`)
    : faelle.length === 1 ? 'Ein Testfall kommt jetzt woanders hin' : `${faelle.length} Testfälle kommen jetzt woanders hin`,
  zeilen: [gone ? 'Testfälle sind Beispielmails, die sagen, was die Regeln tun sollen. Diese prüfen, was gelöscht wird, und werden mit gelöscht. Der Verlauf holt sie mit zurück.'
    : 'Testfälle sind Beispielmails, die sagen, was die Regeln tun sollen. Ist das neue Ziel gewollt, werden sie angepasst.',
    el('ul', { className: 'fall-liste' }, faelle.slice(0, FAELLE).map(f => el('li', {}, el('strong', {}, f.subject || '(kein Betreff)'), ` von ${f.from}`,
      el('span', { className: 'unterzeile' }, f.want === f.got ? `weiter ${wohin(f.got)}, aber durch eine andere Regel: ` : `bisher ${wohin(f.want)}, jetzt ${wohin(f.got)}${f.rule ? ' durch die Regel: ' : ', keine Regel trifft'}`,
        f.rule ? regelMit(f.rule, f.text) : ''))),
    faelle.length > FAELLE ? el('li', {}, `und ${faelle.length - FAELLE} weitere`) : '')],
  ok,
})

/** Why a mail stays although a rule matches it (internal/rules/groups.go) */
export const KENNST_DU = 'du kennst den Absender' // so a spam rule does not count
export const ausgeschaltet = gruppe => `Gruppe „${gruppe}“ ausgeschaltet`
/** Does the mail stay in the inbox only for a time, or until it is read? */
export const wartetNoch = m => Boolean(m.until || m.read)
/** Why such a mail stays. gruppe: the name of the switched-off group whose rule would sort it after that */
export function wartet(m, gruppe = m.group) {
  const tage = m.until ? Math.ceil((new Date(m.until) - Date.now()) / 86_400_000) : 0
  const frist = tage > 1 ? `noch ${tage} Tage` : `bis ${wann(m.until)}` // an hour only matters on the last day
  return el('span', { className: 'ml-wartet', title: tage > 1 ? wann(m.until) : '' }, `${!m.read ? `wartet ${frist}` : m.until ? `wartet, bis du sie gelesen hast, mindestens ${frist}` : 'wartet, bis du sie gelesen hast'}, dann ${m.then ? `„${m.then}“` : gruppe ? `bleibt sie: ${ausgeschaltet(gruppe)}` : 'neu geprüft'}`)
}

/** Why a mail stays whose rule only suggests its folder (m.suggest) */
export const vorgeschlagen = m => `zum Durchgehen, vorgeschlagen: „${m.then}“`

const VIELE = 5 // more values than this are folded
const ZUERST = 3

/** The condition of a rule in words (internal/rules/sentence.go): long lists show their first values, the rest on a click */
export function regelSatz(teile) {
  const satz = el('span', { className: 'regel-satz' })
  for (const t of teile) {
    const werte = [...t.values ?? [], ...(t.patterns ? [t.patterns === 1 ? 'ein Suchmuster' : `${zahl(t.patterns)} Suchmuster`] : [])]
    const reihe = (liste, danach) => liste.flatMap((w, i) => [i ? (i === liste.length - 1 && !danach ? ' oder ' : ', ') : '', el('span', { className: 'wert' }, w)])
    if (werte.length > VIELE) {
      const rest = knopf(`${zahl(werte.length - ZUERST)} weitere`, () => {
        const alle = el('span', { tabIndex: -1 }, reihe(werte))
        gruppe.replaceChildren(alle)
        alle.focus()
      })
      const gruppe = el('span', {}, reihe(werte.slice(0, ZUERST), true), ' oder ', rest)
      satz.append(gruppe)
    } else satz.append(...reihe(werte).filter(Boolean))
    if (t.text) satz.append(t.text)
  }
  return satz
}

/** One side where a rule can be this or that: what the rule does there. The reason only where it differs from the other side */
export const regelSeite = (r, andere) => [regelSatz(r.sentence), ' ', ordnerMarke(r.folder, { konto: r.account }),
  el('span', { className: 'unterzeile' }, [r.off ? 'ausgeschaltet' : andere?.off ? 'eingeschaltet' : '',
    r.suggest ? 'schlägt nur vor' : andere?.suggest ? 'sortiert von selbst' : '', r.account ? `nur für ${kontoName(r.account)}` : '', r.note && andere && r.note !== andere.note ? r.note : ''].filter(Boolean).join(' · '))]

// --- The „⋯“ menu
let offen = null // { knopf, liste }
/** A page that draws itself anew by the clock waits as long as a menu is open in it */
export const menueOffen = () => !!offen?.knopf.isConnected

function schliesse(zurueck = false) {
  if (!offen) return
  const { knopf, liste } = offen
  offen = null
  knopf.setAttribute('aria-expanded', 'false')
  liste.remove()
  if (zurueck && knopf.isConnected) knopf.focus()
}

/**
 * A button „⋯“ with a menu of rarer actions. punkte() makes the entries each time it opens:
 * { text, tun, hinweis?, gefahr?, aus?, href?, download?, neu? (href in a new tab) }, empty values are left out.
 */
export function mehrMenue(name, punkte) {
  const knopf = el('button', { type: 'button', className: 'mehr-knopf', title: 'Mehr', attrs: { 'aria-label': name, 'aria-haspopup': 'menu', 'aria-expanded': 'false' } }, symbol('mehr'))
  const oeffne = (letzter = false) => {
    schliesse()
    const liste = el('div', { className: 'menue', attrs: { role: 'menu', 'aria-label': name, popover: 'manual' } }, punkte().filter(Boolean).map(punkt))
    // In the page beside the button, so that Tab goes on from there; shown above everything, so that no table cuts it off
    knopf.after(liste)
    liste.showPopover?.()
    offen = { knopf, liste }
    knopf.setAttribute('aria-expanded', 'true')
    stelle(knopf, liste)
    const alle = eintraege(liste)
    ;(letzter ? alle.at(-1) : alle[0])?.focus({ preventScroll: true })
  }
  knopf.addEventListener('click', () => (offen?.knopf === knopf ? schliesse(true) : oeffne()))
  knopf.addEventListener('keydown', (e) => {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return
    e.preventDefault()
    oeffne(e.key === 'ArrowUp')
  })
  return knopf
}

function punkt({ text, tun, hinweis, gefahr, aus, href, download, neu }) {
  const inhalt = [el('span', {}, text), hinweis ? el('span', { className: 'unterzeile' }, hinweis) : '']
  const attrs = { role: 'menuitem', tabindex: '-1', 'aria-disabled': aus ? 'true' : null, download, ...(neu ? { target: '_blank', rel: 'noopener noreferrer' } : {}) }
  const p = href ? el('a', { className: 'menue-punkt', href, attrs }, inhalt)
    : el('button', { type: 'button', className: `menue-punkt${gefahr ? ' gefahr-text' : ''}`, attrs }, inhalt)
  p.addEventListener('click', (e) => {
    if (aus) return e.preventDefault()
    schliesse(true) // first: a dialog that opens now gives the focus back to the button
    tun?.()
  })
  return p
}

const eintraege = liste => [...liste.querySelectorAll('[role=menuitem]')]

function stelle(knopf, liste) {
  const k = knopf.getBoundingClientRect()
  const { offsetWidth: b, offsetHeight: h } = liste
  liste.style.left = `${Math.max(8, Math.min(k.right - b, innerWidth - b - 8))}px`
  liste.style.top = `${k.bottom + 4 + h > innerHeight - 8 && k.top - 4 - h > 8 ? k.top - 4 - h : k.bottom + 4}px`
}

document.addEventListener('keydown', (e) => {
  if (offen && !offen.knopf.isConnected) offen = null // the row was drawn anew, its menu went with it
  if (!offen) return
  const alle = eintraege(offen.liste)
  const i = alle.indexOf(document.activeElement)
  const zu = { ArrowDown: (i + 1) % alle.length, ArrowUp: (i - 1 + alle.length) % alle.length, Home: 0, End: alle.length - 1 }[e.key]
  if (zu !== undefined) { e.preventDefault(); e.stopPropagation(); alle[zu]?.focus() }
  else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); schliesse(true) }
  else if (e.key === 'Tab') { schliesse(true) } // and on from the button
  else if (e.key.length === 1 && e.key !== ' ' && !e.ctrlKey && !e.altKey && !e.metaKey) { // by first letter; „/“ closes and searches
    if (e.key === '/') return schliesse()
    const ab = [...alle.slice(i + 1), ...alle.slice(0, i + 1)]
    ab.find(p => p.textContent.toLowerCase().startsWith(e.key.toLowerCase()))?.focus()
  }
}, true)
document.addEventListener('pointerdown', (e) => { if (offen && !offen.liste.contains(e.target) && !offen.knopf.contains(e.target)) schliesse() })
document.addEventListener('scroll', (e) => { if (offen && !offen.liste.contains(e.target)) schliesse() }, true)
window.addEventListener('resize', () => schliesse())
window.addEventListener('hashchange', () => schliesse())
