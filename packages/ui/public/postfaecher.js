// The page „Postfächer“: every mailbox with its method (methode.js), how it stands and „⋯“. The schedule above it is zeitplan.js, sorting again and the
// runs sortieren.js, the comparison of backup and mailbox abgleichen.js, copying to another account uebertragen.js; adding an account and the dialogs konten.js.
import { HIER, sieht } from './sicht.js'
import {
  $, el, aktion, guard, melde, stand, beiStand, laeuft, belegt, knopf, kontoName, mails, zahl, groesse, wann, zuletztAm, datum, fokusRetten, uhrzeit, nurImBackup,
} from './gemeinsam.js'
import { avatar, imEingang, mehrMenue, menueOffen } from './bausteine.js'
import { symbol } from './symbole.js'
import { syncKnopf } from './syncknopf.js'
import { beimZeigen, geheZu, merkeAngaben, sichtbar } from './navigation.js'
import { nachKurz, starteKurz } from './kurz.js'
import { WENIG_FREI, backupStand, beiBackup, gleicheAb, ladeBackup } from './sichern.js'
import { abgleichBereit, beiAbgleich, vergleicheKonto } from './abgleichen.js'
import { neuSortieren } from './neusortieren.js'
import { beiStaenden, ladeStaende, postfachStaende } from './leiste.js'
import { abgleichTeil } from './abgleichfrage.js'
import { antwortVon, beiAntworten, nachAntwort, vergissFertige } from './abgleichantworten.js'
import { METHODEN, folgeText, gewechselt, oeffneMethode, vergissWechsel } from './methode.js'
import {
  entferne, ladeKonten, oeffneBearbeiten, oeffnePasswort, pausiere, testErgebnis, waehleOrdner,
} from './konten.js'
import { fristStand, letzte } from './loeschfrist.js'
import { beiVorschau } from './vergleich.js'
import { vergleichStand } from './sortieren.js'
import { beiZeitplan } from './zeitplan.js'

const NEU_GESICHERT = 30 // days the note stands that a mailbox is backed up although it was not before

beimZeigen(HIER, (angaben) => {
  vergissFertige()
  zeige()
  aktualisiere()
  guard(ladeBackup)()
  ladeStaende()
  hin = angaben.get('konto')
  zuKonto()
})

// #postfaecher?konto=<account>: from the sidebar and from a problem on the overview
let hin = null
function zuKonto() {
  if (!hin || !sieht('liste') || !zeileVon(hin)) return
  const name = hin
  hin = null
  setTimeout(() => { // after the page has gone to its top
    merkeAngaben('') // so that the same link leads here again
    zeileVon(name)?.scrollIntoView({ block: 'center' })
    zeileVon(name)?.querySelector('h3').focus({ preventScroll: true })
  })
}
const zeileVon = name => [...$('#pf-liste').children].find(z => z.dataset.konto === name)

// --- The mailboxes
const sicherung = name => backupStand()?.accounts.find(k => k.name === name)
const PUNKT = { ok: 'gut', warn: 'achtung', ruhig: 'zeitplan', pause: 'gesperrt' }
const standZeile = (art, ...text) => el('li', { className: art }, symbol(PUNKT[art]), el('span', {}, ...text))

/** „Neues und Verschobenes: heute 9:00“ and „Alles abgeglichen: Sonntag“; with „Backup sortieren“ nothing follows the mailbox, so there it is only the new ones */
function standZeilen(k, gestoert) {
  if (k.paused) return [standZeile('pause', 'Wird weder gesichert noch sortiert.'),
    el('li', {}, merke(knopf('Fortsetzen', aktion(() => pausiere(k, false)), ''), 'weiter'))]
  const job = laeuft('sichern') ? stand.sichern.accounts?.find(a => a.name === k.name)?.status : ''
  if (job === 'läuft') return [standZeile('ruhig', 'Wird gerade gesichert …')]
  if (laeuft('sortieren') && laeuft('kurz') && k.sorter.enabled && [undefined, k.name].includes(stand.kurz.account)) return [standZeile('ruhig', 'Wird gerade sortiert …')]
  const s = sicherung(k.name)
  if (!s) return []
  const m = k.method !== 'sort-backup' && s.match
  const wort = k.method === 'sort-backup' ? 'Neue Mails' : 'Neues und Verschobenes'
  const ganz = 'Alles abgeglichen'
  return [
    s.lastSuccessAt ? standZeile(gestoert ? 'ruhig' : 'ok', `${wort}: ${zuletztAm(s.lastSuccessAt)}`) : !gestoert && standZeile('ruhig', 'Noch nicht gesichert'), // or it is the problem
    m && s.lastSuccessAt && (m.matchedAt ? standZeile(m.error ? 'ruhig' : 'ok', `${ganz}: ${zuletztAm(m.matchedAt, false)}`)
      : m.every !== 'never' && standZeile('ruhig', `${ganz}: noch nie`)),
    s.unsaved && s.lastRunStatus === 'ok' ? standZeile('warn', `${mails(s.unsaved)} nicht gespeichert`) : '',
    s.clear && s.lastSuccessAt && fristZeile(fristStand(s.clear, m)),
  ].filter(Boolean)
}
const fristZeile = ([art, text, dazu]) => standZeile(art, text, dazu ? el('span', { className: 'unterzeile' }, dazu) : '')

/** What was done last in this mailbox: by the last run, as the run history knows it (internal/server/laeufe.go), or with the mails that came in since (between.go) */
function zuletzt(k) {
  const l = postfachStaende()?.runs.find(x => x.backup?.some(b => b.account === k.name && b.status === 'ok') || [...x.sort ?? [], ...x.resort ?? []].some(b => b.account === k.name && b.moved))
  const da = postfachStaende()?.states.find(x => x.account === k.name)?.cameIn
  const seither = da && !(l && new Date(l.at) > new Date(da.at))
  if (!l && !seither || k.paused) return ''
  const b = seither ? da : l.backup?.find(x => x.account === k.name) ?? {}
  const sort = seither ? [] : (l.sort ?? []).filter(x => x.account === k.name)
  const moved = seither ? da.moved : sort.reduce((n, x) => n + x.moved, 0)
  const zurueck = sort.some(x => x.moved && x.undone)
  const imBackup = seither ? 0 : (l.resort ?? []).filter(x => x.account === k.name).reduce((n, x) => n + x.moved, 0)
  const teile = [
    b.saved && `${zahl(b.saved)} ${b.saved === 1 ? 'neue Mail' : 'neue Mails'} gesichert`,
    b.filed && `${mails(b.filed)} im Backup einsortiert`,
    moved && (zurueck ? `${mails(moved)} auf dem Server einsortiert und zurückgelegt` : `${mails(moved)} auf dem Server einsortiert`),
    b.followed && `${mails(b.followed)} im Backup verschoben wie im Postfach`,
    imBackup && `${mails(imBackup)} im Backup verschoben`, // by the full match, a comparison or „Neu sortieren“
  ].filter(Boolean)
  return el('li', { className: 'zuletzt' }, `Zuletzt ${teile.length ? teile.join(', ') : 'nichts Neues'}`)
}

/** What is set differently than usual, below the method */
function eigenheiten(k) {
  const neu = k.savedFrom && !k.paused && Date.now() - new Date(k.savedFrom) < NEU_GESICHERT * 86_400_000
  return [
    k.sorter.enabled && k.since && `Nur Mails ab ${datum(k.since)}`,
    k.sorter.enabled && k.sorter.folder && `Sortiert wird ${imEingang([k.name])}`,
    k.backup.serverMonths && el('a', { href: '#archiv/backup?fristen' }, `Auf dem Server ${letzte(k.backup.serverMonths)}`),
    neu && `Wird seit ${datum(k.savedFrom)} auch gesichert, das war vorher aus`,
  ].filter(Boolean).map(t => el('span', { className: 'unterzeile' }, t))
}

/** Everything wrong at this mailbox, with the way to put it right (internal/server/uebersicht.go names the account at each problem) */
function probleme(k) {
  const vorn = `${k.display}: ` // the overview names the mailbox, here it stands above
  return (postfachStaende()?.problems ?? []).filter(p => p.account === k.name).map((p, i) => {
    const zeile = el('div', { className: 'pf-problem' }, symbol('achtung'), el('p', {}, p.text.startsWith(vorn) ? p.text.slice(vorn.length) : p.text))
    if (!i && !k.inVault && stand.konten.vault) zeile.append(merke(knopf('Passwort setzen', e => oeffnePasswort(k, e.currentTarget), ''), 'passwort'))
    else if (/\?(ordnerwahl|uebertragen)/.test(p.area)) zeile.append(el('a', { className: 'knopf', href: `#${p.area}` }, p.area.includes('ordnerwahl') ? 'Ordner wählen' : 'Ansehen'))
    return zeile
  })
}

/** After another method was chosen: what holds now, and the offer to tidy up. It stands until the owner has looked or puts it away. */
function wechsel(k) {
  const w = gewechselt(k)
  if (!w) return ''
  const weg = (nachher) => { vergissWechsel(k.name); zeige(); fokusRetten(nachher ?? zeileVon(k.name)?.querySelector('.pf-wahl')) }
  return el('div', { className: 'ergebnis pf-wechsel' }, el('p', {}, folgeText(w)), el('div', { className: 'aktion-liste' },
    merke(knopf('Ansehen, was umzieht', aktion(async () => {
      if (belegt()) return melde('Gerade läuft noch etwas. Danach geht es.')
      vergissWechsel(k.name)
      if (k.method === 'backup') return vergleicheKonto(k.name)
      geheZu(HIER, new URLSearchParams({ neu: k.name, los: '', ...(w.von === 'backup' && k.method === 'sort-server' && { was: 'posteingang' }) }).toString())
    }), ''), 'ansehen'),
    merke(knopf('Später', () => weg()), 'spaeter')))
}

/** Marks a button, so that the focus finds it again when its row is drawn anew */
const merke = (k, was) => { k.dataset.was = was; return k }

function menue(k) {
  const da = k.inVault && !k.paused
  const mitFrist = hinweis => (k.backup.serverMonths ? `${hinweis} Danach löscht Mail-Tools alte Mails vom Server.` : hinweis)
  const mehr = mehrMenue(`Mehr zu ${k.display}`, () => [
    da && k.method !== 'backup' && neuSortieren(k.name),
    da && (k.method !== 'sort-backup'
      ? { text: 'Jetzt alles abgleichen', aus: belegt(), hinweis: mitFrist('Sieht alle Mails durch, nicht nur Neues und Verschobenes. Dauert länger.'), tun: aktion(() => gleicheAb(k.name)) }
      : { text: 'Alle Mails durchsehen', aus: belegt(), hinweis: mitFrist('Sichert, was im Backup noch fehlt. Dauert länger.'), tun: aktion(() => gleicheAb(k.name)) }),
    k.inVault && stand.konten.accounts.length > 1 && { text: 'Mails übertragen …', tun: () => geheZu(HIER, new URLSearchParams({ von: k.name }).toString()) },
    { text: 'Bearbeiten …', hinweis: k.sorter.enabled || nurImBackup(k.name) ? 'Name, Beschreibung, Passwort, Ordner und Server' : 'Name, Beschreibung, Passwort und Server', tun: () => oeffneBearbeiten(k, mehr, zeige) },
    k.paused ? { text: 'Fortsetzen', tun: aktion(() => pausiere(k, false)) } : { text: 'Pausieren', hinweis: 'Wird dann weder gesichert noch sortiert.', tun: aktion(() => pausiere(k, true)) },
    { text: 'Entfernen …', gefahr: true, tun: aktion(() => entferne(k)) },
  ])
  return merke(mehr, 'mehr')
}

/** What the test of the connection said, while the page is open */
function test(k) {
  const t = testErgebnis(k.name)
  if (!t) return ''
  return el('p', { className: `pf-test ${t.laeuft ? 'hinweis' : t.ok ? 'ok' : 'warnung'}` }, t.laeuft ? t.text : `${t.text} (${uhrzeit(t.zeit)})`)
}

function zeile(k) {
  const id = `pf-${k.name.replace(/[^a-z0-9]/gi, '-')}`
  const falsch = probleme(k)
  const frage = abgleichTeil(k.name, postfachStaende()?.matches ?? [], { neu: ladeStaende, nachher: () => zeileVon(k.name)?.querySelector('h3'), amPostfach: true })
  const wahl = merke(knopf(k.paused ? 'Pausiert' : METHODEN[k.method].name, e => oeffneMethode(k, e.currentTarget), 'pf-wahl'), 'methode')
  wahl.setAttribute('aria-label', k.paused ? `${k.display} ist pausiert, Methode ansehen` : `Methode von ${k.display}: ${METHODEN[k.method].name}. Ändern`)
  wahl.setAttribute('aria-haspopup', 'dialog')
  const dazu = [...falsch, frage, wechsel(k), test(k)].filter(Boolean)
  return el('li', { className: `pf${k.paused ? ' aus' : ''}`, attrs: { 'data-konto': k.name, 'aria-labelledby': id } },
    el('div', { className: 'pf-wer' }, avatar(k.display),
      el('div', {}, el('h3', { id, tabIndex: -1 }, k.display), k.display.includes(k.imap.user) ? '' : el('span', { className: 'unterzeile' }, k.imap.user))),
    el('div', { className: 'pf-methode' }, wahl, eigenheiten(k)),
    el('ul', { className: 'pf-stand' }, standZeilen(k, falsch.length > 0), zuletzt(k)),
    el('div', { className: 'pf-knoepfe' }, k.inVault && !k.paused ? merke(syncKnopf(k.name, `${k.display} synchronisieren`), 'sync') : '', menue(k)),
    dazu.length ? el('div', { className: 'pf-dazu' }, dazu) : '')
}

let gezeigt = ''
function zeige() {
  if (!stand.konten || menueOffen() && $('#pf-liste').contains(document.activeElement)) return // the next look comes soon
  const konten = stand.konten.accounts
  const s = postfachStaende()
  const neu = JSON.stringify([stand.konten, s && [s.problems, s.matches, s.runs, s.states], backupStand()?.accounts, konten.map(k => [testErgebnis(k.name), gewechselt(k), antwortVon(k.name)]),
    laeuft('sichern') && stand.sichern.accounts?.map(a => a.status), laeuft('sortieren') && laeuft('kurz'), new Date().toDateString()])
  if (neu === gezeigt) return
  gezeigt = neu
  const dran = document.activeElement?.closest?.('#pf-liste [data-was], #pf-liste h3') // what had the focus is drawn anew
  const [wer, was] = [dran?.closest('.pf').dataset.konto, dran?.dataset.was]
  $('#pf-liste').hidden = !konten.length
  $('#pf-liste').replaceChildren(...konten.map(zeile))
  if (dran) fokusRetten((was && zeileVon(wer)?.querySelector(`[data-was="${was}"]`)) ?? zeileVon(wer)?.querySelector('h3') ?? $('#t-postfaecher'))
  zuKonto()
}

// --- Above the list: what holds for all of them
function zeigeHinweise() {
  const b = backupStand()
  const nie = !!b?.accounts.length && b.accounts.every(k => k.anzeige === 'nie') && !laeuft('sichern')
  $('#pf-erstes').hidden = !nie
  if (nie) {
    const eng = b.free && b.free < WENIG_FREI
    $('#pf-erstes').replaceChildren('Die erste Sicherung holt alle Mails und kann lange dauern. Sie kommen nach ', el('code', {}, b.dataDir),
      b.free ? el('span', { className: eng ? 'warnung' : '' }, eng ? `, dort sind nur noch ${groesse(b.free)} frei.` : `, dort sind ${groesse(b.free)} frei.`) : '.')
  }
  // Another job with a view of its own
  const woanders = laeuft('uebertragen') ? ['Mails werden in ein anderes Postfach übertragen. ', `#${HIER}?uebertragen`]
    : laeuft('abgleichen') ? ['Backup und Postfach werden verglichen. ', `#${HIER}?abgleich`]
      : laeuft('wiederherstellen') ? ['Mails werden wiederhergestellt oder dafür geprüft. ', '#archiv/backup'] : null
  $('#pf-woanders').hidden = !woanders
  if (woanders) $('#pf-woanders').replaceChildren(woanders[0], el('a', { href: woanders[1] }, 'Ansehen'))
  const v = vergleichStand()
  const a = abgleichBereit()
  const bereit = v?.gilt && v.offen ? [`Dein Vergleich von ${wann(v.wann)} liegt bereit: ${mails(v.offen)} ${v.offen === 1 ? 'würde' : 'würden'} umziehen. `, 'sortieren']
    : a ? [`Dein Vergleich von ${kontoName(a.account)} liegt bereit: ${mails(a.moves)} ${a.moves === 1 ? 'würde' : 'würden'} im Backup umziehen. `, 'abgleich'] : null
  $('#pf-bereit').hidden = !bereit
  if (bereit) $('#pf-bereit').replaceChildren(bereit[0], el('a', { href: `#${HIER}?${bereit[1]}` }, 'Ansehen'))
}

/** The one filled button of the list: the open form of a new mailbox, else synchronising; without a vault it is the one that creates it */
function aktualisiere() {
  const neu = $('#konto-neu').open
  $('#pf-sync').classList.toggle('primaer', !neu && !!stand.konten?.vault)
  $('#konto-form [data-test]').classList.toggle('primaer', !!stand.konten?.vault)
  $('#pf-sync').textContent = laeuft('kurz') && !stand.kurz.account ? 'Läuft …' : 'Jetzt synchronisieren'
  $('#pf-sync').disabled = belegt() || !stand.konten?.accounts.some(k => k.inVault && !k.paused)
  zeigeHinweise()
}

$('#konto-neu').addEventListener('toggle', aktualisiere)
$('#pf-sync').addEventListener('click', aktion(async () => {
  $('#pf-ergebnis').replaceChildren()
  await starteKurz()
}))
nachKurz((kj) => {
  if (!sichtbar(HIER)) return
  $('#pf-ansage').textContent = kj.message ?? '' // what is seen stands in the rows
  guard(ladeBackup)()
})

beiStand((teil) => {
  if (teil === 'konten' && !stand.konten.accounts.length) $('#konto-neu').open = true
  zeige()
  aktualisiere()
})
beiBackup(() => { zeige(); aktualisiere() })
beiStaenden(zeige)
beiAntworten(zeige)
nachAntwort(() => { if (!sichtbar('uebersicht')) ladeStaende() })
beiZeitplan(aktualisiere)
beiVorschau(zeigeHinweise)
beiAbgleich(zeigeHinweise)
setInterval(() => {
  if (!sieht('liste') || document.hidden || belegt()) return
  ladeStaende()
  ladeBackup().catch(() => {})
}, 15_000)

// The overview leads here when a folder is gone: #postfaecher?ordnerwahl=<account>
beimZeigen(HIER, aktion(async (angaben) => {
  const name = angaben.get('ordnerwahl')
  if (!name) return
  merkeAngaben('') // reloading shall not ask the mail server again
  if (!stand.konten) await ladeKonten()
  const k = stand.konten.accounts.find(x => x.name === name)
  if (k) await waehleOrdner(k, zeileVon(name)?.querySelector('.mehr-knopf'))
  else melde(`Das Postfach „${kontoName(name)}“ gibt es nicht mehr.`, true)
}))
