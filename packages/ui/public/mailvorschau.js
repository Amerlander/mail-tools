// An open mail (search.Message), as the search, the mail window (mailfenster.js) and the dialog of „Unbestätigt“ (unbestaetigt.js) show it. Data only via textContent/el(),
// the mail's HTML only in an iframe without script (sandbox), from a route with a strict CSP.
import { el, api, kontoName, tagLang, wann } from './gemeinsam.js'
import { symbol } from './symbole.js'
import { ausgeschaltet, KENNST_DU, ordnerMarke, ordnerWort, ohneRegel, regelMit } from './bausteine.js'

export const ordnerText = f => ordnerWort(f).replace(/ ?\/ ?/g, ' / ')
const datumLang = iso => (iso ? new Date(iso).toLocaleString('de-DE', { dateStyle: 'full', timeStyle: 'short' }) : '')
const groesse = (b) => {
  if (b < 1024) return `${b} B`
  if (b < 1024 * 1024) return `${Math.round(b / 1024)} KB`
  return `${(b / 1024 / 1024).toFixed(1).replace('.', ',')} MB`
}

/** What is known about the sender (search.Origin): a word, and a sentence on what it means. Who checked, the mail provider or Mail-Tools, makes no difference */
export function herkunft(o) {
  const von = o.domain ? `„${o.domain}“` : 'der Absender-Domain'
  const [bild, wort, satz] = {
    confirmed: ['haken', 'Domain bestätigt', `Die Mail kommt wirklich von ${von}. Ob der Absender seriös ist, sagt das nicht.`],
    unconfirmed: ['schild', 'Nicht bestätigt', {
      // Without o.signer nobody has checked the other signature, so its name proves nothing
      foreign: `${o.signer ? `Unterschrieben hat „${o.signer}“, nicht ${von}.` : `Eine Unterschrift von ${von} fehlt, die Mail trägt nur die einer anderen Domain.`} Das ist bei Versanddiensten üblich, beweist aber nichts.`,
      signature: `Die Unterschrift von ${von} passt nicht zur Mail. Sie wurde unterwegs verändert, etwa von einer Mailingliste, oder ist gefälscht.`,
    }[o.why] ?? `Die Mail trägt keine gültige Unterschrift von ${von}. Bei kleinen Absendern ist das normal, bei Banken und Shops verdächtig.`],
    failed: ['achtung', 'Prüfung fehlgeschlagen', {
      policy: `Nach den Angaben von ${von} stammt diese Mail nicht von dort.`,
      server: 'Der Server, der sie geschickt hat, darf das für seine Domain nicht. Das passiert auch bei weitergeleiteten Mails.',
    }[o.why] ?? 'Die Unterschrift passt nicht zur Mail. Sie wurde unterwegs verändert, etwa von einer Mailingliste, oder ist gefälscht.'],
  }[o.state] ?? ['info', 'Nicht geprüft', 'Ob der Absender echt ist, ließ sich bei dieser Mail nicht feststellen. Bei älteren Mails ist das normal.']
  return el('span', { className: `su-herkunft ${o.state}` }, symbol(bild), el('span', {}, el('strong', {}, wort), ' ', satz))
}

/** The rules and this mail (internal/server/mailregeln.go): which moved it, or which one matches, and the rules for spam that match and do not count */
function regelZeilen(r, konto) {
  const marke = ordner => ordnerMarke(ordner, { konto })
  const zeile = (art, bild, kopf, ...regeln) => el('div', { className: `su-herkunft su-regel ${art}` }, symbol(bild), el('div', {}, kopf, regeln))
  const regel = (id, text, ...mehr) => el('span', { className: 'unterzeile' }, regelMit(id, text), ...mehr)
  const zeilen = r.moves.map((m) => {
    const wohin = [marke(m.folder), ` am ${tagLang(m.runId)}`]
    const ohne = ohneRegel(m.rule)
    if (ohne) return zeile('', 'info', [el('strong', {}, ohne), ': nach ', ...wohin])
    return zeile('confirmed', 'haken', [el('strong', {}, m.suggested ? 'Von dir wegsortiert' : 'Sortiert'), ' nach ', ...wohin],
      regel(m.rule, m.text || 'Eine Regel, die es nicht mehr gibt', m.text && m.gone ? ' (gibt es nicht mehr)' : ''))
  })
  const f = r.fits
  if (f) {
    const wie = f.group ? `, aber ${ausgeschaltet(f.group)}` : f.suggest ? ', nur als Vorschlag' : f.read ? ', sobald du sie gelesen hast' : f.until ? `, aber erst ${wann(f.until)}` : ''
    zeilen.push(zeile('', 'info', [el('strong', {}, 'Eine Regel passt'), f.stays ? ': bleibt im ' : ': nach ', marke(f.folder), wie], regel(f.rule, f.text)))
  }
  const gruende = new Map() // why they do not count -> the rules
  for (const p of r.passed) {
    const grund = p.known ? KENNST_DU : ausgeschaltet(p.group)
    gruende.set(grund, [...gruende.get(grund) ?? [], p])
  }
  for (const [grund, liste] of gruende) {
    zeilen.push(zeile('unconfirmed', 'schild', [el('strong', {}, liste.length === 1 ? 'Spamregel passt, gilt aber nicht' : `${liste.length} Spamregeln passen, gelten aber nicht`), `: ${grund}`],
      ...liste.flatMap(p => [el('span', { className: 'unterzeile' }, marke(p.folder), ': ', regelMit(p.rule, p.text)),
        p.note ? el('details', { className: 'unterzeile' }, el('summary', {}, 'Mehr zur Regel'), p.note) : ''])))
  }
  return zeilen.length ? zeilen : ['Keine Regel passt']
}

/** The line „Regeln“ of a mail. It comes after the mail, because to ask for it takes a moment; m keeps the answer for when the mail is drawn anew. */
function regelFeld(m) {
  const name = el('dt', {}, 'Regeln')
  const feld = el('dd', { className: 'su-regeln' }, '…')
  const zeige = (r) => {
    if (r.own) { name.remove(); feld.remove() } else feld.replaceChildren(...regelZeilen(r, m.account))
  }
  if (m.rules) zeige(m.rules)
  else {
    m.fragt ??= api(`/api/suche/mail/${m.id}/regeln`).then((r) => { m.rules = r })
    m.fragt.then(() => zeige(m.rules), (e) => { feld.textContent = `Gerade nicht bekannt: ${e.message}` })
  }
  return [name, feld]
}

/** ordner false: only the account, where the folder in the backup is not the one the mail lies in by now */
export function kopfzeilen(m, { ordner = true } = {}) {
  const h = m.headers
  const kopf = el('dl', { className: 'su-kopfzeilen' })
  const zeile = (name, wert) => { if (wert) kopf.append(el('dt', {}, name), el('dd', {}, wert)) }
  zeile('Von', h.from)
  if (m.origin) zeile('Herkunft', herkunft(m.origin))
  if (m.rules || m.id) kopf.append(...regelFeld(m))
  zeile('An', h.to)
  zeile('Cc', h.cc)
  zeile('Datum', datumLang(h.date))
  if (ordner && m.folder) zeile('Ordner', ordnerMarke(m.folder, { konto: m.account, text: `${kontoName(m.account)} / ${ordnerText(m.folder)}` }))
  else zeile('Postfach', kontoName(m.account))
  if (m.cold) zeile('Liegt', 'nur in der zweiten Kopie')
  return kopf
}

/** How a mail is shown at first: { ansicht: 'html' or 'text', bilder: remote images loaded } */
export const ersteDarstellung = m => ({ ansicht: m.hasHtml ? 'html' : 'text', bilder: false })

/** The buttons „HTML“, „Text“ and „Bilder laden“, '' for a mail that is only text. They change st (ersteDarstellung); neu draws the mail anew. */
export function darstellung(m, st, neu) {
  if (!m.hasHtml) return ''
  const umschalter = el('div', { className: 'su-umschalter', attrs: { role: 'group', 'aria-label': 'Darstellung' } })
  for (const [wert, text] of [['html', 'HTML'], ['text', 'Text']]) {
    const k = el('button', { type: 'button', attrs: { 'aria-pressed': String(st.ansicht === wert) } }, text)
    k.addEventListener('click', () => { st.ansicht = wert; neu() })
    umschalter.append(k)
  }
  const aktionen = el('div', { className: 'su-aktionen' }, umschalter)
  if (st.ansicht === 'html' && (m.blockedImages > 0 || st.bilder)) {
    const bilder = el('button', { type: 'button', attrs: { 'aria-pressed': String(st.bilder) } }, st.bilder ? 'Bilder geladen' : `Bilder laden (${m.blockedImages})`)
    bilder.title = 'Lädt Bilder von fremden Servern. Absender können so sehen, dass die Mail geöffnet wurde.'
    bilder.disabled = st.bilder
    bilder.addEventListener('click', () => { st.bilder = true; neu() })
    aktionen.append(bilder)
  }
  return aktionen
}

export function inhalt(m, st) {
  if (st.ansicht !== 'html' || !m.hasHtml) return el('pre', { className: 'su-text' }, m.text || '(kein Text)')
  const rahmen = document.createElement('iframe')
  // Ohne allow-scripts und ohne allow-same-origin: kein Script, eigener undurchsichtiger Ursprung.
  // allow-popups(-to-escape-sandbox): Links (target=_blank, noopener) oeffnen in einem neuen Tab.
  rahmen.setAttribute('sandbox', 'allow-popups allow-popups-to-escape-sandbox')
  rahmen.setAttribute('referrerpolicy', 'no-referrer')
  rahmen.setAttribute('title', `Inhalt der Mail: ${m.headers.subject || 'ohne Betreff'}`)
  rahmen.className = 'su-rahmen'
  // m.frame: a mail loaded from the mail server, which has no id in the index
  rahmen.src = `${m.frame ?? `/api/suche/mail/${m.id}/koerper`}?images=${st.bilder ? '1' : '0'}`
  return rahmen
}

/** The words for „show the mail in its folder“: one that is only in the second copy lies there */
export const ortZeigen = m => (m.cold ? 'In der zweiten Kopie zeigen' : 'Im Backup-Ordner zeigen')

/** An attachment: what the browser can show opens in a new tab, anything else it downloads. m.files: of a mail loaded from the mail server (m.frame) */
function anhang(m, a, nr) {
  const href = `${m.files ?? `/api/suche/mail/${m.id}/anhang`}/${nr}/${encodeURIComponent(a.name)}`
  return el('a', { className: 'su-anh-name', href, title: a.opens ? 'In einem neuen Tab öffnen' : 'Herunterladen', attrs: a.opens ? { target: '_blank', rel: 'noopener noreferrer' } : { download: '' } }, a.name)
}

/** The attachments, '' if there are none. id: of the heading; fund: the names of those the search found its words in; zeigen: shows them in their folder */
export function anhaenge(m, id, { fund = [], zeigen = null } = {}) {
  if (!m.attachments.length) return ''
  const ort = zeigen && el('button', { type: 'button', className: 'leise' }, symbol('ordner'), ortZeigen(m))
  ort?.addEventListener('click', zeigen)
  return el('section', { className: 'su-anhaenge', attrs: { 'aria-labelledby': id } },
    el('div', { className: 'su-anh-kopf' }, el('h4', { id }, `Anhänge (${m.attachments.length})`), ort || ''),
    el('ul', {}, m.attachments.map((a, nr) => el('li', {}, symbol('klammer'), anhang(m, a, nr), el('span', { className: 'hinweis' }, `${a.type} · ${groesse(a.size)}`),
      fund.includes(a.name) ? el('span', { className: 'pille neutral su-pille-klein' }, 'Suchwort gefunden') : ''))))
}
