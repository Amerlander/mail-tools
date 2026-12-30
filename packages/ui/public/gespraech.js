// The conversation with the assistant (internal/server/assistent.go), for its own page (assistent.js) and the page of the draft (entwurf.js): both show the
// same one, and either can go on with it. Everything the program writes is text: never HTML, only paragraphs, lists and bold words.
import { $, el, aktion, api, beschaeftigt, guard, knopf, speicher } from './gemeinsam.js'

let st = null // GET /api/assistent
let folgt = false
const hoerer = [] // fn(fertig)

export const gespraech = () => st
export const setzeGespraech = (neu) => { st = neu; zeigeWege() }
export const arbeitet = () => st?.talk?.state === 'running'
/** fn(fertig) runs while the program works, and once with true when it is done */
export const beiGespraech = fn => hoerer.push(fn)

export async function ladeGespraech(options) { setzeGespraech(await api('/api/assistent', options)) }

/** An ended conversation, whose draft was taken over or thrown away, makes room for beginning another. On the server it stays until then */
export function legeBeiseite() {
  if (st.talk?.draftGone && !arbeitet()) setzeGespraech({ ...st, talk: undefined })
}

/** The links to the assistant on other pages, only where there is one */
function zeigeWege() {
  for (const x of document.querySelectorAll('[data-assistent]')) x.hidden = !st?.possible
}

/** Follows a run to its end, whatever page is shown */
export const folgeGespraech = guard(async () => {
  for (const fn of hoerer) await fn(false)
  if (folgt || !arbeitet()) return
  folgt = true
  try {
    while (arbeitet()) {
      await new Promise(r => setTimeout(r, 800))
      await ladeGespraech({ abfrage: true })
      if (arbeitet()) for (const fn of hoerer) await fn(false)
    }
  } finally { folgt = false }
  for (const fn of hoerer) await fn(true)
})

/** was: nachricht (with body: { text } or { answers }) or weiter. k: the button that asked for it */
export async function sende(k, was, body) {
  setzeGespraech(await beschaeftigt(k, 'Moment …', () => api(`/api/assistent/${was}`, { method: 'POST', body })))
  folgeGespraech()
}

// --- Which program: that of the conversation, else the one the user chose last, else the first that is ready. Only where several are installed there is a choice
const GEWAEHLT = 'as-programm'
const bereit = new Map() // name → GET /api/assistent/bereit

const installiert = () => st.programs.filter(p => p.installed)
/** { name, vendor } */
export function programm() {
  if (st.talk || !st.programs.length) return { name: st.program, vendor: st.vendor }
  const da = installiert()
  return da.find(p => p.name === speicher.get(GEWAEHLT)) ?? da.find(p => bereit.get(p.name)?.ok) ?? da[0] ?? st.programs[0]
}
/** Can it start? undefined: not asked yet */
export const bereitschaft = () => bereit.get(programm().name)
/** What a start came upon: { kind, text } */
export const merkeHindernis = p => bereit.set(programm().name, { ok: false, ...p })
export const vergissBereitschaft = () => bereit.clear()
/** Asks all that are installed; if none is, what the first says will do */
export async function pruefeBereitschaft() {
  const namen = (installiert().length ? installiert() : [st.programs[0]]).map(p => p.name)
  const antworten = await Promise.all(namen.map(n => api(`/api/assistent/bereit?program=${encodeURIComponent(n)}`)))
  bereit.clear()
  namen.forEach((n, i) => bereit.set(n, antworten[i]))
}
/** The choice, or nothing. gruppe: for its radio buttons, each place its own; neu: draws the place anew */
export function programmWahl(gruppe, neu) {
  const da = installiert()
  if (da.length < 2) return ''
  const jetzt = programm().name
  return el('fieldset', { className: 'schalter-gruppe as-programme' }, el('legend', {}, 'Wer dir hilft'),
    da.map(p => el('label', { className: 'haken' },
      el('input', { type: 'radio', name: gruppe, value: p.name, checked: p.name === jetzt, onchange: () => {
        speicher.set(GEWAEHLT, p.name)
        neu()
        document.querySelector(`input[name="${gruppe}"]:checked`)?.focus()
      } }),
      el('span', {}, p.name, el('span', { className: 'unterzeile' }, `von ${p.vendor}`)))))
}

// --- Before the start, on its own page and in the setup (einrichtung.js): what goes where, and what is in the way
/** What leaves the computer */
export const wasWohin = () => (programm().vendor ? `Absender, Betreffs und Ordnernamen gehen an ${programm().vendor}. Spam und Papierkorb nicht.` : 'Hier antwortet ein Stellvertreter ohne KI. Nichts verlässt deinen Computer.')
export const texteHinweis = () => `Dann gehen ${programm().vendor ? 'dorthin auch' : 'an ihn auch'} die Texte einzelner Mails, wenn Absender und Betreff nicht reichen.`

const code = text => el('code', {}, text)
const aussen = (href, text) => el('a', { href, target: '_blank', rel: 'noopener noreferrer' }, text)
const TERMINAL = 'Öffne ein Terminal (in Windows heißt es „Terminal“ oder „PowerShell“)'
const NEUERE = 'Sieh unter „Einstellungen › Programm“ nach, ob es eine neuere Fassung von Mail-Tools gibt.'
/** What to do about it, by program and the kind of the problem (internal/assistant) */
const ABHILFE = {
  'Claude Code': {
    signedout: () => [`${TERMINAL}, gib `, code('claude'), ' ein und melde dich an.'],
    old: () => [`${TERMINAL} und gib `, code('claude update'), ' ein.'],
  },
  Codex: {
    signedout: () => [`${TERMINAL}, gib `, code('codex login'), ' ein und melde dich an.'],
    old: () => [`${TERMINAL} und gib `, code('codex update'), ` ein. Hilft das nicht, war die Änderung in Codex zu neu für Mail-Tools. ${NEUERE}`],
    limit: () => ['Wann es weitergeht, zeigt dir Codex mit ', code('/usage'), '.'],
  },
}
const HOLEN = () => [
  el('p', {}, el('strong', {}, 'Claude Code'), ' von Anthropic: Installiere es nach der Anleitung auf ', aussen('https://claude.com/product/claude-code', 'claude.com'), ' und melde dich darin mit deinem Claude-Konto an. Es braucht ein kostenpflichtiges Abo.'),
  el('p', {}, el('strong', {}, 'Codex'), ' von OpenAI: Installiere es nach der Anleitung auf ', aussen('https://developers.openai.com/codex/cli', 'openai.com'), ' und melde dich darin mit deinem ChatGPT-Konto an.')]
export function abhilfe(kind) {
  if (kind === 'missing') return el('div', {}, HOLEN())
  if (kind === 'open') return el('p', {}, `Vielleicht hat eine neue Version etwas geändert. ${NEUERE}`)
  const text = ABHILFE[programm().name]?.[kind]
  return text ? el('p', {}, text()) : ''
}
/** p: { kind } of GET /api/assistent/bereit */
export const hindernisTitel = p => ({ missing: 'Der Assistent braucht Claude Code oder Codex', signedout: `${programm().name} ist nicht angemeldet`,
  old: `${programm().name} passt nicht zu Mail-Tools` }[p.kind] ?? `${programm().name} lässt sich nicht starten`)
/** p: the same. If none is there, it is not about the one that was asked */
export const hindernisText = p => (p.kind === 'missing' ? 'Mail-Tools findet auf diesem Computer keins von beiden. Eins genügt.' : p.text)

/** Text of the program: paragraphs, lists with „- “, **bold** */
export function text(t) {
  const fett = s => s.split(/\*\*(.+?)\*\*/g).map((x, i) => (i % 2 ? el('strong', {}, x) : x))
  const out = []
  let liste = null
  for (const zeile of t.split('\n').map(z => z.trim())) {
    const punkt = /^[-•*]\s+(.*)$/.exec(zeile)
    if (punkt) {
      if (!liste) out.push(liste = el('ul', {}))
      liste.append(el('li', {}, fett(punkt[1])))
      continue
    }
    liste = null
    if (zeile) out.push(el('p', {}, fett(zeile.replace(/^#+\s+/, ''))))
  }
  return out
}

/** Its questions. One question with one answer: a click sends it. Else each has its choice and a field, and one button for all.
    antworte(k, answers), name: for the groups of choices, each page its own */
export function fragen(liste, antworte, name) {
  const direkt = liste.length === 1 && !liste[0].multiple && liste[0].options.length
  if (direkt) {
    const q = liste[0]
    return el('div', { className: 'as-frage', attrs: { role: 'group', 'aria-label': 'Frage des Assistenten' } }, text(q.text),
      el('div', { className: 'as-antworten' }, q.options.map((o) => {
        const k = knopf(o, aktion(() => antworte(k, [[o]])), '')
        return k
      })))
  }
  const felder = liste.map((q, i) => {
    const wahl = q.options.map(o => el('input', { type: q.multiple ? 'checkbox' : 'radio', name: `${name}-${i}`, value: o }))
    const eigen = el('input', { type: 'text', maxLength: 1000, autocomplete: 'off', attrs: { 'aria-label': 'Eigene Antwort', placeholder: 'Eigene Antwort' } })
    return {
      antwort: () => [...wahl.filter(x => x.checked).map(x => x.value), eigen.value.trim()].filter(Boolean),
      bild: el('fieldset', { className: 'as-frage' }, el('legend', {}, text(q.text)), wahl.map(x => el('label', { className: 'haken' }, x, x.value)), eigen),
    }
  })
  const k = knopf('Antworten', aktion(async () => {
    const answers = felder.map(f => f.antwort())
    const leer = answers.findIndex(a => !a.length)
    if (leer >= 0) return felder[leer].bild.querySelector('input').focus()
    await antworte(k, answers)
  }), 'primaer')
  return el('div', {}, felder.map(f => f.bild), el('div', { className: 'aktion-block' }, k))
}

/** Enter sends, Shift+Enter is a new line */
export function enterSendet(feld, senden) {
  $(feld).addEventListener('keydown', (e) => {
    if (e.key !== 'Enter' || e.shiftKey || e.isComposing) return
    e.preventDefault()
    $(senden).click()
  })
}
