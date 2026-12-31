// „Einstellungen › Programm“, agents: the switch, the passkeys, what each agent may do, a new agent and the log.
// What loosens the protection asks for the passkey (passkey.js); the server decides what that is.
import {
  $, el, api, melde, guard, aktion, feldFehler, feldOk, belegt, beschaeftigt, bestaetige, stand, kontoName, nichtSortiert, NUR_SORTIERT, leerZeile, knopf, uhrzeit, wann, zahl, fokusRetten, beiStand,
} from './gemeinsam.js'
import { mehrMenue, menueOffen } from './bausteine.js'
import { beimZeigen, merkeAngaben, sichtbar } from './navigation.js'
import { apiMitPasskey, keinPasskeyHier, nachLocalhost } from './passkey.js'
import { WAHL_SCHRITT, kopierKnopf, zeigeAgentSchritt } from './agentschritt.js'
import { SYSTEM } from './system.js'
import { macheLaeufeRueckgaengig, zeigeLaeufe } from './sortieren.js'
import { oeffneMails } from './mailfenster.js'

const HIER = 'einstellungen/programm'
const STUFEN = [
  ['off', 'aus'], ['always', 'Passkey jedes Mal'], ['15m', 'Passkey, dann 15 Minuten frei'], ['1h', 'Passkey, dann 1 Stunde frei'],
  ['4h', 'Passkey, dann 4 Stunden frei'], ['open', 'Passkey, dann frei, bis Mail-Tools endet'], ['free', 'ohne Passkey'],
]
const WIE = {
  none: 'ohne Passkey', free: 'war noch frei', unlock: 'mit Passkey, danach frei', once: 'mit Passkey, nur dieses Mal',
  joined: 'mit der Freigabe davor', denied: 'abgelehnt', timeout: 'nicht beantwortet', refused: 'kein Zugang',
}
const NEIN = ['denied', 'timeout', 'refused']

let daten = null // GET /api/agenten
let gezeigt = ''
let protokoll = [] // the entries shown, newest first
let befehl = null // { id, name, befehl } of the agent just added; the token is in it and nowhere else
let erster = false // „Nächste Schritte“ led here: the step is on top (agentschritt.js), and it has the filled button

const pfad = a => `/api/agenten/${a.id}`
const konten = () => stand.konten?.accounts ?? []
/** Does an agent need a passkey that is not there? */
const fehltPasskey = () => !daten.passkeys.length && daten.agents.some(a => a.blocked)

async function lade({ abfrage = false } = {}) {
  daten = await api(`/api/agenten${erster ? '?schritt=1' : ''}`, { abfrage })
  if (erster && befehl && daten.agents.find(a => a.id === befehl.id)?.connected) befehl = null // it has done its work
  zeige()
}

function zeige() {
  const neu = JSON.stringify([daten, erster, befehl?.befehl, konten().map(k => [k.name, k.display]), new Date().toDateString()])
  if (neu === gezeigt) return
  gezeigt = neu
  $('#ag-an').checked = daten.enabled
  $('#ag-an').disabled = false
  $('#ag-inhalt').hidden = !daten.enabled && !daten.agents.length
  const ort = keinPasskeyHier(daten.adresse.replace(/\/mcp$/, ''))
  $('#ag-ort').textContent = ort
  $('#ag-ort').hidden = !ort
  $('#ag-schritt').hidden = !erster || !daten.schritt
  if (!$('#ag-schritt').hidden) zeigeAgentSchritt({ daten, konten: konten().map(k => k.name), befehl, passkeyGeht: !ort, tun: SCHRITT })
  $('#ag-passkeys').hidden = erster && !daten.passkeys.length // a part of the step then
  zeigePasskeys(!ort)
  zeigeAgenten()
  zeigeInfo()
  zeigeNeu()
  zeigeBefehl()
}

// --- One text for all agents. What each account is for is written at the mailbox (konten.js).
const info = $('#ag-info-text')
let infoStand = '' // as it is saved
const infoGeaendert = () => info.value.trim() !== infoStand
const infoKnopf = () => { $('#ag-info-ok').disabled = !infoGeaendert() }

function zeigeInfo() {
  if (!infoGeaendert()) info.value = daten.note // otherwise the owner is writing
  infoStand = daten.note
  infoKnopf()
}
$('#ag-info').addEventListener('input', infoKnopf)
$('#ag-info').addEventListener('submit', aktion(async (e) => {
  e.preventDefault()
  try {
    daten = await beschaeftigt($('#ag-info-ok'), 'Speichere …', () => api('/api/agenten', { method: 'PUT', body: { note: info.value } }))
  } catch (err) {
    if (err.field === 'note') return feldFehler(info, err.message)
    throw err
  }
  feldOk(info)
  infoStand = info.value.trim() // so that zeigeInfo takes what is saved now
  gezeigt = ''
  zeige()
  melde('Gespeichert. Agenten erfahren es, sobald sie neu starten.')
}))

// --- What the buttons of the step do
const SCHRITT = {
  anlegen: aktion(async () => {
    const name = 'Claude Code'
    const r = await apiMitPasskey('/api/agenten', { method: 'POST', body: { name, accounts: konten().map(k => k.name), choice: WAHL_SCHRITT } })
    await api('/api/agenten', { method: 'PUT', body: { enabled: true } })
    befehl = { ...r, name }
    await lade()
  }),
  einschalten: aktion(async () => {
    await api('/api/agenten', { method: 'PUT', body: { enabled: true } })
    await lade()
  }),
  neuerBefehl: a => aktion(async () => {
    befehl = { ...await apiMitPasskey(`${pfad(a)}/befehl`, { method: 'POST' }), name: a.name, neu: true }
    await lade()
  }),
  passkey: aktion(async () => {
    await apiMitPasskey('/api/passkeys', { method: 'POST' })
    melde('Der Passkey ist eingerichtet.')
    await lade()
  }),
}

// --- Passkeys
function zeigePasskeys(geht) {
  const dran = document.activeElement?.closest('#ag-passkeys')
  const noetig = fehltPasskey()
  const da = daten.passkeys.length > 0
  const einrichten = knopf(da ? 'Weiteren Passkey einrichten' : 'Passkey einrichten', aktion(async () => {
    await apiMitPasskey('/api/passkeys', { method: 'POST' })
    melde(da ? 'Der weitere Passkey ist eingerichtet.' : 'Der Passkey ist eingerichtet.')
    await lade()
  }), noetig && !erster ? 'primaer' : '')
  einrichten.disabled = !geht
  $('#ag-pk-liste').replaceChildren(
    el('p', { className: `lesebreite${noetig ? ' warnung' : ''}` }, da
      ? 'Damit gibst du frei, was ein Agent möchte.'
      : `Mit einem Passkey gibst du frei, was ein Agent möchte: mit ${SYSTEM.finger}, deinem Passwort-Manager oder einem Sicherheitsschlüssel.${noetig ? ' Solange keiner eingerichtet ist, wird jeder Agent abgewiesen, der ihn braucht.' : ''}`),
    da ? el('ul', { className: 'ag-schluessel' }, daten.passkeys.map(k => el('li', {},
      el('div', {}, k.name, el('span', { className: 'unterzeile' }, k.lastUsedAt ? `zuletzt benutzt ${wann(k.lastUsedAt)}` : 'noch nicht benutzt')),
      mehrMenue(`Mehr zu ${k.name}`, () => [{ text: 'Entfernen', gefahr: true, aus: !geht, tun: entferneSchluessel(k) }])))) : '',
    el('p', {}, einrichten))
  if (dran) fokusRetten(einrichten.disabled ? $('#ag-pk-titel') : einrichten)
}

const entferneSchluessel = k => aktion(async () => {
  const letzter = daten.passkeys.length === 1
  const ja = await bestaetige({
    titel: `${k.name} entfernen?`,
    zeilen: [letzter ? 'Es ist der einzige. Danach werden alle Agenten abgewiesen, die ihn brauchen, bis du einen neuen einrichtest.' : 'Freigeben kannst du danach mit den übrigen Passkeys.',
      'Zum Bestätigen fragt der Browser noch einmal nach einem Passkey. Im Passwort-Manager löschst du ihn selbst.'],
    ok: 'Passkey entfernen', art: 'gefahr',
  })
  if (!ja) return
  await apiMitPasskey(`/api/passkeys/${k.id}`, { method: 'DELETE' })
  melde(`${k.name} entfernt.`)
  await lade()
})

// --- The agents
function zeigeAgenten() {
  const dran = document.activeElement?.closest('[data-agent]')?.dataset.agent // whose switch or button was pressed
  const rolle = document.activeElement?.dataset?.rolle
  $('#ag-liste').replaceChildren(...daten.agents.map(agentBlatt))
  if (!dran) return
  const blatt = document.querySelector(`#ag-liste [data-agent="${dran}"]`)
  const wieder = rolle === 'wahl' ? '[data-rolle="wahl"]:checked' : `[data-rolle="${rolle}"]:not(:disabled)`
  fokusRetten((rolle && blatt?.querySelector(wieder)) || blatt?.querySelector('h4') || $('#t-agenten'))
}

/** Sends a change of an agent. If it fails or the passkey was not confirmed, the page shows again what holds. */
const aendere = (a, body, text) => aktion(async () => {
  try {
    await apiMitPasskey(pfad(a), { method: 'PATCH', body })
    melde(text)
  } finally {
    gezeigt = ''
    await lade()
  }
})

/**
 * What an agent may do, as one choice (Choices on the server). gewaehlt: its key; eigene: what holds for an agent whose settings are none of
 * the choices, which then stands as a further one. waehle(choice) is called when another one is taken.
 */
function wahlFeld(name, gewaehlt, { eigene = '', waehle } = {}) {
  const punkt = (key, label, zusatz, hinweis) => {
    const radio = el('input', { type: 'radio', name, value: key, checked: key === gewaehlt, attrs: { 'data-rolle': 'wahl', autocomplete: 'off' } })
    if (waehle && key) radio.addEventListener('change', () => waehle(daten.choices.find(c => c.key === key)))
    return el('label', { className: 'haken' }, radio, el('span', {}, el('strong', {}, label), zusatz, el('span', { className: 'unterzeile' }, hinweis)))
  }
  return el('fieldset', { className: 'ag-wahl' }, el('legend', {}, 'Das darf er tun'),
    daten.choices.map(c => punkt(c.key, c.label, c.recommended ? ' (empfohlen)' : '', c.hint)),
    eigene ? punkt('', 'Eigene Einstellung', '', eigene) : '')
}

const einzeln = new Set() // agents whose „Im Einzelnen“ is open: the sheets are drawn anew after each change

function agentBlatt(a) {
  const ohne = a.noPasskey
  const wirkt = t => (ohne && t.level !== 'off' ? 'free' : t.level)
  const freie = a.toolsets.flatMap(t => (t.free ?? []).map(f => ({ key: t.key, ...f }))) // a toolset may be free in some mailboxes only, and in each until another time
  const ungefragt = a.toolsets.filter(t => wirkt(t) === 'free')
  const gruppe = key => daten.toolsets.find(t => t.key === key)
  const namenVon = liste => new Intl.ListFormat('de').format(liste.map(t => `„${gruppe(t.key).label}“`))

  // For settings of its own: what holds, without unfolding anything
  const gilt = [...new Set(a.toolsets.map(wirkt))].map(stufe => `${namenVon(a.toolsets.filter(t => wirkt(t) === stufe))}: ${STUFEN.find(([s]) => s === stufe)[1]}.`).join(' ')
    + (a.apart ? ' Lesen und Ändern gibst du getrennt frei.' : '')
  const wahl = wahlFeld(`ag-${a.id}-wahl`, a.choice, { eigene: a.choice ? '' : gilt, waehle: c => aendere(a, { choice: c.key }, `${a.name}: ${c.label}.`)() })

  const reihen = a.toolsets.map((t) => {
    const g = gruppe(t.key)
    const wahl = el('select', { id: `ag-${a.id}-${t.key}` }, STUFEN.map(([v, text]) => el('option', { value: v }, text)))
    wahl.value = wirkt(t)
    wahl.setAttribute('aria-label', `${g.label}: Stufe für ${a.name}`)
    wahl.dataset.rolle = `stufe-${t.key}`
    wahl.disabled = ohne
    wahl.addEventListener('change', () => aendere(a, { levels: { [t.key]: wahl.value } }, `${a.name}: ${g.label}, ${wahl.selectedOptions[0].textContent}.`)())
    return el('div', { className: 'ag-reihe' },
      el('div', {}, el('span', { className: 'ag-gruppe' }, g.label), el('span', { className: 'unterzeile' }, g.hint)), wahl)
  })

  const box = el('input', { type: 'checkbox', className: 'schalter', checked: ohne, attrs: { role: 'switch', 'data-rolle': 'ohne' } })
  box.addEventListener('change', () => aendere(a, { noPasskey: box.checked }, box.checked ? `${a.name} arbeitet jetzt ohne Passkey.` : `${a.name} braucht wieder den Passkey.`)())

  const einzelnes = el('details', { className: 'ag-einzeln', open: einzeln.has(a.id) }, el('summary', { attrs: { 'data-rolle': 'einzeln' } }, 'Im Einzelnen'),
    reihen,
    a.choice === 'hour' ? el('p', { className: 'hinweis lesebreite' }, 'Jetzt öffnet eine Freigabe alles zusammen. Änderst du hier eine Stufe, gibst du Lesen und Ändern getrennt frei.') : '',
    el('label', { className: 'haken' }, box, 'Ohne Passkey'))
  einzelnes.addEventListener('toggle', () => { if (einzelnes.isConnected) einzeln[einzelnes.open ? 'add' : 'delete'](a.id) })

  const sperren = knopf('Jetzt sperren', aktion(async () => {
    await api(`${pfad(a)}/sperren`, { method: 'POST' })
    melde(`${a.name} ist gesperrt und fragt beim nächsten Aufruf wieder.`)
    await lade()
  }), '')
  sperren.dataset.rolle = 'sperren'
  const bis = t => (t.until ? ` bis ${uhrzeit(t.until)}` : ', bis Mail-Tools endet')
  const wo = t => (t.accounts.length === a.accounts.length ? '' : ` in ${new Intl.ListFormat('de').format(t.accounts.map(kontoName))}`)
  const freiText = [...new Set(freie.map(t => wo(t) + bis(t)))].map((gleich) => {
    const liste = freie.filter(t => wo(t) + bis(t) === gleich)
    return `${namenVon(liste)} ${liste.length === 1 ? 'ist' : 'sind'}${wo(liste[0])} frei${bis(liste[0])}`
  }).join('; ')

  const mehr = mehrMenue(`Mehr zu ${a.name}`, () => [
    { text: 'Name und Postfächer ändern', tun: () => oeffneBearbeiten(a, mehr) },
    { text: 'Entfernen', gefahr: true, tun: entferne(a) },
  ])
  const namen = a.accounts.map(n => kontoName(n))
  return el('section', { className: 'blatt', attrs: { 'data-agent': a.id, 'aria-labelledby': `ag-t-${a.id}` } },
    el('div', { className: 'ag-kopf' },
      el('div', {}, el('h4', { id: `ag-t-${a.id}` }, a.name),
        el('p', { className: 'hinweis' }, `${namen.length === 1 ? 'Postfach' : 'Postfächer'}: ${namen.join(', ')} · ${a.lastCall ? `letzter Aufruf ${wann(a.lastCall)}` : 'noch kein Aufruf'}`)),
      mehr),
    !daten.enabled ? el('p', { className: 'hinweis' }, 'Der Zugang ist ausgeschaltet, gerade kommt kein Agent herein.') : '',
    a.blocked ? el('p', { className: 'warnung' }, 'Wird abgewiesen, bis ein Passkey eingerichtet ist.') : '',
    freie.length ? el('div', { className: 'ag-frei' }, el('span', {}, freiText), sperren) : '',
    wahl,
    ungefragt.length ? el('p', { className: 'ag-ohne' }, a.toolsets.every(t => ['free', 'off'].includes(wirkt(t))) ? 'Dieser Agent arbeitet, ohne dich zu fragen.'
      : `Für ${namenVon(ungefragt)} fragt dich dieser Agent nicht.`) : '',
    einzelnes)
}

const entferne = a => aktion(async () => {
  const ja = await bestaetige({
    titel: `${a.name} entfernen?`,
    zeilen: ['Der Agent kommt sofort nicht mehr herein. In Claude Code bleibt der Eintrag stehen, dort entfernt ihn „claude mcp remove mail-tools“.'],
    ok: 'Agent entfernen', art: 'gefahr',
  })
  if (!ja) return
  await api(pfad(a), { method: 'DELETE' })
  if (befehl?.id === a.id) { befehl = null; zeigeBefehl() }
  melde(`${a.name} entfernt.`)
  await lade()
  fokusRetten($('#t-agenten'))
})

// --- The dialog for name and accounts
const kontenWahl = (box, gewaehlt) => box.replaceChildren(...konten().map(k => el('label', { className: 'haken' },
  el('input', { type: 'checkbox', value: k.name, checked: gewaehlt(k.name) }), k.display)))
const gewaehlteKonten = box => [...box.querySelectorAll('input:checked')].map(i => i.value)

let bearbeitet = null
function oeffneBearbeiten(a, ausloeser) {
  bearbeitet = { a, ausloeser }
  $('#ad-titel').textContent = `${a.name} bearbeiten`
  feldOk($('#ad-name'))
  $('#ad-name').value = a.name
  kontenWahl($('#ad-konten'), n => a.accounts.includes(n))
  $('#ad-hinweis').hidden = !daten.passkeys.length
  $('#agent-dialog').showModal()
  $('#ad-name').focus()
}
$('#ad-abbrechen').addEventListener('click', () => $('#agent-dialog').close())
$('#agent-dialog').addEventListener('close', () => { if (bearbeitet?.ausloeser.isConnected) bearbeitet.ausloeser.focus(); bearbeitet = null })
$('#ad-form').addEventListener('submit', async (e) => {
  e.preventDefault()
  if (!bearbeitet) return
  const { a } = bearbeitet
  try {
    await beschaeftigt($('#ad-ok'), 'Speichere …', () => apiMitPasskey(pfad(a), { method: 'PATCH', body: { name: $('#ad-name').value, accounts: gewaehlteKonten($('#ad-konten')) } }))
  } catch (err) { // the page behind the dialog cannot be read now
    return feldFehler(err.field === 'accounts' ? $('#ad-konten input') ?? $('#ad-name') : $('#ad-name'), err.message)
  }
  $('#agent-dialog').close()
  melde('Änderungen gespeichert.')
  guard(lade)()
})

// --- A new agent
let neuGefuellt = ''
function zeigeNeu() {
  const kn = JSON.stringify(konten().map(k => [k.name, k.display]))
  if (kn !== neuGefuellt) {
    neuGefuellt = kn
    kontenWahl($('#ag-konten'), () => true)
    $('#ag-wahl').replaceChildren(wahlFeld('ag-neu-wahl', daten.choices.find(c => c.recommended).key))
    if (!daten.agents.length && !erster) $('#ag-neu').open = true
  }
  // One filled button per page: the step, or a passkey that is missing, comes first
  $('#ag-hinzu').className = erster || fehltPasskey() ? '' : 'primaer'
}

$('#ag-form').addEventListener('submit', aktion(async (e) => {
  e.preventDefault()
  const name = $('#ag-name')
  const choice = $('#ag-wahl input:checked').value
  let r
  try {
    r = await beschaeftigt($('#ag-hinzu'), 'Füge hinzu …', () => apiMitPasskey('/api/agenten', { method: 'POST', body: { name: name.value, accounts: gewaehlteKonten($('#ag-konten')), choice } }))
  } catch (err) {
    if (err.field === 'name') return feldFehler(name, err.message)
    if (err.field === 'accounts' && $('#ag-konten input')) return feldFehler($('#ag-konten input'), err.message)
    throw err
  }
  befehl = { ...r, name: name.value.trim() }
  $('#ag-neu').open = false
  await lade()
  const box = $(erster ? '#ag-schritt' : '#ag-befehl')
  box.scrollIntoView({ block: 'nearest' })
  box.focus()
}))

/** The command for Claude Code: once, because the token in it is stored nowhere */
function zeigeBefehl() {
  const box = $('#ag-befehl')
  box.hidden = !befehl || erster // the step shows it itself
  if (box.hidden) return box.replaceChildren()
  const text = el('pre', {}, befehl.befehl)
  const [kopieren, kopiert] = kopierKnopf('Befehl kopieren', text)
  box.replaceChildren(
    el('p', {}, el('strong', {}, `${befehl.name} ist angelegt.`), ' Diesen Befehl einmal in einem Terminal ausführen, danach Claude Code neu starten:'),
    text,
    el('div', { className: 'knopf-zeile' }, kopieren, knopf('Fertig', () => { befehl = null; zeigeBefehl(); fokusRetten($('#t-agenten')) }, ''), kopiert),
    el('p', { className: 'hinweis' }, 'Er steht nur jetzt hier: Das Zugangstoken darin speichert Mail-Tools nicht. Geht es verloren, den Agenten entfernen und neu hinzufügen. ',
      'Für andere Programme mit MCP: Adresse ', el('code', {}, befehl.adresse), ', dazu die Kopfzeile ', el('code', {}, 'Authorization: Bearer …'), ' mit dem Token aus dem Befehl.'))
}

// --- The log. What a call changed can be taken back from here, as long as nothing newer stands on it (protokollStand on the server).
const ZURUECK = {
  loeschen: {
    text: 'Regel löschen', titel: 'Regel löschen?', ok: 'Regel löschen', fertig: 'Regel gelöscht.',
    zeilen: ['Was sie schon verschoben hat, bleibt, wo es ist.'],
  },
  fassung: {
    text: 'Vorherige Fassung zurückholen', titel: 'Vorherige Fassung zurückholen?', ok: 'Zurückholen', fertig: 'Die Regel ist wieder wie vorher. Das gilt ab dem nächsten Lauf.',
    zeilen: ['Die Regel sagt dann wieder, was sie vor dieser Änderung sagte. Was sie schon verschoben hat, bleibt, wo es ist.'],
  },
  anlegen: {
    text: 'Regel wiederherstellen', titel: 'Gelöschte Regel wiederherstellen?', ok: 'Wiederherstellen', fertig: 'Die Regel ist wieder da und gilt ab dem nächsten Lauf.',
    zeilen: ['Sie kommt an ihren alten Platz zurück.'],
  },
  ordner: {
    text: 'Ordner löschen', titel: 'Ordner löschen?', ok: 'Ordner löschen', fertig: 'Ordner gelöscht.',
    zeilen: [],
  },
}
const MIT_ORDNER = { text: 'Regel und Ordner löschen', titel: 'Regel und Ordner löschen?', ok: 'Regel und Ordner löschen', fertig: 'Regel und Ordner gelöscht.' }

/** What the button does. A folder the agent made with the rule goes as well, unless another rule needs it (e.ordner) */
function zurueckWie(e) {
  const z = ZURUECK[e.zurueck]
  if (!e.ordner) return z
  const name = e.change.rule.folder.name
  return { ...z, ...(e.zurueck === 'loeschen' && e.ordner === 'geht' ? MIT_ORDNER : {}),
    zeilen: [...z.zeilen, e.ordner === 'geht' ? `Der Ordner „${name}“ verschwindet aus den Regeln. Gibt es ihn schon am Mailserver, bleibt er dort mit allen Mails darin.`
      : `Der Ordner „${name}“ bleibt: Eine andere Regel nutzt ihn.`] }
}

const nimmZurueck = e => aktion(async () => {
  if (e.zurueck === 'lauf') await macheLaeufeRueckgaengig(e.laeufe)
  else {
    const z = zurueckWie(e)
    if (!await bestaetige({ titel: z.titel, zeilen: [e.what, ...(e.zurueck === 'fassung' ? [`Vorher: ${e.change.was}`] : []), ...z.zeilen], ok: z.ok })) return
    try {
      await api(`/api/agenten/protokoll/${e.id}/zurueck`, { method: 'POST' })
      melde(z.fertig)
    } finally {
      await ladeProtokoll()
    }
  }
  await ladeProtokoll()
  fokusRetten($('#ag-protokoll > summary'))
})

/** Brings a draft into another mailbox, as it lies in the mail program now */
const legeUm = (e, andere) => aktion(async () => {
  const wahl = el('select', { id: 'ag-ziel', autocomplete: 'off' }, andere.map(k => el('option', { value: k.name }, k.display)))
  if (!await bestaetige({
    titel: 'In welches Postfach soll der Entwurf?', ok: 'Umlegen',
    zeilen: [`Er liegt jetzt in ${kontoName(e.entwurf.konto)}.`, el('div', { className: 'dialog-felder' }, el('label', {}, 'Postfach', wahl)),
      'Als Absender steht danach die Adresse des neuen Postfachs darin, alles andere bleibt. Die bisherige Fassung kommt in den Papierkorb.'],
  })) return
  const ziel = wahl.value
  try {
    melde('Lege den Entwurf um …')
    const { rest } = await api(`/api/agenten/entwuerfe/${e.entwurf.key}/postfach`, { method: 'POST', body: { konto: ziel } })
    melde(rest ? `Der Entwurf liegt jetzt in ${kontoName(ziel)}. Die bisherige Fassung ließ sich nicht in den Papierkorb legen, lösche sie im Mailprogramm.` : `Der Entwurf liegt jetzt in ${kontoName(ziel)}.`)
  } finally {
    await ladeProtokoll()
  }
  fokusRetten($('#ag-protokoll > summary'))
})

/** Of a draft: the button, and where it lies by now */
/** The draft as the agent wrote it last, in the mail window; it comes from drafts.json, so nobody has to open the vault */
async function zeigeEntwurf(e) {
  const mail = await api(`/api/agenten/entwuerfe/${e.entwurf.key}`)
  await oeffneMails({ gruppen: [{ titel: 'Entwurf', mails: [{ subject: mail.headers.subject, from: mail.headers.from, account: mail.account, hole: () => mail,
    notiz: `Der Entwurf, wie ${e.agent} ihn zuletzt geschrieben hat. Er liegt in ${kontoName(mail.account)} unter den Entwürfen und ist nicht verschickt. Was du dort daran änderst, steht hier nicht.` }] }] })
}

function entwurfAktion(e) {
  const andere = konten().filter(k => k.name !== e.entwurf.konto)
  return [knopf('Entwurf ansehen', guard(() => zeigeEntwurf(e))), andere.length ? knopf('In anderes Postfach …', legeUm(e, andere)) : '',
    e.entwurf.konto !== e.change.draft.account ? el('span', { className: 'unterzeile' }, `liegt jetzt in ${kontoName(e.entwurf.konto)}`) : '']
}

function protokollZeile(e) {
  const nein = NEIN.includes(e.how)
  const zurueck = e.zurueck === 'lauf' && e.laeufe.every(l => nichtSortiert(l.account)) ? el('span', { className: 'hinweis' }, NUR_SORTIERT) : e.zurueck ? knopf(zurueckWie(e)?.text ?? 'Lauf rückgängig machen', nimmZurueck(e)) : ''
  if (e.zurueck === 'lauf') zurueck.disabled = belegt()
  const was = e.change?.was ? el('span', { className: 'unterzeile' }, `vorher: ${e.change.was}`) : ''
  return el('tr', {},
    el('td', { className: 'nowrap', attrs: { 'data-label': 'Wann' } }, wann(e.at)),
    el('td', { attrs: { 'data-label': 'Agent' } }, e.agent),
    el('td', { className: 'ag-aufruf', attrs: { 'data-label': 'Aufruf' } }, el('div', {}, e.what || e.tool, was, e.what ? el('span', { className: 'unterzeile' }, e.tool) : '')),
    el('td', { attrs: { 'data-label': 'Freigabe' } }, el('div', { className: nein ? 'warnung' : '' }, WIE[e.how] ?? e.how,
      e.failed && !nein ? el('span', { className: 'unterzeile warnung' }, 'mit Fehler beendet') : '')),
    el('td', { className: 'aktionen' }, e.change?.runs?.length ? knopf('Mails ansehen', guard(() => zeigeLaeufe(e.change.runs))) : '', zurueck, e.entwurf ? entwurfAktion(e) : '', e.stand ? el('span', { className: zurueck ? 'unterzeile' : 'hinweis' }, e.stand) : ''))
}

let protokollGezeigt = ''
async function ladeProtokoll({ mehr = false, abfrage = false } = {}) {
  const nur = $('#ag-nur').checked
  const anzahl = protokoll.length + (mehr ? 50 : 0)
  const { eintraege, gesamt } = await api(`/api/agenten/protokoll?${new URLSearchParams({ anzahl, ...(nur ? { nur: 'aenderungen' } : {}) })}`, { abfrage })
  if (nur !== $('#ag-nur').checked) return // chosen meanwhile, that answer is on its way
  protokoll = eintraege
  const neu = JSON.stringify([eintraege, gesamt, nur, belegt(), new Date().toDateString()])
  if (neu === protokollGezeigt) return
  protokollGezeigt = neu
  const dran = document.activeElement?.closest('#ag-zeilen') // the row with the button is drawn anew
  $('#ag-zeilen').replaceChildren(...(eintraege.length ? eintraege.map(protokollZeile) : [leerZeile(5, nur ? 'Noch hat kein Agent etwas geändert.' : 'Noch kein Aufruf.')]))
  if (dran) fokusRetten($('#ag-protokoll > summary'))
  const rest = gesamt - eintraege.length
  $('#ag-mehr').parentElement.hidden = rest <= 0
  $('#ag-mehr').textContent = `Ältere zeigen (${zahl(rest)})`
}
$('#ag-mehr').addEventListener('click', aktion(async () => {
  await ladeProtokoll({ mehr: true })
  fokusRetten($('#ag-protokoll > summary'))
}))
$('#ag-nur').addEventListener('change', aktion(async () => {
  merkeAngaben($('#ag-nur').checked ? 'aenderungen' : '')
  protokoll = []
  await ladeProtokoll()
}))

// --- The page
$('#ag-an').addEventListener('change', aktion(async () => {
  const an = $('#ag-an').checked
  try {
    daten = await api('/api/agenten', { method: 'PUT', body: { enabled: an } })
  } catch (e) {
    $('#ag-an').checked = !an
    throw e
  }
  zeige()
  melde(an ? 'Der Zugang für Agenten ist an.' : 'Der Zugang für Agenten ist aus, alle Freigaben sind beendet.')
}))

beimZeigen(HIER, (angaben) => {
  const nur = angaben.has('aenderungen') // from the notification of a change
  erster = angaben.has('erster')
  if (nachLocalhost(erster ? 'ersteragent' : ['aenderungen', 'agenten', 'version'].find(t => angaben.has(t)) ?? 'programm')) return
  $('#ag-nur').checked = nur
  protokoll = []
  const bearbeiten = angaben.get('agent') // from a request: the mailboxes of this agent
  if (bearbeiten) merkeAngaben('agenten') // once, not again when the page is loaded anew
  guard(async () => {
    await lade()
    const a = daten.agents.find(x => x.id === bearbeiten)
    if (a && sichtbar(HIER)) oeffneBearbeiten(a, document.querySelector(`#ag-liste [data-agent="${a.id}"] .mehr-knopf`))
    await ladeProtokoll()
  })()
})
beiStand((teil) => { if (teil === 'konten' && daten && sichtbar(HIER)) zeige() })

// The tray menu, the approval page and the clock change it too; not while the owner is choosing something
setInterval(() => {
  if (!sichtbar(HIER) || document.hidden || !daten || menueOffen() || $('dialog[open]') || document.activeElement?.matches('#ag-liste select')) return
  lade({ abfrage: true }).then(() => ladeProtokoll({ abfrage: true })).catch(() => {})
}, 3000)
