// What is called differently on a Mac. The page always runs on the same computer as the program, so the browser knows.
export const MAC = /^mac/i.test(navigator.userAgentData?.platform || navigator.platform)

export const SYSTEM = MAC ? {
  symbol: 'das Symbol in der Menüleiste',
  neuOeffnen: 'Mail-Tools im Ordner „Programme“ öffnen',
  dateien: 'Finder',
  finger: 'Touch ID',
  rechner: 'Mac',
  schutz: 'touchid',
} : {
  symbol: 'das Symbol in der Taskleiste',
  neuOeffnen: 'mail-tools.exe neu starten',
  dateien: 'Explorer',
  finger: 'Windows Hello',
  rechner: 'PC',
  schutz: 'hello',
}

/** Texts in the HTML files that have a version for the Mac: data-mac holds it, data-mac-placeholder that of a field */
export function setzeSystemTexte(wurzel) {
  if (!MAC) return
  for (const e of wurzel.querySelectorAll('[data-mac]')) e.textContent = e.dataset.mac
  for (const e of wurzel.querySelectorAll('[data-mac-placeholder]')) e.placeholder = e.dataset.macPlaceholder
}
