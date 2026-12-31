// The icons, drawn as lines in a 24 by 24 field. They take the colour of the text around them and are always decoration:
// what they mean stands beside them as text. In the pages: <span data-symbol="suche"></span>.
const SVG = 'http://www.w3.org/2000/svg'

// name -> one or more paths
const PFADE = {
  // Sidebar
  uebersicht: ['M4 11l8-7 8 7', 'M6 9.5V20h12V9.5', 'M10 20v-5h4v5'],
  probelauf: ['M4 6h10', 'M4 12h6', 'M4 18h6', 'M14 15l3 3 4-6'],
  laeufe: ['M4 12a8 8 0 1 0 2.6-5.9', 'M4 4v4.5h4.5', 'M12 8v4.5l3 1.8'],
  regeln: ['M9 6h11', 'M9 12h11', 'M9 18h11', 'M4 6h.01', 'M4 12h.01', 'M4 18h.01'],
  newsletter: ['M4 5h13v14H6a2 2 0 0 1-2-2z', 'M17 9.5h3V17a2 2 0 0 1-2 2h-1', 'M7.5 9h6', 'M7.5 12.5h6', 'M7.5 16h3.5'],
  suche: ['M11 4a7 7 0 1 0 0 14 7 7 0 0 0 0-14z', 'M20 20l-4.2-4.2'],
  sicherung: ['M4 13h16v6H4z', 'M4 13l2.5-8h11L20 13', 'M8 16h.01', 'M12 16h4'],
  konto: ['M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8z', 'M4.5 20a7.5 7.5 0 0 1 15 0'],
  info: ['M12 4a8 8 0 1 0 0 16 8 8 0 0 0 0-16z', 'M12 11v5', 'M12 8h.01'],
  programm: ['M4 7h9', 'M17 7h3', 'M15 5v4', 'M4 17h3', 'M11 17h9', 'M9 15v4'],
  zeitplan: ['M12 4a8 8 0 1 0 0 16 8 8 0 0 0 0-16z', 'M12 8v4l3 2'],
  agent: ['M5 8.5h14V19H5z', 'M12 8.5V5', 'M12 4h.01', 'M9.3 12.5v1.5', 'M14.7 12.5v1.5', 'M2.5 12v3.5', 'M21.5 12v3.5'],
  uebertragen: ['M12.5 5H20v14h-7.5', 'M4 12h11', 'M11 8l4 4-4 4'],
  brief: ['M3.5 6h17v12h-17z', 'M4 7l8 6 8-6'],
  // Buttons and states
  menue: ['M4 7h16', 'M4 12h16', 'M4 17h16'],
  schliessen: ['M6 6l12 12', 'M18 6L6 18'],
  mehr: ['M5 12h.01', 'M12 12h.01', 'M19 12h.01'],
  sync: ['M4.5 12a7.5 7.5 0 0 1 13-5.1', 'M17.8 3.2v4h-4', 'M19.5 12a7.5 7.5 0 0 1-13 5.1', 'M6.2 20.8v-4h4'],
  zurueck: 'M15 18l-6-6 6-6',
  klammer: 'M21 11.5l-8.6 8.6a5 5 0 0 1-7.1-7.1l8.6-8.6a3.3 3.3 0 0 1 4.7 4.7l-8.6 8.6a1.7 1.7 0 0 1-2.4-2.4l7.9-7.9',
  haken: 'M5.5 12.5l4.3 4.3 8.7-9.3',
  gut: ['M12 3.5a8.5 8.5 0 1 0 0 17 8.5 8.5 0 0 0 0-17z', 'M8.5 12.2l2.4 2.4 4.6-5'],
  achtung: ['M12 4.5L21 20H3z', 'M12 10.5v4', 'M12 17.2h.01'],
  // Folders a mailbox has anyway
  posteingang: ['M4 13l2.5-8h11L20 13v6H4z', 'M4 13h4.5l1.2 2.5h4.6L15.5 13H20'],
  gesendet: ['M20.5 3.5L10 14', 'M20.5 3.5L14 20.5l-4-6.5-6.5-4z'],
  entwurf: ['M4 20l1-4.5L16 4.5l3.5 3.5L8.5 19z', 'M14 6.5l3.5 3.5'],
  papierkorb: ['M4.5 7h15', 'M9.5 7V4.5h5V7', 'M6.5 7l1 13h9l1-13'],
  ordner: 'M3.5 18.5v-13h6l2 2.5h9v10.5z',
  archiv: ['M4 5h16v4H4z', 'M5.5 9v10h13V9', 'M10 12.5h4'],
  // Target folders (icon in folders.json of the rules)
  glocke: ['M6 16.5v-6a6 6 0 0 1 12 0v6l1.5 1.5h-15z', 'M10 20.5h4', 'M12 4.5V3'],
  blitz: 'M13.5 3L5 13.5h6L10.5 21 19 10.5h-6z',
  herz: 'M12 20C5.5 15.5 3.5 12 3.5 9a4.3 4.3 0 0 1 8.5-1.2A4.3 4.3 0 0 1 20.5 9c0 3-2 6.5-8.5 11z',
  sanduhr: ['M6 3.5h12', 'M6 20.5h12', 'M7.5 3.5c0 5 3 6.5 4.5 8.5 1.5-2 4.5-3.5 4.5-8.5', 'M7.5 20.5c0-5 3-6.5 4.5-8.5 1.5 2 4.5 3.5 4.5 8.5'],
  euro: ['M18.5 6.5A7.5 7.5 0 1 0 18.5 17.5', 'M3.5 10.5h9', 'M3.5 13.5h8'],
  projekt: ['M3.5 8h17v11.5h-17z', 'M9 8V5h6v3', 'M3.5 13h17'],
  buch: ['M12 6.5C10 5 7 4.5 3.5 4.5v13.5c3.5 0 6.5.5 8.5 2 2-1.5 5-2 8.5-2V4.5C17 4.5 14 5 12 6.5z', 'M12 6.5V20'],
  code: ['M8.5 7.5L4 12l4.5 4.5', 'M15.5 7.5L20 12l-4.5 4.5'],
  server: ['M4 4.5h16v6H4z', 'M4 13.5h16v6H4z', 'M7.5 7.5h.01', 'M7.5 16.5h.01'],
  schluessel: ['M8 11.5a4 4 0 1 0 0 8 4 4 0 0 0 0-8z', 'M11 12.5L19.5 4', 'M16 7.5l3 3'],
  gespraech: 'M4 5h16v11H11l-4.5 4v-4H4z',
  paket: ['M4 8l8-4 8 4v8.5l-8 4-8-4z', 'M4 8l8 4 8-4', 'M12 12v8.5'],
  beleg: ['M5.5 3.5h13v17l-2.2-1.5-2.1 1.5-2.2-1.5-2.2 1.5-2.1-1.5-2.2 1.5z', 'M9 8.5h6', 'M9 12.5h6'],
  gesperrt: ['M12 3.5a8.5 8.5 0 1 0 0 17 8.5 8.5 0 0 0 0-17z', 'M6 6l12 12'],
  schild: ['M12 3.5l7.5 2.5v5.5c0 4.5-3 7.5-7.5 9-4.5-1.5-7.5-4.5-7.5-9V6z', 'M12 8.5v4', 'M12 15.5h.01'],
  pille: ['M5.8 12.2l6.4-6.4a4.2 4.2 0 0 1 6 6l-6.4 6.4a4.2 4.2 0 0 1-6-6z', 'M9 9l6 6'],
  megafon: ['M4 10v4h3l9 4.5v-13L7 10z', 'M8 14l1.5 5.5', 'M19.5 10v4'],
  ruecklauf: ['M9 8L4.5 12.5 9 17', 'M4.5 12.5H15a4.5 4.5 0 0 0 0-9h-1.5'],
}

export function symbol(name, klasse = '') {
  const s = document.createElementNS(SVG, 'svg')
  s.setAttribute('viewBox', '0 0 24 24')
  s.setAttribute('aria-hidden', 'true')
  s.setAttribute('class', `symbol ${klasse}`.trim())
  for (const d of [].concat(PFADE[name] ?? PFADE.ordner)) {
    const p = document.createElementNS(SVG, 'path')
    p.setAttribute('d', d)
    s.append(p)
  }
  return s
}

/** Puts the icons into a page that names them with data-symbol */
export function setzeSymbole(wurzel) {
  for (const e of wurzel.querySelectorAll('[data-symbol]')) e.replaceWith(symbol(e.dataset.symbol, e.className))
}
