// „Neu sortieren“, „Welche Mails“: the accounts,one tree of their folders with shortcuts, and since when. The dry run itself is the one of
// sortieren.js. The inbox alone, or the default folder an account has instead (standardordner.js), is the ordinary one; with any other folder the rules see its mails as if they had just arrived
// (internal/server/neusortieren.go), and what lies in spam or trash goes through the check of internal/sorter/rescue.go.
import { $, el, api, stand, belegt, knopf, kontoName, nurImBackup, datum, beschaeftigt, fokusRetten, guard, feldOk, melde } from './gemeinsam.js'
import { standardOrdner } from './bausteine.js'
import { ordnerBaum } from './ordnerbaum.js'

/** Where „Neu sortieren …“ leads: all folders of this account, to be changed there */
export const neuSortierenAdresse = name => '#postfaecher?' + new URLSearchParams({ neu: name })
/** „Neu sortieren …“ in the menu of an account */
export const neuSortieren = name => ({
  text: 'Neu sortieren …', tun: () => { location.hash = neuSortierenAdresse(name) },
  hinweis: nurImBackup(name) ? 'Das Backup nach den Regeln von heute' : 'Postfach und Backup nach den Regeln von heute',
})

const TAGE = 30 // of spam and trash, unless the owner takes another time
const EINGANG = { key: 'posteingang', label: 'Posteingang', purpose: 'posteingang', accounts: [] }

let folders = [] // GET /api/sorter/ordner
let gelesen = new Set() // the accounts whose server was asked once; the others have the inbox alone
const aus = new Set() // accounts the owner has turned off here
let alles = false // „Alle Ordner“: also those that are only in the backup, or that nobody has read yet
let unberuehrt = true // the owner has chosen nothing yet
let eigeneZeit = false // the owner has chosen a time
let melden = () => {} // what happens when the choice changes

/** The accounts that can be sorted, on the server or in the backup */
const alleKonten = () => (stand.konten?.accounts ?? []).filter(k => k.sorter.enabled || nurImBackup(k.name)).map(k => k.name)
const angelassen = () => alleKonten().filter(k => !aus.has(k))
const imPostfach = name => !nurImBackup(name)
/** Those the dry run is for. The ordinary one of the inbox leaves out where the backup is sorted: new mails are filed there when they are saved. */
const konten = () => (gewoehnlich() ? angelassen().filter(imPostfach) : angelassen())
/** „Nur Mails ab“ of the chosen accounts, '' for one without. Counts for the inbox as long as no other time is chosen here. */
const eigenesAb = () => konten().map(name => stand.konten.accounts.find(k => k.name === name).since)
/** Is there an account to sort at all? */
export const kannSortieren = () => alleKonten().length > 0

const baum = ordnerBaum({ name: 'Ordner', beiWahl: () => { alles = false; geaendert() } })
$('#sn-baum').append(baum.element)

const ordner = () => (folders.length ? folders : [{ ...EINGANG, accounts: alleKonten().map(account => ({ account, paths: ['INBOX'], default: true })) }])
const vonKonten = f => f.accounts.some(a => !aus.has(a.account))
const schluessel = passt => ordner().filter(f => vonKonten(f) && passt(f)).map(f => f.key)
const zweck = z => () => schluessel(f => f.purpose === z)
/** The shortcuts: what each of them ticks */
const KURZ = {
  posteingang: () => schluessel(f => f.accounts.some(a => a.default && !aus.has(a.account))), spam: zweck('spam'), papierkorb: zweck('papierkorb'),
  einsortierte: () => schluessel(f => f.accounts.some(a => a.sorted && !aus.has(a.account))), alle: () => schluessel(f => !istAusSpam(f)),
}
const istAusSpam = f => f.purpose === 'spam' || f.purpose === 'papierkorb'
const gleich = (a, b) => a.length === b.length && a.every(x => b.includes(x))

const gewaehlte = () => { const keys = new Set(baum.gewaehlt()); return ordner().filter(f => keys.has(f.key)) }
const nurEingang = liste => !alles && liste.length > 0 && gleich(liste.map(f => f.key), KURZ.posteingang())
/** Is it the ordinary run, new mails in the inbox of a mailbox that is sorted? */
const gewoehnlich = (liste = gewaehlte()) => nurEingang(liste) && angelassen().some(imPostfach)
const ausSpam = liste => liste.some(istAusSpam)

/** What is ticked as long as the owner has chosen nothing: the inbox, or all folders where only the backup is sorted */
function waehleStandard() {
  alles = kannSortieren() && !alleKonten().some(imPostfach)
  baum.waehle(alles ? KURZ.alle() : KURZ.posteingang())
}

// --- Since when: a number of days, a date, or without
const tag = n => { const d = new Date(); d.setDate(d.getDate() - n); return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}` }
const seit = () => { const w = $('#sn-zeit').value; return w === 'ab' ? $('#sn-ab').value : w ? tag(Number(w)) : '' }

function setzeZeit(since) {
  const tage = [...$('#sn-zeit').options].map(o => o.value).find(v => Number(v) && tag(Number(v)) === since)
  $('#sn-zeit').value = !since ? '' : tage ?? 'ab'
  $('#sn-ab').value = since && !tage ? since : ''
}

/** Until the owner chooses, the time that fits the ticks */
function passeZeitAn() {
  if (eigeneZeit) return
  const liste = gewaehlte()
  setzeZeit(ausSpam(liste) ? tag(TAGE) : '')
}

// --- The choice as the server takes it
/** { accounts, since, again }, again null for the ordinary run */
export function auswahl() {
  const liste = gewaehlte()
  const accounts = konten()
  if (gewoehnlich(liste)) return { accounts, since: seit(), again: null }
  if (alles) return { accounts, since: seit(), again: { all: true } }
  const f = {}
  for (const o of liste) for (const a of o.accounts) if (!aus.has(a.account)) (f[a.account] ??= []).push(...a.paths)
  return { accounts, since: seit(), again: { folders: f } }
}

/** The same choice gives the same text, wherever it comes from */
export const auswahlText = ({ accounts, since, again }) => JSON.stringify([[...accounts].sort(), since,
  again && (again.all ? 'alle' : Object.entries(again.folders ?? {}).map(([k, f]) => [k, [...f].sort()]).sort((x, y) => (x[0] < y[0] ? -1 : 1)))])

/** The choice in words, for the line that folds it out */
export function auswahlSatz() {
  const liste = gewaehlte()
  const alle = gewoehnlich(liste) ? alleKonten().filter(imPostfach) : alleKonten()
  const wer = konten()
  const namen = liste.map(f => f.label.split('/').at(-1))
  const kurz = Object.entries(KURZ).find(([, keys]) => gleich(keys(), liste.map(f => f.key)))?.[0]
  const was = alles ? 'alle Ordner' : !liste.length ? 'keine Ordner' : kurz === 'einsortierte' ? 'einsortierte Mails' : namen.length > 2 ? `${namen.length} Ordner` : namen.join(' und ')
  const wo = alle.length < 2 ? '' : wer.length === alle.length ? 'aller Postfächer' : wer.length === 1 ? `von ${kontoName(wer[0])}` : `von ${wer.length} Postfächern`
  const w = $('#sn-zeit').value
  const eigene = gewoehnlich(liste) ? eigenesAb() : []
  const ab = seit() || (eigene.every(d => d === eigene[0]) ? eigene[0] : '')
  return `${was}${wo && ` ${wo}`}${w === '365' ? ', letzte 12 Monate' : Number(w) ? `, letzte ${w} Tage` : ab ? `, ab ${datum(ab)}` : eigene.some(Boolean) ? ', ab dem Datum des Postfachs' : ''}`
}

/** What is missing before a dry run can start: [field, text], or null */
export function auswahlFehlt() {
  if (!konten().length) return [$('#sn-konten button'), 'Bitte mindestens ein Postfach wählen.']
  if (!alles && !gewaehlte().length) return [$('#sn-baum input'), 'Bitte mindestens einen Ordner wählen.']
  if ($('#sn-zeit').value === 'ab' && ($('#sn-ab').validity.badInput || !$('#sn-ab').value)) return [$('#sn-ab'), 'Bitte ein ganzes Datum eingeben.']
  return null
}

// --- What it looks like
function geaendert() {
  unberuehrt = false
  for (const x of document.querySelectorAll('#sort-form [aria-invalid]')) feldOk(x)
  passeZeitAn()
  zeige()
  melden()
}

/** One of several that can be on. The tick says it too, not the tint alone. */
function schalteWahl(k, an) {
  k.setAttribute('aria-pressed', String(an))
}

function zeige() {
  const alle = alleKonten()
  $('#sn-konten').hidden = alle.length < 2
  const box = $('#sn-konten .sn-wahl')
  if (!gleich([...box.children].map(k => k.dataset.konto + k.textContent), alle.map(k => k + kontoName(k)))) {
    box.replaceChildren(...alle.map((name) => {
      const k = knopf(kontoName(name), () => {
        if (aus.has(name)) aus.delete(name); else aus.add(name)
        baum.setze(ordner(), angelassen())
        if (alles) baum.waehle(KURZ.alle())
        geaendert()
      }, '')
      k.dataset.konto = name
      return k
    }))
  }
  const liste = gewaehlte()
  const wie = gewoehnlich(liste)
  const nichtDabei = wie ? angelassen().filter(nurImBackup) : []
  for (const k of box.children) {
    k.disabled = wie && nurImBackup(k.dataset.konto)
    schalteWahl(k, !k.disabled && !aus.has(k.dataset.konto))
  }
  const keys = baum.gewaehlt()
  $('#sn-kurz [data-kurz="posteingang"]').textContent = standardOrdner() === 'INBOX' ? 'Posteingang' : 'Standardordner'
  for (const k of document.querySelectorAll('#sn-kurz button')) {
    const ziel = KURZ[k.dataset.kurz]()
    k.disabled = !ziel.length
    schalteWahl(k, k.dataset.kurz === 'alle' ? alles : !alles && ziel.length > 0 && gleich(ziel, keys))
  }
  $('#sn-zeit').options[0].textContent = wie && eigenesAb().some(Boolean) ? 'Wie beim Postfach eingestellt' : 'Alle Mails'
  $('#sn-ab-feld').hidden = $('#sn-zeit').value !== 'ab'
  $('#sn-hinweis').textContent = [
    ausSpam(liste) ? 'Aus Spam und Papierkorb ist nur angehakt, was echt ist: Du kennst den Absender, er ist bestätigt, und keine Spamregel trifft zu. Alles andere bleibt liegen, du kannst es einzeln anhaken.' : '',
    nichtDabei.length ? `Nicht dabei: ${new Intl.ListFormat('de').format(nichtDabei.map(kontoName))}. Dort kommen neue Mails schon beim Sichern in ihre Ordner.` : '',
    !wie && liste.some(f => !f.purpose) && konten().some(imPostfach) ? 'Was Mail-Tools nicht selbst einsortiert hat, steht im Vergleich für sich und ist nicht angehakt.' : '',
  ].filter(Boolean).join(' ')
  $('#sn-hinweis').hidden = !$('#sn-hinweis').textContent
  zeigeUngelesene()
}

/** Accounts whose folders nobody has read yet: on a click, because the vault may ask for Windows Hello */
function zeigeUngelesene() {
  const fehlen = konten().filter(k => !gelesen.has(k))
  const box = $('#sn-ungelesen')
  box.hidden = !fehlen.length
  if (box.hidden) return box.replaceChildren()
  const k = knopf('Ordner laden', guard(async () => {
    if (belegt()) return melde('Gerade läuft etwas anderes.', true)
    await beschaeftigt(k, 'Lade Ordner …', async () => {
      for (const name of fehlen) await api(`/api/konten/${encodeURIComponent(name)}/ordner`) // the server does one thing at a time
    })
    await ladeOrdner()
    fokusRetten($('#sn-baum input'))
  }), '')
  box.replaceChildren(el('p', { className: 'hinweis' }, fehlen.length === alleKonten().length ? 'Die Ordner hat Mail-Tools noch nicht gelesen.' : `Noch nicht gelesen: die Ordner von ${fehlen.map(kontoName).join(', ')}.`), k)
}

/** The folders as the servers listed them last. Nobody is asked, so the tree is there at once. */
export async function ladeOrdner() {
  const v = await api('/api/sorter/ordner', { abfrage: true })
  const wieImmer = unberuehrt || nurEingang(gewaehlte()) // then it stays that, whatever folder it is now
  // Every account may call its trash something else, so the row is named like the button above
  folders = v.folders.map(f => (f.key === 'papierkorb' ? { ...f, label: 'Papierkorb' } : f))
  gelesen = new Set(v.accounts.filter(a => a.at).map(a => a.account))
  baum.setze(ordner(), angelassen())
  if (alles && !unberuehrt) baum.waehle(KURZ.alle())
  else if (unberuehrt) waehleStandard()
  else if (wieImmer) baum.waehle(KURZ.posteingang())
  zeige()
  melden()
}

/** Accounts were added, removed or do not sort any more */
export function kontenGeaendert() {
  for (const k of [...aus]) if (!alleKonten().includes(k)) aus.delete(k)
  baum.setze(ordner(), angelassen())
  if (unberuehrt) waehleStandard()
  zeige()
}

/** Sets the ticks of one shortcut, for these accounts, or for all */
export function waehleKurz(name, namen = []) {
  aus.clear()
  if (namen.length) for (const k of alleKonten()) if (!namen.includes(k)) aus.add(k)
  eigeneZeit = false
  baum.setze(ordner(), angelassen())
  waehle(name)
}

function waehle(name) {
  alles = name === 'alle'
  baum.waehle(KURZ[name]())
  geaendert()
}

/** Puts the choice of a dry run into the form (the job) */
export function setzeAuswahl({ accounts, since, again }) {
  aus.clear()
  for (const k of alleKonten()) if (!accounts.includes(k) && (again || !nurImBackup(k))) aus.add(k)
  baum.setze(ordner(), angelassen())
  unberuehrt = false
  alles = !!again?.all
  baum.waehle(alles ? KURZ.alle() : again ? schluessel(f => f.accounts.some(a => again.folders[a.account]?.some(p => a.paths.includes(p)))) : KURZ.posteingang())
  eigeneZeit = true
  setzeZeit(since ?? '')
  zeige()
}

/** fn runs whenever something of the choice changes */
export function starteAuswahl(fn) {
  melden = fn
  for (const k of document.querySelectorAll('#sn-kurz button')) k.addEventListener('click', () => waehle(k.dataset.kurz))
  $('#sn-zeit').addEventListener('change', () => { eigeneZeit = true; if ($('#sn-zeit').value === 'ab') $('#sn-ab').value ||= eigenesAb().find(Boolean) ?? ''; geaendert() })
  $('#sn-ab').addEventListener('input', () => { eigeneZeit = true; geaendert() })
  baum.setze(ordner(), angelassen())
  waehleStandard()
  zeige()
}
