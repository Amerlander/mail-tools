# Mail-Tools nach Go portieren (ohne Node)

Status: **Umgesetzt** (W1–W8) · Entwurf 2026-10-19 · Grundlage: Bestandsaufnahme im Code auf main `aee5694` und die Idee
„Mail-Tools komplett nach Go umschreiben (ohne Node)“. Vorbild: das Programm Transcribe (Go-Server,
Oberfläche per `go:embed`, kein Node).

Vorgänger: die Karte „Als startbare .exe ausliefern (portabel, z. B. Go)“. Ihr Go-Starter mit eingebettetem
Node liegt auf dem Branch `obeya/als-startbare-exe-ausliefern-portabel-z-417482` (`0ffe356`), noch nicht auf
main. `mail-tools.exe` ist damit 64 MB groß (zum Vergleich: `transcribe.exe` 8 MB).

---

## Ziel

Die Server-Logik der Mail-Tools läuft in Go. Am Ende steht **eine einzelne Datei ohne Node**, die sich wie
heute verhält:

- Die Oberfläche `packages/ui/public` und die HTTP-API von `packages/ui/server.js` bleiben, wie sie sind.
- Vorhandene `accounts.json`, `vault.json`, `state/`, Backups (`.eml`, `.md`, Zustandsdatei) und der
  Suchindex funktionieren weiter. Der Datenordner wird gefunden wie heute (`MAIL_BACKUP_DIR` >
  `backup.config.json` > bisheriger Ordner > Standard, siehe `backup/src/service.js:resolveDataDir`).
- Die Tests sind nach `go test` portiert.
- Kommandozeile: `check`, `sort`, `undo`. Tresor, Ordner und Backup laufen nur über die Oberfläche.
- Die Datei wird geschätzt 15–20 MB groß statt 64 MB.

Nicht Teil dieses Plans: Regeln in der Oberfläche bearbeiten (eigene Karte nach der Portierung, siehe
„Danach“).

---

## Ist-Stand

- Rund 4.000 Zeilen Server-Logik in `core`, `sorter`, `backup`, `search` und `ui`, dazu rund 2.000 Zeilen
  vitest-Tests (`core/test/accounts`, `sorter/test/{rules,content,plan}`, `backup/test/{backup-index,
  imap-client,resort,service}`, `search/test/{fold,fuzzy,search}`) und 18 Regeldateien (`.js`) unter
  `packages/sorter/rules/`.
- `ui/server.js` hat 33 Routen (Konten, Tresor, Backup, Nachsortieren, Sorter, Suche) mit Jobs, die sich
  abbrechen lassen.
- Die Oberfläche zeigt Regeln nur an (`GET /api/sorter/rules`) und prüft eine Mail
  (`POST /api/sorter/check`). Neue Regeln legt die KI nach `packages/sorter/CLAUDE.md` an.
- Für den Tresor gibt es heute keine Tests.
- Bibliotheken laut Go-Modul-Proxy: go-imap v2 noch `v2.0.0-beta.8` (v1.2.1 stabil), modernc.org/sqlite
  `v1.60.1`, html-to-markdown `v2.5.2`. Installiert ist Go 1.25.4.

---

## Vorgehen

**Modul für Modul portieren, erst am Ende umschalten.** Der Go-Code landet Paket für Paket auf main, neben
dem Node-Code. Bis zum Umschalten (W8) bleibt Node die ausgelieferte App und die Referenz für die
Vergleichsläufe. Jedes Paket ist für sich lauffähig und getestet, nichts davon ändert das Verhalten der App,
die man heute startet. Ausnahme ist W2: Dort wechselt das Regelformat, und Node liest ab dann JSON.

Verworfen ist das Würger-Muster, bei dem Go fehlende Routen an Node durchreicht: Zwei Prozesse auf denselben
Dateien bedeuten eine doppelte Hello-Abfrage und zwei Schreiber auf SQLite.

**Vergleichs-Harness** (aus W1, in allen späteren Paketen genutzt): Ein Go-Testhelfer ruft ein kleines
Node-Skript mit derselben Eingabe auf und vergleicht das Ergebnis als JSON mit dem der Go-Funktion. Die
Vergleiche über echte Daten (Backup, Tresor) laufen nur lokal und werden per Umgebungsvariable eingeschaltet,
damit `go test` ohne Node und ohne private Daten grün ist.

**Ort im Repository:** Das Go-Modul liegt im Wurzelordner (`go.mod`, `cmd/mail-tools/`, `internal/…`).
`go:embed` kann nur Dateien unter dem eigenen Paketordner einbetten (kein `..`). Deshalb liegt die Datei, die
`packages/ui/public` und `core/src/hello-key.ps1` einbettet, im Wurzelpaket.

---

## Bausteine: Ersatz, Risiko, Kompatibilität

| Baustein | Heute (Node) | Go | Risiko · Kompatibilität |
|---|---|---|---|
| **Tresor** | `core/src/vault.js`: AES-256-GCM, Schlüssel per scrypt (N=2^15, r=8, p=1); DPAPI über PowerShell `ConvertFrom-SecureString`, Hello über `hello-key.ps1` | `x/crypto/scrypt`, `crypto/cipher`; dieselben PowerShell-Aufrufe, Skript per `go:embed` | Bitgleich, `vault.json` bleibt lesbar. Hello und DPAPI nur unter Windows, unter Linux/macOS nur „master“. |
| **Regeln** | 18 `.js`-Dateien, `sorter/src/engine.js` | JSON (Format R4, unten), `github.com/dlclark/regexp2` im ECMAScript-Modus | Dieselbe Regex-Semantik. `foldText` und `bodyPlain` exakt portieren. |
| **Mail-Parsing** | mailparser (in 7 Dateien von sorter, backup, search) | eigener Nachbau (`internal/mailparse`), nicht enmime (siehe W4) | **Größtes inhaltliches Risiko:** Der Text aus HTML weicht im Detail ab. Davon hängen Inhaltsregeln (`body`, `bodyScore`) und Suchtreffer ab. Gegenmittel: Vergleichslauf über die echten `.eml` im Backup. |
| **IMAP** | `backup/src/ImapClient.js`, `sorter/src/imap.js` (imapflow) | go-imap v2 (Beta) oder v1.2.1 (stabil, ältere API) | Entscheidet der Worker in W6. Gmail-Eigenheiten, Timeouts, Abbruch mitten im Job. |
| **Markdown-Backup** | turndown, JSDOM, axios (Bilder nach `assets/`), archiver (ZIP) | html-to-markdown v2, `x/net/html`, `net/http`, `archive/zip` | Ausgabe weicht in Kleinigkeiten ab. Kein Code liest die `.md`. |
| **Volltextsuche** | `node:sqlite`, FTS5, `fold.js`, `fuzzy.js`, fuzzysort-Fork | modernc.org/sqlite (reines Go, FTS5) | `contentless_delete` braucht SQLite ≥ 3.43, in W1 prüfen. Schema bleibt, `fold.js` exakt gleich. Vom fuzzysort-Fork nur die strenge Teilfolge (geschätzt 100–150 Zeilen). |
| **HTML-Vorschau** | sanitize-html | bluemonday | **Sicherheitsrelevant:** Regeln 1:1 nachbauen, Tests aus `search.test.js` übernehmen. |
| **HTTP und Jobs** | express, Jobs mit Abbruch | `net/http`, Jobs als Goroutinen mit `context` | API-Antworten bleiben gleich (Form der JSON-Antworten im Vergleichs-Harness prüfen). |

---

## Regelformat R4 (entschieden)

- Eine Datei je Gruppe wie heute (`rules/common/08-phishing.json`,
  `rules/accounts/<konto>/05-catchall.json`). Die Reihenfolge ergibt sich weiter aus dem Dateinamen.
- Jede Regel ist reine Daten: `id`, `folder`, `note` (die Begründung, ersetzt die heutigen Kommentare),
  `when` und optional `sources`. Kommentare, die für eine ganze Datei gelten, stehen in `about`.
- Ein Muster ist Text (Teilstring ohne Groß/Klein) oder `"/regex/flags"`. Ein Text, der wie eine Regex
  aussieht, wird als `{ "text": "…" }` geschrieben. Gemeinsame Listen wie `STARK` und `ADVERTORIAL` stehen
  in der Datei unter `lists` (je `{ "note", "patterns" }`) und werden mit `"@stark"` eingebunden.
- Beim Laden prüfen ein JSON-Schema und eigene Checks auf unbekannten Ordner, doppelte `id`, kaputte Regex
  und unbekannten Schlüssel. Die Meldung nennt Datei und Regel.
- Das Programm kann die Dateien verlustfrei zurückschreiben (Grundlage für den späteren Editor).
- Funktions-`when` nutzt keine Regel, das fällt weg.

Beispiel:

```json
{ "id": "phishing-eigene-domain-fake", "folder": "spamPhishing",
  "note": "Eigene Domain gibt es nur als info@",
  "when": { "all": [ { "from": "/@muster\\.example/i" }, { "not": { "from": "info@muster.example" } } ] } }
```

---

## Workstreams

Je Paket eine Karte, nacheinander. W4 muss vor W5–W7 fertig sein; W6 und W7 sind die größten.

- [x] **W1:** Gerüst. Go-Modul im Wurzelordner (ersetzt `launcher/`, falls der Starter bis dahin auf main
  ist), `net/http` mit `go:embed` der Oberfläche, Build für Windows, Linux und macOS. Konten
  (`accounts.json` lesen, schreiben, Migration aus dem Altbestand wie `core/src/accounts.js`), Tresor in Go
  samt neuen Tests (Lesen einer mit Node geschriebenen `vault.json` in allen drei Modi), Datenordner wie
  `resolveDataDir`. Vergleichs-Harness gegen Node. Prüfen, ob modernc.org/sqlite FTS5 mit
  `contentless_delete` kann (SQLite ≥ 3.43). `accounts.test` portieren. Ändert nichts an der App.
  **Stand W1:** `go.mod` im Wurzelordner, `launcher/` ist ein Teil davon (eigenes `go.mod` entfällt, Bauen
  mit `go run ./launcher/cmd/build`, entfernt wird es in W8). Go-Programm `cmd/mail-tools` mit Oberfläche,
  Konten und Tresor; übrige `/api`-Routen antworten mit 501. `cmd/build` baut für Windows, Linux, macOS
  (je rund 6 MB). Pakete: `internal/jsonx` (liest und schreibt JSON wie Node, Byte für Byte gleich),
  `internal/accounts`, `internal/vault`, `internal/home` (Datenordner, `resolveDataDir`),
  `internal/nodecmp` (Harness: `nodecmp.Need`, `Call`, `Equal`). Tresor-Tests: Node-Fixtures für master
  und hello in `internal/vault/testdata` (laufen ohne Node), live gegen Node in allen drei Modi; Hello spielt
  dabei die Testdatei selbst als `powershell.exe`. FTS5 mit `contentless_delete`: geht (SQLite 3.53.4).
  **Für spätere Pakete:** modernc.org/sqlite ab v1.60 und x/crypto ab v0.56 verlangen Go 1.26, deshalb
  v1.59.0 und v0.55.0 (oder vorher Go aktualisieren). Der Verbindungstest der Konten kommt mit W6
  (`imapFehlertext` und der testConnection-Teil von `accounts.test` dort portieren).
- [x] **W2:** Regeln als JSON (Node liest sie). Format R4 mit JSON-Schema und Ladeprüfungen. Einmaliges
  Node-Skript wertet die 18 `.js` aus und schreibt JSON (RegExp → `"/source/flags"`), danach überträgt die
  KI die Kommentare in `note`/`about`. `sorter/src/engine.js` lädt die JSON-Dateien, die `.js` werden
  gelöscht. Prüfung: Alle Fixtures in `test/fixtures.json` treffen vorher und nachher dieselbe Regel.
  `sorter/CLAUDE.md` auf JSON umschreiben. Dieses Paket landet bewusst vor der Go-Engine, damit die Regeln
  nur in einem Format gepflegt werden.
  *Erledigt:* Alle 142 Fixtures treffen vorher und nachher dieselbe Regel (mit und ohne Mailtext), die
  geladenen Regeln sind nach dem Übersetzen identisch mit den alten (`/source/flags` verglichen). Für W3
  festgelegt: Schema `packages/sorter/rules.schema.json` (Draft 2020-12), Prüfung in Node von Hand in
  `compileRuleFile` (gleiche Regeln plus Ordner, IDs, Regex, Listen, `bodyScore.min`), Test gegen das
  Schema mit ajv in `test/rule-files.test.js`. Eine Liste ist `{ "note"?, "patterns": [...] }`; `"@name"`
  in einer Liste wird an Ort und Stelle eingesetzt, sonst steht es für die ganze Liste. Ein Text, der mit
  `@` beginnt, ist immer ein Listenverweis; einer, der auf `^/(.*)/([a-z]*)$` passt, immer eine Regex
  (Flags nur `i`, `m`, `s`, sonst Ladefehler). `bodyScore.min` ist Pflicht. Funktions-`when` und
  `content: true` sind entfernt. Der Advertorial-Block in `96-spam-inhalt.json` steht in beiden Regeln
  ausgeschrieben (Listen gibt es nur für Muster, nicht für Bedingungen).
- [x] **W3:** Regel-Engine in Go. Laden und Prüfen der JSON-Regeln, Matching mit regexp2 (ECMAScript),
  `foldText` und `bodyPlain` exakt portiert, verlustfreies Zurückschreiben. Befehl `mail-tools check`,
  Routen `GET /api/sorter/rules` und `POST /api/sorter/check`. `rules.test`, `content.test` und `plan.test`
  portieren; Vergleich gegen die Node-Engine über alle Fixtures. `sorter/CLAUDE.md` nennt zusätzlich
  `mail-tools check` und `go test`.
  **Stand W3:** Paket `internal/rules`: Laden mit denselben Prüfungen und Meldungen wie `compileRuleFile`
  (bei kaputter Regex weicht nur die Erklärung von V8 bzw. regexp2 ab), Matching, zwei Durchgänge, `FoldText`,
  `BodyPlain` (Kappung in UTF-16-Einheiten, NFC über `golang.org/x/text`, `toLowerCase` samt İ und Schluss-Sigma),
  Ordner-Schlüssel als Kopie von `folders.js` (`internal/rules/folders.go`, ein Test vergleicht beide). Regex:
  regexp2 im ECMAScript-Modus; `$` ohne Flag `m` wird zu `(?!\n)$`, weil regexp2 sonst auch vor einem letzten
  Zeilenumbruch trifft. Anzeige der Regex wie `RegExp.source` (V8-Maskierung). Vergleich mit Node über alle
  Fixtures (mit und ohne Text, Abwandlungen, Quellordner INBOX und Archiv, je beide Durchgänge, rund 1.200
  Fälle), die Faltung, die Liste von `GET /api/sorter/rules` und die Fehlermeldungen: alles gleich.
  Zurückschreiben: `rules.ReadFile` liest eine Datei als jsonx-Baum, `rules.WriteFile` prüft und schreibt im
  Hausformat (Breite 120, Textlisten aufgefüllt, Muster unter `lists` je eine Zeile, Windows-Zeilenenden
  bleiben). Drei Dateien (`30-dev`, `45-geld`, `05-catchall`) waren von Hand anders umbrochen und stehen jetzt
  im Hausformat, Inhalt unverändert; ein Test prüft, dass jede Regeldatei im Hausformat steht.
  Regelordner der Go-Datei: `<Datenordner>/packages/sorter/rules`, sonst `<Datenordner>/rules`, sonst die beim
  Bauen eingebetteten Regeln (`embed.go`). **Für W8:** Liegen die Regeln danach nicht mehr unter `packages/`,
  `rules.Locate` und `embed.go` anpassen. Ein Kontoname mit `/`, `\` oder `..` wird abgelehnt (Node prüft das
  nicht).
  Paket `internal/sorter`: `PlanAccount`, `Apply` (Protokoll `moves.jsonl` wie Node), `ListRuns`,
  `ResolveFolders`, `StateDir` gegen die Schnittstelle `sorter.Client`; `plan.test` und der planAccount-Teil von
  `content.test` sind portiert (Fake-Client). **Für W4/W6:** `sorter.Client` mit go-imap umsetzen
  (`FetchBodies` mit dem Mail-Parser aus W4, BODY.PEEK, Pakete, Fehler zählen); die Tests von
  `fetchBodyTexts` und `bodyTextFromSource` aus `content.test` gehören dorthin. `rulesFingerprint` (für das
  Nachsortieren, W7) ist noch nicht portiert.
- [x] **W4:** Mail-Parsing in Go (geplant mit enmime, siehe Stand). Ein Go-Paket ersetzt mailparser überall (Sorter-Body und IMAP,
  Backup-Index, Nachsortieren, Suche). Vergleichslauf gegen mailparser über die echten `.eml` im Backup: Header,
  Text, Anhänge, und je Mail die getroffene Regel. Abweichungen werden behoben oder im Plan als bewusst
  festgehalten. **Erst danach geht es mit W5–W7 weiter.**
  **Stand W4:** Paket `internal/mailparse` statt enmime. enmime zerlegt Mails anders als mailparser (Trenner mit
  Leerraum dahinter, Base64 mit Fehlern wird verworfen statt so weit wie möglich gelesen, Zeichensatz geraten statt
  angegeben, eingebettete Mails nicht zerlegt), und gleich verhalten heißt hier, dieselben Regeln wie mailparser.
  Deshalb ist der ganze Weg von mailparser nachgebaut, in den Versionen, die mailparser 3.9.46 selbst lädt
  (`node_modules/mailparser/node_modules`: mailsplit 5.4.26, libmime 5.5.1, libqp 3.0.1, libbase64 1.4.1):
  Zerlegen (`split.go`), Kopfzeilen, kodierte Wörter, RFC 2231 (`header.go`), Adressen wie nodemailer/addressparser
  (`address.go`), Datum wie `new Date()` in V8 (`date.go`, ungültig = aktuelle Zeit wie mailparser), Zeichensätze
  wie libmime/iconv-lite (Einbyte-Tabellen aus iconv-lite erzeugt, Mehrbyte über `golang.org/x/text`), Text und
  HTML wie `getTextContent`, Anhänge (`mail.go`). HTML zu Text wie html-to-text 10 samt Nachbau von htmlparser2
  und dessen Entitäten (`internal/mailparse/htmltext`). Tabellen erzeugt `internal/mailparse/testdata/gen.mjs`.
  Aufrufer: `mailparse.Parse` (simpleParser), `BodyText` (bodyTextFromSource), `ReadMailHead`, `ReadMailBody`,
  `HeadMessage` (resort.js, liefert `rules.Message`), `search.ExtractRecord` (parse.js).
  Vergleich: `MAIL_TOOLS_REAL_DATA=1 go test -run TestCompareRealMails ./internal/mailparse` (Node-Ergebnis mit
  `MAIL_TOOLS_MAILCMP=<ordner>` zwischenspeichern). Über alle 71.955 `.eml` im Backup: **keine Abweichung**, weder bei
  Kopfzeilen, Adressen, Datum, Text (Byte für Byte, auch Leerraum), HTML, Anhängen (Inhalt per SHA-1), dem
  Datensatz der Suche, Kopf und Text für die Inhaltsregeln noch bei der getroffenen Regel (beide Durchgänge).
  Ohne echte Daten vergleicht `TestCompareCases` 16 erfundene Sonderfälle mit Node.
  **Bewusst nicht nachgebaut** (kein heutiger Aufrufer braucht es, kommt im Backup nicht vor): `textAsHtml` und
  `textToHtml` mit linkify (nur die `.md` von W7 nutzt sie als Rückfall; mailparser-Option skipTextToHtml gilt in Go
  immer), die `list`-Zusammenfassung der List-*-Kopfzeilen (Aufrufer lesen sie roh), UTF-7/UTF-32, `partId` und
  Prüfsummen der Anhänge. Bei mehrfachen To/Cc liefert mailparser eine Liste ohne `value`; `AddressList.Lists`
  bildet das ab. **Für W6:** `FetchBodies` ruft `mailparse.BodyText(quelle[:maxBytes], rules.BodyMaxChars)`;
  die Tests von `fetchBodyTexts` aus `content.test` gehören zu W6. **Für W7:** `Parse` ohne `SkipImageLinks` ersetzt
  cid:-Verweise durch data:-URLs wie simpleParser; `Headers.String("x-spam")` wie `${headers.get('x-spam')}`.
- [x] **W5:** Suche. SQLite mit FTS5 über modernc.org/sqlite, Schema wie heute, `SCHEMA_VERSION` von 1 auf
  2 (der Index wird beim ersten Go-Start einmal neu aufgebaut). `fold.js` exakt, `fuzzy.js` und die strenge
  Teilfolge aus dem fuzzysort-Fork, Ordnerbaum über Konten, Spam-Ausblendung, HTML-Vorschau mit bluemonday
  (Regeln 1:1 aus sanitize-html), `.eml`-Download, „Im Explorer zeigen“, Index aufbauen und aktualisieren
  als abbrechbarer Job. `fold.test`, `fuzzy.test` und `search.test` portieren, dazu ein Vergleich der
  Trefferlisten gegen Node für eine feste Liste von Suchbegriffen.
  **Stand W5:** Paket `internal/search`: `fold.go` (Faltung, einfache Form, `alt`, `FoldWithMap` in UTF-16-Positionen),
  `query.go` (Anfrage, FTS-Ausdruck, Hervorhebung, Ausschnitt in UTF-16-Positionen), `fuzzysort.go` (Nachbau von
  `prepare` und `go` mit `allowTypo: false` samt Prioritaetswarteschlange, damit Gleichstaende gleich ausgehen),
  `fuzzy.go` (Stufen 1–6), `folders.go` (Spam/Papierkorb, Ordnerbaum; `localeCompare` ueber `golang.org/x/text/collate`),
  `db.go`, `indexer.go` (Goroutinen statt Kindprozess und worker_threads; Lesen und Falten parallel zum Schreiben, rund
  2 bis 5½ Minuten fuer 71.955 Mails je nach Plattencache, Node beim ersten Lauf 7), `search.go` (Suchdienst, Index-Job mit Abbruch und Tausch der Nebendatei),
  `message.go` (Vorschau). Routen in `internal/server/suche.go`, alle wie in Node. `highlight` aus `fuzzy.js` ist nicht
  portiert (kein Aufrufer). Sperre gegen Backup und Nachsortieren: `indexBelegt`/`sucheBlockiert` stehen bereit, die
  Gegenseite kommt mit W7.
  Vorschau: bluemonday bereinigt; die Umformungen von sanitize-html (`transformTags`: rel/target an Links, cid- und
  Remote-Bilder, unerlaubte Schemata, CSS entschaerfen) macht vorher ein eigener Durchgang ueber dieselben Tokens
  (`golang.org/x/net/html`). Das HTML ist sicher wie vorher, aber nicht Byte fuer Byte gleich (z. B. `<br/>` statt
  `<br />`, Inline-CSS unveraendert statt von postcss neu geschrieben); die Zahl blockierter Bilder zaehlt CSS-Verweise nur
  in Stil-Angaben, nicht im Text.
  Vergleich mit Node (`go test -run CompareSearch ./internal/search`, ueber das echte Backup mit `MAIL_TOOLS_REAL_DATA=1`):
  Node baut einen Index, Node und Go suchen darin (Go in einer Kopie mit Version 2); Go baut einen eigenen, Tabelle
  `docs` samt Texten, Ordnern und Kennzeichen muss gleich sein, und Node und Go suchen auch darin. Ueber alle 71.955 Mails
  und rund 540 Suchen (Volltext, unscharf, Filter, Ordnerbaum, boese Eingaben): **keine Abweichung**. Ausgenommen ist
  nur das Datum von Mails mit ungueltigem Datum (mailparser nimmt dann die Zeit des Lesens). Zwischen dem Node- und dem
  Go-Index unterscheidet sich die Reihenfolge nur bei Gleichstand (gleiche Relevanz bzw. gleiche Stunde), weil dort die
  Kennung entscheidet und jeder Indexer sie in seiner Lesereihenfolge vergibt.
  **Zum Nebeneinander bis W8:** Node schreibt Version 1, Go Version 2; wer nach dem jeweils anderen sucht, baut den Index
  einmal neu auf (einige Minuten).
- [x] **W6:** IMAP und Sorter. go-imap v1 oder v2 (Worker entscheidet und begründet es hier). Verbindung
  testen, Ordner anlegen und auflösen (`folderPaths`), Lauf als Dry-Run, Apply, Undo, Liste der Läufe im
  bisherigen `state/`-Format, Befehle `sort` und `undo`, alle Sorter-Routen. Abbruch mitten im Job und
  Timeouts. Prüfung gegen ein echtes Konto im Dry-Run: dieselben Verschiebungen wie Node.
  **Entscheidung: go-imap v2** (`v2.0.0-beta.8`, fest in `go.mod`). Gründe: v1 wird nicht mehr weiterentwickelt, v2
  schon; v2 verschiebt mit MOVE und fällt ohne MOVE selbst auf COPY, STORE, EXPUNGE zurück (v1 braucht dafür
  Zusatzpakete); `Close` beendet einen laufenden Befehl sicher aus einer anderen Goroutine (Grundlage für Abbruch
  und Zeitlimit); v2 bringt einen IMAP-Server im Speicher mit, gegen den die Tests laufen. Das Beta-Risiko ist klein:
  go-imap steckt nur in `internal/imapx` und `internal/sorter/imap.go`, eine API-Änderung bleibt dort.
  **Stand W6:** `internal/imapx`: Verbindung (993 TLS, 143 STARTTLS, unverschlüsselt nur zu 127.0.0.1/localhost auf
  anderen Ports, wie imapflow), Zeitlimits wie imapflow (Verbindung 90 s, Begrüßung 16 s, Funkstille 5 min; der
  Verbindungstest 15/15/30 s), Abbruch über `context` (lesende Befehle sofort, verändernde laufen zu Ende),
  `Fehlertext` wie `imapFehlertext`, `TestConnection`. `internal/sorter/imap.go`: `sorter.Client` mit go-imap, Umschlag
  und Kopfzeilen wie imapflow (Namen ohne Anführungszeichen, Gruppen, Message-ID roh mit `<>` aus der Kopfzeile,
  kodierte Wörter mit den Zeichensätzen aus `mailparse`), Text per `mailparse.BodyText`, Probelauf mit EXAMINE.
  `sorter.SortAccount`, `UndoRun`, `LoadAccount` (IMAP_PASSWORD, Tresor, sonst Abfrage). Apply verschiebt in Paketen
  zu 200 und protokolliert jedes sofort (`moves.jsonl`, `undone.jsonl` wie Node). Server: alle Sorter-Routen als
  Aufgabe mit Sperre, Verbindungstest der Konten. Befehle `mail-tools sort` (`--account --apply --limit --since
  --top --watch`) und `mail-tools undo --account --run`.
  **Bewusst anders als Node:** Abbrechen wirkt sofort (Node: nach dem laufenden Konto); ein abgebrochener Probelauf
  hat keine Vorschau, ein abgebrochenes Anwenden meldet, was schon verschoben ist (rückgängig machbar). Markierte
  Mails werden unabhängig von der Schreibweise des Flags erkannt. Go schaltet weder UTF8=ACCEPT noch IMAP4rev2 ein
  (Ordnernamen kommen in UTF-7 und werden dekodiert, also gleich). Das Datum der Mail parst go-imap (keine Regel
  nutzt es).
  **Prüfung:** `go test ./internal/sorter` lässt Node (`planAccount`, `applyPlan`, `undoRun` mit imapflow) und Go auf
  je einem gleich befüllten Testserver mit allen 142 Beispielmails laufen: Plan (mit und ohne Limit), Ergebnis,
  `moves.jsonl`, `undone.jsonl` und die Ordner danach sind gleich; dazu kodierte Wörter gegen libmime. Echte Konten
  (`MAIL_TOOLS_REAL_DATA=1 MAIL_TOOLS_HOME=<Datenordner> go test -run TestCompareRealAccount ./internal/sorter`, liest
  nur): Drei von vier ergeben dieselben Verschiebungen,
  eins bei Strato nicht: Dort liest Node keine einzige Mail, weil imapflow 1.7.8 IMAP4rev2 einschaltet
  und der Server danach auf jede Suche leer antwortet; Go liest alle (257 Verschiebungen). Eigene Karte für Node
  vorgeschlagen.
  **Für W7:** `imapx.Dial`, `Conn.Do` (Zeitlimit und Abbruch) und `Conn.Select` nutzen; Tests gegen
  `internal/imapx/imaptest` (Server im Speicher, `Proxy` mit `Freeze` für Zeitlimit und Abbruch).
- [x] **W7:** Backup. Mails holen (Duplikate über Message-ID, Gmail: Sammelordner zuletzt, kein Löschen vom
  Server), `.eml` und Markdown mit html-to-markdown, externe Bilder nach `assets/`, ZIP, `backup-index`,
  Zustandsdatei wie heute, Löschen vom Server (12/24/36 Monate), Nachsortieren nach Regeln, alle
  Backup-Routen. `backup-index.test`, `imap-client.test`, `resort.test` und `service.test` portieren.
  Alte `.md` bleiben unangetastet, neue Mails bekommen Go-Markdown.
  **Stand W7:** Paket `internal/backup`: `index.go` (Duplikat-Index, Schlüssel wie `keyFromHead` samt latin1 und
  Ersatzschlüssel, Neuaufbau mit 8 Goroutinen und `.tmp`), `save.go` (Ordnername wie `_saveIfNotExist`, auch das
  Datum aus UTC mit lokaler Uhrzeit und `--` für Zeichen außerhalb der BMP; ZIP), `markdown.go`, `imap.go` (Client
  über `imapx`: Ordner per Pfad, `\Noselect` übersprungen, `\All` zuletzt, `\Flagged`/`\Important` davor; UID SEARCH,
  UID FETCH `BODY.PEEK[]` in Paketen zu 50 mit EXAMINE, Mails bleiben ungelesen; Löschen mit `\Deleted` und
  UID EXPUNGE bzw. EXPUNGE in Paketen zu 200), `fetch.go` (`fetchAndBackupEmail`), `service.go` (Zustand, Zeitraum,
  Lauf über mehrere Konten mit Abbruch, Gmail-Sperre fürs Löschen), `resort.go` (Plan, Anwenden, Rückgängig, Läufe,
  Fingerabdruck). Routen in `internal/server/backup.go`, Sperren gegenseitig mit Sortieren, Konten und Suche wie in
  Node. Der Fingerabdruck der Regeln schließt wie in Node `folders.js` ein (eingebettet über `embed.go`,
  `mailtools.FoldersJS`). **Für W8:** `folders.js` muss dafür bleiben (oder dieselben Bytes woanders), sonst meldet
  das Nachsortieren einmal „Regeln geändert“.
  **Bewusst anders als Node:** Markdown mit html-to-markdown; Mails ohne HTML bekommen den Text unverändert (Node:
  `textAsHtml` durch turndown); Anhänge als `[Dateiname](cid)` statt `[undefined](cid)`; Bilder nur über http(s), mit
  20 s Zeitlimit, 25 MB Grenze und vier gleichzeitig; ein Bild, das nicht lädt, behält seine Adresse (Node fiel dann
  für die ganze Mail auf den Text zurück); lokale Pfade aus der Mail werden nie gelesen. Keine leere ZIP, wenn kein
  Anhang einen Dateinamen hat. Ein IMAP-Ordnername, der aus dem Kontoordner führen würde (`..`), wird nicht gesichert.
  `\Important` (Gmail „Wichtig“) zählt wie `\Flagged` (imapflow kennt das Attribut nicht, dort stand „Wichtig“ vorn).
  Abbrechen wirkt sofort, auch mitten im Abruf. Kommandozeile für das Backup gibt es nicht (Plan: nur Oberfläche).
  **Prüfung:** Die vier Node-Tests sind portiert (`index_test`, `imap_test`, `resort_test`, `service_test`), dazu eine
  Sicherung gegen den IMAP-Server im Speicher (holen, Duplikat, Markdown mit Bild, ungelesen, Löschen, Abbruch bei
  schweigendem Server) und die API (`internal/server/backup_test.go`). Vergleich mit Node (`compare_test.go`):
  Schlüssel, Ordner und Dateien einer gesicherten Mail (`.eml` Byte für Byte, Namen in der ZIP), Zustand
  (`nextState` Byte für Byte), Zeitraum, Löschgrenze, Fingerabdruck, Indexaufbau und Nachsortieren über alle 142
  Beispielmails (Plan, Ergebnis, Baum, `sortlog`/`sortmap`/`sortundone`, Rückgängig, Läufe): gleich. Über das echte
  Backup (`MAIL_TOOLS_REAL_DATA=1 MAIL_TOOLS_HOME=<Datenordner> go test -run CompareReal ./internal/backup`, nur
  lesend): Schlüssel aller 71.955 `.eml` gleich, Plan des Nachsortierens für alle vier Konten gleich.
- [x] **W8:** Umschalten. Die Go-Datei wird die App: Node, `package.json`-Workspaces und `launcher/`
  entfernen, `packages/*` außer `packages/ui/public` löschen (Oberfläche vorher an ihren endgültigen Ort,
  falls das Einbetten das verlangt). `docs/program.md`, `CLAUDE.md` und `sorter/CLAUDE.md` auf Go umschreiben. Einmal
  mit den echten Daten im Repo-Ordner starten: Konten, Tresor (Hello), Suche nach Neuaufbau, ein Backup,
  ein Sortier-Dry-Run.
  **Stand W8:** Node-Code, `package.json`, `package-lock.json` und `launcher/` sind weg; von `packages/` bleibt nur
  `packages/ui/public` (Einbetten verlangt keinen anderen Ort). Regeln liegen in `rules/` (`rules.Locate` nimmt nur noch
  `<Datenordner>/rules`, sonst die eingebetteten), Schema `rules.schema.json` im Wurzelordner (die `$schema`-Verweise der
  Regeldateien bleiben gleich), Beispielfaelle `rules/fixtures.json`, Anleitung `rules/CLAUDE.md` (bisher `sorter/CLAUDE.md`),
  dazu ein kurzes `CLAUDE.md` im Wurzelordner. `hello-key.ps1` bettet `internal/vault` selbst ein. `folders.js` gibt es nicht
  mehr: `rules.FoldersJS()` erzeugt denselben Text aus `Folders` (LF wie im Git; so lag die Datei im Repo-Ordner), der
  Fingerabdruck des Nachsortierens ist fuer die echten Regeln gleich dem von Node. `cmd/build` baut nach `dist/` (Windows
  rund 16 MB). Bisherige Ablageorte im Repo-Ordner (`packages/backup/*.env`, `packages/sorter/state/`) gelten weiter, solange
  es sie gibt (nicht im Git, bleiben beim Umschalten liegen).
  Tests: Die Vergleiche gegen Node sind entfernt. Die mit festen Eingaben laufen weiter gegen einmal festgehaltene
  Node-Ergebnisse (`internal/nodegold`, `testdata/node-*.json`: html-to-text, 16 Sonderfaelle von mailparser, Faltung und
  Ladefehler der Regeln, Funktionen der Suche, `JSON.stringify`/`Number`/`String`); der Ablauf Plan, Verschieben,
  Rueckgaengig mit allen Beispielmails laeuft in Go allein (`TestBeispielmailsIMAP`). Weggefallen: der Schema-Test mit ajv
  (Schema und Loader muessen von Hand zusammenpassen) und die Vergleiche ueber echte Daten.
  Lauf mit den echten Daten (Datei aus dem Branch, `MAIL_TOOLS_HOME` = Repo-Ordner): vier Konten und Tresor
  (Hello, eine Abfrage) gelesen, Verbindungstest ok, Sortier-Probelauf ueber alle vier Konten (314 Mails wuerden verschoben), Backup von zwei Konten
  (alle Mails) ohne Loeschen, Suchindex der Node-Fassung neu aufgebaut (71.990 Mails in 553 s),
  Suche ok. Offen als eigene Karte: ein zweiter Start oeffnet keine laufende Instanz (der alte Starter tat das).

---

## Entscheidungen

- Erst der Starter mit eingebettetem Node (Vorgängerkarte), die Go-Portierung als eigenes Projekt.
- Kommandozeile nur `check`, `sort`, `undo`.
  **Since 2026-12-27** also `rules`, which checks a rule folder.
- Regelformat R4: JSON mit `note`. Verworfen sind goja (lässt sich nicht zurückschreiben, Interpreter als
  Fehlerquelle), YAML (unintuitiv, Einrückungsfehler), JSONC (Kommentare beim Zurückschreiben aufwendig) und
  Go-Code (jede Regel ein Build).
- Der Regel-Editor in der Oberfläche kommt erst nach der Portierung.
  **Done since 2026-12-26** ([overhaul plan](overhaul-plan.md)); since 2026-12-27 it changes every rule ([assistant plan](assistant-plan.md)).
- Gesetzt, überstimmbar: Beim ersten Go-Start wird der Suchindex einmal neu aufgebaut. Alte `.md` bleiben,
  neue Mails bekommen Go-Markdown. Der Tresor bleibt kompatibel.
- Mail-Parsing: Nachbau von mailparser statt enmime (W4), damit Text und Regeltreffer gleich bleiben.
- IMAP: go-imap v2 (W6, Begründung dort).

## Risiken

1. **Text aus HTML** (W4): betrifft Inhaltsregeln und Suche. Erledigt: Vergleichslauf über das echte Backup ohne Abweichung.
2. **IMAP- und Gmail-Sonderfälle** (W6, W7), dazu go-imap v2 als Beta.
3. **HTML-Bereinigung** der Vorschau (W5): sicherheitsrelevant, Tests übernehmen.
4. **Faltung** in Suche und Regeln (W3, W5): muss exakt gleich arbeiten, sonst ändern sich Treffer.
5. **Regex-Semantik** (W3): regexp2 im ECMAScript-Modus, Vergleich über alle Fixtures.

## Aufwand (Schätzung)

Rund 4.000 Zeilen Go und 2.000 Zeilen Tests in 8 Paketen, je etwa eine Worker-Sitzung; W6 und W7 sind die
größten, W2 das kleinste.

## Danach

Eigene Karte: Regeln in der Oberfläche bearbeiten (nutzt das verlustfreie Zurückschreiben aus W3).
