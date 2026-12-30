// Passkeys. The server answers with { signatur } to whatever needs one; the browser asks the owner, and the signed answer goes
// back. Passkeys belong to the name „localhost“, so nothing here works at another address.
import { api, ApiFehler } from './gemeinsam.js'
import { SYSTEM } from './system.js'

const kann = () => location.hostname === 'localhost' && !!window.PublicKeyCredential?.parseRequestOptionsFromJSON

/** Why passkeys do not work on this page, empty if they do. adresse: where Mail-Tools can be reached for sure */
export function keinPasskeyHier(adresse) {
  if (kann()) return ''
  if (location.hostname !== 'localhost') return `Passkeys gehen nur unter ${adresse ?? 'http://localhost'}, diese Seite ist unter ${location.origin} offen. Mail-Tools dafür über ${SYSTEM.symbol} öffnen.`
  return 'Dieser Browser kann die Passkeys von Mail-Tools nicht verwenden. Mit einer aktuellen Fassung von Chrome, Edge, Firefox oder Safari geht es.'
}

/** The former address 127.0.0.1 leads to the one passkeys work at. True: the page is about to change */
export function nachLocalhost(tab) {
  if (location.hostname !== '127.0.0.1') return false
  location.replace(`/localhost?tab=${tab}`)
  return true
}

const TEXT = {
  NotAllowedError: 'Nichts geändert: Der Passkey wurde nicht bestätigt.',
  InvalidStateError: 'Hier gibt es schon einen Passkey für Mail-Tools.',
  AbortError: 'Nichts geändert: Der Passkey wurde nicht bestätigt.',
}

async function unterschreibe({ create, publicKey }) {
  if (!kann()) throw new ApiFehler(keinPasskeyHier())
  try {
    const c = create
      ? await navigator.credentials.create({ publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(publicKey) })
      : await navigator.credentials.get({ publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(publicKey) })
    return c.toJSON()
  } catch (e) {
    throw new ApiFehler(TEXT[e?.name] ?? `Der Passkey ging nicht: ${e?.message ?? e}`)
  }
}

/** Like api, and asks for the passkey whenever the server wants a signature (making a further one takes two) */
export async function apiMitPasskey(path, options) {
  let r = await api(path, options)
  while (r.signatur) r = await api(`/api/passkeys/signatur/${r.signatur.id}`, { method: 'POST', body: await unterschreibe(r.signatur) })
  return r
}
