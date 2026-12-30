// Mail-Tools in the browser. index.html is the frame; each area is a page of its own (uebersicht.html, postfaecher.html, regeln.html,
// assistent.html, newsletter.html, archiv.html, einstellungen.html, agenten.html, einrichtung.html), put into the frame before the modules start, which look up their
// elements when they load.
import { $, melde, guard, beiStand } from './gemeinsam.js'
import { setzeSymbole } from './symbole.js'
import { SYSTEM, setzeSystemTexte } from './system.js'
import { ladeOrdnerBilder } from './bausteine.js'
import { auftaktZeigen } from './auftakt.js'
import { umzugAngebot, umzugFragen, umzugNachricht } from './umzug.js'
import './tresorfrage.js' // before the pages: a question may be open already

const BEREICHE = ['uebersicht', 'postfaecher', 'assistent', 'regeln', 'newsletter', 'archiv', 'einstellungen', 'agenten', 'einrichtung']

async function ladeSeiten() {
  const seiten = await Promise.all(BEREICHE.map(async (name) => {
    const res = await fetch(`${name}.html`)
    if (res.status === 401) throw new Error(`Diese Seite gehört zu einem früheren Start. Mail-Tools über ${SYSTEM.symbol} neu öffnen.`)
    if (!res.ok) throw new Error(`Die Oberfläche konnte nicht geladen werden (${name}, ${res.status}).`)
    return res.text()
  }))
  $('#ansichten').innerHTML = seiten.join('') // our own files, never data
  setzeSymbole(document)
  setzeSystemTexte(document)
}

async function start() {
  const angebot = umzugAngebot()
  auftaktZeigen(angebot) // not awaited: the page loads behind the film
  const umzug = await angebot
  if (umzug.offer) await umzugFragen(umzug) // first of all: what follows writes into the data folder
  await ladeSeiten()
  const [navigation, sortieren, regeln, konten, sichern, wiederherstellen, kurz, zeitplan, uebertragen, freigabe, einrichtung, entwurf, abgleichen] = await Promise.all([
    import('./navigation.js'), import('./sortieren.js'), import('./regeln.js'), import('./konten.js'), import('./sichern.js'),
    import('./wiederherstellen.js'), import('./kurz.js'), import('./zeitplan.js'), import('./uebertragen.js'),
    import('./freigabe.js'), import('./einrichtung.js'), import('./entwurf.js'), import('./abgleichen.js'), import('./assistent.js'), import('./agenten.js'), import('./leiste.js'), import('./uebersicht.js'), import('./suche.js'), import('./fassung.js'),
    import('./dateien.js'), import('./newsletter.js'), import('./ueber.js'), import('./bilder.js'), import('./postfaecher.js'),
    ladeOrdnerBilder().catch(() => {}), // without them the folders are grey
  ])
  // Rules can be installed while the page is open, with other folders: whoever comes back to it finds them
  document.addEventListener('visibilitychange', () => { if (!document.hidden) ladeOrdnerBilder().catch(() => {}) })
  beiStand((teil) => {
    if (teil !== 'konten') return
    sortieren.fuelleSortKonten()
    regeln.fuelleRegelKonten()
    wiederherstellen.fuelleWiederherstellKonten()
    uebertragen.fuelleUebertragKonten()
  })
  await guard(konten.ladeKonten)()
  await guard(zeitplan.ladeZeitplan)()
  await guard(einrichtung.starteEinrichtung)() // on a new installation it is the first page
  navigation.starteNavigation()
  umzugNachricht()
  freigabe.starteAnfragen()

  guard(entwurf.starteEntwurf)()
  guard(abgleichen.starteAbgleichen)()
  guard(wiederherstellen.starteWiederherstellen)()
  guard(uebertragen.starteUebertragen)()
  if (!await kurz.kurzAufgreifen()) { // else kurz.js follows its steps itself
    guard(sichern.starteSichern)()
    await sortieren.starteSortieren()
  }
  sortieren.sortierenBereit()
}

start().catch(e => melde(e.message, true))
