# Backup: Backup-Ordner, Zustand, Löschen, the rules at the backup, Wiederherstellen

Das Backup läuft unter „Backup“ in der Oberfläche (`internal/backup`, Routen in `internal/server/backup.go`).
Eine Kommandozeile für das Backup gibt es nicht.
Konten kommen aus `accounts.json` im Datenordner von Mail-Tools (alle außer den pausierten), Passwörter aus dem Tresor.

**Backup-Ordner** (`internal/home`; der aufgelöste Pfad steht oben unter „Backup“, die Quelle im Tooltip), erste passende Regel gewinnt:

1. Umgebungsvariable `MAIL_BACKUP_DIR`
2. `backup.config.json` im Datenordner von Mail-Tools mit `{ "dataDir": "..." }` (relativer Pfad gilt relativ zum Datenordner; die Datei ist nicht im Git und wird nicht automatisch angelegt)
3. `MAIL` im Datenordner von Mail-Tools

Darin pro Konto: `<konto>/<IMAP-Ordnerpfad>/<Mail-Ordner>/` mit `<name>.eml`, `<name>.md`, `assets/` und bei Anhängen `attachments/` (“The text and the attachments”),
dazu `<konto>_state.json` (Zustand), `<konto>_index.jsonl` (Duplikat-Index) und die Dateien des Nachsortierens.
Ein IMAP-Ordnername, der aus dem Kontoordner herausführen würde (`..`), wird nicht gesichert.

**One path per folder** (`folders.go`, `together.go`): a folder has the same path in the backup whatever its server puts between the levels. `FolderPath` turns the
path on the server into it, for the backup run, re-sorting and every move the backup follows: split at the server's delimiter, each level made safe (`TargetMailbox`).

- **„INBOX.“ as a namespace:** if every folder of the account except the inbox lies below it, that level says nothing and is left out: `INBOX.Projekte.Alpha` is
  `Projekte/Alpha`. If one folder lies beside the inbox, those below it are real subfolders and keep their path.
- **What is known of the server** is in `<konto>_folders.json`: `{"delimiter","belowInbox","former":{"<other path>":"<present path>"}}`. The log of the moves names folders without
  their delimiter, so the last one seen counts. A backup run writes the file; a sorting run only where there is none yet.
- **Bringing folders together:** earlier versions wrote the path as the server does in one place and with `/` in another, so a folder could be there twice. Every
  backup run looks for that once it has the server's list of folders and before it fetches. Only a folder that this list or the log of the moves (`moves.jsonl`) names
  is taken for doubled; any other dot is part of a name. The same happens when the server starts to write its paths differently.
  - Mail by mail and written down like re-sorting (`sortlog` with `"joined": true`, `sortmap`, duplicate index, file records). It is not in the list of earlier runs
    and cannot be undone. Nothing is deleted or overwritten: a mail that is in both folders stays there twice, a taken name gets a number.
  - A mail that is only in the second copy keeps its folder there. One that cannot be moved, because its file is open, waits for the next run. If the program ends between
    moving a mail and writing it down, the next run writes it down (`catchUp`).
- **Earlier runs** can still be undone: `former` and the `joined` lines lead from the folders they name to those of today.
- **Capitals:** `alpha` and `Alpha` are one folder on Windows and on the Mac, whose drives do not tell them apart as they come, and two elsewhere (`foldsCase`).

**Zustand** `<konto>_state.json`: `lastRunAt`, `lastRunFinishedAt`, `lastRunStatus` (`ok` | `abgebrochen` | `fehler`), `lastSuccessAt`,
`coveredUntil`, `found`, `saved`, `unsaved`, `duplicates` (davon schon in anderem Ordner gesichert; fehlt in alten Dateien = 0),
`deleteOlderThan`/`deletedBefore`/`deletedAt`/`deletedCount` (the last deletion on the server by an earlier version; kept, but no longer written), `error`. Geschrieben über `<datei>.tmp` und Umbenennen.
`found` are the mails the run looked at, `saved` those of them the backup has now. „Zuletzt gesichert“ (`lastSuccessAt`) wird nur nach einem vollständig erfolgreichen Lauf fortgeschrieben.
`coveredUntil` is the start of the last run after which every mail was saved. The page no longer shows it. A version from before the fast sync still searches from there on, so the file stays readable for it.
Gibt es nur die alte `<konto>_last_execution.txt` (Startzeit eines Laufs, kein Erfolgsnachweis) oder ist die Datei unlesbar, zeigt die Oberfläche „Stand unsicher“.

**The fast sync** (`sync.go`, `fetch.go`): a run looks in every folder only at what is new there. The server numbers the mails of a folder one after the other (UID), and a mail that arrives, is copied in or is
moved gets the next number of its new folder, however old it is. There is no search by date.

- **What is remembered** is in `<konto>_sync.json`: `{"server","user","folders":{"<path on the server>":{"uidValidity","next","open":[…]}}}`. `next` is the first number not looked at yet, `open` are mails
  before it that have to be looked at again: they could not be saved, or the log of the moves had the last word on them (`ownMoves`). Other mails do not wait for them.
- **Header lines first:** the run reads the key of each new mail, and loads only those whole whose key the index does not know or whose folder in the backup is gone. Also loaded are mails that only their content can judge: those for
  which the index names a draft or a version in the trash, and those that came to the trash (“Drafts”).
- **The numbers move on last,** once every mail was looked at and the backup followed what it saw, and the saved mails and the index are on the drive. A run that is cancelled, breaks off or cannot follow leaves them
  where they were. The next one reads the same header lines again, but loads only what is not saved by then.
- **All header lines are read once** if the file is missing, unreadable or of another mailbox under the same name, if the index had to be built anew, and for a single folder if its UIDVALIDITY changed or its next number is
  smaller than before. „Alle Mails durchsehen“ does so every time, where there is no full match („Backup sortieren“).
- **The first run after the change** from the search by date saves what earlier runs missed. It follows only mails that arrived from two days before `coveredUntil` on, as the version before would have. What
  lies elsewhere in the backup for longer is for the full match, which asks the first time. The same holds for a folder that was numbered anew. A folder the account did not have before has only new mails: a renamed one takes its mails along.
- **What it does not see** is a mail that leaves a folder without getting a new number elsewhere; the full match does. That is a mail deleted for good, and one that lay in two folders before and is taken out of one of
  them. At Gmail this is common, because every label is a folder: a mail that is archived was in „Alle Nachrichten“ all along, and one with a label that leaves the inbox later was in the folder of the label. A star
  or „Wichtig“ gives a new number in a view, which is no place. Header lines are enough for that, and for the second copy of every mail in „Alle Nachrichten“.
- **Is a server fit for it?** `mail-tools numbers` (`numbers.go`) only reads: it compares the numbers of all folders before and after signing in again, and once the owner moved an old mail by hand, it says which number that got.

Abgerufen wird mit EXAMINE und `BODY.PEEK[]`, die Mails bleiben ungelesen. Gmail: Sammelordner (`\All`) zuletzt, `\Flagged`/`\Important` davor, damit jede Mail in ihrem Label-Ordner landet.
Abbrechen wirkt sofort, auch mitten im Abruf; weitere Konten werden dann nicht gesichert, gelöscht wird nichts.

**Index und Duplikate** (`<konto>_index.jsonl`, `index.go`): eine Zeile `{id, path, at}` pro gesicherter Mail, nur angehängt; spätere Zeilen gelten, eine unvollständige letzte Zeile (Absturz) wird ignoriert.
`id` ist die Message-ID (ohne `<>`, kleingeschrieben), ohne Message-ID `nomsgid:<sha1>` aus Date/From/Subject, Größe und den ersten 2 KB des Quelltexts. `path` ist der Mail-Ordner relativ zu `<konto>/`.
Eine Mail, die schon gesichert ist, wird nicht noch einmal geschrieben, auch wenn sie inzwischen in einem anderen Mailordner liegt (z. B. vom Sortierer verschoben). Sie zählt als gesichert und zusätzlich als `duplicates` („davon n bereits gesichert (andere Ordner)“). At the end of the run it moves to where it lies now, see “The backup follows the mail program”.
**Drafts** (`drafts.go`) are saved like any other mail, also those an agent wrote (`internal/drafts`), and **the sent mail is saved beside its draft**, whether the mail program gives it a new Message-ID or keeps that of the draft (Mailbird does both).
As long as the index names only a draft or a version in the trash for a Message-ID, “saved already” means this very version:

- A mail outside the drafts folder with other content is saved, and the index names it from then on, for duplicates, deletion period and moves. Its draft stays in the backup as it is. If the content is the same byte for byte, it is a duplicate: Gmail shows a draft in „Alle Nachrichten“ too.
- A draft changed on the server under its Message-ID is saved as a further version, and the index names the newest. Here only what a reader sees counts (subject, addresses, text, attachments), so a new date alone makes no new version. At most one version comes with each run; what was changed in between is not in the backup.
- Another version in the trash is saved as well, but the draft stays in the index, so that the sent mail is still recognised. Here too what a reader sees decides.
- If the index names only a version in the trash, a mail outside the trash with other content is saved, and the index names it from then on. This happens in the first backup of an account: folders are read in the server's order, “Deleted Items” before “Drafts” and “Sent Items”, and the trash may hold old versions of the draft. The same content is a duplicate, so a mail moved out of the trash is not saved twice: for a draft what a reader sees decides, as above, for every other mail each byte.
- If the trash holds several versions, each is saved, and the index stays with the one it names.
- No version is saved twice: before another one is written, the drafts and the trash of the backup are searched for it, whatever folder and date it had there. If it is found, it is a duplicate (or already there, in the same folder), and the index stays as it is, unless it names the trash and the version lies among the drafts. Of a mail that is only in the second copy, what a reader sees is compared there; while the copy is out of reach only the checksum tells, and the version may be saved once more.
- Once the index names the mail itself, every further mail with its Message-ID is a duplicate, also a draft left on the server.
- **An ordinary mail in the trash** is there because the backup followed it (below). It is told from an old version of a draft by the `sortmap` (`thrownAway`): it was moved there and lay in a folder before that is neither for drafts nor trash. A version that was only ever saved from the trash may be either. When such a mail comes out of the trash again, what a reader sees decides, not each byte, because some servers write the source anew: it is the same mail and is not saved twice. Everything else stays as above, so another version in the trash, or another mail under its Message-ID, is saved before it may be taken off the server. Without the `sortmap` every byte counts, and at worst the mail is saved once more.

The drafts folder is the one the server marks (`\Drafts`), with everything below it, and any with a usual name (`search.IsDraftsFolder`); so for the trash (`\Trash`, `search.IsTrashFolder`). Where only the backup is read (index built anew, file check, second copy), the name alone tells.
The format of the index is unchanged. Drafts, versions in the trash and sent mails that an older version of Mail-Tools took for saved are caught up on by the full match, and so before a deletion period, as long as they are on the server.
`TestEntwurfImBackup` and `internal/backup/drafts_test.go` hold all this.
Neue Mail-Ordner bekommen ein Kennzeichen (8 Hex-Zeichen von sha1(id)) angehängt, damit Mails mit gleichem Datum, Absender und Betreffanfang nicht kollidieren; ist der Name trotzdem belegt, wird mit ` 2`, ` 3` … ausgewichen. Alte Ordner ohne Kennzeichen bleiben, wie sie sind.

**Neuaufbau:** Fehlt die Indexdatei (erster Lauf), wird sie aus den vorhandenen `.eml` unter `<konto>/` aufgebaut (nur die ersten 64 KB jeder Datei, 8 Goroutinen, Fortschritt im Protokoll).
Neu aufbauen: Indexdatei löschen, der nächste Lauf baut sie auf. Of several versions under one Message-ID it names the mail itself before a draft, and a draft before what is in the trash. Geschrieben wird in `<index>.tmp` und erst am Ende umbenannt, ein abgebrochener Aufbau hinterlässt keinen halben Index.
Ordner ohne `.eml` (sehr alte Sicherungen nur mit `.md`) kennt der Index nicht; solche Mails werden einmal neu gesichert.

**When a mail counts as saved:** if it was written in this run, or its index entry points to a folder that still exists and holds an `.eml`. A draft or a version in the trash does not vouch for the mail that was sent, nor a version in the trash for the current draft or for another version in the trash (see “Drafts”).
If the folder is missing, the mail is saved anew and the entry updated. If saving or the entry fails, a folder begun is removed and the mail counts as not saved.

**The text and the attachments** (`markdown.go`, `texts.go`): the `.eml` is the mail. The `.md` and the files beside it are made from it, to be read in Obsidian or any editor; the program itself reads only the `.eml`.

- **Properties:** the `.md` begins with a YAML head: `subject`, `from`, `to` and `cc` (lists), `date` (`2026-10-31T08:15:00`, the time on this computer; left out if the mail has no valid one), `folder` (in the backup, with `/`),
  `account` (the name of its folder) and, if the provider noted one, `spam`. The names are English in every language, so that a search in Obsidian does not depend on it. Every text is quoted, so nothing in a mail can add a property.
- **Attachments** are files in `attachments/`, and the line `**Attachments:**` under the head links them (`./attachments/<name>`). Names are made safe for Windows, Mac and links; the same name twice gets a number. An image that stands in the
  text lies there too, without a link. An attachment without a name, such as a forwarded mail, gets one (`attachment.eml`) and is linked.
- **What stays in a ZIP** (`<name>.zip`, linked as “name (ZIP)”): files that run something when they are opened (`staysPacked`: programs, scripts, web pages, SVG, Office files with macros …), so that a click in a note never starts what a stranger
  sent, and those the system does not let be written, as a virus scanner does.
- **Body:** HTML goes through html-to-markdown (`<style>` and stylesheet links are dropped before), a mail without HTML keeps its text as it is, also if the conversion fails.

**Mails saved before** (`reformTexts` in `texts.go`) had a list instead of the properties, links without a target, and all attachments in the ZIP. The upkeep brings them into the present form by itself, before it copies: three mails at a
time, three minutes in a row, and the next run follows at once while something is left. A backup or re-sorting pauses it, and after a restart it goes on where it was.

- The `.eml` is only read, and has to match its record; a damaged one is left to the check. The body of the `.md` stays word for word, also with images loaded then.
- The ZIP goes only if it is as recorded and each of its files lies in `attachments/` with the same content. Otherwise it stays.
- Until then a mail is backed up, checked, copied and searched like every other, so a backup may be converted in part, or not at all. A mail that is only in the second copy keeps the former form until it comes back.
- When a mail moves, the next upkeep corrects the property `folder`, and nothing else.

**Changes of the owner in a `.md`** stay for good: a text that was changed is never written anew, neither by the conversion nor after a move (its `folder` then names the former one, and the attachments of a mail from before stay in the ZIP). For mails from before there were records, a `.md` later than its `.eml` counts as changed unless it says exactly what
the program would write. What the check makes of it is under “File check”.

**Images on the internet and `assets/`** (`images.go`): the backup loads none unless the owner has switched on „Bilder aus dem Internet laden“ („Einstellungen › Programm“), because whoever loads one
tells the sender that the address exists and the mail arrived. Off is the default, also for installations from before the switch, whose backup had always loaded them. The choice is `backup-images.json` in
the data folder of Mail-Tools (`{"load": true}`); without the file, or if it cannot be read, nothing is loaded. An image that is not loaded keeps its address in the `.md`, and what was loaded earlier stays in `assets/`.

Switched on, the images (`http`/`https` only) of newly saved mails go into the mail folder (`assets/1.png`, `2.jpg` … in the order of the document), and the `.md` names `./assets/<name>`; at most 4 at once, 20 s, 25 MB. Never loaded are:

- **images of spam and trash:** mails in such a folder on the server (its mark or its name, with everything below), mails the provider marks as spam in the header (`X-Spam`, `X-Spam-Level`, `X-Spam-Flag`,
  `X-Spam-Status`), and those the rules would sort into spam, because the backup runs before the inbox is sorted (`SpamByRules`; whom the owner knows counts as when sorting). So does a mail whose sender check failed. If the rules cannot be read, no image is loaded.
- **anything on this computer or in the home network** (`internal/publicnet`, also used for unsubscribing): what counts is the address the connection really goes to, also after a redirect. There is no way through a proxy.

Switching it off stops a running backup from loading more. `data:` images (also `cid:` images, which are put in when the mail is parsed) stay in the `.md` either way. Local paths in a mail are never read. `assets/` is always created.

## The rules at the backup (`byrules.go`, `filing.go`, `resort.go`)

Where the rules (`internal/rules`, the rule folder of the data folder, else those built in; own rules in `eigene-regeln.json` first) sort the backup, one planner says where a mail belongs: `PlanAccount` in `byrules.go`. Three things ask it, so they always agree:

- **Filing new mails** in an account with the method „Backup sortieren“ (`docs/program.md` “Konten”), at the end of every backup run (`filing.go`).
- **„Neu sortieren …“** (`internal/server/imbackup.go`), in an account with „Backup sortieren“ for the whole backup, with „Postfach sortieren“ for the mails that are only in the backup: those on the server are sorted there, and the backup follows.
- **The hint after a change of the rules** (`internal/server/hinweis.go`), which only counts.

In every other respect the mailbox decides on the folders of the backup (next sections). „Nur sichern“ sorts nothing.

**Which mails:**

- **Sent mails, drafts, spam and trash keep what they hold.** Otherwise a phishing invoice would lie among genuine ones. Only a mail a rule put there goes on from there. All others are sorted, also from folders of the owner; without a rule they stay in their folder.
- **What the owner filed stays**, with „Falscher Ordner“ or in the mail program (`wie-im-postfach`), and so does what was set aside in „Unbestätigt“. „Neu sortieren …“ offers such mails unticked if their folder was chosen.
- **With „Postfach sortieren“** a mail that once was on the server and is there no longer is sorted like the others. What lies in another folder than the default one without a rule having put it there is only an offer, as on the server.
- **„Nur Mails ab“** of an account holds for the default folder, a period chosen for „Neu sortieren …“ for all.

**What nobody knows here:** whether a mail was read, and when it is old enough. Every mail counts as read and as old enough (`youngerThan`), when it is saved just as later: otherwise „Neu sortieren …“ would move mails although no rule changed. What waits in the inbox on the server is filed in
the backup already. Whom the owner knows and where a mail comes from say search index and sender check of today. A mail for which a rule asks that is filed only once it is settled (`search.Judge.Settled`), by a later run.

**Filing** (`filing.go`):

- A mail is saved in the folder it came from and filed at the end of the same run. Until then it stands in `<konto>_unfiled.jsonl`, written before the mail itself. A cancelled run, a crash, an open file or rules that cannot be read lose nothing: the mails are saved, and the next run files them.
- Afterwards the mail stays where it is, whatever becomes of it in the mailbox: such an account follows nothing (`look.still`), and there is no full match (`Matches`).
- The moves have `"filed": true` in the `sortlog`. They are no run in the list and have no undo.
- The result says how many (`filed` in `GET /api/backup/job`).

**Changing the method:** what a run on the server still left to follow is followed first, then never again. Whoever leaves „Backup sortieren“ is offered one full match (`OfferMatch`, `once` in `<konto>_match.json`), also with `match: never`, because the mails lie where the rules put them. It asks before it moves
anything, and the answer `never` declines it for good (`DeclineMatch`).

**Moving** is the same for „Neu sortieren …“ and the full match, in `resort.go`:

- **Nur das Backup:** Mail-Ordner werden innerhalb von `<Backup-Ordner>/<konto>/` per `rename` verschoben. Der Mailserver wird nie angefasst, nichts wird gelöscht.
  Leer gewordene Ordner werden entfernt (nur leere, nur unterhalb des Kontos, nie die Quellordner).
- **Klassifizierung wie live:** Kopfzeilen aus dem Anfang der `.eml` (bis Kopfende, höchstens 64 KB); `from` = „Name <adresse>“,
  `to` = To + Cc + X-Original-To + Delivered-To, `subject`, `date`, `headers` (list-id, list-unsubscribe, precedence, message-id, x-original-to, delivered-to).
  `datedAhead` and `datedBack` decide as on the server: they compare lines of the mail itself (`mailparse.Dating`).
  Inhaltsregeln laufen in einem zweiten Durchgang nur für Mails ohne Treffer; dafür wird der Text gelesen (Kopf plus 24.000 Bytes, höchstens 20.000 Zeichen).
  Where a rule depends on links that may come after that, up to 256 KB of that mail are read for its links.
- **Ziel:** Pfad des Ordner-Schlüssels aus der `folders.json` der Regeln (logische Segmente mit `/`, `<>:"|?*` und Steuerzeichen durch `_` ersetzt), z. B. `6 Benachrichtigungen/Dev & Code/<mail-ordner>`.
  A folder chosen for the account (`sorter.folderPaths`, „Postfächer“, „⋯“, „Bearbeiten …“, „Zielordner“) comes before that: the mails go where the backup keeps
  that folder of the server, so both look alike. Ist der Name im Ziel belegt, wird ` 2`, ` 3` … angehängt.
- **Wiederholbar:** Ein neuer Lauf betrachtet alle diese Mails, auch die schon verschobenen (laut sortmap), klassifiziert neu und verschiebt, wenn Ziel ≠ aktueller Ort.
  Trifft keine Regel mehr, geht die Mail an ihren Ursprung zurück. So does one that an own rule leaves in the inbox.
  Spam rules pass over senders the owner knows, as they do when sorting ([`../rules/CLAUDE.md`](../rules/CLAUDE.md)), going by what the search index says today: such a mail does not go to the spam, and one that
  an earlier re-sorting put there when its sender was still a stranger goes back. What sorting had moved to the spam on the server before it was backed up stays there. The dry run counts
  the mails left alone. Without an index nobody is known.
  Mails of a rule group that is off stay where they are, wherever that is: on the server they have not moved either.
- **Probelauf/Anwenden:** Der Probelauf liest nur. Anwenden führt genau diesen Plan aus; fehlt ein Mail-Ordner inzwischen oder enthält er eine andere Mail (Schlüssel geprüft), wird er übersprungen und gezählt.
  Die Vorschau liegt nur im Speicher, ist 60 Minuten gültig und einmal anwendbar. Abbrechen wirkt nach der laufenden Verschiebung.
  Nachsortieren, Backup-Lauf (inkl. Index-Aufbau), Sortieren und Konto-Aktionen laufen nie gleichzeitig (HTTP 409); Anwenden, Rückgängig und Backup-Lauf starten auch nicht, während ein von Hand gestarteter Aufbau des Suchindex läuft. Sorting on the server does start then, and the backup follows it later. Nach jedem dieser drei aktualisiert sich der Suchindex von selbst ([`suche.md`](suche.md)).
- **Duplikat-Index:** Pro Verschiebung eine neue Zeile in `<konto>_index.jsonl` (gleiches `id`, neuer `path`), aber nur wenn der Eintrag auf den alten Ort zeigt (eine zweite Kopie derselben Mail bleibt maßgeblich).
  Fehlt die Indexdatei, wird keine angelegt; der nächste Backup-Lauf baut sie aus den `.eml` auf.
- **Regelstand:** Fingerabdruck = sha256 über Namen und Inhalt aller Regeldateien des Kontos (`accounts/<konto>/`, `common/`) und den Text der früheren `folders.js`,
  den heute `Folders.JS()` aus der `folders.json` erzeugt (Byte für Byte wie die alte Datei, damit frühere Läufe ihren Fingerabdruck behalten; ändert sich Name, Schlüssel oder Reihenfolge der Ordner, ändert sich der Wert; Symbol und Farbe zählen nicht).
  Own rules that apply to the account come first in it. Without any, nothing is added and the value is the same as before there were own rules (`TestFingerprintOwnRules`).
  The kinds of mail (`kinds.json`) of the set count too. Those built in, which a set without its own uses, count only once a rule of the account names a kind
  (`TestFingerprintGeneralKinds`): otherwise a new version of the program would change the value for everybody.
  The shared lists (`lists.json`) count as well, but only if the set has that file, so without it the value is the same as before there were shared lists.
  The folder keys of the rule groups that are off come last in it; with all groups on, or in a set without groups, nothing is added (`TestFingerprintGroups`).
  Chosen folders that differ from those of the rules change it as well; without any it stays the same (`TestResortChosenFolder`).
  Nach jedem Anwenden steht er als Meta-Zeile in der sortmap. By it the hint notices a change of the rules, whoever made it: `rules-hint.json` in the data folder has, for each account, the value for which there is nothing to say any more, and what was counted last. Everybody begins with the rules of the first start.

### The backup follows every run (`follow.go`)

Decided: **the backup follows.** Whatever Mail-Tools moves on the server moves in the backup too, without a tick and without a question: a run by hand, by schedule,
from the tray, by an agent, of the first setup and of the draft of rules, `mail-tools sort --apply`, „Falscher Ordner“ and „Unbestätigt“. Undoing takes both back. A backup run alone
would not do it, because it does not save a mail twice. Left where it was, the search would show the wrong folder, and a mail wrongly taken for spam would stay out of sight, as the
search leaves out spam by default. What the owner moves in the mail program is followed by the next backup run (next section).

- **By the log.** `Follow` reads `moves.jsonl` and `undone.jsonl` from the place it reached last and takes the steps in their order. It does not matter who wrote them. A mail that
  is not backed up yet needs nothing: the backup saves it where it is then.
- **When:** a job follows before it moves anything on the server and right after, however far it got; a backup run before it fetches; and the program one minute after its start, with
  the upkeep every ten minutes and after an index job started by hand (`aufholen` in `internal/server/mitziehen.go`). The command line does not touch the backup, so its runs are
  followed that way.
- **The place** is in `<konto>_follow.json`. If it is unknown (the first start with this, or another log), following starts at the end of the log: from the start it would be every
  move ever made.
- **What cannot move now moves later.** Windows does not move a folder in which a file is open, and an index job started by hand keeps the backup busy. The run goes ahead all the
  same. The mail waits in the file, later moves of the same mail wait behind it, and result and list of runs say how many are still to come.
- **After a crash** between moving a mail and writing that down, the next time finds it at its target and writes only the lines that are missing. The index comes last, so a mail it
  names in its new place is through. Following twice changes nothing.
- **Undoing** takes back exactly the mails that went back on the server, into the inbox those whose old folder is gone there. One that was backed up only after the run lies in the
  folder of the run from the start; it goes to where the run had found it. A run undone before the backup followed is not followed at all, and an undo that broke off counts for the
  mails it names.
- **Written down** like re-sorting (`sortlog`, `sortmap`, duplicate index, file records), so second copy and search index follow the same way, with the ID of the run on the server
  and `"follows": true`. Such a run is not in the list of earlier re-sorting runs: it is undone where it was made. There is no meta line with a fingerprint, because the rules were not
  applied to the whole backup.
- **Following never spoils the run.** What goes wrong in the backup is part of the result, and the place stays where it was.
- A mail that is only in the second copy (“Hot and cold”) stays in its folder there, as when re-sorting, and the result says how many did. The sent copy or draft of a mail that also
  lay in the inbox is not the mail that was moved, and stays. A mail without a Message-ID stays too: the log has nothing that would find it again.
- **Re-sorting** may have put a mail into the folder of the rules before a run moves it on the server. Undoing the run on the server takes it back all the same; the undo of
  the re-sorting alone then finds it gone.

### The backup follows the mail program (`look.go`)

A backup run sees which mails are new in a folder of the server (“The fast sync”), and moves those that lie elsewhere in the backup. That way it follows what
the owner moves, deletes or marks as spam in the mail program, and what a filter of the provider does, however old the mail is. The full match below does so for all mails.

- **When:** last, once all folders were looked at. What the runs of Mail-Tools moved was followed before the
  first mail was read. A mail the log names after that, for example by the command line, is left to the log.
- **Only a clear place counts** (`place`). In one ordinary folder: there. In an ordinary folder and in trash or spam: the ordinary one. In several ordinary folders the mail stays.
  Views over other folders (`\All`, `\Flagged`, `\Important`) and drafts are no place. Neither are folders made by restoring: a restored mail keeps its folder, also while it still lies
  in the trash, until the owner moves it on.
- **Drafts stay** where they are. In the trash of the server only the version the backup has counts: an old version of a draft there does not mean that the sent mail was deleted.
- **A copy is not a move.** Before a mail moves, its old folder on the server is asked for it (`Holds`); if it is still there, it stays.
- **What only re-sorting moved comes back** to where the server has it, also what a run did in earlier versions. Nothing moved on the server, so only the full match sees it. In an account that is not sorted it stays (`unsorted`, `resorted`): as long as such a
  mail lies on the server where it was before the rules sorted it, nobody has moved it there. Once the owner moves it, it follows.
- **Half a look counts for nothing:** if a folder cannot be read or the run is cancelled, no mail moves, and the next run looks again. The mails are saved all the same. A single mail the server names but does not deliver holds up
  no other; it is looked at again.
- **Nothing is deleted.** A deleted mail lies in the trash of the backup and stays there, also after the trash on the server was emptied. What becomes of a mail that is nowhere on the server is for the full match.
- **Written down** like a followed run, with the rule `wie-im-postfach` (`LookRule`). The moves are in `<konto>_follow.json` under `open` before the first one, so a crash, or a file open
  in another program, is made good the next time the backup follows. There is no undoing, the mailbox would still say the same: whoever wants a mail elsewhere moves it in the mail
  program. Re-sorting leaves these mails alone, wherever they came from.
- **The result** says how many moved (`followed` in `GET /api/backup/job`).

### The full match (`match.go`, `reconcile.go`, `gone.go`, `known.go`)

The fast sync sees what is new in a folder. The full match compares every mail of an account: it saves what is missing, moves in the backup what lies elsewhere on the server, and finds the mails that are gone from there. It
changes nothing on the server; only a deletion period, if the owner set one, deletes there after it (“The deletion period”). There is none with „Backup sortieren“, where the rules decide on the folders (`Matches`), and the page does not offer such an account.

- **When:** `backup.match` of the account is `week` (the default), `month` or `never` („Alles abgleichen“ at the method, under „Postfächer“). A match that is due is the last step of a run, after sorting (`internal/server/abgleich.go`), for the accounts
  that were just backed up, one after the other. Once two minutes have passed the run begins no further one; the rest is due in the next. After a failure or a cancelled one it is due again a day later, not with every hourly sync, and a match started by
  hand does not wait for that. It begins anew then: reading takes seconds to minutes, and what was moved stays moved. By hand it is „Jetzt alles abgleichen“ in the menu of the mailbox (`mode: "voll"`), at once.
- **The order:** the fast sync; then the key of every mail in every folder (`PlanReconcile`); another fast sync for mails that turned out to be missing in the backup; the moves; and last the deletion period,
  so every mail has its place in the backup before it leaves the server.
- **The first match of a backup asks.** It moves nothing if there is anything to move: the overview and the row of the mailbox say how many mails lie elsewhere, and how many of them only because the rules had sorted the backup, with the way to sort the server
  first. „Im Backup verschieben“ matches at once and from then on without asking. „Mails ansehen“ shows them by folder. Until the answer no match is due; the fast sync goes on. It asks again after the rules sorted the backup by hand and after a
  match was taken back, because the next one would undo that. A new backup has nothing to ask.
- **Moved while it reads:** a mail may have been in neither folder. In its new one it has a new number, so the match asks every folder for new numbers until there are none. Only then a mail counts as gone (`settled`).
- **If a folder cannot be read,** or the server delivers fewer mails than it named, there is no result and nothing moves. The mails are saved all the same: a failed match is no failed backup. The row of the mailbox and the overview name it.
- **Time:** it grows with the mailbox, 3 to 4 s for 20,000 mails on the test server (fast sync 0.3 s). With a provider the answers decide: one for 1,000 mails, and one or two for each folder. It loads header lines only.

**Vanished mails.** A mail counts as vanished if the backup saw it on the server before (`<konto>_known.jsonl`) and it lies in no folder there now. It goes to the folder **„Auf dem Server gelöscht“** of the backup, or stays where it is, as the
account says (`backup.stay`). Both are written down in `<konto>_vanished.jsonl`, so each is looked for only once.

- **Not counted:** what was gone before the first match (all of that stays where it is), what Mail-Tools deleted itself (`<konto>_deleted.jsonl`), and mails before `deletedBefore`, for what earlier versions deleted without such a line. That limit
  is only the one of the last run. Drafts never count. A mail gone from trash or spam stays there, and one that is only in the second copy keeps its folder.
- **The folder is one of the backup only.** In English it is “No longer on the server”: a name with “Deleted” would make it a trash folder, which the search leaves out. The one an account has stays, whatever the language is later. If the server has
  a folder of that name, or the backup one that is not from here, it is „Auf dem Server gelöscht 2“. The re-sorting leaves its mails alone, like all whose place is known.
- **The former folder** is in `sortlog` and `sortmap`, with the rule `vom-server-verschwunden` (`VanishRule`), and restoring names it („Lagen vorher in“).
- **There again:** a vanished mail that is seen on the server goes to where it lies there, with both settings. If its place there is not clear (several folders, or only one made by restoring), it goes back to its former folder.
- **Too many at once:** if more than 100 mails and more than a tenth of the mailbox are gone, nothing moves and nothing is deleted. The overview asks: „Noch einmal nachsehen“ matches again at once, „Sie sind wirklich weg“ goes on with as many as
  it named. Until the answer the match looks again at its usual time; if the mails are back, the question is gone too.
- **At Gmail** with „Alle Nachrichten“ hidden from mail programs an archived mail looks like a deleted one, so none counts as vanished there.

### The deletion period

„Auf dem Server“ on the sheet „Wie lange Mails bleiben“ of the page „Backup“, for each mailbox (`backup.serverMonths` in `accounts.json`, `internal/backup/clear.go`): all mails, or those of the last 1, 2, 3 or 5 years. What is older goes from the server for good, to free space there, and stays
in the backup where it lies. It is off until the owner switches it on, for each mailbox by itself, and goes with every method. Agents cannot set it.

- **The question:** switching it on or shortening it asks the server first (`GET /api/konten/{name}/alte?months=`, only reading) and says how many mails go at once and before which date. `PATCH /api/konten/{name}` refuses it without `confirmDelete: true`.
  A longer one deletes less and does not ask.
- **When:** as the last step of the full match, and only of one that got to its end and moved everything it wanted to. If the match asks, fails or is cancelled, nothing is deleted, and the row of the mailbox says why. With „Backup sortieren“ nothing is matched: there a run that looks
  through all mails comes before it, once a week. A new or shorter period goes with the next sync, one that broke off is tried again a day later.
- **Never without the match:** with „Alles abgleichen: nie“ the week takes its place, and the page says so. Whoever sets „nie“ later switches the period off. So does another method, and another server or user; coming back does not switch it on again.
- **Old** is a mail by its `Date` line and by the day it arrived. So a new one that claims to be from 1998 stays, and so does an old one that was only put into the mailbox lately. One without a valid date stays, too.
- **Proven** is what lies in the backup: the mail is loaded whole, the `.eml` is read and has to match its recorded checksum, and both have to be the same mail, byte for byte or by date and everything a reader sees, since some servers write the source anew at every
  fetch. That tells apart mails for which a sender used one Message-ID twice. A mail that is only in the second copy is read there; if the copy is out of reach, the mail stays on the server.
- **What stays:** mails with a star, whatever was ever restored (“Restore to the server”), and what is only a view over other folders. Right before the deletion the server is asked once more for the star and whether the mail still is in its folder, and the settings whether the period
  still holds, so switching it off stops a deletion under way. The row says how many old mails stay, and why.
- **Not with Gmail:** every mail is in „Alle Nachrichten“ as well, so deleting one there takes it out of the whole account, and in another folder only its label.
- **Deleting** is `\Deleted` and UID EXPUNGE. Where a server has no UIDPLUS, plain EXPUNGE deletes everything marked in the folder, so nothing is deleted if other mails are marked there already.
- **State:** `clear` in `<konto>_match.json`: `months`, `at`, `before`, `n`, `kept` of the last deletion that got to its end, `triedAt` and `error` of one after that which did not. A deletion that fails is no failed backup.

**A line before every deletion.** Before Mail-Tools deletes mails on the server it writes a line for each into `<konto>_deleted.jsonl`, and begins only once they are on the drive. After a crash between the two the mails are still on the server; the next
match that sees them takes the lines back, as it does when the server refused the deletion or the mail was restored.

**Matching with a preview, for one account:** `#postfaecher?abgleich`, from „Mails ansehen“ in the question before the first match, and from „Ansehen, was umzieht“ after an account left „Backup sortieren“ for „Nur sichern“. It only shows what would move, to be applied and undone. On the command
line `mail-tools match` (`cmd/mail-tools/match.go`) says the same in words and writes nothing at all.

- **The preview** says how many mails move from where to where, how many of them into or out of trash and spam, and why others stay: in several folders (at Gmail with
  several labels), only in a view over all folders, no longer on the server, only in the second copy, in a folder made by restoring, or a draft.
- **Which place counts** is decided as in a backup run (`places`). If one of several folders is that of the backup, the mail lies right. When a mail moves into or out of the trash, the version on
  the server has to be the one in the backup: both have a `Received` line, or their content is the same.
- **What only re-sorting moved goes back** to where the server has the mail, also in an account that is not sorted: the comparison is there to follow the server. The dry run says how many those are
  (`resorted`). It advises „Neu sortieren …“ instead, or, in an account that is not sorted, moving nothing if they are to stay.
- **Sorted meanwhile:** moves in the log since the reading began win, also those between dry run and moving. The result says how many (`sorted`).
- **Moving** is that of re-sorting (`ApplyAccount`), with the rule `wie-im-postfach` and without a meta line, because the rules were not asked. The run is in the list of earlier runs there, together with
  those of re-sorting, and `UndoResort` takes it back. The next backup looks only at what is new in a folder, so the mails stay there until the next match, and that one asks first; the question before undoing says so.
- **What was found is remembered** in `<konto>_known.jsonl`, also mails that lie right already: they leave no line in the `sortmap`. Every backup run adds those it looked at. Once known stays known,
  also after the mail left the server.
- **API:** `POST /api/backup/compare {"account"}` starts the dry run in the place of a re-sorting job (`GET /api/backup/resort/job`, `"compare": true`). Moving, undoing, cancelling and the list of runs are
  those of re-sorting (`/api/backup/resort/…`). A dry run can be applied once and for 60 minutes.

- **API of the full match:** `POST /api/backup/run {"accounts","mode":"voll"}` starts it, `GET /api/backup/job` has the result as `match` of the account. `GET /api/uebersicht` has the questions as `matches`, and
  `POST /api/backup/match/answer {"account","answer"}` answers: `move` (the first one), `never` (no full match of this mailbox), `gone` or `look` (too many). It returns the `id` of the run, or `"later": true` if something else is running: then the answer waits and goes on by itself, so several can be given one after the other (`abgleichantworten.go`). `GET /api/backup/match/answers` lists them with what became of each. After a restart the next run does them.

„Neu sortieren …“ leaves where they are what the owner moved, what „Falscher Ordner“ corrected, and what was set aside in „Unbestätigt“ (“The rules at the backup”, above).

**Dateien pro Konto im Backup-Ordner** (alle nur angehängt, eine JSON-Zeile pro Eintrag, unvollständige letzte Zeile wird ignoriert; Pfade relativ zu `<konto>/`, Trenner `/`):

- `<konto>_sortlog.jsonl`: **Protokoll aller Pfadänderungen** durch Nachsortieren und Rückgängig:
  `{"runId","account","key","from","to","rule","origin","at"}` und bei Rückgängig zusätzlich `"undoOf": "<runId>"` (dann `rule: null`), when following a run on the server `"follows": true`,
  when folders were brought together `"joined": true` (“One path per folder”), when a new mail was filed `"filed": true` (“The rules at the backup”).
  `key` ist derselbe Schlüssel wie im Duplikat-Index, `from`/`to` sind Mail-Ordner (nicht Dateien), `rule` die Regel-ID oder `null` (zurück zum Ursprung),
  `origin` der Ursprungsordner (z. B. `INBOX`). Wer einen Pfadstand nachführt, wendet die Zeilen in Dateireihenfolge an: Ordner `from` heißt ab `at` `to`.
  Die Suche nutzt das Änderungsdatum der Datei für den Hinweis „veraltet“.
- `<konto>_sortmap.jsonl`: Überlagerung für das Nachsortieren: `{"key","origin","current","prev","rule","at","runId"[,"undoOf"]}`; spätere Zeilen ersetzen den Eintrag mit `current == prev`.
  Meta-Zeilen `{"meta":"resort"|"undo","runId","at","fingerprint",…}` merken den Regelstand des letzten Laufs (`fingerprint: null` nach Rückgängig oder Abbruch).
- `<konto>_sortundone.jsonl`: rückgängig gemachte Läufe `{"runId","undoRunId","at","total","restored"}`.
- `<konto>_known.jsonl`: mails that were found on the server: `{"key","at"}` once per mail, and `{"compared":true,"at"}` after each match of the whole account. Without such a line
  a missing mail means nothing.
- `<konto>_unfiled.jsonl`: new mails still to be filed: `{"key"}`, before the mail itself is written (“The rules at the backup”). It goes when nothing is left, or when the account has another method.
- `<konto>_deleted.jsonl`: mails Mail-Tools deleted on the server: `{"key","at","folder"}`, `folder` on the server, on the drive before the deletion begins (“A line before every deletion”).
- `<konto>_vanished.jsonl`: mails that vanished from the server: `{"key","at","folder"[,"to"][,"before":true]}`, `folder` in the backup until then, `to` where it went (without it the mail stayed), `before` if it was gone before the first match.
- `<konto>_expired.jsonl`: mails deleted for good in the backup: `{"key","at","folder","path"}`, on the drive before the deletion begins (“The period of the last place”).
- `<konto>_there.jsonl`: the mails that are on the server: `{"server","user","at","n"}`, then `n` times `{"key"}` as the last complete pass saw them, then those every sync saw since. Written anew by the next pass. The second copy leaves it out.
  In the first three `{"key","at","back":true}` takes the line back, because the mail was seen on the server again. If one of these cannot be read, nothing is matched.

Four files here are written anew instead of growing: `<konto>_sync.json` (“The fast sync”), `<konto>_folders.json` (“One path per folder”), `<konto>_match.json` (“The full match”:
`{"server","user"[,"moves"][,"baseline"][,"matchedAt"][,"triedAt","error"][,"preview":{"at","moves","resorted"}][,"missing":{"at","n","of"[,"accepted"]}]}`) and `<konto>_follow.json`, up to where the backup followed the runs on the server:
`{"moves": {"at","sum"}, "undone": {"at","sum"}, "open": [{"runId","messageId","source","dest","rule"[,"undo"][,"inbox"]}]}`. `at` is a place in the log, `sum` stands for what is right
before it and tells the log from another one, `open` are the mails still to come. The second copy leaves this file out, because it belongs to the logs of this computer, and the
numbers as well: a copy that takes the place of the backup may lack the newest mails, so the first run has to look at everything. It has no `<konto>_match.json` either, so the match asks again before it moves anything there.

## File check and second copy (`upkeep.go`, `filestate.go`, `check.go`, `copy.go`, `copycheck.go`, `repair.go`)

Both work in the background after every backup, re-sorting and undo, one minute after the program starts and every ten minutes when
something is due. One run at a time: first record what is not recorded yet, then bring texts into the present form (“Mails saved before”), then the copy, then the check, last a portion of the
check of the second copy; a check started by hand comes first. They never hold up a backup or re-sorting: those pause them (within one file) and let them go on afterwards. A restart of the
program does not wait for them either; they go on where they were.

**Records** (`<konto>_files.jsonl`): size, checksum (first half of the SHA-256), and modification time of every file of a mail folder. A
backup writes the line when it saves the mail, with the checksum of the `.eml` taken from what the server sent, not from the disk. Mails
from before there were records are taken down once as they are; that run is the first check. Only appended to:
`{"path","id","at","files":[{"n","s","h","m"}]}`, `{"path","from","at"}` (moved by re-sorting), `{"path","gone":true,"at"}` (accepted as
missing), `{"path","cold":true|false,"at"}` (only in the second copy, or here again; with `id` and `files`
the mail is recorded anew at the same time). The first kind may also say of the `.md` that it has the present form (`"form":2`), which folder it names (`"in"`) and that the owner changed it (`"own":true`);
`"since"` is the first `at` of a mail that was recorded anew only for its text. Earlier versions of the program pass over these.

**Check:** reads every recorded file and compares. By itself once a week, or with „Jetzt prüfen“. It repairs nothing by itself. Kinds:

- *missing*: the mail or one of its files is gone. Not if the backup has fetched the mail again into another folder. A draft and the mail
  sent under its Message-ID do not stand in for each other.
- *damaged*: unreadable, empty, no longer the same mail, or other content although the modification time is as before.
- *changed*: other content, written later.

**A `.md` the owner changed is no finding:** other content, written later, and not only zeros. The check records it as it is now, marked as the owner's, and the second copy takes it over. A `.md` that is gone, or has other content under its former time, is reported like every other file, and so is any change to the `.eml` or an attachment.

A folder moved by hand is recognised by its key. An `.eml` that is empty or only zeros is never recorded as intact. Findings are in
`<konto>_check.json` (at most 500 per account, the rest is counted), on the overview and under „Backup“, with the place of the
intact version in the second copy. Mails on the list are looked at again on every run, so a repaired one disappears by itself. „Das ist
richtig so“ records a mail as it is now, or no longer expects a missing one.
If re-sorting or its undo moves a mail on the list, its finding goes with it: new path, and its place in the second copy once the copy
has moved it too.

**Repair from the second copy:** „Unversehrte Fassung zurückholen …“ on a finding whose mail is intact in the second copy
(`POST /api/backup/files/repair`, `{account, path}`), after a confirmation. It puts back the files that are not as recorded; the others stay
as they are, and the second copy is only read.

- Before anything is written, every file needed has to match its recorded checksum in the copy. If one does not, or the copy is out of
  reach, nothing changes.
- The files are written beside the damaged ones (`<name>.mt-tmp`), forced onto the drive and read again. Only then do they take the
  place of the damaged ones, which are not kept, with the recorded modification time. If writing fails, the mail stays as it was.
- For a missing mail its folder is made again.
- The mail then leaves the list and the overview at once, and the search index is updated. Not while a backup, re-sorting, sorting,
  restoring, an account action or an index job started by hand is running (HTTP 409).

**Second copy:** a folder outside the backup folder (another drive, `\\server\folder`), chosen under „Backup“. Same layout as the
backup folder, with its own `<konto>_files.jsonl` that says what is in it, so it can take the place of the backup. Settings and state are
in `copy.json` in the data folder of Mail-Tools. Nothing in it is overwritten, and nothing is deleted except what the owner confirmed (“The period of the last place”):

- A file is copied only if it still has its recorded checksum. A mail with a damaged file is held back and reported at once.
- A mail moved by re-sorting, or when folders were brought together, is moved in the copy too. A mail gone from the backup stays in the copy.
- If a file with other content is in the way (an accepted change), it is set aside as `<name>.frueher-<time>`. Only a text the program made itself gives way to the converted one, and its ZIP goes as it did in the backup; every version of the owner is set aside.
- A file gets its name only once it is complete and on the drive (`<name>.mt-tmp` until then).
- Index and logs (re-sorting, restored mails, mails found on the server) only grow; if the one in the backup is not a continuation, the former one is set aside. Only
  `<konto>_state.json` and `<konto>_folders.json` are replaced.

The folder is recognised by `mail-tools-kopie.json`; without it nothing is written, because the drive letter may belong to another stick
today. If the folder is out of reach, the backup succeeds as usual, and the overview says how many mails the copy lacks, as soon as it
lacks any. A copy made by hand before is taken over: equal files are not written again.

- **Progress:** first every account is compared with the copy, then the missing mails are copied. `running` in `GET /api/backup/files` counts all accounts together: `done` of `total` mails and `bytes` of `bytesTotal` are in the
  copy, those of earlier runs included, and `left` says how many seconds it still takes at the pace so far (a sleep of the computer does not count). So the bar never starts anew after an interruption.
- **Stopping:** „Anhalten“ stops all that is done with the copy (copying, mails that leave or come back, the check) until „Fortsetzen“, also after a restart: `stopped` in `copy.json`, `PUT /api/backup/copy` with `{stopped}`.
  What is there stays, and so do the periods, but nothing leaves this computer meanwhile. The backup goes on, and the overview says how many mails the copy lacks. Only what the owner confirms on the overview is still deleted there.

**Check of the second copy** (`copycheck.go`): compares the files in the copy with the copy's own records. „Dateien der Kopie prüfen“ under
the folder of the copy says how often: weekly, monthly (the default) or quarterly (`checkEvery` in `copy.json`: `week`, `month`, `quarter`),
counted from the beginning of the last round. „Kopie jetzt prüfen“ starts a round at once. The first round follows the first copying.

- **Repaired by itself:** a mail that is missing or damaged there is copied again from the backup if its files here have their recorded
  checksum. The damaged file is set aside as `<name>.frueher-<time>`. The page says how many it were in the last round.
  A repair is noted in the state file (`begun`) before the copy is changed, so that it counts even if the round is interrupted right then.
- **Reported**, on the overview and under „Backup“, is what cannot be put right: a mail that is only in the copy (see „Hot and
  cold“, or gone from the backup), or one that cannot be written there. If the mail itself (`.eml`) is lost and its date is after the last
  deletion on the server, the page adds that it may still be on the mail server, unless a line in `<konto>_deleted.jsonl` says that Mail-Tools deleted it there. A mail that is damaged in both places is on the list of
  the backup, as an own finding of the file check.
- **Spread:** a round reads for three minutes each time the upkeep runs (every ten minutes), two mails at a time, and goes on after the last
  block it finished, also after a restart. One the owner started runs through. A backup or re-sorting stops it like the other steps.
- **Out of reach** is no finding: the round starts or goes on once the copy is back, and the page shows when it was last checked
  completely. Before a mail counts as damaged, the folder has to answer, and the mail is read a second time. A hanging network drive holds
  up this background run only, never a backup; answers to the interface come within seconds.
- **Letting go:** „Nicht mehr erwarten …“ takes a lost mail that is only in the copy out of the records here and there; a backup that sees
  it on the mail server then saves it again („Jetzt alles abgleichen“ for old ones). If only other files of the mail are lost, „Ohne diese
  Dateien behalten …“ keeps the mail without them. The files in the copy stay where they are. (`POST /api/backup/copy/accept`, `{account, path}`)
- Findings are looked at again once a day and whenever the records of the backup changed. State: `<konto>_copycheck.json` in the backup
  folder, valid only for this folder and this copy. API: `PUT /api/backup/copy` with `{checkEvery}`, `POST /api/backup/copy/check`, and
  `copy.check` in `GET /api/backup/files`.

**Age and space** (`ages.go`, `alter.js`): `GET /api/backup/ages` counts the mails and the size of their files by year, and what is older than each period one can choose, all of it and what of it is on this computer
(`here`, `hereBytes`). It comes from the records alone, so no folder is walked and the copy is not asked, and is counted anew only when they change (while mails move, every 20 seconds at most). The date is the one the periods go by.

**Hot and cold** (`cold.go`): „Auf diesem Rechner“ on the sheet „Wie lange Mails bleiben“ limits the backup folder (hot) to the mails of the last months; older ones are
then only in the second copy (cold), which has everything that is in the backup. `keepMonths` in `copy.json`, 0 (the default) keeps everything. A mail's
age goes by the date in the name of its folder, that is the date of the mail; without one, by the time it was recorded.

- **Leaving** is a step of its own after the copy. A mail goes only if the records of the copy have it, every file of it was read from the
  copy just then and matched its checksum, and its folder here holds exactly the recorded files, unchanged. If the copy is out of reach,
  nothing goes, however long that lasts. If a file in the copy is damaged, the mail stays, is copied again, and goes on a later run.
- **Order:** the line `{"path","cold":true,"at"}` is on the drive first, then the folder is renamed to `MAIL/.mt-umzug/<n>` and removed. After a
  crash in between, the next run finishes it.
- **Coming back:** with a longer period or „immer“, mails are read from the copy, checked, and put back with their modification times
  (`"cold":false`). One that is damaged in the copy stays there and is counted.
- **How often:** once a day per account, and whenever its records or the period changed.
- **API:** `PUT /api/backup/copy` with `{dir}` and/or `{keepMonths}`; `GET /api/backup/copy/keep?months=` says beforehand how many mails
  would leave.
- **While the copy is unfinished** a period may be chosen, but every mail stays until the copying is through. The question before says how many mails are missing there, and the sheet of the copy what leaves afterwards.
- **Changing the folder of the copy** is refused while mails are only there, unless the new folder has all of them. Not copying any more is
  refused too; bring them back first.

What the others do with a mail that is only in the copy:

- *Backup:* it counts as backed up and is not saved again, also after the duplicate index was rebuilt. With a deletion period, it is taken
  off the server only if the `.eml` in the copy matches its checksum at that moment; otherwise it stays there, and the next run looks at it again.
- *File check:* covers the backup folder only and does not miss it; the check of the second copy reads it there.
- *Re-sorting* and its undo leave it in the folder it is in, and say how many.
- *Search and restoring* read it from the copy. Out of reach, they say so within seconds (HTTP 409); the hits stay ([`suche.md`](suche.md)).

### The period of the last place

(`expire.go`, `expiredelete.go`, `there.go`) The last place is the second copy, without one the backup folder. How long mails stay there is `lastMonths` in `copy.json`: 0 (for good, the default) or 12, 24, 36, 60 or 120, one setting for all mailboxes. This is the only way
a mail is ever deleted in the backup, and never by itself: the owner confirms the very list.

**The setting:** in the copy never shorter than on this computer. A longer `keepMonths` takes it along, „immer“ there means „immer“ here. With another last place (a copy is set up or given up) it is off again. Setting it deletes nothing.

**Which mails** are on the list. All of this has to hold:

- The `Date` line is valid, from 1970 or later, and before the day the period begins. It counts, not the name of the folder and not when the mail came or moved. If the mail set out more than a week after its date (`mailparse.Dating`), it stays, and so does one without a valid date.
- It is not on the server, wherever: `<konto>_there.jsonl` does not have its key. That also protects mails with a star and restored ones. The file is written by every complete pass, that of the full match or of the first backup, and every sync adds what it sees. A mail deleted there meanwhile stays in it
  until the next pass, so the question comes after that one.
- The pass is at most 62 days old and of the same mailbox (server and user). Where nothing is matched („Backup sortieren“, or the match switched off), a sync makes a pass of its own once a month while there is a period. Everything of a mailbox that is paused, removed, or was not read as a whole
  for so long stays, and the sheet says of which. If the match asks whether too many mails are gone, its pass does not count until the answer.
- Without a Message-ID the key comes from the content, and some servers write that anew each time. Such a mail is only on the list if it was recognised on the server once (`<konto>_known.jsonl`).
- The records of the backup have it. What only the records of the copy know, because somebody deleted it in the backup folder by hand, is not asked about.
- The owner did not change its `.md`: what they wrote there exists nowhere else.

**The question** (`expired.json` beside `copy.json`, with its list in `expired-<id>.jsonl`; on this computer only) is on the overview, one for all mailboxes. „Später“ and a confirmation both put the next one off for a month, unless the period changes. One that waits for a month gets a new list. It is worked out by the upkeep
after every backup, at most once a day unless a pass or the setting changed.

**Deleting** is the first step of an upkeep run. Each mail is looked at again: still the same `.eml`, still not on the server, nothing but its own files in its folder, and a `.md` the owner never changed: a mail with notes is not even on the list. If not, it stays, and the next question decides. Then, in this order:

1. Its line goes into `<konto>_expired.jsonl` and onto the drive.
2. Its folder here is renamed to `MAIL/.mt-umzug/<n>` and removed, and its record becomes `gone`.
3. The same in the second copy, also if the mail still lies in another folder there. What was set aside there as `.frueher-…` goes along, a file of somebody else keeps the folder.

So after a crash the next run sees by the line and the records what is left. With a copy nothing begins while it is out of reach or behind; if it goes away midway, the rest waits. If the drive of the copy does not let go of a mail for a week, it stays there and the sheet says so. Another period or folder stops what has not begun.
By the records neither the file check, the check of the copy nor restoring misses the mail, by the line the full match does not, and the search is brought up to date right after. If the mail is on the server again later, it is saved anew and the line is taken back.

**API:** `PUT /api/backup/copy` with `{lastMonths}`; `expiry` in `GET /api/backup/files` and `GET /api/uebersicht` (`question`, `deleting`, `last`, `unknown`); `GET /api/backup/expired?id=…&account=…` is the list; `POST /api/backup/expired` answers, with `{id, answer: "later"}` or `{id, answer: "delete", accounts, confirm: true}`.
There is no tool for agents.

## Restore to the server (`restore.go`)

Puts mails from the backup back on the mail server: a folder under „Backup“, section „Mails auf dem Server wiederherstellen“,
one of the folders with gaps that the check of the whole account found there, or ticked mails under „Mail-Archiv“ („Mails auswählen“, or the button in the preview). One account per run.

- **Always into a new folder:** each run creates „Wiederhergestellt JJJJ-MM-TT HH-MM“ (below `INBOX.` where the server wants that), with
  ` 2`, ` 3` … if the name is taken in any case. The server has to confirm that it created the folder, and the folder has to be empty,
  before the first mail goes in. No other folder is written to, and nothing is moved, changed or deleted, not even the folder of a
  cancelled run. A second run makes a folder of its own.
- **Which mails:** those directly in the chosen folder of the backup, without its subfolders, or the ticked ones (at most 5,000). Chosen
  beforehand: only those missing on the server (the default, see below), or all. With all, and for the single mail in the preview, the
  server is not looked at; a mail that still is there is then there twice, once in the new folder.
- **What arrives:** the `.eml` as it was saved (only bare line feeds become CRLF), oldest first. Its date on the server is the `Date`
  line, or, if that is missing or makes no sense, that of the topmost `Received` line. Whether it was read is not in the backup: all are
  marked as read.
- **Plan, confirm, run:** `POST /api/backup/restore/plan` (`{ids}` of the search or `{account, folder}`) only reads and returns account,
  new folder, number, size and the first five mails. `POST /api/backup/restore/run` (`{planId}`) runs exactly that plan, once, within 60 minutes.
  `GET /api/backup/restore/job` tells the progress, `POST /api/backup/restore/cancel` cancels, `GET /api/backup/restore/folders?account=`
  lists the folders. It never runs at the same time as backup, re-sorting, sorting or account actions (HTTP 409).
- **Cancelled or broken off:** cancelling lets the mail being sent finish (at most 10 seconds, then the connection is cut). What has
  arrived stays in the new folder, the result says how many. A mail the server refuses is counted and named, the others go on; after five
  refused in a row, or when the mailbox is full, the run ends with an error. At the end the server's own count of the folder is compared.
- **Deletion period:** it leaves out every mail that was ever restored, wherever it lies by now, and everything in the folders made for
  them. The log and the row of the mailbox say how many stayed. To get rid of them, delete them in the mail program.

**Only what is missing on the server** (`missing.go`): `POST /api/backup/restore/check` (same body as `plan`) starts a job of its own that
ends with the plan for the missing mails (`GET /api/backup/restore/job`: `kind` `check` or `restore`, `progress`, `found`, `plan`; no
`plan` if nothing is missing). It is cancelled like a restore and excludes the same things. The confirmation then says how many are missing,
how many of them still are in trash or spam, and how many are there.

- **Missing** is a mail that lies in no folder of the account, whichever one it came from. Trash and spam do not count, by the server's
  mark (`\Trash`, `\Junk`) or by name (`IsTrashFolder`, `IsSpamFolder` in `internal/search/folders.go`), with everything below them. Former
  folders „Wiederhergestellt …“ do count, so after a cancelled run a second one gets only the rest. A mail found only in trash or spam and
  in a view over all folders (`\All`, `\Flagged`, `\Important`) is missing too, because some servers show trash and spam there.
  So is a sent mail of which the server only has the draft with the same Message-ID.
- Mails deleted on purpose, or by the deletion period, are missing like any other, so a folder can bring them back. Only the check of the whole account leaves out the latter.
- **Compared** by the key of the duplicate index. From the server comes only the `Message-ID` line of each mail, 1,000 per request; for
  mails without one also the size and the first 64 KB. In the backup such a mail has two keys, as saved and with CRLF line ends, because
  restoring sends it that way.
- **Reads only:** `EXAMINE` and `BODY.PEEK`, nothing becomes read.
- **All or nothing:** if a folder cannot be opened, the connection breaks off, or the server names fewer mails than it counts, the check
  ends with an error. So it does if a chosen mail is only in the second copy and that is out of reach. Half a result would call mails missing that are there.

**The whole account** („Wo fehlt etwas?“, `CheckAccount`): `POST /api/backup/restore/overview` (`{account, since}`, `since` `YYYY-MM-DD` or
empty) compares every mail of the account in the backup with the server, by the same rules, and counts per folder of the backup. On the
server it reads no more than the check of one folder. The job (`kind` `check`, `whole` true) ends with the overview, `GET
/api/backup/restore/overview`: `folders` with something missing, the largest gap first (`missing`, `trashed`, `present`), and `present` in all.

- **Trash and spam folders of the backup**, by their name and with everything below them, are marked `aside`: they stand in a line of their
  own and not in the sum. Their mails are missing even while they still lie in the trash of the server, and would hide the real gaps.
- **The deletion period** took off the server what `<konto>_deleted.jsonl` names: that is left out.
- **Date:** with `since`, mails from before it are left out, by their `Date` line. One without a valid date always counts. The field starts at `deletedBefore` of the account (`GET /api/backup/restore/folders` returns it), otherwise empty: earlier versions wrote
  down only that limit of their last deletion, no lines.
- **Restoring a folder:** `POST /api/backup/restore/overview/plan` (`{id, folder}`) returns the usual plan for exactly the mails counted, without
  another look at the server, then `run` as always. The folder is then marked (`restored`) and cannot be planned again; the others stay. If only
  a part arrived, a new check finds the rest.
- The server keeps the last overview for 60 minutes, in memory only. It is gone after a restart and with the start of the next check of an account.

**Record** `<konto>_restored.jsonl` in the backup folder (only appended to, on disk before the mail concerned is sent):
`{"meta":"start","runId","at","folder","source","total"}`, one `{"key","runId","folder"}` per mail (`key` as in the duplicate index) and
`{"meta":"end","runId","at","status","restored","failed","missing"}` (`status`: `ok` | `abgebrochen` | `fehler`). If it cannot be written,
nothing is restored; if it cannot be read, a run with a deletion period stops before it deletes. Deleting the file ends the protection.

The next backup finds the restored mails in their new folder and recognises them as backed up already (`duplicates`). In the backup they stay in the folder they had.

Tests: `go test ./internal/backup` (Sicherung gegen einen IMAP-Server im Speicher), API in `internal/server/backup_test.go`.
