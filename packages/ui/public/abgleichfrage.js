// What the full match of a mailbox with its backup does not decide by itself (internal/server/abgleich.go), asked on the overview and at the mailbox under
// „Postfächer“. The first one would move mails in the backup, or conspicuously many mails are gone from the mailbox at once. Until the owner answers, the match
// moves nothing there. An answered question turns into what becomes of it, in the same place, so the next one can be answered at once (abgleichantworten.js).
import { $, el, api, melde, aktion, beiStand, stand, kontoName, nichtSortiert, knopf, zahl, mails, fokusRetten } from './gemeinsam.js'
import { mehrMenue } from './bausteine.js'
import { symbol } from './symbole.js'
import { vergleicheKonto } from './abgleichen.js'
import { neuSortierenAdresse } from './neusortieren.js'
import { abgleichSatz } from './sichern.js'
import { antwortKonten, antwortVon, beantworte } from './abgleichantworten.js'
import { jahre, loeschSatz } from './loeschfrist.js'

/** The questions on the overview, in the order of the accounts; neu loads it anew */
export function zeigeAbgleichFragen(fragen, neu) {
  const box = $('#ue-abgleich')
  const reihe = (stand.konten?.accounts ?? []).map(k => k.name)
  const konten = [...new Set([...fragen.map(f => f.account), ...antwortKonten()])].sort((a, b) => reihe.indexOf(a) - reihe.indexOf(b))
  const teile = konten.map(name => abgleichTeil(name, fragen, { neu, nachher: () => $('#ue-titel') })).filter(Boolean)
  box.hidden = !teile.length
  if (teile.length !== box.children.length || teile.some((t, i) => box.children[i] !== t)) box.replaceChildren(...teile) // a button someone is about to press stays
}

const gebaut = { seite: new Map(), postfach: new Map() } // account -> { key, element }

/** The question of this mailbox or what becomes of its answer, else null. neu loads anew what shows it, nachher says where the focus goes then; amPostfach: it
 *  stands at its mailbox, below its name, where another button is the main one */
export function abgleichTeil(account, fragen, wo) {
  const a = antwortVon(account)
  const f = a && a.state !== 'done' ? null : fragen.find(x => x.account === account)
  const da = gebaut[wo.amPostfach ? 'postfach' : 'seite']
  if (!f && !a) { da.delete(account); return null }
  const key = JSON.stringify([f, a, stand.konten?.accounts.find(k => k.name === account)])
  const alt = da.get(account)
  if (alt?.key === key) return alt.element
  const element = f ? (f.missing ? fehlen : liegenAnders)(f, wo, a) : antwort(a, wo)
  if (alt?.element.contains(document.activeElement)) setTimeout(() => fokusRetten(element))
  da.set(account, { key, element })
  return element
}

const frage = (titel, saetze, ...knoepfe) => el('div', { className: 'ergebnis teil' }, el('p', {}, el('strong', {}, titel)), ...saetze.filter(Boolean).map(s => el('p', { className: 'lesebreite' }, s)),
  el('div', { className: 'aktion-liste' }, ...knoepfe))

/** The deletion period of the mailbox (loeschfrist.js), 0 without one: it waits for the answer as well */
const fristVon = account => stand.konten?.accounts.find(k => k.name === account)?.backup.serverMonths ?? 0

function liegenAnders({ account, preview: p }, wo) {
  const frist = fristVon(account)
  const name = kontoName(account)
  return frage(`${wo.amPostfach ? '' : `${name}: `}${mails(p.moves)} ${p.moves === 1 ? 'liegt' : 'liegen'} im Backup in einem anderen Ordner als im Postfach.`, [
    frist ? `Mail-Tools kann sie im Backup dorthin legen, wo sie im Postfach liegen, und hält das danach von selbst so. Danach löscht es vom Server, was älter als ${jahre(frist)} ist, wie du es eingestellt hast. Bis du antwortest, bleibt dort alles.`
      : 'Mail-Tools kann sie im Backup dorthin legen, wo sie im Postfach liegen, und hält das danach von selbst so. In deinem Postfach ändert sich nichts, gelöscht wird nichts.',
    p.resorted > 0 && zurueck(p.resorted, account)],
  knopf('Im Backup verschieben', aktion(() => beantworte(account, 'move', p.moves)), wo.amPostfach ? '' : 'primaer'),
  knopf('Mails ansehen', aktion(() => vergleicheKonto(account)), wo.amPostfach ? 'leise' : ''),
  mehrMenue(`Mehr zum Abgleich von ${name}`, () => [{
    text: 'Dieses Postfach nie ganz abgleichen',
    hinweis: frist ? 'Alles bleibt, wo es ist, auch die alten Mails auf dem Server. Neues und Verschobenes kommt weiter mit jeder Sicherung.' : 'Alles bleibt, wo es ist. Neues und Verschobenes kommt weiter mit jeder Sicherung.',
    tun: aktion(async () => {
      await api('/api/backup/match/answer', { method: 'POST', body: { account, answer: 'never' } })
      await wo.neu()
      fokusRetten(wo.nachher())
      melde(`${name} wird nicht mehr ganz abgeglichen. Ändern kannst du das unter „Postfächer“ bei der Methode.`)
    }) }]))
}

/** Mails only the rules had sorted, and only in the backup: with „Postfach sortieren“ the server can be sorted again first */
function zurueck(n, account) {
  const satz = `${n === 1 ? 'Eine davon haben' : `${zahl(n)} davon haben`} nur die Regeln im Backup einsortiert. ${n === 1 ? 'Sie geht' : 'Sie gehen'} dorthin zurück, wo ${n === 1 ? 'sie vorher lag' : 'sie vorher lagen'}.`
  return nichtSortiert(account) ? satz : [`${satz} Soll es nach den Regeln gehen, dann statt des Abgleichs: `, el('a', { href: neuSortierenAdresse(account) }, 'Neu sortieren …')]
}

/** a: the answer before this question, when it was to look again */
function fehlen({ account, missing: m }, wo, a) {
  const bleiben = stand.konten?.accounts.find(k => k.name === account)?.backup.stay
  return frage(`${wo.amPostfach ? '' : `${kontoName(account)}: `}${zahl(m.n)} von ${mails(m.of)} sind ${a?.answer === 'look' && !a.error && !a.cancelled ? 'auch jetzt nicht' : 'auf einmal nicht mehr'} im Postfach.`, [
    'Vielleicht stimmt dort etwas nicht, zum Beispiel fehlt ein ganzer Ordner. Im Backup sind die Mails noch alle, und neue sichert Mail-Tools weiter. Bis du antwortest, verschiebt der Abgleich nichts.',
    fristVon(account) && 'Auch alte Mails löscht Mail-Tools so lange nicht vom Server.',
    bleiben ? 'Sind sie wirklich weg, bleiben sie im Backup, wo sie sind.' : 'Sind sie wirklich weg, kommen sie im Backup in den Ordner „Auf dem Server gelöscht“.'],
  knopf('Noch einmal nachsehen', aktion(() => beantworte(account, 'look', m.n)), wo.amPostfach ? '' : 'primaer'),
  knopf('Sie sind wirklich weg', aktion(() => beantworte(account, 'gone', m.n)), wo.amPostfach ? 'leise' : ''))
}

// --- What becomes of an answer
const TUT = {
  move: n => `${mails(n)} ${n === 1 ? 'wird' : 'werden'} im Backup verschoben …`,
  gone: () => 'Das Backup wird abgeglichen …',
  look: () => 'Es wird noch einmal nachgesehen …',
}
const WARTET = {
  move: n => `${mails(n)} im Backup verschieben: kommt gleich dran.`,
  gone: () => 'Backup abgleichen: kommt gleich dran.',
  look: () => 'Noch einmal nachsehen: kommt gleich dran.',
}

function antwort(a, wo) {
  const fehler = a.error || a.match?.error
  const [art, bild, text] = a.state === 'waiting' ? ['wartet', 'zeitplan', WARTET[a.answer](a.n)]
    : a.state === 'running' ? ['laeuft', 'sicherung', TUT[a.answer](a.n)]
      : fehler ? ['fehler', 'achtung', `Der Abgleich ist nicht fertig geworden: ${fehler}`]
        : a.cancelled ? ['teil', 'achtung', 'Der Abgleich wurde abgebrochen.']
          : [a.match?.failed || a.clear?.error ? 'teil' : 'ok', a.clear?.error ? 'achtung' : 'gut', `${a.match ? abgleichSatz(a.match) : 'Alles abgeglichen.'} ${loeschSatz(a.clear, a.match)}`.trim()]
  return el('div', { className: `ergebnis ab-antwort ${art}`, tabIndex: -1 }, symbol(bild),
    el('p', {}, wo.amPostfach ? '' : [el('strong', {}, kontoName(a.account)), ' '], text),
    a.state === 'running' ? el('progress', { max: 1, attrs: { 'aria-label': text } }) : '')
}

// How far the one that runs is
beiStand((teil) => {
  const m = teil === 'sichern' && stand.sichern?.current?.mail
  if (!m?.total) return
  for (const p of document.querySelectorAll('.ab-antwort progress')) { p.max = m.total; p.value = m.index }
})
