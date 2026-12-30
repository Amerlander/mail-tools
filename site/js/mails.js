// The mails of the film: invented senders, all of them. Each line is one kind of mail, printed on one cell of the letters'
// texture: folder, how often it comes, then sender and subject in German and in English. Folder -1 stays in the inbox.

export const FOLDERS = [
  { key: 'read', color: '#0d7680', de: 'Lesen', en: 'Reading', n: 440 },
  { key: 'orders', color: '#b0562c', de: 'Bestellungen', en: 'Orders', n: 330 },
  { key: 'money', color: '#2b7f4d', de: 'Geld und Verträge', en: 'Money', n: 140 },
  { key: 'notes', color: '#2860c4', de: 'Benachrichtigungen', en: 'Notifications', n: 410 },
  { key: 'unknown', color: '#8f7200', de: 'Unbestätigt', en: 'Unconfirmed', n: 112 },
  { key: 'spam', color: '#69747a', de: 'Spam', en: 'Spam', n: 250 },
]
// all but the one letter the film follows
export const TOTAL = FOLDERS.reduce((s, f) => s + f.n, 0)

const ROWS = `
0|5|Tonwerk Magazin|Glasuren im Winter: 12 Rezepte|Kiln & Clay|Winter glazes: 12 recipes
0|5|Gartenwelt|Tulpen jetzt setzen|Garden World|Plant your tulips now
0|4|Reiseportal Fernweh|Letzte Plätze: Lissabon ab 89 Euro|Faraway Travel|Last seats: Lisbon from €89
0|4|Technikmarkt Volt|Nur heute: 20 % auf Leuchten|Volt Electronics|Today only: 20% off lamps
0|3|Ölmühle Sorrento|Öl zum halben Preis|Sorrento Oil Mill|Olive oil, half price
0|4|Buchladen am Eck|Neu im Regal: 9 Romane|Corner Books|New on the shelf: 9 novels
0|3|Schuhhaus Aktuell|Der Winterschlussverkauf läuft|Shoe House|The winter sale is on
0|3|Kochbrief|Suppen für kalte Tage|The Cooking Letter|Soups for cold days
0|3|Wochenblick|Sieben Texte fürs Wochenende|Weekly View|Seven reads for the weekend
0|3|Radwelt|Lichter, die halten|Bike World|Lights that last
1|5|Paketdienst Nord|Dein Paket ist unterwegs|Parcel North|Your parcel is on its way
1|4|Werkstattbedarf Kühn|Versendet: Schleifscheiben|Kuehn Tool Supply|Shipped: grinding discs
1|4|Markt am Platz|Dein Kassenzettel|Market Square|Your receipt
1|3|Buchladen am Eck|Bestellung bestätigt|Corner Books|Order confirmed
1|3|Lampen Lorenz|Deine Lieferung kommt morgen|Lorenz Lamps|Your delivery comes tomorrow
1|3|Druckerei Sommer|Rechnung Einladungskarten|Sommer Print|Invoice: invitation cards
1|2|Kaffeerösterei Süd|Rechnung 2026-0193|Southside Coffee|Invoice 2026-0193
1|2|Fahrrad Kruse|Dein Beleg über 48 Euro|Kruse Bikes|Your receipt for €48
2|4|Bank Lindenau|Dein Kontoauszug ist da|Lindenau Bank|Your statement is ready
2|3|Stadtwerke|Abrechnung Strom|City Utilities|Your electricity bill
2|3|Versicherung Anker|Beitragsrechnung zum Jahreswechsel|Anchor Insurance|Your premium for the new year
2|2|Bezahldienst Taler|Zahlung an Lampen Lorenz|Taler Pay|Payment to Lorenz Lamps
2|2|Mobilfunk Eins|Deine Rechnung für Dezember|Mobile One|Your December bill
2|2|Steuerkanzlei Falk|Unterlagen angekommen|Falk Tax Office|Documents received
3|5|Codeberg West|Build erfolgreich: kursplan|Code West|Build passed: timetable
3|4|Codeberg West|Karla hat dich erwähnt|Code West|Karla mentioned you
3|4|Heimserver|Datensicherung erfolgreich|Home server|Nightly backup successful
3|3|Kalender|Erinnerung: Zahnarzt|Calendar|Reminder: dentist
3|3|Berufsnetz|Du hast 3 neue Kontakte|Work Network|You have 3 new contacts
3|3|Fotowolke|Deine Erinnerungen an diesem Tag|Photo Cloud|Your memories from this day
3|3|Musikdienst|Dein Jahresrückblick|Music Service|Your year in music
3|2|Domainhafen|Domain verlängert|Domain Harbour|Domain renewed
4|4|Dachprofi Direkt|Ihr Dach, unser Preis|Roof Direct|Your roof, our price
4|3|Museum Lindenau|Ihre Anfrage zur Ausstellung|Lindenau Museum|Your question about the show
4|3|Keramik Athen|Workshop im Frühjahr|Athens Ceramics|Workshop in spring
4|3|Hörstudie|Testpersonen in Ihrer Nähe|Hearing Study|Volunteers near you
5|5|Paketdienst N0rd|Ihr Paket wartet: 2,99 Euro offen|Parcel N0rth|Your parcel is held: pay €2.99
5|4|Cloud-Speicher|Ihre 50 GB sind zu 99 % voll|Cloud Storage|Your 50 GB are 99% full
5|4|Gewinnzentrale|Sie wurden ausgewählt!!|Prize Centre|You have been selected!!
5|4|Sicherheitsteam|Ihr Konto wurde eingeschränkt|Security Team|Your account is limited
5|3|Dr. Schlank|7 Kilo in 7 Tagen|Dr. Slim|Lose 15 lb in 7 days
5|3|Kryptobote|Verdoppeln Sie Ihr Geld|Crypto Courier|Double your money
-1|3|Kita Regenbogen|Elternabend am Mittwoch|Rainbow Nursery|Parents' evening on Wednesday
-1|3|Lisa Brandt|Fotos vom Wochenende|Lisa Brandt|Photos from the weekend
-1|2|Gartenfreunde Süd|Arbeitseinsatz am Samstag|South Side Gardeners|Work party on Saturday
-1|2|Praxis Weber|Ihr Termin am Montag um 9 Uhr|Weber Dental|Your appointment, Monday at 9
-1|2|Stadtbücherei|Ihre Vormerkung liegt bereit|City Library|Your book is ready to collect
-1|2|Papa|Wie geht das mit dem Drucker?|Dad|How do I get the printer to work?
-1|2|Musikschule Lindenau|Vorspiel im Januar|Lindenau Music School|Recital in January
-1|2|Turnverein|Halle am Samstag geschlossen|Gymnastics Club|Hall closed on Saturday
-1|1|Nina Albers|Rezept für den Kuchen|Nina Albers|The cake recipe
-1|1|Nina Albers|Endlich umgezogen!|Nina Albers|We finally moved!
-1|1|Theo Albers|Mein erster Brand|Theo Albers|My first kiln load
-1|0|Nina Albers|Kommst du am Samstag?|Nina Albers|Are you coming on Saturday?`

export const MAILS = ROWS.trim().split('\n').map(r => {
  const [folder, weight, sde, bde, sen, ben] = r.split('|')
  return { folder: +folder, weight: +weight, de: [sde, bde], en: [sen, ben] }
})
export const NINA = MAILS.length - 1

export const LETTER = {
  en: {
    from: 'Nina Albers', subject: 'Are you coming on Saturday?',
    text: ['Dear Jonas,', '', 'it has been far too long. We’re having a', 'few people over on Saturday, from three.', '', 'There will be soup, and Theo wants to show', 'you what came out of his first kiln load.', '', 'Are you coming?', '', 'Nina'],
    mark: 'Saturday',
  },
  de: {
    from: 'Nina Albers', subject: 'Kommst du am Samstag?',
    text: ['Lieber Jonas,', '', 'wir haben uns viel zu lange nicht gesehen.', 'Am Samstag kommen ab drei ein paar', 'Leute zu uns.', '', 'Es gibt Suppe, und Theo will dir zeigen,', 'was aus seinem ersten Brand geworden ist.', '', 'Kommst du?', '', 'Nina'],
    mark: 'Samstag',
  },
}
export const REPLY = {
  en: {
    from: 'Draft to Nina Albers', subject: 'Re: Are you coming on Saturday?',
    text: ['Dear Nina,', '', 'yes, I’ll be there on Saturday, a little', 'after three.', '', 'I’ll bring the big cake, and the glaze', 'samples I promised Theo.', '', 'See you then', 'Jonas'],
  },
  de: {
    from: 'Entwurf an Nina Albers', subject: 'Re: Kommst du am Samstag?',
    text: ['Liebe Nina,', '', 'ja, ich komme am Samstag, kurz', 'nach drei.', '', 'Ich bringe den großen Kuchen mit und', 'für Theo die Glasurproben, die ich ihm', 'versprochen habe.', '', 'Bis dann', 'Jonas'],
  },
}

export const YEARS = Array.from({ length: 18 }, (_, i) => 2009 + i)

const plain = s => s.toLowerCase().normalize('NFD').replace(/[\u0300-\u036f]/g, '').replace(/ß/g, 'ss')

// one wrong, missing, extra or swapped letter is forgiven, in words of four letters and more
function near(a, b) {
  if (Math.abs(a.length - b.length) > 1) return false
  let i = 0
  while (i < a.length && a[i] === b[i]) i++
  const x = a.slice(i), y = b.slice(i)
  return x.slice(1) === y.slice(1) || x.slice(1) === y || x === y.slice(1) || (x[0] === y[1] && x[1] === y[0] && x.slice(2) === y.slice(2))
}
function hits(word, token) {
  if (word.includes(token)) return true
  return token.length > 3 && (near(word, token) || near(word.slice(0, token.length), token))
}

// For every kind of mail and every year: does it match? Every word asked for has to be found.
export function search(query, lang) {
  const tokens = plain(query).split(/\s+/).filter(Boolean)
  if (!tokens.length) return null
  return MAILS.map(m => {
    const words = plain(m[lang].join(' ')).split(/[^a-z0-9€%]+/).filter(Boolean)
    const missing = tokens.filter(t => !words.some(w => hits(w, t)))
    return YEARS.map(y => missing.every(t => String(y).includes(t) && t.length > 1))
  })
}
// the parts of a text that made it match, for the marker
export function marked(text, query) {
  const tokens = plain(query).split(/\s+/).filter(Boolean)
  return text.split(/([\s:,?!]+)/).map(part => {
    const w = plain(part)
    if (!/[a-z0-9]/.test(w)) return [part, false]
    return [part, tokens.some(t => hits(w, t))]
  })
}
