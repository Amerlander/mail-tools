// Who checks whether the senders of a mailbox are genuine: the words for the assistant and for editing an account under „Postfächer“. The server says
// which case it is (search.WhoChecks, `senders` of an account): by = provider, self, few or '' (not known yet), and changed if the
// provider changes the mails, so that Mail-Tools can only confirm and never says „nicht bestätigt“.
import { el } from './gemeinsam.js'
import { symbol } from './symbole.js'

const OHNE_VERMERK = 'Dein Anbieter hinterlässt keinen verlässlichen Vermerk, ob ein Absender echt ist'
const VERAENDERT = 'Was sich nicht bestätigen lässt, bleibt „Nicht geprüft“ und wird deshalb auch nicht beiseitegelegt.'

const FAELLE = {
  provider: {
    ton: 'ok', titel: 'Absender werden geprüft',
    text: 'Dein Anbieter prüft, ob der Absender einer Mail echt ist, und vermerkt das Ergebnis. Mail-Tools übernimmt es, auch bei alten Mails mit diesem Vermerk.',
    wer: 'durch den Anbieter',
  },
  self: {
    ton: 'ok', titel: 'Mail-Tools prüft Absender',
    text: `${OHNE_VERMERK}. Mail-Tools prüft neue Mails deshalb selbst.`,
    klein: 'Ältere Mails können „Nicht geprüft“ bleiben.',
    wer: 'durch Mail-Tools', dazu: 'Alte Mails evtl. „Nicht geprüft“',
  },
  selfChanged: {
    ton: 'warnung', titel: 'Mail-Tools kann Absender nur teilweise prüfen',
    text: `${OHNE_VERMERK}, und verändert Mails beim Zustellen. Mail-Tools prüft neue Mails selbst, kann echte Absender hier aber oft nicht bestätigen.`,
    klein: VERAENDERT,
    wer: 'teilweise, durch Mail-Tools', dazu: 'Der Anbieter verändert Mails, vieles bleibt „Nicht geprüft“',
  },
  few: {
    ton: 'warnung', titel: 'Noch nicht sicher',
    text: 'Im Postfach liegen zu wenige Mails von verschiedenen Absendern, um zu erkennen, ob dein Anbieter Absender prüft. Bis dahin prüft Mail-Tools neue Mails selbst.',
    klein: 'Sobald genug Mails da sind, stellt Mail-Tools es von selbst fest. Ältere können „Nicht geprüft“ bleiben.',
    wer: 'noch nicht sicher', dazu: 'Zu wenige Mails, bis dahin prüft Mail-Tools. Alte evtl. „Nicht geprüft“',
  },
  fewChanged: {
    ton: 'warnung', titel: 'Noch nicht sicher',
    text: 'Im Postfach liegen zu wenige Mails von verschiedenen Absendern, um zu erkennen, ob dein Anbieter Absender prüft. Bis dahin prüft Mail-Tools neue Mails selbst, kann echte Absender aber oft nicht bestätigen, weil dein Anbieter Mails beim Zustellen verändert.',
    klein: VERAENDERT,
    wer: 'noch nicht sicher', dazu: 'Zu wenige Mails. Der Anbieter verändert sie, vieles bleibt „Nicht geprüft“',
  },
  offen: {
    ton: 'offen', titel: 'Wer Absender prüft, ist noch offen',
    text: 'Es ließ sich gerade nicht feststellen. Mail-Tools versucht es beim nächsten Sortieren oder Sichern noch einmal.',
    wer: 'noch offen', dazu: 'Zeigt sich beim Sortieren oder Sichern',
  },
}
const SYMBOL = { ok: 'gut', warnung: 'achtung', offen: 'info' }

const fall = s => FAELLE[s?.by ? `${s.by}${s.changed && s.by !== 'provider' ? 'Changed' : ''}` : 'offen'] ?? FAELLE.offen

/** The sheet in the assistant */
export function pruefungBlatt(senders) {
  const f = fall(senders)
  return el('div', { className: `blatt er-pruefung ${f.ton}` }, symbol(SYMBOL[f.ton]),
    el('div', {}, el('h3', {}, f.titel), el('p', {}, f.text), f.klein ? el('p', { className: 'hinweis' }, f.klein) : ''))
}

/** What stands in the dialog of an account */
export function pruefungZeile(senders) {
  const f = fall(senders)
  return el('div', {}, el('span', { className: { warnung: 'warnung', offen: 'hinweis' }[f.ton] ?? '' }, f.wer), f.dazu ? el('span', { className: 'unterzeile' }, f.dazu) : '')
}
