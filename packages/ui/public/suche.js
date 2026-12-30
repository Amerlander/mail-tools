// The page „Mail-Archiv“ (archiv/suche):Sofortsuche im Backup mit Facetten und Vorschau. Daten vom Server nur per
// textContent/el(), Mail-HTML nur im iframe ohne Script (sandbox) von einer Route mit strenger CSP.
import { $, el, api, guard, aktion, beiStand, belegt, fokusRetten, kontoName, mails, speicher, wann, zahl } from './gemeinsam.js'
import { symbol } from './symbole.js'
import { avatar, mehrMenue, ordnerFarbe, ordnerMarke, ordnerSymbol } from './bausteine.js'
import { anhaenge, darstellung, ersteDarstellung, herkunft, inhalt, kopfzeilen, ordnerText, ortZeigen } from './mailvorschau.js'
import { oeffneRegel } from './regeleditor.js'
import { fehlendeWiederherstellen, wiederherstellen } from './wiederherstellen.js'
import { beimZeigen, geheZu, merkeAngaben, sichtbar } from './navigation.js'
import { schliesseLeiste } from './leiste.js'
import { SYSTEM } from './system.js'

const ANSICHT = 'archiv/suche'
const LIMIT = 50
const DEBOUNCE = 120

/** Datum fuer die Trefferliste: heute Uhrzeit, dieses Jahr Tag + Monat, sonst Datum. */
function datumKurz(iso) {
  if (!iso) return ''
  const d = new Date(iso)
  const jetzt = new Date()
  if (d.toDateString() === jetzt.toDateString()) return d.toLocaleTimeString('de-DE', { hour: '2-digit', minute: '2-digit' })
  if (d.getFullYear() === jetzt.getFullYear()) return d.toLocaleDateString('de-DE', { day: 'numeric', month: 'short' })
  return d.toLocaleDateString('de-DE', { day: '2-digit', month: '2-digit', year: 'numeric' })
}
const FUNDSTELLE = { betreff: 'Betreff', absender: 'Absender', empfaenger: 'Empfänger', text: 'Text', datei: 'Dateiname', anhang: 'Anhang', ordner: 'Ordner' }

const abgebrochen = e => e?.name === 'AbortError'

function initSuche() {
  const q = $('#su-q')
  const liste = $('#su-liste')
  const layout = $('#su-layout')
  const vorschau = $('#su-vorschau')
  const dateien = $('#su-dateien')
  const schmal = window.matchMedia('(max-width: 900px)')

  const st = {
    status: null, hits: [], total: 0, offset: 0, aktiv: -1, mode: 'volltext', order: 'relevanz',
    folder: null, controller: null, seq: 0, timer: null, statusTimer: null, vorschauId: null, vorschauTimer: null, bilder: false, ansicht: 'html',
    mail: null, geladen: false, letzteParams: '',
    waehlen: false, gewaehlt: new Map(), // mails ticked to be restored: id -> account
  }

  const segs = list => (list ?? []).map(s => (s.hit ? el('mark', {}, s.text) : document.createTextNode(s.text)))

  // --- Index-Status

  const indexMehr = mehrMenue('Mehr zum Suchindex', () => {
    const aus = st.status?.job?.status === 'running' || !!st.status?.blockiert
    return [
      { text: 'Index aktualisieren', hinweis: st.status?.blockiert || 'Geschieht nach jeder Sicherung von selbst.', aus, tun: () => starteIndex('aktualisieren') },
      { text: 'Index neu aufbauen', hinweis: 'Liest alle Mails neu ein. So lange sucht die Suche im bisherigen Index.', aus, tun: () => starteIndex('neu') },
    ]
  })

  // Asked again and again while the view is visible: the server updates the index itself after every backup and every
  // re-sorting, and the hits then have to show the new mails without a click.
  async function ladeStatus({ abfrage = false } = {}) {
    let s
    try {
      s = await api('/api/suche/status', { abfrage })
    } catch (e) {
      st.statusRoh = ''
      zeigeIndexFehler(e.message)
      naechsteAbfrage(3000)
      return null
    }
    st.status = s
    const roh = JSON.stringify({ ...s, old: null })
    if (roh !== st.statusRoh) { st.statusRoh = roh; zeigeStatus() } // unchanged: leave the page alone (aria-live)
    zeigeAlte(s.old)
    const laeuft = s.job?.status === 'running'
    naechsteAbfrage(laeuft || s.old.running ? 800 : 3000)
    if (!laeuft) {
      const x = s.job?.stats ?? {}
      const neuerLauf = !!s.job && st.jobGesehen !== undefined && s.job.id !== st.jobGesehen
      st.jobGesehen = s.job?.id ?? null
      if (neuerLauf && s.job.mode === 'neu') setzeAuswahl(st.waehlen) // built anew: the mails have other ids
      if (neuerLauf && (!st.geladen || x.neu || x.aktualisiert || x.verschoben || x.entfernt || x.filesRead)) sucheErneut()
    } else {
      if (st.jobGesehen === undefined) st.jobGesehen = null // its end brings new hits
      if (s.ready && !st.geladen) { st.geladen = true; neueSuche(true) } // new index in place, its attachments still follow
    }
    return s
  }

  function naechsteAbfrage(ms) {
    clearTimeout(st.statusTimer)
    st.statusTimer = setTimeout(() => {
      if (!sichtbar(ANSICHT)) return // zeigen() starts again
      if (document.hidden) return naechsteAbfrage(ms)
      ladeStatus({ abfrage: true })
    }, ms)
  }

  // Same search over the updated index; the list stays where it was scrolled to
  async function sucheErneut() {
    const oben = liste.scrollTop
    await neueSuche(true)
    liste.scrollTop = oben
  }

  function zeigeIndexFehler(text) {
    $('#su-index-text').textContent = text
    $('#su-index-text').className = 'gefahr-text'
  }

  const PHASE = {
    suchen: s => `Suche Mail-Dateien … ${zahl(s.seen)} gefunden`,
    vergleichen: () => 'Vergleiche mit dem Index …',
    lesen: s => `Lese Mails: ${zahl(s.gelesen)} von ${zahl(s.zuLesen)}`,
    aufraeumen: () => 'Räume auf …',
    absender: () => 'Prüfe die Absender neuer Mails …',
    anhaenge: s => (s.fileMails ? `Lese Anhänge: ${zahl(s.filesRead)} von ${zahl(s.fileMails)} Mails` : 'Prüfe Anhänge …'),
    fertig: () => 'Fertig',
  }

  function zeigeStatus() {
    const s = st.status
    const job = s.job
    const laeuft = job?.status === 'running'
    const text = $('#su-index-text')
    text.className = 'hinweis'
    text.textContent = s.ready ? (s.lastUpdateAt ? '' : 'Aufbau noch nicht abgeschlossen') : s.exists && !s.schemaOk ? 'Index aus einer älteren Version' : 'Noch kein Index'
    $('#su-form').hidden = !s.ready
    dateien.hidden = !s.ready
    $('#su-stand').textContent = s.lastUpdateAt ? `Stand ${wann(s.lastUpdateAt)}` : 'Stand'
    $('#su-umfang').textContent = `${mails(s.total)} durchsuchbar`
    const blockiert = s.blockiert
    $('#su-aufbauen').disabled = laeuft || !!blockiert
    $('#su-aufbauen').title = blockiert ?? ''
    indexMehr.hidden = !s.ready

    // Fortschritt. A few mails that have just come in are no reason to push the results down: they simply appear.
    const nebenbei = s.comesIn && s.ready && !(laeuft && Math.max(job.stats?.zuLesen ?? 0, job.stats?.fileMails ?? 0) > 100)
    $('#su-fortschritt').hidden = !laeuft || nebenbei
    if (laeuft) {
      const x = job.stats ?? { phase: 'suchen', seen: 0 }
      const neu = job.mode === 'neu' || !s.ready
      $('#su-fs-titel').textContent = `${neu ? 'Index wird aufgebaut' : 'Index wird aktualisiert'}: ${(PHASE[x.phase] ?? (() => '…'))(x)}`
      const balken = $('#su-balken')
      if (x.phase === 'lesen' && x.zuLesen) { balken.max = x.zuLesen; balken.value = x.gelesen }
      else if (x.phase === 'anhaenge' && x.fileMails) { balken.max = x.fileMails; balken.value = x.filesRead }
      else balken.removeAttribute('value')
      const teile = [`${Math.round((x.ms ?? 0) / 1000)} s`]
      if (x.neu) teile.push(`${zahl(x.neu)} neu`)
      if (x.aktualisiert) teile.push(`${zahl(x.aktualisiert)} geändert`)
      if (x.verschoben) teile.push(`${zahl(x.verschoben)} verschoben`)
      if (x.fehler) teile.push(`${zahl(x.fehler)} nicht lesbar`)
      $('#su-fs-zahl').textContent = teile.join(' · ')
    }

    // Ergebnis des letzten Laufs
    const erg = $('#su-index-ergebnis')
    erg.hidden = true
    if (job && !laeuft && st.zeigeErgebnis === job.id) {
      erg.hidden = false
      const x = job.stats ?? {}
      if (job.status === 'done') {
        erg.className = 'hinweis su-index-ergebnis'
        const teile = [`${zahl(x.neu ?? 0)} neu`, `${zahl(x.aktualisiert ?? 0)} geändert`, `${zahl(x.verschoben ?? 0)} verschoben`, `${zahl(x.entfernt ?? 0)} entfernt`]
        erg.textContent = `Index ${job.mode === 'neu' ? 'neu aufgebaut' : 'aktualisiert'} in ${Math.max(1, Math.round((x.ms ?? 0) / 1000))} s: ${teile.join(', ')}${x.fehler ? `; ${zahl(x.fehler)} Mails nicht lesbar (übersprungen)` : ''}.`
      } else if (job.status === 'cancelled') {
        erg.className = 'warnung su-index-ergebnis'
        erg.textContent = 'Abgebrochen. Bereits gelesene Mails bleiben im Index; „Index aktualisieren“ macht dort weiter.'
      } else {
        erg.className = 'gefahr-text su-index-ergebnis'
        erg.textContent = `Fehler beim Indexieren: ${job.error ?? 'unbekannt'}`
      }
    }

    // Veraltet: die Aktualisierung nach dem letzten Lauf fehlt (abgebrochen, gescheitert)
    const v = s.veraltet
    const vh = $('#su-veraltet')
    vh.hidden = !v || laeuft || nebenbei
    if (v && !laeuft) {
      const g = []
      if (v.gruende.includes('backup')) g.push('gesichert')
      if (v.gruende.includes('nachsortiert')) g.push('sortiert')
      let t = g.length ? `Seit der letzten Aktualisierung wurde ${g.join(' und ')}.` : ''
      if (v.neueKonten?.length) t += ` Neu im Backup: ${v.neueKonten.map(kontoName).join(', ')}.`
      const jetzt = el('button', { type: 'button', disabled: !!blockiert }, 'Index aktualisieren')
      jetzt.addEventListener('click', () => starteIndex('aktualisieren'))
      vh.replaceChildren(el('span', {}, `${t.trim()} Die Suche findet neue und verschobene Mails erst nach einer Aktualisierung.`), jetzt)
    }
    if (blockiert && !laeuft && !nebenbei) { vh.hidden = false; vh.textContent = blockiert }

    // Leerer Anfang oder Suchbereich
    $('#su-start').hidden = s.ready || laeuft
    $('#su-bereich').hidden = !s.ready
    $('#su-start-hinweis').textContent = s.exists && !s.schemaOk
      ? 'Der vorhandene Index stammt aus einer älteren Version und wird neu aufgebaut.'
      : ''
    $('#su-datei').textContent = s.indexFile
    if (s.ready) fuelleKonten(s.accounts)
    zeigeDateien(s.ready ? s.files : null)
  }

  // The senders of old mails, checked once in the background: a quiet line below „Stand …“ that is not read aloud. What came of it is only told to
  // whoever saw it running.
  function zeigeAlte(o) {
    if (o.running) st.alteGesehen = true
    const text = o.running ? `Absender alter Mails: ${zahl(o.done)} von ${zahl(o.total)} geprüft`
      : o.cancelled ? 'Alte Mails: nach der nächsten Sicherung weiter'
      : st.alteGesehen && o.confirmed ? `Absender von ${zahl(o.confirmed)} alten ${o.confirmed === 1 ? 'Mail' : 'Mails'} bestätigt` : ''
    $('#su-alte').hidden = !text
    $('#su-alte-text').textContent = text
    const knopf = $('#su-alte-abbrechen')
    const hatteFokus = document.activeElement === knopf
    knopf.hidden = !o.running
    if (knopf.hidden && hatteFokus) fokusRetten(text ? $('#su-alte-text') : q)
    if (st.alteBestaetigt !== undefined && o.confirmed > st.alteBestaetigt && st.mail?.origin?.state === 'unchecked') frischeHerkunft(st.mail.id)
    st.alteBestaetigt = o.confirmed
  }

  // The mail in the preview may be one of those confirmed just now. Only that line changes, the mail stays where it was scrolled to.
  async function frischeHerkunft(id) {
    const m = await api(`/api/suche/mail/${encodeURIComponent(id)}`, { abfrage: true }).catch(() => null)
    if (!m?.origin || st.mail?.id !== id) return
    st.mail.origin = m.origin
    vorschau.querySelector('.su-herkunft')?.replaceWith(herkunft(m.origin))
  }

  // Attachments: of how many the text can be searched, and why not that of the others
  function zeigeDateien(p) {
    $('#su-anhaenge').hidden = !p?.total
    if (!p?.total) return
    $('#su-dateien-zahl').textContent = `Text aus ${zahl(p.read)} von ${zahl(p.total)} Anhängen durchsuchbar`
    const zeile = (name, n) => (n ? [el('dt', {}, name), el('dd', {}, zahl(n))] : [])
    const ausgelassen = p.total - p.read - p.open
    $('#su-dateien-liste').replaceChildren(
      ...zeile('Durchsuchbar', p.read),
      ...zeile('davon Scans und Fotos (Texterkennung)', p.recognized),
      ...zeile('davon nur der Anfang (sehr lang)', p.partly),
      ...zeile('Noch nicht gelesen', p.open),
      ...(ausgelassen ? [el('dt', { className: 'su-dateien-titel' }, 'Ausgelassen')] : []),
      ...zeile('Absender nicht bestätigt', p.sender),
      ...zeile('In Spam oder Papierkorb', p.folder),
      ...zeile('Ohne erkennbaren Text (z. B. Fotos)', p.noText),
      ...zeile('Nicht lesbar (beschädigt oder mit Passwort)', p.unreadable),
      ...zeile('Zu groß (über 25 MB)', p.tooBig))
  }

  function fuelleKonten(accounts) {
    const sel = $('#su-konto')
    const wert = sel.value
    const optionen = accounts.map(a => el('option', { value: a.account }, kontoName(a.account)))
    const text = liste => liste.map(o => `${o.value}|${o.text}`).join('\n')
    if (text(optionen) !== text([...sel.options].slice(1))) {
      sel.replaceChildren(el('option', { value: '' }, 'Alle Postfächer'), ...optionen)
      sel.value = optionen.some(o => o.value === wert) ? wert : ''
    }
    zeigeKontoWahl()
  }
  /** The accounts stand in the column with the folders; the field is for when that is folded away */
  const zeigeKontoWahl = () => { $('#su-konto').closest('label').hidden = $('#su-konto').options.length < 3 || !$('#su-facetten').hidden }

  async function starteIndex(modus) {
    try {
      const job = await api('/api/suche/index',{ method: 'POST', body: { modus } })
      st.zeigeErgebnis = job.id
      await ladeStatus()
    } catch (e) {
      zeigeIndexFehler(e.message)
    }
  }

  $('#su-aufbauen').addEventListener('click', () => starteIndex('aktualisieren'))
  indexMehr.hidden = true // until there is an index
  $('.su-index').append(indexMehr)
  // „Stand …“ closes like a menu does
  document.addEventListener('pointerdown', (e) => { if (dateien.open && !dateien.contains(e.target)) dateien.open = false })
  dateien.addEventListener('keydown', (e) => { if (e.key === 'Escape' && dateien.open) { dateien.open = false; dateien.querySelector('summary').focus() } })
  $('#su-abbrechen').addEventListener('click', async () => {
    try { await api('/api/suche/index/abbrechen', { method: 'POST' }) } catch (e) { zeigeIndexFehler(e.message) }
    ladeStatus()
  })

  $('#su-alte-abbrechen').addEventListener('click', async () => {
    try { await api('/api/suche/alte/abbrechen', { method: 'POST' }) } catch (e) { zeigeIndexFehler(e.message) }
    ladeStatus()
  })

  // --- Suchparameter

  function zeitraum() {
    const w = $('#su-zeitraum').value
    if (w === 'eigen') return { von: $('#su-von').value, bis: $('#su-bis').value }
    if (!w) return {}
    const d = new Date(Date.now() - Number(w) * 86_400_000)
    const ymd = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
    return { von: ymd }
  }

  function params(offset = 0) {
    const p = new URLSearchParams()
    p.set('q', q.value.slice(0, 500))
    p.set('ohneSpam', $('#su-ohne-spam').checked ? '1' : '0')
    if ($('#su-ohne-papierkorb').checked) p.set('ohnePapierkorb', '1')
    if ($('#su-unscharf').checked) p.set('unscharf', '1')
    if ($('#su-anhang').checked) p.set('anhang', '1')
    if ($('#su-konto').value) p.set('konten', $('#su-konto').value)
    const z = zeitraum()
    if (z.von) p.set('von', z.von)
    if (z.bis) p.set('bis', z.bis)
    if (st.folder) p.append('ordner', `*:${st.folder.key}`) // zusammengeführter Ordner über alle (gewählten) Konten
    p.set('limit', String(LIMIT))
    p.set('offset', String(offset))
    return p
  }

  function filterAktiv() {
    return $('#su-ohne-papierkorb').checked || $('#su-unscharf').checked || $('#su-anhang').checked || !!$('#su-konto').value || !!$('#su-zeitraum').value || !!st.folder
  }

  // --- Suchen

  function planeSuche() {
    clearTimeout(st.timer)
    st.timer = setTimeout(() => neueSuche(), DEBOUNCE)
  }

  async function neueSuche(erzwingen = false) {
    clearTimeout(st.timer)
    if (!st.status?.ready) return
    const p = params(0)
    const schluessel = p.toString()
    if (!erzwingen && schluessel === st.letzteParams) return
    st.letzteParams = schluessel
    await suche(p, false)
  }

  async function suche(p, anhaengen) {
    st.controller?.abort()
    const controller = st.controller = new AbortController()
    const seq = ++st.seq
    liste.setAttribute('aria-busy', 'true')
    const langsam = setTimeout(() => { if (seq === st.seq) $('#su-zahl').textContent = 'Suche …' }, 250)
    try {
      const r = await api(`/api/suche/query?${p}`, { signal: controller.signal })
      if (seq !== st.seq) return // veraltete Antwort
      zeigeErgebnis(r, anhaengen)
    } catch (e) {
      if (abgebrochen(e) || seq !== st.seq) return
      zeigeFehler(e.message)
    } finally {
      clearTimeout(langsam)
      if (seq === st.seq) liste.removeAttribute('aria-busy')
    }
  }

  function zahlText(r) {
    if (r.mode === 'ersatz') return `Keine genauen Treffer · ${zahl(r.fuzzyCount ?? r.hits.length)} ähnliche in ${zahl(Math.max(1, Math.round(r.tookMs)))} ms`
    if (r.mode === 'unscharf') return `${zahl(r.total)} unscharfe Treffer${r.capped ? ' (die besten)' : ''} in ${zahl(Math.round(r.tookMs))} ms`
    const t = `${zahl(r.total)} ${r.total === 1 ? 'Treffer' : 'Treffer'} in ${zahl(Math.max(1, Math.round(r.tookMs)))} ms`
    if (!r.query.trim()) return `${t} · neueste zuerst`
    return r.order === 'datum' ? `${t} · neueste zuerst (viele Treffer)` : `${t} · beste zuerst`
  }

  function zeigeErgebnis(r, anhaengen) {
    st.mode = r.mode
    st.order = r.order
    st.total = r.total
    st.offset = r.offset
    $('#su-zahl').textContent = zahlText(r)
    const modus = $('#su-modus')
    modus.hidden = !['ersatz', 'ergaenzt'].includes(r.mode)
    if (r.mode === 'ersatz') {
      modus.replaceChildren('Keine genauen Treffer. Ähnliche Betreffs, Absender, Dateinamen und Ordner:')
      if (r.hiddenSpam > 0) {
        const k = el('button', { type: 'button', className: 'leise' }, 'Spam einschließen')
        k.addEventListener('click', () => { $('#su-ohne-spam').checked = false; neueSuche() })
        modus.append(` Im ausgeblendeten Spam gibt es ${zahl(r.hiddenSpam)} genaue Treffer.`, ' ', k)
      }
    }
    if (r.mode === 'ergaenzt') modus.textContent = 'Wenige genaue Treffer, darunter ähnliche (markiert mit „ähnlich“).'

    if (!anhaengen) {
      st.hits = []
      liste.replaceChildren()
      st.aktiv = -1
    }
    const start = st.hits.length
    st.hits.push(...r.hits)
    const mehrereKonten = (st.status?.accounts?.length ?? 0) > 1
    liste.append(...r.hits.map((h, i) => treffer(h, start + i, mehrereKonten)))
    $('#su-mehr').hidden = r.mode === 'unscharf' ? st.hits.length >= r.total : st.hits.filter(h => !h.fuzzy).length >= r.total
    zeigeLeer(r)
    if (!anhaengen) zeigeFacetten(r.facets)
    if (!anhaengen && st.vorschauId != null) {
      const i = st.hits.findIndex(h => h.id === st.vorschauId)
      if (i >= 0) markiere(i, { laden: false })
    }
    q.setAttribute('aria-expanded', String(st.hits.length > 0))
  }

  const dateiname = h => (h?.fileName ?? []).map(s => s.text).join('')

  function treffer(h, index, mehrereKonten) {
    const ort = `${mehrereKonten ? `${kontoName(h.account)} · ` : ''}${ordnerText(h.folder)}`
    // The file with the words in its name: before the excerpt if that comes from the same file, otherwise a line of its own
    const datei = dateiname(h)
    const gleiche = h.fromAttachment && datei === h.attachment
    const opt = el('div', { id: `su-opt-${h.id}`, className: `su-treffer${h.fuzzy ? ' su-aehnlich' : ''}`, attrs: { role: 'option', 'aria-selected': 'false' } },
      el('span', { className: 'su-haken', attrs: { 'aria-hidden': 'true' } }),
      avatar((h.senderSegments ?? []).map(s => s.text).join('') || h.senderAddr, ordnerFarbe(h.folder, h.account)),
      el('div', { className: 'su-inhalt' },
        el('div', { className: 'su-z1' },
          el('span', { className: 'su-absender', title: h.senderAddr || '' }, segs(h.senderSegments)),
          h.hasAtt ? el('span', { className: 'su-anhang-icon', title: 'mit Anhang' }, symbol('klammer'), el('span', { className: 'sr-only' }, 'mit Anhang')) : '',
          el('time', { className: 'su-datum', attrs: { datetime: h.date ?? '' } }, datumKurz(h.date))),
        el('div', { className: 'su-betreff' }, h.subject ? segs(h.subjectSegments) : el('span', { className: 'leer' }, '(ohne Betreff)')),
        datei && !gleiche ? el('p', { className: 'su-datei', title: datei }, symbol('klammer'), el('span', {}, segs(h.fileName))) : '',
        h.snippet?.length ? el('p', { className: 'su-ausschnitt' }, h.fromAttachment ? el('span', { className: 'su-fundort' }, gleiche ? segs(h.fileName) : h.attachment, ': ') : '', segs(h.snippet)) : '',
        el('div', { className: 'su-z2' },
          ordnerMarke(h.folder, { konto: h.account, text: ort }),
          h.fuzzy ? el('span', { className: 'pille neutral su-pille-klein' }, 'ähnlich') : '',
          h.where?.length ? el('span', { className: 'pille neutral su-pille-klein', title: h.attachment ? `Hier stehen die Suchwörter (Anhang: ${h.attachment})` : 'Hier stehen die Suchwörter' }, `in ${h.where.map(w => FUNDSTELLE[w] ?? w).join(' · ')}`) : '')))
    zeigeHaken(opt, h.id)
    opt.addEventListener('click', (e) => {
      if (st.waehlen && e.target.closest('.su-haken')) return waehle(h)
      markiere(index, { laden: true, sofort: true })
      if (schmal.matches) zeigeVorschauAnsicht(true)
    })
    return opt
  }

  function zeigeLeer(r) {
    const leer = $('#su-leer')
    leer.hidden = st.hits.length > 0
    if (st.hits.length) return
    leereVorschau() // the mail of an earlier search would look like a hit
    const zeilen = [el('p', { className: 'su-leer-titel' }, r.query.trim() ? `Keine Treffer für „${r.query.trim()}“.` : 'Keine Mails mit diesen Filtern.')]
    const knoepfe = []
    if (r.hiddenSpam > 0) {
      zeilen.push(el('p', {}, `Spam ist ausgeblendet. Dort gibt es ${zahl(r.hiddenSpam)} ${r.hiddenSpam === 1 ? 'Treffer' : 'Treffer'}.`))
      const k = el('button', { type: 'button' }, 'Spam einschließen')
      k.addEventListener('click', () => { $('#su-ohne-spam').checked = false; neueSuche() })
      knoepfe.push(k)
    } else if ($('#su-ohne-spam').checked) {
      zeilen.push(el('p', {}, 'Spam ist ausgeblendet.'))
    }
    if (filterAktiv()) {
      const k = el('button', { type: 'button', className: 'leise' }, 'Filter zurücksetzen')
      k.addEventListener('click', filterZuruecksetzen)
      knoepfe.push(k)
    }
    if (!$('#su-unscharf').checked && r.query.trim()) zeilen.push(el('p', { className: 'hinweis' }, 'Tipp: „Unscharf“ findet auch Betreffs und Absender mit Tippfehlern.'))
    leer.replaceChildren(...zeilen, knoepfe.length ? el('div', { className: 'knopf-zeile su-leer-knoepfe' }, knoepfe) : '')
  }

  function zeigeFehler(text) {
    st.hits = []
    liste.replaceChildren()
    $('#su-mehr').hidden = true
    $('#su-zahl').textContent = ''
    const leer = $('#su-leer')
    leer.hidden = false
    const nochmal = el('button', { type: 'button' }, 'Erneut versuchen')
    nochmal.addEventListener('click', () => neueSuche(true))
    leer.replaceChildren(el('p', { className: 'gefahr-text', attrs: { role: 'alert' } }, text), nochmal)
  }

  function filterLeeren() {
    $('#su-ohne-papierkorb').checked = false
    $('#su-unscharf').checked = false
    $('#su-anhang').checked = false
    $('#su-konto').value = ''
    $('#su-zeitraum').value = ''
    $('#su-eigen').hidden = true
    st.folder = null
  }
  function filterZuruecksetzen() {
    filterLeeren()
    neueSuche()
  }

  // --- Facetten (Konten und Ordnerbaum)

  // Ein Baum für alle Konten: facets.merged = [{ key, label, count, accounts: [{ account, count }] }].
  // Schlüssel und Anzeigename haben je Ebene ein Segment ("/"); gleiche bzw. gleichbedeutende Ordner
  // verschiedener Konten (INBOX/Inbox, Sent/Gesendet ...) sind schon auf dem Server zusammengeführt.
  function baum(merged) {
    const wurzel = { kinder: new Map(), n: 0 }
    for (const f of merged) {
      let knoten = wurzel
      const keys = f.key.split('/')
      const labels = f.label.split('/')
      keys.forEach((k, i) => {
        const pfad = keys.slice(0, i + 1).join('/')
        if (!knoten.kinder.has(k)) knoten.kinder.set(k, { name: labels[i] || k, pfad, n: 0, konten: new Map(), kinder: new Map() })
        knoten = knoten.kinder.get(k)
        knoten.n += f.count
        for (const a of f.accounts) knoten.konten.set(a.account, (knoten.konten.get(a.account) ?? 0) + a.count)
      })
      wurzel.n += f.count
    }
    return wurzel
  }

  /** schluessel: finds the button again when the column is drawn anew */
  function knopf({ schluessel, text, n, gedrueckt, onClick, bild = '', konten = null }) {
    // mehrere Konten: dezentes Mail-Symbol mit der Kontenzahl; für Screenreader steht alles im aria-label
    const mehr = !!konten && konten.size > 1
    const liste = mehr ? [...konten].sort((a, b) => a[0].localeCompare(b[0])).map(([k, c]) => `${kontoName(k)}: ${zahl(c)}`).join(', ') : ''
    const k = el('button', {
      type: 'button', className: 'su-f-knoten', title: liste,
      attrs: { 'aria-pressed': String(gedrueckt), 'aria-label': mehr ? `${text}, ${zahl(n)} Treffer in ${konten.size} Postfächern (${liste})` : null },
    },
    bild, el('span', { className: 'su-f-name', title: mehr ? '' : text }, text),
    el('span', { className: 'zahl' }, mehr ? el('span', { className: 'su-f-konten', attrs: { 'aria-hidden': 'true' } }, `✉ ${konten.size} `) : '', zahl(n)))
    k.dataset.knoten = schluessel
    k.addEventListener('click', onClick)
    return k
  }

  function zeigeFacetten(facets) {
    const box = $('#su-facetten')
    const kinder = []
    const konto = $('#su-konto').value
    if ((st.status?.accounts?.length ?? 0) > 1 && facets.accounts.length) {
      kinder.push(el('h3', { className: 'su-f-titel' }, 'Postfächer'))
      const ul = el('ul', { className: 'su-baum' })
      // Ordnerwahl bleibt beim Kontowechsel stehen (Ordner sind kontenübergreifend zusammengeführt)
      ul.append(el('li', {}, knopf({ schluessel: 'konten', text: 'Alle Postfächer', n: facets.accounts.reduce((s, a) => s + a.n, 0), gedrueckt: !konto, onClick: () => { $('#su-konto').value = ''; neueSuche() } })))
      for (const a of facets.accounts) {
        ul.append(el('li', {}, knopf({ schluessel: `konto:${a.account}`, text: kontoName(a.account), n: a.n, gedrueckt: konto === a.account, onClick: () => { $('#su-konto').value = konto === a.account ? '' : a.account; neueSuche() } })))
      }
      kinder.push(ul)
    }
    kinder.push(el('h3', { className: 'su-f-titel' }, 'Ordner'))
    const merged = facets.merged ?? []
    // Always there, so that the folders stay in place when one is chosen
    kinder.push(el('ul', { className: 'su-baum' }, el('li', {}, knopf({ schluessel: 'ordner', text: 'Alle Ordner', n: merged.reduce((s, f) => s + f.count, 0), gedrueckt: !st.folder, onClick: () => { st.folder = null; neueSuche() } }))))
    if (merged.length) kinder.push(baumListe(baum(merged)))
    else kinder.push(el('p', { className: 'hinweis su-f-leer' }, 'Keine Ordner mit Treffern.'))
    const dran = box.contains(document.activeElement) ? document.activeElement.dataset.knoten : null
    box.replaceChildren(...kinder)
    if (dran) {
      const alle = [...box.querySelectorAll('[data-knoten]')]
      fokusRetten(alle.find(k => k.dataset.knoten === dran) ?? alle[0])
    }
  }

  const RANG = { posteingang: 0, entwuerfe: 2, gesendet: 3, archiv: 4, spam: 8, papierkorb: 9 }
  function baumListe(knoten) {
    const ul = el('ul', { className: 'su-baum' })
    const rang = k => RANG[k.pfad] ?? 5
    const sortiert = [...knoten.kinder.values()].sort((a, b) => rang(a) - rang(b) || a.name.localeCompare(b.name, 'de'))
    for (const k of sortiert) {
      const gewaehlt = st.folder?.key === k.pfad
      const li = el('li', {}, knopf({
        schluessel: `ordner:${k.pfad}`, text: k.name, n: k.n, gedrueckt: gewaehlt, bild: ordnerSymbol(k.pfad), konten: k.konten,
        onClick: () => { st.folder = gewaehlt ? null : { key: k.pfad, label: k.name }; neueSuche() },
      }))
      if (k.kinder.size) li.append(baumListe(k))
      ul.append(li)
    }
    return ul
  }

  function setzeFacettenSichtbar(an) {
    $('#su-facetten').hidden = !an
    layout.classList.toggle('ohne-facetten', !an)
    const k = $('#su-facetten-knopf')
    k.setAttribute('aria-expanded', String(an))
    k.textContent = an ? 'Ordner ausblenden' : 'Ordner einblenden'
    zeigeKontoWahl()
  }
  $('#su-facetten-knopf').addEventListener('click', () => {
    const an = $('#su-facetten').hidden
    setzeFacettenSichtbar(an)
    if (!schmal.matches) speicher.set('mt-su-facetten', an ? '1' : '0')
  })
  // Until the owner chooses, a window without room for all three columns starts without the folders
  const breit = window.matchMedia('(min-width: 1181px)')
  const facettenVorgabe = () => !schmal.matches && (speicher.get('mt-su-facetten') ?? (breit.matches ? '1' : '0')) !== '0'
  setzeFacettenSichtbar(facettenVorgabe())
  breit.addEventListener('change', () => setzeFacettenSichtbar(facettenVorgabe()))

  // --- Ticking mails, to restore them to the server. Ticks stay while one searches on.

  function zeigeHaken(opt, id) {
    if (st.waehlen) opt.setAttribute('aria-checked', String(st.gewaehlt.has(id))); else opt.removeAttribute('aria-checked')
  }

  function zeigeAuswahl() {
    $('#su-auswahl').hidden = !st.waehlen
    layout.classList.toggle('waehlt', st.waehlen)
    if (st.waehlen) liste.setAttribute('aria-multiselectable', 'true'); else liste.removeAttribute('aria-multiselectable')
    $('#su-auswaehlen').textContent = st.waehlen ? 'Auswahl beenden' : 'Mails auswählen'
    for (const h of st.hits) { const opt = document.getElementById(`su-opt-${h.id}`); if (opt) zeigeHaken(opt, h.id) }
    const konten = [...new Set(st.gewaehlt.values())]
    const text = $('#su-auswahl-text')
    text.className = konten.length > 1 ? 'warnung' : ''
    text.textContent = !st.gewaehlt.size ? 'Mails in der Liste ankreuzen.'
      : konten.length > 1 ? `${mails(st.gewaehlt.size)} aus ${konten.length} Postfächern (${konten.map(kontoName).join(', ')}): bitte je Postfach einzeln wiederherstellen.`
        : `${mails(st.gewaehlt.size)} ausgewählt (${kontoName(konten[0])})`
    $('#su-wiederherstellen').disabled = belegt() || konten.length !== 1
  }

  function setzeAuswahl(an) {
    st.waehlen = an
    st.gewaehlt.clear()
    $('#su-nur-fehlende').checked = true
    zeigeAuswahl()
  }

  function waehle(h) {
    if (!st.gewaehlt.delete(h.id)) st.gewaehlt.set(h.id, h.account)
    zeigeAuswahl()
  }

  $('#su-auswaehlen').addEventListener('click', () => setzeAuswahl(!st.waehlen))
  $('#su-auswahl-alle').addEventListener('click', () => {
    const alle = st.hits.every(h => st.gewaehlt.has(h.id))
    for (const h of st.hits) if (alle) st.gewaehlt.delete(h.id); else st.gewaehlt.set(h.id, h.account)
    zeigeAuswahl()
  })
  $('#su-wiederherstellen').addEventListener('click', aktion(async () => {
    const auswahl = { ids: [...st.gewaehlt.keys()] }
    if (await ($('#su-nur-fehlende').checked ? fehlendeWiederherstellen(auswahl) : wiederherstellen(auswahl))) setzeAuswahl(false)
  }))
  beiStand(zeigeAuswahl)

  // --- Auswahl und Tastatur

  function markiere(i, { laden = true, sofort = false } = {}) {
    if (!st.hits.length) return
    const n = Math.max(0, Math.min(st.hits.length - 1, i))
    liste.querySelector('[aria-selected="true"]')?.setAttribute('aria-selected', 'false')
    const h = st.hits[n]
    const opt = document.getElementById(`su-opt-${h.id}`)
    opt?.setAttribute('aria-selected', 'true')
    st.aktiv = n
    q.setAttribute('aria-activedescendant', opt?.id ?? '')
    liste.setAttribute('aria-activedescendant', opt?.id ?? '')
    opt?.scrollIntoView({ block: 'nearest' })
    if (laden) {
      clearTimeout(st.vorschauTimer)
      if (sofort) ladeVorschau(h.id)
      else st.vorschauTimer = setTimeout(() => ladeVorschau(h.id), 90)
    }
  }

  function pfeile(e) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      if (!st.hits.length) return false
      e.preventDefault()
      markiere(st.aktiv < 0 ? 0 : st.aktiv + (e.key === 'ArrowDown' ? 1 : -1))
      return true
    }
    if (e.key === 'Enter') {
      e.preventDefault()
      if (st.aktiv < 0 && st.hits.length) markiere(0, { sofort: true })
      if (st.aktiv >= 0) {
        if (st.vorschauId !== st.hits[st.aktiv].id) ladeVorschau(st.hits[st.aktiv].id)
        if (schmal.matches) zeigeVorschauAnsicht(true)
        vorschau.focus()
      }
      return true
    }
    return false
  }

  q.addEventListener('keydown', pfeile)
  liste.addEventListener('keydown', (e) => {
    if (pfeile(e)) return
    if (e.key === ' ' && st.waehlen && st.aktiv >= 0) { e.preventDefault(); waehle(st.hits[st.aktiv]) }
    if (e.key === 'Home' || e.key === 'End') { e.preventDefault(); markiere(e.key === 'Home' ? 0 : st.hits.length - 1) }
    if (e.key === 'Escape') { e.preventDefault(); q.focus() }
  })
  liste.addEventListener('focus', () => { if (st.aktiv < 0 && st.hits.length) markiere(0) })
  vorschau.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape') return
    e.preventDefault()
    if (schmal.matches) zeigeVorschauAnsicht(false)
    q.focus()
  })
  q.addEventListener('input', planeSuche)
  $('#su-form').addEventListener('submit', (e) => { e.preventDefault(); neueSuche(true) })
  for (const id of ['#su-ohne-spam', '#su-ohne-papierkorb', '#su-unscharf', '#su-anhang', '#su-konto', '#su-von', '#su-bis']) {
    $(id).addEventListener('change', () => neueSuche())
  }
  $('#su-zeitraum').addEventListener('change', () => {
    $('#su-eigen').hidden = $('#su-zeitraum').value !== 'eigen'
    neueSuche()
  })
  $('#su-mehr').addEventListener('click', () => {
    const vorher = st.hits.length
    suche(params(st.mode === 'unscharf' ? st.hits.length : st.hits.filter(h => !h.fuzzy).length), true).then(() => {
      if (st.hits.length > vorher) document.getElementById(`su-opt-${st.hits[vorher].id}`)?.scrollIntoView({ block: 'nearest' })
    })
  })

  // "/" fokussiert die Suche von ueberall (ausser beim Tippen in einem Feld)
  document.addEventListener('keydown', (e) => {
    if (e.key !== '/' || e.ctrlKey || e.metaKey || e.altKey) return
    const t = e.target
    if (t instanceof HTMLElement && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))) return
    if (document.querySelector('dialog[open]')) return
    e.preventDefault()
    geheZu(ANSICHT)
    if (schmal.matches) zeigeVorschauAnsicht(false)
    q.focus()
    q.select()
  })

  // --- Vorschau

  function zeigeVorschauAnsicht(an) {
    layout.classList.toggle('zeigt-vorschau', an)
    if (an) vorschau.scrollIntoView({ block: 'start' })
    if (!an && st.aktiv >= 0) document.getElementById(`su-opt-${st.hits[st.aktiv]?.id}`)?.scrollIntoView({ block: 'nearest' })
  }
  schmal.addEventListener('change', () => {
    if (!schmal.matches) zeigeVorschauAnsicht(false)
    setzeFacettenSichtbar(facettenVorgabe())
  })

  let vorschauController = null
  async function ladeVorschau(id) {
    st.vorschauId = id
    vorschauController?.abort()
    const controller = vorschauController = new AbortController()
    vorschau.setAttribute('aria-busy', 'true')
    try {
      const m = await api(`/api/suche/mail/${encodeURIComponent(id)}`, { signal: controller.signal })
      if (st.vorschauId !== id) return
      st.mail = m
      Object.assign(st, ersteDarstellung(m))
      zeigeVorschau()
    } catch (e) {
      if (abgebrochen(e) || st.vorschauId !== id) return
      vorschau.replaceChildren(zurueckKnopf(), el('p', { className: 'gefahr-text', attrs: { role: 'alert' } }, e.message))
    } finally {
      if (st.vorschauId === id) vorschau.removeAttribute('aria-busy')
    }
  }

  function leereVorschau() {
    clearTimeout(st.vorschauTimer)
    vorschauController?.abort()
    st.vorschauId = null
    vorschau.removeAttribute('aria-busy')
    zeigeVorschauAnsicht(false)
    vorschau.replaceChildren(el('p', { className: 'su-vorschau-leer' }, 'Einen Treffer auswählen, um die Mail hier zu sehen.'))
  }

  function zurueckKnopf() {
    const k = el('button', { type: 'button', className: 'leise su-zurueck' }, symbol('zurueck'),'Zurück zur Liste')
    k.addEventListener('click', () => {
      zeigeVorschauAnsicht(false)
      const opt = document.getElementById(`su-opt-${st.vorschauId}`)
      if (opt) liste.focus()
      else q.focus()
    })
    return k
  }

  function zeigeVorschau() {
    const m = st.mail
    const h = m.headers

    const mehr =mehrMenue('Mehr zu dieser Mail', () => [
      { text: 'Regel aus dieser Mail …', hinweis: 'Wohin solche Mails künftig sollen.', tun: guard(async () => {
        if (await oeffneRegel({ from: h.from ?? '', to: h.to ?? '', subject: h.subject ?? '' })) meldeVorschau('Regel gespeichert. Sie gilt ab dem nächsten Lauf.')
      }) },
      { text: 'Als .eml herunterladen', href: `/api/suche/mail/${m.id}/eml`, download: m.fileName },
      { text: ortZeigen(m), tun: () => zeigeOrt(m) },
      { text: 'Auf dem Server wiederherstellen …', aus: belegt(), tun: aktion(() => wiederherstellen({ ids: [m.id] })) },
    ])

    const hit = st.hits.find(x => x.id === m.id)
    const teile = [
      zurueckKnopf(),
      el('div', { className: 'su-v-kopf' }, el('h3', { className: 'su-v-betreff', id: 'su-v-betreff' }, h.subject || '(ohne Betreff)'), mehr),
      kopfzeilen(m), darstellung(m, st, () => { zeigeVorschau(); fokusRetten(vorschau.querySelector('.su-umschalter [aria-pressed="true"]')) }),
      el('p', { id: 'su-v-meldung', className: 'hinweis su-v-meldung', attrs: { role: 'status' } }), inhalt(m, st),
      anhaenge(m, 'su-v-anh', { fund: [hit?.attachment, dateiname(hit)], zeigen: () => zeigeOrt(m, '?anhaenge=1') }),
    ]
    vorschau.setAttribute('aria-labelledby', 'su-v-betreff')
    vorschau.replaceChildren(...teile.filter(Boolean))
  }

  async function zeigeOrt(m, was = '') {
    try { await api(`/api/suche/mail/${m.id}/reveal${was}`, { method: 'POST' }); meldeVorschau(`${SYSTEM.dateien} geöffnet.`) } catch (e) { meldeVorschau(e.message, true) }
  }

  function meldeVorschau(text, fehler = false) {
    const p = $('#su-v-meldung')
    if (!p) return
    p.textContent = text
    p.className = `${fehler ? 'gefahr-text' : 'hinweis'} su-v-meldung`
    if (fehler) p.scrollIntoView({ block: 'nearest' }) // the button may stand far below, at the attachments
    clearTimeout(meldeVorschau.t)
    meldeVorschau.t = setTimeout(() => { p.textContent = '' }, 4000)
  }

  // --- Ansicht sichtbar

  /** angaben: ?konto=<account> shows the mails of this one, from the sidebar */
  async function zeigen(angaben) {
    const konto = angaben.get('konto')
    if (konto) {
      merkeAngaben('') // so that the same link leads here again
      filterLeeren()
      q.value = ''
      st.geladen = false
      zeigeVorschauAnsicht(false)
    }
    const s = await ladeStatus()
    if (konto) $('#su-konto').value = s?.accounts?.some(a => a.account === konto) ? konto : ''
    if (s?.ready && !st.geladen) { st.geladen = true; neueSuche(true) }
    if (s?.ready && !schmal.matches) q.focus({ preventScroll: true }) // on a phone the keyboard would cover the hits
  }

  function suchen(text) {
    filterLeeren()
    q.value = text
    if (sichtbar(ANSICHT)) return neueSuche(true)
    st.geladen = false // zeigen() searches once the state of the index is known
    zeigeVorschauAnsicht(false)
    geheZu(ANSICHT)
  }

  return { zeigen, suchen }
}

const suche = initSuche()
beimZeigen(ANSICHT, guard(suche.zeigen))
/** Opens the archive with this text, without filters */
export const suchen = text => suche.suchen(text)

// The field in the sidebar
$('#leiste-suche').addEventListener('submit', (e) => {
  e.preventDefault()
  const text = $('#ls-q').value.trim()
  $('#ls-q').value = ''
  schliesseLeiste()
  suchen(text)
})
