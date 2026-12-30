// Lists of mails by target folder, for the dry run and the runs. All mails are in memory, the page holds only the
// rows asked for: a list stays quick with thousands of mails.
import { el, inhaltPille, knopf, mails as mailsText, tagLang, zahl } from './gemeinsam.js'
import { absender, avatar, ordnerFarbe, ordnerSymbol, ordnerWort, ladeRegelWorte, regelText, regelWort } from './bausteine.js'

const ZUERST = 10 // rows of a group before „Weitere“
const NACHSCHUB = 200 // rows „Weitere“ adds
const FILTER_AB = 10 // no filter for fewer mails

/** Mails by folder ([[folder, mails]]), the largest first */
export function nachOrdner(mails) {
  const m = new Map()
  for (const x of mails) {
    if (!m.has(x.folder)) m.set(x.folder, [])
    m.get(x.folder).push(x)
  }
  return [...m].sort((a, b) => b[1].length - a[1].length || a[0].localeCompare(b[0], 'de'))
}

/**
 * Lists that share one filter field. zuerst (gruppe): how many rows before „Weitere“. A mail: { from, subject, rule?, content?, date?, star?, hinweis?, source? (the folder it lies in),
 * way? (where it lies and the folders it passes), via? (those it passed) }.
 * wahl makes groups with waehlbar selectable: { an(mail) -> bool, setze(mails, an) }.
 */
export function mailListen(wahl = null) {
  const gruppen = []
  let worte = []

  const feld = el('input', { type: 'search', placeholder: 'Absender, Betreff oder Regel', autocomplete: 'off' })
  const leer = el('p', { className: 'hinweis', hidden: true, attrs: { role: 'status' } }, 'Keine Mail passt auf den Filter.')
  let warten = null
  feld.addEventListener('input', () => {
    clearTimeout(warten)
    warten = setTimeout(() => {
      worte = feld.value.toLowerCase().split(/\s+/).filter(Boolean)
      for (const g of gruppen) g.filtere()
      leer.hidden = gruppen.some(g => !g.element.hidden)
    }, 120)
  })

  /** „Posteingang → Kunde Muster → Rechnungen“ for a mail that rules send on from folder to folder. In a run the way there: „über Kunde Muster“ */
  function weg(m) {
    if (m.via?.length) return el('span', { className: 'ml-weg' }, `über ${m.via.map(ordnerWort).join(' → ')}`)
    if (!m.way?.length) return ''
    const text = m.way.map(ordnerWort).join(' → ')
    return el('span', { className: 'ml-weg', title: `${text} → ${ordnerWort(m.folder)}` }, `${text} → `, el('strong', {}, ordnerWort(m.folder)))
  }

  function zeile(m, farbe, waehlbar, beiWahl, aktion, feld, ohneQuelle, angebot) {
    const [name, adresse] = absender(m.from)
    const inhalt = [
      avatar(name || adresse, farbe),
      el('span', { className: 'ml-von', title: m.from }, name || adresse || '(ohne Absender)', name ? el('span', { className: 'ml-adresse' }, adresse) : ''),
      el('span', { className: 'ml-betreff', title: m.subject },
        m.star ? el('span', { className: 'ml-stern', title: 'mit Stern' }, el('span', { attrs: { 'aria-hidden': 'true' } }, '★'), el('span', { className: 'sr-only' }, 'mit Stern: ')) : '', m.subject || '(ohne Betreff)', weg(m)),
      el('span', { className: 'ml-regel', title: m.source ? `liegt in ${ordnerWort(m.source)}` : '' }, feld?.(m) ?? [m.source && !ohneQuelle ? el('span', { className: 'ml-aus' }, `aus ${ordnerWort(m.source)}`) : '', regelWort(m.rule, m.hinweis), ...(m.content ? [' ', inhaltPille()] : []), aktion?.(m) ?? '']),
      waehlbar && !angebot ? el('span', { className: 'ml-bleibt' }, 'bleibt diesmal liegen') : '',
      el('span', { className: 'ml-datum' }, m.date ? tagLang(m.date) : ''),
    ]
    if (!waehlbar) return el('li', { className: 'ml-zeile' }, inhalt)
    const haken = el('input', { type: 'checkbox', checked: wahl.an(m) })
    haken.addEventListener('change', () => beiWahl([m], haken.checked))
    return el('li', {}, el('label', { className: 'ml-zeile' }, haken, inhalt))
  }

  /**
   * A group with its heading, in the colour of ordner (path; konto: whose); hinweis is a remark beside it. aktion(mail)
   * makes what stands at the end of a row behind the rule, feld(mail) what stands there instead of the rule (null: the
   * rule); both only for groups without ticks. angebot: the mails are unticked at first, so nothing is said of one that is. einzeln: no tick for
   * all at once. ohneQuelle: the folder a mail lies in is clear.
   */
  function gruppe({ titel, ordner, konto, mails, hinweis = '', waehlbar = false, angebot = false, einzeln = false, ohneQuelle = false, aktion = null, feld = null, zuerst = ZUERST }) {
    const farbe = ordnerFarbe(ordner, konto)
    ladeRegelWorte(mails.map(m => m.rule))
    let treffer = mails
    let sichtbar = zuerst
    const liste = el('ul', { className: `ml-liste${mails.some(m => m.date) ? '' : ' ohne-datum'}${feld ? ' mit-feld' : ''}` })
    const zahlFeld = el('span', { className: 'zahl' })
    const mehr = knopf('', () => {
      const ab = liste.children.length
      sichtbar += NACHSCHUB
      zeichne()
      if (mehr.hidden) liste.children[ab]?.querySelector('input')?.focus() // the button is gone: go on in the list
    })
    const alle = waehlbar && !einzeln ? el('input', { type: 'checkbox' }) : null
    const element = el('div', { className: `ml-gruppe${wahl && !waehlbar ? ' ohne-wahl' : ''}${angebot ? ' angebot' : ''}` },
      el('div', { className: 'ml-kopf' }, alle ?? '', el('h4', {}, ordnerSymbol(ordner, konto), titel), hinweis ? el('span', { className: 'hinweis' }, hinweis) : '', zahlFeld),
      liste, mehr)

    const waehle = (welche, an) => { wahl.setze(welche, an); kopf() }
    alle?.addEventListener('change', () => {
      waehle(treffer, alle.checked)
      for (const h of liste.querySelectorAll('input')) h.checked = alle.checked
    })

    function kopf() {
      const gefiltert = treffer.length < mails.length ? ` · ${zahl(treffer.length)} Treffer` : ''
      const an = waehlbar ? mails.filter(wahl.an).length : 0
      if (!alle) { zahlFeld.textContent = (an ? `${zahl(an)} von ${mailsText(mails.length)}` : mailsText(mails.length)) + gefiltert; return }
      const anTreffer = gefiltert ? treffer.filter(wahl.an).length : an
      zahlFeld.textContent = (an < mails.length ? `${zahl(an)} von ${mailsText(mails.length)}` : mailsText(an)) + gefiltert
      alle.checked = anTreffer > 0
      alle.indeterminate = anTreffer > 0 && anTreffer < treffer.length
      alle.setAttribute('aria-label', gefiltert ? `Alle Treffer in „${titel}“ auswählen` : `Alle Mails nach „${titel}“ auswählen`)
    }

    /** Adds the rows that are missing up to sichtbar */
    function zeichne() {
      liste.append(...treffer.slice(liste.children.length, sichtbar).map(m => zeile(m, farbe, waehlbar, waehle, aktion, feld, ohneQuelle, angebot)))
      const rest = treffer.length - liste.children.length
      mehr.hidden = rest <= 0
      mehr.textContent = rest > NACHSCHUB ? `Weitere ${zahl(NACHSCHUB)} von ${zahl(rest)} anzeigen` : rest === 1 ? 'Noch eine anzeigen' : `Weitere ${zahl(rest)} anzeigen`
    }

    function filtere() {
      treffer = !worte.length ? mails : mails.filter((m) => {
        m.suchtext ??= `${m.from} ${m.subject} ${m.rule ?? ''} ${regelText(m.rule)} ${[m.source, ...(m.way ?? m.via ?? [])].filter(Boolean).map(ordnerWort).join(' ')}`.toLowerCase()
        return worte.every(w => m.suchtext.includes(w))
      })
      element.hidden = !treffer.length
      sichtbar = zuerst
      liste.replaceChildren()
      zeichne()
      kopf()
    }

    const g = { element, filtere }
    gruppen.push(g)
    filtere()
    return element
  }

  /** The filter field, empty for a handful of mails */
  const filter = anzahl => (anzahl > FILTER_AB ? el('div', { className: 'ml-filter' }, el('label', {}, 'Mails filtern', feld), leer) : '')
  return { gruppe, filter }
}
