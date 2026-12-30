# Suche

Schnelle Volltextsuche mit Vorschau in den gesicherten Mails des Backups, über alle Konten und Ordner.
Sie steckt unter „Mail-Archiv“ (`internal/search`, Routen in `internal/server/suche.go`). Mailserver werden nie angefragt, Mail-Dateien nur gelesen.
„Mails auswählen“ ticks mails (click or space; ticks stay while searching on) to put them back on the mail server, see “Restore to the server” in [`backup.md`](backup.md).

Tests: `go test ./internal/search` (Fixture-Mails im Temp-Ordner).

## Aufbau

| Datei | Aufgabe |
|---|---|
| `doc.go` | Paketbeschreibung |
| `db.go` | SQLite-Datei (modernc.org/sqlite, reines Go mit FTS5): Schema, `SchemaVersion`, Meta-Werte, Pfad des Index |
| `indexer.go` | `RunIndex`: Baum durchlaufen, vergleichen, parsen, in Paketen schreiben; Nebendatei beim Neuaufbau |
| `record.go` | Datensatz einer `.eml` für den Index (Kopfzeilen, Empfänger, Text) |
| `search.go` | Suchdienst: Status, Suche, Facetten, Vorschau, `.eml`, „Ordner zeigen“, Index-Job mit Abbruch und Tausch der Nebendatei |
| `query.go` | Nutzereingabe → sichere FTS5-Anfrage, Hervorhebung als Segmente, Ausschnitte |
| `fold.go` | Deutsche Normalisierung `Fold`, einfache Form `Collapse`, Spalte `alt` |
| `fuzzy.go` | unscharfe Suche in Stufen (exakt, Präfix, Teilstring, Tippfehler, strenge Teilfolge) über Betreff, Absender, Empfänger, Dateinamen, Ordner |
| `fuzzysort.go` | Nachbau der Teilfolge aus dem fuzzysort-Fork (`prepare`, `go` ohne Tippfehler, gleiche Reihenfolge bei Gleichstand) |
| `folders.go` | `IsSpamFolder`, `IsTrashFolder`, zusammengeführter Ordnerbaum über Konten (`FolderKey`, `MergeFolders`) |
| `message.go` | Vorschau: `.eml` parsen, HTML bereinigen (bluemonday), Pfadschutz, CSP |
| `attachments.go` | The attachments of an open mail: what the browser shows or downloads, and their ZIP in the backup |
| `files.go` | Attachments: their names, whose text is read, reading it, states and counts |
| `authnote.go` | Whether the own mail provider confirms a sender, one rule per provider |
| `learn.go`, `places.go` | Learns where any other provider puts its note, and the file that keeps the places |
| `judge.go` | Where a mail comes from: the provider's note, else the kept result of the own check. The checking for sorting and the index |
| `sendercheck.go` | The step after the index: learning from the backup, self-test of the mailboxes, new mails nobody has checked yet |
| `whochecks.go` | Who checks the senders of an account, for the assistant and the list of accounts |
| `oldsenders.go` | The check of the old mails in the background, once each |
| `senders.go` | What a note says in words, for preview and sorting; whom the owner knows |
| `unsub.go` | What a mail offers for unsubscribing, and whether a one-click request may be sent for it |
| `newsletters.go` | Senders of newsletters for the page „Newsletter“, and the link of one of them |

Indexiert wird in Goroutinen im Server-Prozess (Kindprozesse gibt es nur für den Text der Anhänge, siehe „Attachments“). Lesen und Falten laufen parallel
(Kerne − 1, höchstens 6 Goroutinen), geschrieben wird gleichzeitig auf einer Verbindung in Paketen.
Abfragen laufen lesend (`query_only`) gegen dieselbe SQLite-Datei (WAL-Modus).

## Index

Datei `<Backup-Ordner>/search-index.sqlite` (Backup-Ordner siehe `docs/backup.md`), überschreibbar mit `MAIL_SEARCH_INDEX`.
Die Datei kann jederzeit gelöscht werden; „Index aufbauen“ legt sie neu an.

- `docs(id, account, folder, dir, eml, msgid, subject, sender_name, sender_addr, recipients, date_ts, has_att, size, mtime, spam, trash, note, unsub)`:
  `folder` ist der Mailordnerpfad relativ zum Konto (mit `/`), `dir` der Mail-Ordner, `eml` die Datei (alles relativ zu `<Backup-Ordner>/<konto>/`).
  `note`: where the mail comes from (0 nothing known, 1 confirmed by the mail provider or the own check, 2 the provider's check failed).
  `unsub`: how the mail lets one unsubscribe (0 not at all, 1 only by mail, 2 on a page, 3 with one request), see “Newsletters”.
  Both come from the mail, the kept results of the own check (`sender-checks.jsonl`) and the learned places (`sender-notes.json`), so an index built anew loses nothing.
  `meta` says with which places the notes of an account were entered (`sender-notes:<account>`); if others count now, they are entered again.
- `files(doc, nr, name, kind, state, body)`: every attachment with its name, how its text is read (`kind`, `filetext.Kind`; 0: not at all), its state (`fileOpen` … in `files.go`)
  and, if read, its text. Images shown in the text of an HTML mail (`embedded`) are no attachments here, as in the preview.
- `bodies(id, body)`: Text der Mail (Whitespace zusammengezogen, höchstens 30.000 Zeichen; HTML-Mails ohne Textteil werden zu Text reduziert). Nur für Ausschnitte.
- `fts` (FTS5, `tokenize='unicode61 remove_diacritics 2'`, `prefix='2 3'`, contentless mit `contentless_delete=1`, `rowid = docs.id`)
  über `subject, sender, recipients, body` (gefaltet, siehe unten) und eine Zusatzspalte `alt` mit den einfachen Formen von Umlaut-Wörtern, dazu `att` mit dem Text der Anhänge und `files` mit ihren Namen.
- `folders(fid, account, folder)` und `dm(id, fid, flags, date_ts)`: schmale Schattentabelle für schnelle Filter, Zählung und Facetten
  (`flags`: 1 Spam, 2 Papierkorb, 4 Anhang).
- `old_checks(id, again)`: old mails whose sender was checked (“Where a mail comes from”); `again` 0 means done with, else the time (ms) from which on to look again.
- `meta`: `schema_version`, `last_update_at`, `last_duration_ms`, `last_errors`, `last_stats`, `generation`.
  Passt `schema_version` nicht zu `SchemaVersion` in `db.go` (heute 5; ein Index der Node-Fassung hat 1), sucht die Suche nicht darin und „Index aktualisieren“ baut neu auf.
  The server starts that rebuild by itself right after the program starts (`RebuildOldIndex` in `internal/server/indexauto.go`).

**Aktualisieren** (Standard): Konten = Unterordner des Backup-Ordners mit gültigem Kontonamen (versteckte wie `.obsidian` nicht).
Bekannte Mail-Ordner werden nur per `stat` auf ihre `.eml` geprüft (Pfad, mtime, Größe), unbekannte gelesen.
Nur Neue und Geänderte werden geparst. Verschwundene werden entfernt. Verschobene (Nachsortieren) erkennt der Indexer
an Message-ID plus Größe und trägt nur den neuen Ort ein, der Text bleibt. Geschrieben wird in Transaktionen zu je 200 Mails.
Defekte Mails werden übersprungen und gezählt (bis zu 20 Beispiele in `last_stats`).

**Mails that are only in the second copy** (`cold.go`, see „Hot and cold“ in [`backup.md`](backup.md)) stay in the index. Their size and date come
from the backup's records, so an update does not need the copy. Only a mail not indexed yet (or all of them, when the index is built anew) is read
from there; while the copy is out of reach, they count as one error, and the next update adds them.

**Neu aufbauen** („Index neu aufbauen“): in eine Nebendatei `<index>.neu`. Erst wenn sie fertig ist, ersetzt sie den alten Index; bis dahin sucht die Suche im alten.
Abbrechen verwirft die Nebendatei. Beim allerersten Aufbau wird direkt in die Datei geschrieben (Ergebnisse erscheinen nach und nach;
ein Abbruch hinterlässt einen gültigen Teil-Index, „Index aktualisieren“ macht weiter).

**Veraltet**: Der Status meldet `veraltet`, wenn nach der letzten Aktualisierung ein Backup-Lauf Mails gesichert hat
(`<konto>_state.json`), nachsortiert wurde (`<konto>_sortlog.jsonl`) oder neue Konten im Backup-Ordner liegen. Das ist nur ein Hinweis; nach einem Lauf folgt die Aktualisierung von selbst.

**Von selbst** (`internal/server/indexauto.go`): Nach jeder Sicherung, jedem Nachsortieren und dessen Rückgängigmachen startet der Server
„Aktualisieren“, gleich ob der Lauf aus Oberfläche, Tray-Menü oder Zeitplan kam; gibt es noch keinen Index, baut er ihn dabei auf. Eine Sicherung,
die abbrach oder mit Fehler endete, zählt mit, wenn sie Mails gesichert hat. Die Seite „Mail-Archiv“ fragt den Status ab, solange sie offen ist, und
wiederholt die Suche, wenn der Index neue Mails hat. Bricht der Nutzer die Aktualisierung ab oder scheitert sie, folgt die nächste nach dem nächsten Lauf.

**Sperren**: Index-Job und Backup-Lauf bzw. Nachsortieren (Anwenden, Rückgängig) laufen nie gleichzeitig. Ein von Hand gestarteter Index-Job
geht vor (HTTP 409 mit Text). Einer, den der Server selbst gestartet hat, macht dem Lauf Platz: er wird abgebrochen (Gelesenes bleibt im Index) und
startet nach dem Lauf erneut. Ein Neustart auf eine neue Fassung wartet, bis die Aktualisierung fertig ist.

## Attachments

**Names** of all attachments can be searched, whoever sent them, also in spam and trash (which the search leaves out or not as ever). They are in the index with
the mail itself, so they are found before any file is read. A name is split into words at everything that is no letter or digit: „Kursplan_Herbst-2026.xlsx“ is found by
„herbst“, „kursplan 2026“ and „xlsx“.

**Whose text is read.** Only that of attachments from

- the owner's own sent mails (folders that count as „Gesendet“),
- confirmed senders (`note` = 1),
- people the owner has written to (recipients of the sent folders of all accounts), unless the provider's check of that mail failed
  (`note` = 2).

Never those in spam or trash. Every update decides anew: an attachment moved out of spam is read then, one moved into it loses its text, and the
first mail to somebody makes the text of what they sent earlier searchable.

**Which kinds** (`filetext/kind.go`, by the ending, else the type):

| Kind | Files | Text |
|---|---|---|
| PDF | `.pdf` | its text; pages with fewer than 20 letters are drawn at 200 dpi and go to text recognition |
| Office | `.docx`, `.xlsx`, `.pptx` and their variants, OpenDocument (`.odt`, `.ods`, `.odp` …) | from the XML in the zip, at most 100 MB unpacked |
| Text | `.txt`, `.csv`, `.tsv`, `.md` | as it is (UTF-8, UTF-16, else Windows-1252) |
| Image | `.jpg`, `.png`, `.gif`, `.bmp`, `.tif`, `.webp` | text recognition, turned as the camera says |

Of everything else (`.zip`, the old `.doc` and `.xls`, `.heic` …) only the name counts.

**Text recognition** is the one the system brings along; it reads print, hardly any handwriting.

- **Windows** (`Windows.Media.Ocr`, `ocr_windows.go`, called through COM without cgo): offline, about 40 ms per page, in the languages set up in Windows. Capital umlauts
  sometimes lose their dots („Olleitung“); „Ölleitung“ finds them all the same.
- **macOS** (Vision, `VNRecognizeTextRequest`, `ocr_darwin.go`, called without cgo through `purego`): offline, always in German and English. Small capital umlauts sometimes lose
  their dots here, too. Checked on 2026-12-29 on two virtual Macs of GitHub, also in the sealed app: 0.4 to 1.6 s per page with an Apple processor (macOS 26), 1 to 3 s with an Intel one
  (macOS 15). Of a long scan, slow Macs therefore read only the first pages (`softLimit`, 20 s per file).
- **OCRia-nano-1.5** was considered for the Mac and left out: on the same six pages it read as well (all words, Vision 511 of 515) and was up to twice as fast, but it is a download of
  100 MB with the ONNX Runtime, has no binding for Go, and its licence limits who may use it for what.

**Whose note counts.** The provider's note is an `Authentication-Results` header. A sender can write one into the mail too, with any
name in it. Servers put their lines on top of what they receive, so only the place proves who wrote it. The rules in `authnote.go` were
read off the headers of the 82,749 mails in the backup (December 2026):

| Provider | IMAP server | A note counts if it … |
|---|---|---|
| Netcup | `*.netcup.net` | bears the server's short name (`mx2f44`) and stands above or directly after the topmost `Received` line, which must be `by` that server. Directly after it only from April 2021 on: before, 405 mails came in without a note, and a forged one would have stood in the gap. And never after an inner line (below). |
| Strato | `*.strato.de` | bears `strato.com` and stands above the topmost `Received` line, which must be `by smtpin.rzone.de`. One note or several. |
| Gmail | `imap.gmail.com` | bears `mx.google.com` and directly follows the second `Received` line (`by mx.google.com`; only `Received-SPF` in between), below the one of an internal server given by its IP address. Notes of `mr.google.com` (mails Gmail fetched from another mailbox) do not count. |

For any other provider the place is learned (“Learning the place”, below). Where no note counts, the own check decides (“Where a mail comes from”).
A mail counts as confirmed if the note says `dkim=pass` for the organisational domain of the `From` address, or `dmarc=pass` for it. It counts
as failed if any of the provider's notes has a failed DKIM, DMARC or SPF check. Confirmed means the domain is genuine, not that the file
is harmless, hence the limits.

**Inner lines at Netcup.** The server notes something only about mails that reach it over the network. One written on the server itself has no note, so one
directly after its line would be the sender's and does not count (`hopOf`, as in the learned rule). The mails since April 2021 whose topmost line is by the
own server (four mailboxes, 2026-12-27):

| Topmost line | Mails | With a note |
|---|---|---|
| `by mx… (Postfix, from userid N)`: a script on the server | 122 | 0 |
| `from localhost by mx… with SpamAssassin`: the spam filter | 4,191 | 0 |
| `from` another machine of Netcup: `smtp.netcup.net`, webmail, web hosting, relays | 439 | 439 |
| `from` a machine outside | 46,613 | 46,610 |

Mails from another machine of Netcup therefore go on counting; 91 of them are confirmed. Compared over all 75,745 mails of the four mailboxes, the rule with
and without this condition gives the same result, 33,993 confirmed mails in both. A mail handed over on the server by SMTP (`from … (localhost [127.0.0.1])`)
has not occurred; its note does not count either.

Remaining gap: since April 2021, three mails reached the Netcup mailboxes without any note (September 2026). In such a mail a forged note would
count. The file would then be read, within the limits below.

**How they are read** (`internal/filetext`). A child process (the same exe with `file-text`, no window) gets one file after the other over
stdin and returns plain text. For PDFs, PDFium runs in it as WebAssembly (`go-pdfium`, pure Go) without access to disk or network; scripts, links and
embedded files are not touched. Limits: 25 MB per file, 1 million characters of text, 40 seconds, 1 GB of memory for the process, which may not start
others (a job object on Windows). If a file makes it hang or crash, only that process ends; the file is counted as unreadable and the next one
gets a new process. After three unreadable files in one mail the rest of that mail is passed over. Two processes read side by side, at low priority.

The text is read last (phase `anhaenge`), after the mails themselves can be searched; what was read stays when the run is cancelled.
`files` in the index status counts the attachments whose text could be read (not a zip, say): `{ total, read, partly, recognized, noText, unreadable, tooBig, sender, folder,
open }` (`partly` and `recognized` are part of `read`: very long files, only their beginning; scans and images, by text recognition).

**In the search**, `where` has `datei` for words in a file name, and `fileName` is the name with the most of them, as segments. For words in the text it has `anhang`,
`attachment` names the file, and `fromAttachment` says that the snippet is from it. A name ranks between sender and text (`files` weighs 2), the text of an attachment lower
than the same words in the mail (`att` weighs 0.5). The fuzzy search finds names with typing errors and by parts of words, like subjects; the text of an attachment like that of
the mail: whole words and beginnings of words, no typing errors.

## Where a mail comes from (`judge.go`)

The preview shows it as „Herkunft“, and sorting sets mails aside by it (`internal/sorter/unconfirmed.go`, `docs/program.md` „Unbestätigt“): failed ones always, unconfirmed ones of new senders if the owner wants it. Everything that wants to
know asks a `Judge`: the note of the provider (as above) comes first, good or bad; where none counts, the kept result of Mail-Tools' own check of the DKIM signature
(`internal/sendercheck`). It is read from the mail and the kept results each time, not from the index.

- `confirmed`: the domain in From is genuine. That says nothing about whether the sender is honest: spammers sign their own domains.
- `unconfirmed`: nothing confirms it, because there is no valid signature (`unsigned`), only that of another domain (`foreign`, a mailing service), or, by the own
  check, one that does not fit the mail (`signature`). Normal for museums, authorities and small firms, so alone it never decides anything.
- `failed`: DMARC (`policy`), SPF (`server`) or DKIM (`signature`) failed at the provider. Forwarding and mailing lists cause that too; sorting takes a failed mail
  with a `List-Id` for unconfirmed. The own check never says it.
- `unchecked`: no note, and not checked, or checked too late to say. Such a mail is never set aside.

Rules ask for it with `origin` (`RuleOrigin`, `rules/CLAUDE.md` "Combining signs"); there `unsigned` and `foreign` are values of their own.

**When the own check may say `unconfirmed`.** Confirming a mail is possible at any age. The opposite needs all of this, else the mail is `unchecked`:

- It was new when it was checked: delivered at most 14 days before, by the topmost `Received` line. Without that line, or with a time in the future, it is not new. The
  day of the check is kept, so the word on a mail stays the same as it gets older.
- The DNS gave a clear answer. A missing key counts as not signed; a disturbed DNS is no result, and the next run asks again.
- The signature had not expired between delivery and check. If it had expired before the mail came, that counts as not signed. A signature that expires minutes
  after the delivery therefore stays `unchecked`; a forger gains by it that the mail stays in the inbox like any unchecked one, never that it counts as confirmed.
- **The self-test** of the mailbox went well. Some providers change mails on the way (a line in the text, a word in the subject), and then genuine signatures do not
  fit. The newest signed mail of each of up to 20 domains from the last 30 days is checked: at least 8 of them have to give a clear result, and 80 % have to be valid
  (of unchanged new mails it is over 99 %). Broken ones in mailing lists do not count. Before that is known, nothing is set aside by the own check; it is
  repeated after 7 days by sorting, daily by the step after the index.

If a mail carries only signatures of other domains, those are not checked, so the preview does not name them as the signer.

**Who checks.** Only sorting, the step after the index and the check of old mails ask the DNS; preview, re-sorting, trying out rules and indexing itself read what is kept.

- *Sorting* (`internal/sorter/sendercheck.go`) loads mails whole only if their origin matters for a rule or for „Unbestätigt“, they are new and signed by the sender's
  domain. With the switch „Neue Absender ohne Bestätigung“ off, the headers are enough for „Unbestätigt“: only the provider ever says `failed`. It does not mark them as read. Per run at most 300 mails of up to 5 MB, and 20 seconds for all checks together; the rest is `unchecked` this time.
- *The step after the index* (`sendercheck.go`, phase `absender`) checks the other new mails from the backup, for the text of attachments and the newsletters, and enters `note`
  and `unsub`. At most 2 minutes per update and 25 MB per mail; the next update goes on. Of the spam it takes only newsletters whose sender also has some outside.
- *The check of old mails* (`oldsenders.go`), see below.

**Old mails** are checked once, in the background, as soon as an update of the index is done: those outside spam and trash without a note that counts and without a
kept result, the newest first.

- It only ever confirms. Every clear answer is remembered, a missing key too, but the mail then stays `unchecked`. For that to hold by every clock and time zone, it takes
  mails from 16 days on, not from 14. Confirmed mails get `note` and `unsub` at once (at the latest after 20 seconds), their attachments are read by the next update.
- What is done is in the table `old_checks`, so a run goes on where the last one stopped. In an index built anew all mails are looked at again, without asking the DNS again; so are those
  of an account once other learned places count there.
- A key the DNS does not tell is asked for again a day later. After five such keys in a row the whole DNS counts as out of reach: the run ends, and goes on after an hour at
  the earliest.
- It makes way for whatever changes the backup or the index (`PauseOld`, `ResumeOld`) and holds up neither a backup nor a restart. „Abbrechen“ stops it until the next update of the
  index. After a restart, and every ten minutes if something is left, it goes on by itself.
- Mails that are only in the second copy wait while that is out of reach.
- The page „Mail-Archiv“ shows it under „Stand …“ beside the field (`old` in the status), without a progress block.

In the owner's backup it took two minutes and confirmed 2,342 of 8,110 mails (2026-12-27). The measurement before had 2,586: it also counted the folder „Deleted Messages“, which is trash
here (137), and signatures that are valid but for their date (102).

`Service.Senders` tells who is new: not written to, and no mail older than 30 days in a folder of one's own. For freemail only the address counts, else the
registrable domain. It returns nothing where the index cannot know (no backup of the account, no sent mail).

## Learning the place (`learn.go`)

At a provider that `authnote.go` does not know, Mail-Tools finds out from the mails where the provider puts its note. From then on that note counts as those of the
three do. `sender-notes.json` in the data folder keeps, per mailbox (a hash, no address), the result and the places with name, server and days.

**What a place is.** The provider's own `Received` line, written as the mail came in, and the note above it or directly after it (only `Received-SPF` in between).

- *That line* is the topmost one, or the second one below a line of an inner machine (Gmail, or a mail server that hands over by LMTP).
- *The server* in it may be any one in the same domain. The name in the note is that of the server, its short name (`mx2f44`), one in its domain, or another fixed name
  (`strato.com`). The last only counts above the line, where no sender gets to; directly after it the name has to fit the server.
- *Straight from outside* (`hopOf`) means: the line says `from`, and what it says there is neither a machine of the same domain nor one in a private network. A script on
  the same server (`by mx… (Postfix, from userid 30)`), LMTP and a spam filter on `localhost` are inner lines.
- A note directly after the line only counts in mails straight from outside. In those from another machine of the provider it counts once 20 such mails have shown it.

**When a place is learned.** All of it from mails outside spam and trash, sent mail and drafts:

- *Practically all carry the note:* of the mails straight from outside the newest 20 or more, from 8 domains or more, without a gap. Two without the note among 50 in
  a row are a gap; one alone is not. Below an inner line there is no telling where a mail came from, so there every mail has to carry it.
- *It agrees with the own check* for the newest signed mail of each of up to 20 domains: 8 have to be confirmed by both. Against it speak a valid signature the note does not
  confirm, a broken or missing one it calls valid. More than one of these, and more than one in ten, and the place is turned down.
- So whoever wants to teach Mail-Tools a wrong place has to send practically all mails of the mailbox, with valid signatures of 8 domains.

**From when on.** With a backup, all its mails are looked through once for the days since when the note stands there. Here a mail in spam without the note counts as well: a forged
one could have stood there. Over a gap the note does not count; earlier days without one, again with 20 mails from 8 domains, are kept as a place of their own. Then `note` and
`unsub` of all mails of the account are entered anew. That is repeated when many older mails have come into the backup.

**When it stops.** Every day it is looked at whether the newest mails still carry the note. After a gap the place ends the day before it, and it ends too when 50 mails in a row
came another way. It stays valid for its days, the own check takes over, and Mail-Tools learns anew. Until that is noticed, at most a day, a forged note could count.

**Results** (`Learned.State`): `learned`, `none` (enough mails, but no place) and `few` (too few mails, domains or signatures). If the DNS does not answer there is no result.
`none` is tried again daily, `few` with every index update.

**Where the mails come from.** The step after the index takes the newest 300 of the backup. Without a backup of the account, sorting takes the newest 200 of the folder it sorts,
once a day; that is all it sees, so the first day is later then. The assistant does the same after its count (`sorter.LookAtSenders`, below).

**Compared with the fixed rules** on 2026-12-27, those switched off, read only (`TestLearnReal`):

| Mailbox | Learned | Counts from | Mails compared | Different |
|---|---|---|---|---|
| Gmail | full name, second line, after it | 2015-01-07 | 3,864 of 4,215 | 0 |
| Netcup, 1 | short name, after the line | 2021-03-31, without 2026-09-29 | 45,427 of 66,710 | 20 |
| Netcup, 2 | the same | 2022-01-31 | 2,868 of 2,875 | 0 |
| Netcup, 3 | the same | 2025-11-28 | 360 of 364 | 0 |
| Netcup, 4 | too few mails: 13 outside spam | – | – | – |
| Strato | `strato.com`, above the line | 2020-08-24 | 3,882 of 4,469 | 0 |

- *The 20* came on 2021-03-31. The fixed rule for Netcup begins on 2021-04-01, a round date; the last mail without a note came on 2021-03-30. What was learned is right.
- *2026-09-29* is left out: that day three mails, all spam, came without a note. The fixed rule lets notes of that day count.
- *Not compared* are mails from before the first day (at Netcup 1 many of a former provider), from 2026-09-29 and without a `Received` line.
- No provider beyond these three has been seen. One that notes nothing in mails from its own customers, or puts several inner lines on top, is not learned; the own check goes on there.

## Who checks here (`whochecks.go`)

The assistant and „Bearbeiten …“ of a mailbox under „Postfächer“ say who checks the senders of an account. `Service.WhoChecks` works it out each time from what is kept, so the page follows every run by itself:

- `provider`: one of the three fixed ones, or its place is learned.
- `self`: `none` was learned. The page does not say that the provider notes nothing, only that there is no note one can rely on: a place that was turned down looks the same.
- `few`: too few mails to tell. Mail-Tools checks new mails itself until then.
- Empty: nobody has looked yet, or the DNS did not answer.
- `changed`, with the last two: by the self-test the provider changes the mails. Then the page says that Mail-Tools can confirm only some of them and that the rest stays „Nicht geprüft“.

**In the assistant** `sorter.LookAtSenders` finds it out after the count, on the same connection: the headers of the newest 200 mails, and at most 20 whole mails each for learning and for the self-test.
It takes at most 12 seconds, 5 of them for the DNS, and never costs the count anything; what stays open the next run finds out. It leaves every mail unread.

## Newsletters

`Newsletters` collects the mails with a `List-Unsubscribe` header by account and sender, for the page „Newsletter“ (`internal/server/newsletter.go`).
A request to unsubscribe (`unsub` = 3) needs more than `note` = 1, which can rest on DMARC through SPF alone and then says nothing about the headers:

- `List-Unsubscribe` once with an `https` link, and `List-Unsubscribe-Post: List-Unsubscribe=One-Click`,
- a DKIM signature that the provider's trusted note calls valid, of the organisational domain of the `From` address,
- whose `h=` covers both headers. If the note fits several signatures, all of them have to.

Where no note counts, the own check has to have found one valid signature of that domain that covers both headers.

RFC 8058 would accept the signature of any domain. That would let somebody send on a real mail with a link and a signature of their own added. Asking
for the sender's own domain costs nothing: of 7,423 mails since June 2026, all 2,571 that pass otherwise have it. They come from 118 of 184
newsletter senders (counted per account); 24 more have only a page, 8 only take mails, 34 are not confirmed.

The index holds no link, because it identifies the owner to the sender. `UnsubLink` reads it from the newest confirmed mail outside spam when it is
needed, and checks the mail anew.

## Normalisierung

`Fold(s)`: klein, `ä→ae`, `ö→oe`, `ü→ue`, `ß→ss`, danach NFKD und Diakritika entfernen. Gilt beim Indexieren und Suchen gleich.
Damit finden sich „münchen“ und „muenchen“. Für „munchen“ enthält die Spalte `alt` die einfache Form jedes Wortes mit Umlaut oder
`ae/oe/ue` („München“, „Muenchen“ → `munchen`). Enthält die Anfrage einen echten Umlaut, wird zusätzlich die einfache Form gesucht
(„München“ findet so auch die englische Schreibweise „Munchen“).

## Suche

`GET /api/suche/query` mit `q`, `konten` (Komma-Liste), `ordner` (mehrfach), `ohneSpam` (Standard 1), `ohnePapierkorb`, `unscharf`,
`von`, `bis` (JJJJ-MM-TT, `bis` einschließlich), `anhang`, `limit` (Standard 50, höchstens 200), `offset` (höchstens 10.000); Ja-Werte `1`, `true`, `ja`.
Antwort `{ total, tookMs, mode, query, order, offset, limit, capped?, fuzzyCount?, hits: [{ id, account, folder, subject, subjectSegments, sender, senderAddr, senderSegments,
date, hasAtt, spam, trash, snippet, where, fileName?, attachment?, fromAttachment?, fuzzy?, stufe? }], facets: { accounts: [{account, n}], folders: [{account, folder, n}],
merged: [{ key, label, count, accounts: [{account, count}] }] }, hiddenSpam }`. Ohne Index: HTTP 409.
`ordner` als `"konto:Ordner/Pfad"` oder `"*:<key>"` (zusammengeführter Ordner über alle bzw. die gewählten Konten, `key` aus `facets.merged`;
ein Anzeigename wie `*:Sent Items` geht auch), beides schließt Unterordner ein. Segmente sind immer `[{ text, hit }]`, nie HTML.
`where`: Fundstellen der Suchwörter (`betreff`, `absender`, `empfaenger`, `text`, `datei`, `anhang`, `ordner`); die Oberfläche zeigt sie als kleine Pille „in Betreff · Text“.

- **Eingabe**: Wörter (Präfixsuche ab 2 Zeichen), `"Phrase"` (auch noch offen beim Tippen), `-wort` schließt aus.
  Alles andere wird zu normalen Wörtern zerlegt; jedes Token wird in Anführungszeichen gesetzt. `OR`, `NEAR(`, `*`, `:`, `"`, Klammern usw.
  erzeugen nie einen FTS-Syntaxfehler (Tests mit einer Liste solcher Eingaben). Höchstens 500 Zeichen und 32 Begriffe.
- **Leere Anfrage**: neueste Mails mit den Filtern.
- **Ranking**: `bm25(fts, 5, 3, 1, 1, 1, 0.5, 2)` (Betreff 5, Absender 3, Empfänger 1, Text 1, `alt` 1, Text der Anhänge 0,5, Dateinamen 2), bei Gleichstand neuere zuerst.
  Ab 5.000 Treffern wird nach Datum sortiert (`order: "datum"`), weil bm25 über sehr viele Treffer Zeit kostet; die Oberfläche sagt das an.
- **Facetten**: Treffer je Konto und Ordner für die aktuelle Suche (ohne Konto-/Ordner-Eingrenzung), aus der Tabelle `dm`, pro Index-Stand zwischengespeichert.
  `merged` fasst gleiche Ordner aller Konten zusammen (`FolderKey`/`MergeFolders`: gefaltet, Groß/Klein egal, Standardordner kanonisch, z. B.
  Inbox/Posteingang → Posteingang, Sent/Sent Items/Gesendet/Gesendete Elemente → Gesendet, Trash/Deleted/Deleted Messages/Papierkorb/Gelöscht → Papierkorb,
  Spam/Junk/Unerwünscht → Spam, Drafts/Entwürfe → Entwürfe, Archive/Archives/Archiviert → Archiv). Anzeigename je Ebene: kanonisch, sonst die häufigste Schreibweise.
  Ist ein Konto gewählt, zählen nur dessen Ordner. Die Spam-/Papierkorb-Kennzeichen kommen weiter aus den Originalnamen (`IsSpamFolder`/`IsTrashFolder`).
- **Unscharf** (`unscharf` oder automatisch bei weniger als 3 Treffern und mindestens 3 Zeichen, nicht wenn es genaue Treffer im ausgeblendeten Spam gibt),
  `fuzzy.go`: Vokabular (gefaltete Wörter aus Betreff, Absender, Empfängern, Dateinamen, Ordner) mit Wort→Mail-Listen im Speicher, pro Index-Stand
  beim ersten unscharfen Suchen gebaut. Jedes Anfragewort bekommt pro Mail die beste **Stufe**: 1 exaktes Wort (auch einfache Umlautform,
  „muller“ = „Müller“), 2 Wortanfang, 3 Teilstring im Wort, 4 Tippfehler (Damerau-Levenshtein 1, ab 4 Zeichen), 5 Tippfehler Abstand 2 (ab 8 Zeichen),
  6 strenge Teilfolge (`fuzzysort.go`; nur wenn ≥ 60 % der Zeichen am Stück und alle in einem Fenster ≤ 1,5 × Wortlänge innerhalb eines Wortes).
  Tippfehler: ein Durchlauf über das Vokabular mit Zeichenmasken-Vorfilter, höchstens 10 Kandidatenwörter je Abstand.
  Mehrere Wörter sind UND-verknüpft; die Stufe einer Mail ist die schlechteste Wortstufe (`stufe` im Treffer).
  Der Mailtext geht nur exakt bzw. mit Wortanfang ein (FTS5 über `body`, `alt` und `att`, Stufe 1/2), damit exakte Text-Treffer vor Tippfehlern stehen;
  er entfällt, wenn schon ≥ 2.000 Mails jedes Wort exakt im Betreff haben (dann `capped`).
  Reihenfolge: Stufe, dann Feldgewicht (Betreff 5, Absender 3, Dateiname 2, Text/Empfänger 1, Ordner 0,5), dann neuere zuerst.
  Hervorgehoben werden ganze getroffene Wörter. Ergänzte Treffer haben `fuzzy: true`, `mode` ist `unscharf`, `ersatz` oder `ergaenzt` (sonst `volltext`).

## Spam und Papierkorb

`IsSpamFolder(pfad)`: ein Pfadsegment beginnt (Groß/Klein egal) mit `spam`, `junk`, `unerwünscht`.
`IsTrashFolder(pfad)`: mit `trash`, `papierkorb`, `deleted`, `gelöscht`. Unterordner (z. B. `Spam/Phishing & Betrug`) zählen mit,
IMAP-Namen wie `INBOX.Spam` ebenfalls. Spam ist standardmäßig ausgeblendet, der Papierkorb nicht.

## Sicherheit der Vorschau

- `GET /api/suche/mail/{id}` parst die `.eml` erst auf Anfrage. Der Pfad kommt nur aus der Datenbank und wird geprüft (`ResolveEml`): gültiger Kontoname,
  keine leeren/`.`/`..`-Segmente, keine `\` oder `:`, Endung `.eml`, nach Auflösen von Verknüpfungen innerhalb des Backup-Ordners.
  Gilt auch für den `.eml`-Download und „Ordner zeigen“ (Explorer or Finder).
- **Attachments:** `GET /api/suche/mail/{id}/anhang/{nr}/{name}` (`nr` as the preview lists them; the name only names the tab) reads one from the `.eml`.
  PDFs, pictures (PNG, JPEG, GIF, WebP, BMP) and plain text open in a new tab (`opens` in the preview), everything else is a download, HTML and SVG
  too: they could run a script at the address of the interface. The content decides, not the type the mail claims; it is sent with that type and `nosniff`.
  A mail loaded from the mail server („Unbestätigt“) has its own address for them (`files`), from memory.
- `POST /api/suche/mail/{id}/reveal?anhaenge=1`, the button beside „Anhänge“, selects the ZIP of the attachments in the folder of the mail, or the
  `.eml` if there is none.
- HTML wird mit bluemonday und einer strengen Allowlist bereinigt; die Umformungen (Links, Bilder, CSS) macht vorher ein eigener Durchgang über dieselben Tokens (`golang.org/x/net/html`):
  kein `script`, `iframe`, `object`, `embed`, `form`, `input`, `svg`, `meta`, `base`, `link`, keine Event-Attribute; Links nur `http`, `https`, `mailto`,
  immer mit `rel="noopener noreferrer" target="_blank"`. Remote-Bilder und `url(...)`/`@import` in CSS sind ohne `images=1` entfernt;
  `cid:`-Bilder (bis 512 KB, kein SVG) werden als `data:`-URI eingebettet.
- Ausgeliefert wird das HTML nur über `GET /api/suche/mail/{id}/koerper` mit
  `Content-Security-Policy: default-src 'none'; img-src data: [https:]; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'`,
  `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `Cache-Control: no-store`, `Cross-Origin-Resource-Policy: same-origin`, `X-Frame-Options: SAMEORIGIN`.
- Die Oberfläche zeigt es in `<iframe sandbox="allow-popups allow-popups-to-escape-sandbox" referrerpolicy="no-referrer">`: ohne `allow-scripts` und ohne `allow-same-origin`
  (kein Script, eigener undurchsichtiger Ursprung). `allow-popups` nur, damit Links in einem neuen Tab aufgehen.
- Textvorschau, Betreffs, Absender und Ausschnitte setzt die Oberfläche nur per `textContent`/DOM-Knoten ein, nie per `innerHTML`.
