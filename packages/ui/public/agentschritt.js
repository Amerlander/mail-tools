// „Einen KI-Agenten helfen lassen“, at the top of the agents under „Einstellungen › Programm“ (agenten.js), where „Nächste Schritte“ (uebersicht.js) sends
// whoever wants to connect an agent of their own instead of asking the assistant: what an agent is, then the command, the passkey and a first prompt. Each part is ticked off by what the server knows, never by a click.
import { $, el, knopf, mails, kontoName, wann, fokusRetten } from './gemeinsam.js'
import { symbol } from './symbole.js'
import { SYSTEM } from './system.js'

/** What its access may do (Choices on the server): „Vorschlagen“, so that nothing is saved or moved without a passkey of its own, whatever the prompt says. */
export const WAHL_SCHRITT = 'suggest'

/** When the passkey asks, for each choice */
const FRAGT = {
  read: 'Mail-Tools fragt dich danach, wenn der Agent zum ersten Mal in einem Postfach liest. Dann ist Lesen dort eine Stunde frei.',
  suggest: 'Mail-Tools fragt dich danach, wenn der Agent zum ersten Mal in einem Postfach liest, und dann vor jeder einzelnen Änderung.',
  hour: 'Mail-Tools fragt dich danach, wenn der Agent zum ersten Mal in ein Postfach möchte. Dann arbeitet er dort eine Stunde frei.',
  '': 'Mail-Tools fragt dich danach, wenn der Agent etwas möchte, das gerade nicht frei ist.',
}

const AUFTRAG = 'Sieh dir mit Mail-Tools die Absender in meinem Posteingang an, für die es noch keine Regel gibt. Schlag mir höchstens zehn Regeln vor, '
  + 'zeig mir zu jeder die Vorschau und frag mich, bevor du etwas speicherst. Verschiebe nichts.'

const und = liste => new Intl.ListFormat('de').format(liste)

/** A button that copies what stands in an element, and what became of it */
export function kopierKnopf(text, quelle, klasse = '') {
  const status = el('span', { className: 'hinweis', attrs: { role: 'status' } })
  const k = knopf(text, async () => {
    try {
      await navigator.clipboard.writeText(quelle.textContent)
      status.textContent = 'Kopiert.'
    } catch { // not allowed here: mark it, so that Ctrl+C does it
      getSelection().selectAllChildren(quelle)
      status.textContent = 'Markiert, bitte mit Strg+C kopieren.'
    }
  }, klasse)
  return [k, status]
}

/**
 * Draws the step. daten: GET /api/agenten?schritt=1; konten: the names of all accounts; befehl: of the agent just added, or null.
 * tun: { anlegen, einschalten, neuerBefehl(agent), passkey }, what the buttons do.
 */
export function zeigeAgentSchritt({ daten, konten, befehl, passkeyGeht, tun }) {
  const box = $('#ag-schritt')
  const s = daten.schritt
  const rolle = document.activeElement?.closest('#ag-schritt [data-rolle]')?.dataset.rolle
  const agent = daten.agents.find(a => a.connected) ?? daten.agents.at(-1)
  const gemeldet = !!agent?.connected && daten.enabled
  const frei = !!agent && !agent.blocked
  const stufe = key => agent?.toolsets.find(t => t.key === key)?.level
  const wahl = key => `„${daten.choices.find(c => c.key === key).label}“`
  // The one filled button: what comes next
  const dran = !s.ready ? 'sichern' : !agent || !gemeldet ? 'verbinden' : !frei ? 'passkey' : s.done ? '' : 'auftrag'
  const art = name => (dran === name ? 'primaer' : '')
  const teil = (name, titel, fertig, ...inhalt) => el('li', { className: fertig ? 'fertig' : '', attrs: { 'data-rolle': name } },
    fertig ? symbol('gut') : el('span', { className: 'ue-offen', attrs: { 'aria-hidden': 'true' } }),
    el('div', {}, el('strong', {}, titel, el('span', { className: 'sr-only' }, fertig ? ' (erledigt)' : ' (offen)')), ...inhalt.flat()))

  const verbinden = () => {
    const satz = (...t) => el('p', { className: 'hinweis' }, ...t)
    if (agent && !daten.enabled) return [satz('Der Zugang für Agenten ist ausgeschaltet.'), el('p', {}, knopf('Zugang einschalten', tun.einschalten, art('verbinden')))]
    if (gemeldet) return [satz(`${agent.name} hat sich gemeldet.`)]
    if (befehl) {
      const text = el('pre', {}, befehl.befehl)
      return [satz('Diesen Befehl einmal in einem Terminal ausführen, danach Claude Code neu starten. Sobald es sich meldet, steht es hier.'), text,
        befehl.neu ? satz('Kennt Claude Code „mail-tools“ schon, vorher einmal ', el('code', {}, 'claude mcp remove mail-tools'), ' ausführen.') : '',
        el('div', { className: 'knopf-zeile' }, ...kopierKnopf('Befehl kopieren', text, art('verbinden')), el('span', { className: 'hinweis' }, 'Er steht nur jetzt hier.'))]
    }
    if (agent) {
      return [satz(`${agent.name} hat einen Zugang, sich aber noch nicht gemeldet. Den Befehl dafür zeigt Mail-Tools nur einmal. Ist er weg, bekommst du einen neuen, und der alte gilt nicht mehr.`),
        el('p', {}, knopf('Neuen Befehl anzeigen', tun.neuerBefehl(agent), art('verbinden')))]
    }
    return [satz(`Claude Code muss auf diesem ${SYSTEM.rechner} schon eingerichtet sein. Mail-Tools legt ihm einen Zugang an und zeigt dir den Befehl, der beide verbindet. Der Zugang gilt für ${und(konten.map(kontoName))} und steht auf ${wahl(WAHL_SCHRITT)}: Der Agent darf suchen und lesen, und jede Änderung gibst du einzeln frei. Ändern kannst du das weiter unten.`),
      s.ready ? el('p', {}, knopf('Zugang anlegen', tun.anlegen, art('verbinden'))) : '']
  }

  const passkey = () => {
    if (agent?.noPasskey) return el('p', { className: 'hinweis' }, `${agent.name} arbeitet ohne Passkey, er fragt dich also nur in Claude Code.`)
    if (daten.passkeys.length) return el('p', { className: 'hinweis' }, FRAGT[agent?.choice ?? WAHL_SCHRITT])
    const k = knopf('Passkey einrichten', tun.passkey, art('passkey'))
    k.disabled = !passkeyGeht
    return [el('p', { className: 'hinweis' }, `Damit gibst du frei, was der Agent möchte: mit ${SYSTEM.finger}, deinem Passwort-Manager oder einem Sicherheitsschlüssel. Ohne wird er abgewiesen.`),
      agent ? el('p', {}, k) : '']
  }

  const auftrag = () => {
    const text = el('blockquote', {}, AUFTRAG)
    const rest = s.inbox ? `Im Posteingang ${s.inbox === 1 ? 'liegt' : 'liegen'} noch ${mails(s.inbox)} (Stand ${wann(s.at)}). ` : ''
    return [el('p', { className: 'hinweis' }, `${rest}Mit diesem Auftrag schlägt dir Claude Code Regeln für die Absender vor, die noch keine haben:`), text,
      el('div', { className: 'knopf-zeile' }, ...kopierKnopf('Auftrag kopieren', text, art('auftrag'))),
      agent && stufe('rules') === 'off' ? el('p', { className: 'hinweis warnung' }, `${agent.name} darf keine Regeln speichern. Dafür wählst du weiter unten ${wahl('suggest')}.`) : '',
      agent && (agent.noPasskey && stufe('sort') !== 'off' || !['off', 'always'].includes(stufe('sort')))
        ? el('p', { className: 'hinweis warnung' }, `${agent.name} darf Mails verschieben, ohne jedes Mal zu fragen. Soll er sicher nichts ohne dich verschieben, wähle weiter unten ${wahl('suggest')}.`) : '',
      el('p', { className: 'hinweis' }, 'Gespeicherte Regeln gelten ab dem nächsten Lauf. Ob sie passen, zeigt dir vorher ', el('a', { href: '#postfaecher?sortieren' }, 'Neu sortieren'), '; zurücknehmen kannst du jede unten im Protokoll.')]
  }

  box.replaceChildren(
    el('h4', { id: 'ag-schritt-titel' }, 'Einen KI-Agenten helfen lassen'),
    el('p', { className: 'lesebreite' }, 'Ein KI-Agent ist ein Programm, dem du Aufgaben in deinen eigenen Worten gibst, zum Beispiel Claude Code. Hier sieht er sich an, was im Posteingang liegen bleibt, '
      + 'schlägt Regeln dafür vor und speichert sie, wenn du zustimmst.'),
    el('p', { className: 'warnung lesebreite' }, 'Was er liest, geht an den Anbieter seiner KI, bei Claude Code an Anthropic.'),
    el('p', { className: 'lesebreite' }, 'Mail-Tools funktioniert auch ganz ohne Agenten. Regeln schlägt dir auch der ', el('a', { href: '#assistent' }, 'Assistent'), ' vor, oder du legst sie selbst an, unter ', el('a', { href: '#sortieren/regeln' }, 'Regeln'), '.'),
    s.ready ? '' : el('div', { className: 'ag-zuerst', attrs: { 'data-rolle': 'sichern' } },
      el('p', {}, 'Zuerst einmal sichern: Ein Agent liest die gesicherten Mails und probiert seine Regeln daran aus.'),
      el('a', { className: 'knopf primaer', href: '#postfaecher' }, 'Zu den Postfächern')),
    el('ol', { className: 'ue-schritte', attrs: { 'aria-labelledby': 'ag-schritt-titel' } },
      teil('verbinden', 'Claude Code verbinden', gemeldet, verbinden()),
      teil('passkey', 'Passkey einrichten', frei, passkey()),
      teil('auftrag', 'Den ersten Auftrag geben', s.done, auftrag())))
  if (rolle) fokusRetten(box.querySelector(`[data-rolle="${rolle}"] :is(button, a):not(:disabled)`) ?? $('#ag-schritt-titel'))
}
