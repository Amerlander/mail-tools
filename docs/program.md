# Mail-Tools: how it works

For whoever works on it; who wants to use it finds the download in the [README](../README.md).

E-Mail-Werkzeuge in einer Datei: Browser-Oberflaeche mit den Bereichen Übersicht, Postfächer, Regeln, Newsletter, Mail-Archiv, Backup und Einstellungen,
dazu die Befehle `check`, `sort` und `undo`. Geschrieben in Go, ohne Node; die Oberflaeche ist in die Datei eingebettet.

```bash
go run ./cmd/mail-tools                      # Oberflaeche starten (URL mit Token steht im Terminal, Browser geht auf)
go run ./cmd/mail-tools check --from "..." --subject "..."   # welche Regel trifft? (--help zeigt alle Angaben)
go run ./cmd/mail-tools sort --account all   # Sortier-Probelauf fuer alle Konten, mit --apply verschieben (Strg+C bricht ab)
go run ./cmd/mail-tools undo --account <konto> --run <Lauf-ID>   # einen Lauf rueckgaengig machen
go run ./cmd/mail-tools match                # what the full match would move in the backup (docs/backup.md); only reads
go run ./cmd/mail-tools numbers              # do the mail servers number their mails as the backup needs it (docs/backup.md); only reads
go run ./cmd/mail-tools rules                # check the files of the rule folder as they lie there; --format writes the house style
go run ./cmd/build                           # startbare Datei dist/mail-tools.exe bauen (siehe unten)
go run ./cmd/build -install <Ordner>         # bauen, dann die Datei im Programmordner ersetzen (siehe unten)
go run ./cmd/build -package                  # what is handed on: dist/Mail-Tools.zip, the program with a short guide in German and English (see below)
go run ./cmd/rules <Regelordner>             # einen Regelsatz pruefen (rules/CLAUDE.md)
go run ./cmd/rules -measure <Datenordner> <Regelordner>   # how many mails of the backup each rule hits, only reads (rules/CLAUDE.md)
go run ./cmd/rules -measure <Datenordner> -against <alter Regelordner> <Regelordner>   # which of them changed rules would sort elsewhere
go run ./cmd/rules -cases rules <Regelordner>   # what the general rules keep out of the spam and these do not (rules/CLAUDE.md)
go run ./cmd/build -version v1.2.3           # a release, which looks for newer ones (see "Releases und Updates")
go run ./cmd/build -notes v1.2.3             # what is new in it, from the text of its tag: checks that it is there in German and English
go run ./cmd/release check v1.2.3            # compares the draft of a release on GitHub with a build of one's own; sign then signs and publishes it (see "Releases und Updates")
go run ./cmd/texts                           # which texts have no English one yet (see "Languages")
go run ./cmd/demo                            # Vorfuehrung mit Demo-Konten auf einem IMAP-Testserver (siehe unten)
go test ./...                                # Tests
```

Needs Go 1.26 (`go.mod`), because of `emersion/go-msgauth`. An older Go from 1.21 on downloads it by itself. Go 1.27 no longer runs on macOS 12,
so take no dependency that asks for it.

## Startbare Datei

`go run ./cmd/build` baut `dist/mail-tools.exe` (rund 25 MB, reines Go ohne cgo). Doppelklick startet die Oberflaeche und oeffnet den
Browser, ohne Konsolenfenster (ab Windows 11 24H2; aeltere Versionen zeigen es wie frueher): sichtbar ist nur das Tray-Symbol, dessen
Menue Mail-Tools beendet. Braucht der Tresor das Master-Passwort, fragt ein eigenes Konsolenfenster nur dafuer danach; ein Fehler beim Start kommt als
Meldungsfenster. In einer Shell gestartet laeuft die Datei wie bisher in deren Konsole (Adresse, Meldungen, Strg+C beendet). Moeglich
macht das ein Manifest (`consoleAllocationPolicy`, `cmd/mail-tools/winres/`, eingebunden als `rsrc_windows_*.syso`). Dieselben
Ressourcen geben der Datei Name und Symbol: Benachrichtigungen, Explorer und Task-Manager zeigen „Mail-Tools“ mit dem Briefumschlag statt
`mail-tools.exe`. Nach Aenderungen an `winres/` oder am Symbol (`internal/desktop/symbol.go`): `go generate ./cmd/mail-tools`.

- **Datenordner = Ordner der Datei** (portabel): `accounts.json`, `vault.json`, `rules/`, `setup.json`, `state/`, `backup.config.json` und der Standard-Backupordner
  `MAIL/` liegen neben der Datei. Ueberschreibbar mit `MAIL_TOOLS_HOME`. `go run` nimmt den aktuellen Ordner, im Repo also den
  Wurzelordner.
- **Programmordner:** die Datei, mit der Mail-Tools im Alltag laeuft, liegt mit allen Daten ausserhalb des Repos in einem eigenen Ordner
  (`mail-tools.exe`, Konten, Tresor, `schedule.json`, Protokoll in `state/`, Backup in `MAIL/`). Das Repo selbst haelt keine echten Daten.
  `go run ./cmd/build -install <Ordner>` baut und legt die Datei dorthin, die Regeln dort bleiben, wie sie sind; laeuft Mail-Tools gerade, gilt die neue Fassung ab
  dem naechsten Start. Die laufende Instanz merkt das (Groesse oder Aenderungszeit der Datei) und bietet im Tray-Menue und oben in der
  Oberflaeche „Neue Fassung – neu starten“ an. Von selbst startet sie neu, sobald nichts laeuft, keine Vorschau aufs Anwenden wartet
  und die Oberflaeche seit 5 Minuten nicht bedient wurde (fruehestens eine Minute nach dem Ersetzen; nach einem gescheiterten
  Neustart nur noch per Klick). Der Neustart wartet, bis kein Sortieren,
  Sichern, Nachsortieren, Verbindungstest oder Indexaufbau mehr laeuft, startet die neue Datei mit denselben Angaben, Port und Token
  (offene Seiten laden sich neu) und beendet die alte. Danach fragt der Tresor beim ersten Zugriff erneut (Windows Hello, Master-Passwort).
  Das Ersetzen geschieht nach jeder Landung auf `main` von selbst: ein `post-merge`-Hook im Hauptcheckout
  (`.git/hooks/post-merge`, nicht im Git) ruft `cmd/build/post-merge.sh` auf, und das genau diesen Befehl im Hintergrund,
  Ausgabe in `dist/install.log`. Den Ordner nennt einmal `git config mailtools.install <Ordner>`; ohne ihn wird nichts installiert. Scheitert er, zeigt ein Meldungsfenster den Grund. Den Hook in einem neuen Checkout anlegen:
  die zwei Zeilen aus dem Kopf von `cmd/build/post-merge.sh`.
- **A home for the program** (`internal/umzug`): started from the downloads folder, a temporary folder or straight out of a ZIP, and still
  without data, the page first asks where Mail-Tools should live. It proposes `Mail-Tools` in the user's folder; another folder can be typed in,
  but none in the downloads or a temporary folder, none that a cloud synchronises (the backup can grow to many gigabytes), not
  `%LOCALAPPDATA%/Mail-Tools`, and none with other files in it. „Umziehen“ copies the program there, starts it with the same port and token (the page goes on
  by itself), adds „Mail-Tools“ to the start menu and takes „Mit Windows starten“ along; only the downloaded file stays behind. If there
  is a Mail-Tools in the folder already, it is opened and nothing overwritten; whoever starts the download once more is led to it.
  „Hier lassen“ keeps the place and does not ask again (`home.json` in the data folder). An installation with data is never moved, nor one
  with `--home` or `MAIL_TOOLS_HOME`. Windows only.
- **A newer download updates the one that is there:** then the button is „Aktualisieren“. It puts the downloaded program in the place of the
  old one, touches no data, and starts it; one that runs is asked to restart, which it does as soon as nothing runs. „Bisherige öffnen“
  leaves it as it is. If the new program does not start, the old file comes back. Of two releases the version decides, otherwise the time
  of the commit, which every build carries (`update.ReadEdition`; neither file is started for it). An older or equal download, or one that
  cannot be compared, only opens what is there. `go build` leaves the time out in a git worktree, so build to hand on in the main checkout.
- **Handing it on:** `go run ./cmd/build -package`, in the main checkout, makes `dist/Mail-Tools.zip` (`Mail-Tools-arm64.zip` with `-target windows-arm64`, `Mail-Tools-Mac.zip` with
  `-target macos`): the program and a short guide from the warning at the first start to removing Mail-Tools, in German (`Anleitung.html`) and English (`Guide.html`). Each is one file
  with its pictures inside. Sources: [`docs/guide/anleitung.html`](guide/anleitung.html) and [`docs/guide/guide.html`](guide/guide.html), with one look
  (`guide.css`); the pictures come from the demo. Whoever changes a page or a button they show changes both. `go test .` fails when a guide names a button the
  program no longer has, or when the two no longer have the same steps (`guide_test.go`).
  **Windows and the Mac share the two sources:** where they differ, both stand there, `<!--windows-->PC<!--mac Mac-->` (`internal/guide`), so opened in a browser a source shows the
  guide for Windows. The one for the Mac comes with `-package -target macos`. Pictures that differ are there twice, for the Mac as `*-mac.png`.
- Port 4780 (oder `MAIL_UI_PORT`), ist er belegt, ein freier. `MAIL_UI_NO_OPEN=1` startet ohne Browser.
- Weitere Ziele: `go run ./cmd/build -target all` oder z. B. `-target linux-x64,macos` (Dateien `dist/mail-tools-<os>-<arch>`, the Mac app
  below). Linux ist nicht erprobt; dort gibt es kein Symbol und als Schutz des Tresors nur das Master-Passwort.

## Mac

`go run ./cmd/build -target macos` makes `dist/Mail-Tools.app` for both processors of the Mac and packs it as `dist/mail-tools-macos.zip`, which
the updates take. With `-package` it also makes `dist/Mail-Tools-Mac.zip`, the app with the guide, for whoever is new (“Handing it on” above).
It needs macOS 12. AppKit, keychain, Touch ID and text recognition are called without cgo (`purego`), so it builds on every system. Only the seal
(`codesign`) needs a Mac: an app built elsewhere runs when copied over, but as a download macOS calls it damaged. Releases are built on a Mac.

- **Place and data** (`internal/macapp`): an app is replaced as a whole, so its data cannot lie beside it as under Windows. It lies in
  `~/Library/Application Support/Mail-Tools`. Started from the downloads folder, the app asks whether it may move into the folder „Programme“
  (or replace the one there: of two versions it proposes the newer one); „Hier lassen“ is remembered in `home.json`.
- **Menu bar** (`internal/desktop`): the envelope at the top right has the same menu as the symbol under Windows; a click opens the menu, as
  usual there. No symbol in the Dock, except while a dialog is open. Results come as notifications, which macOS asks about at the first start.
- **Start at sign-in:** a file in `~/Library/LaunchAgents`. macOS lists it under System Settings › General › Login Items.
- **Vault:** its key lies in the keychain, which gives it only to Mail-Tools. With „Touch ID oder Mac-Passwort“ the program asks before it fetches
  the key, once per start; „Schlüsselbund“ never asks. That Touch ID guards the key itself needs an Apple developer account.
- **Mail servers** (`internal/discover`): macOS looks MX and SRV up. If the program asked the DNS server itself, mostly the router, macOS would
  ask whether it may find devices on the local network. That question comes only for a mail server in one's own network.
- **Updates** arrive as under Windows; the app is replaced as a whole.
- **No Apple developer account so far.** A downloaded app has to be allowed once: open it, „Fertig“, then System Settings › Privacy & Security ›
  „Dennoch öffnen“ („Open Anyway“; the guide shows it). macOS knows such an app by its exact contents, so after every update the keychain asks once more: „Immer erlauben“.
  With an account: `MAIL_TOOLS_MAC_SIGN="Developer ID Application: …"` signs the build with `cmd/build/entitlements.plist`; the
  notarisation (`xcrun notarytool submit`, `xcrun stapler staple`, then pack again) is still to be added to the workflow.

## Releases und Updates

They are at `https://github.com/Amerlander/mail-tools/releases`. How the repository became public, and what is still open: [`docs/plan/release-plan.md`](plan/release-plan.md).

- **Two kinds of builds.** A release carries its version (`go run ./cmd/build -version v1.2.3`, which the workflow calls with the tag) and
  looks for newer ones. Every other build has none, shows its commit and never looks, above all the one that a landing installs into
  the program folder: hook and updates never get in each other's way. `mail-tools.exe --version` says which one it is.
- **How an update arrives** (`internal/update`, Windows and Mac): at the start and once a day the program asks GitHub for the newest release. It
  reads the signature of that release first ("The signature" below): without a right one nothing is downloaded. Then it downloads the file for its system and processor, compares it
  with the check sum that was signed, and only after that unpacks it, sees that it starts and says the announced version, and puts it
  in the place of its own file. The restart is the one described above: by itself once nothing runs and nobody uses the page. If anything goes
  wrong, the old program stays, the page says why, and it tries again the next day.
- **„Einstellungen › Programm“** shows version and newest release, with „Jetzt suchen“. Switching off „Updates von selbst installieren“
  (`update.json` in the data folder) leaves it at a line at the top with „Jetzt aktualisieren“; a click there restarts as soon as nothing runs.
- **Making a release,** in the main checkout:
  1. `git tag -a v1.2.3`, look at the notes with `go run ./cmd/build -notes v1.2.3` (`dist/notes.md`), then push the tag. `.github/workflows/release.yml` tests, builds
     for Windows (x64 and ARM) and the Mac and leaves a draft, which nobody is offered. For each of them it has the package with the guide, to which the product page links, and the bare program, which the updates take.
  2. `go run ./cmd/release check v1.2.3` needs no key and publishes nothing. The tag has to be the same here and on GitHub and its commit on `main`. Then it builds everything in a
     fresh clone, with the Go that `go.mod` names, and compares it with the draft, also the notes. What it has seen is in `dist/release/v1.2.3/manifest.txt`.
  3. `go run ./cmd/release sign v1.2.3` with the main key in `MAIL_TOOLS_RELEASE_KEY`: signs that manifest, adds the signature to the draft, sees that the files there are still the same and
     publishes. The key lies in the owner's vault (claude-secrets, entry `mail-tools-release`): an agent may start the command with `secret_run`, the owner sees it in a window and approves it with Windows Hello,
     each time anew. Without the variable the command asks for the key in the terminal.
- **The text of the tag** is what people read under „Was ist neu“, in both languages: a line per change, what they notice and not what was rebuilt. If one language is missing or
  has fewer changes than the other, there is no release.

  ```
  Deutsch:
  - Die Suche findet jetzt auch Text in Anhängen

  English:
  - The search now finds text in attachments, too
  ```
- A program that still offers to move out of the downloads folder does not look yet; that comes in its new place.
- To try it: `go run ./cmd/demo --update` (below).

### The signature

An installation takes only what is signed with a key that never was on GitHub (`internal/update/sign.go`), so taking over the account there is not enough to give everybody another program.
`mail-tools-signature.txt` in the release holds the version and the SHA-256 of each file by its name, signed as one text with Ed25519. So an old program cannot come as a new one, nor
one for another system as the right one. The public halves are in `internal/update/release-keys.txt` and built into the program. If the signature is missing or wrong, „Einstellungen › Programm“ says so, and
neither the file nor the page of that release is offered. Versions 1.0.0 and 1.0.1 know no signature and pass over it; for them the names of the files stay as they are.

- **What `check` can compare.** The Windows programs are the same to the last byte when they are built with the same Go. The ZIPs hold the time of their making, so their contents are compared, and that nothing else is in them.
  The app was sealed on a Mac: its list of files, `Info.plist` and symbol are the same, and so is the program, to the last byte, but for the block at its end that `codesign` writes and the entries that point to it.
  That block may hold check sums only, no rights and no signer. What cannot be made here are these check sums and their list, `CodeResources`; neither is run, and wrong ones only make macOS refuse the app
  (the workflow has tried that it does not).
- **Two keys.** The main key signs. The spare one signs nothing and is for the day the main one is gone; every installation knows both.
  - Main key: in the vault; on paper or a USB stick, at home; in the password manager.
  - Spare key: on paper or a USB stick only, somewhere else than the backup of the main key; not on the computer and not in the password manager.
- **Making them,** once: `go run ./cmd/release keys` in a terminal of one's own (Windows Terminal or PowerShell). It refuses anywhere else, so an agent never gets to see a key. Each is shown once, on a screen that
  leaves nothing in the history of the window, and has to be typed in again from its backup before it counts. A key is 14 groups of 4 characters, with a check sum that finds a slip of the pen, so it can be written down by hand.
  Into the vault, in a second window while it is shown or later from the backup: `claude-secrets setup secret mail-tools-release MAIL_TOOLS_RELEASE_KEY`. If the clipboard was used, copy something else afterwards and delete the entry from
  its history (Windows key + V). For the USB stick, write the file straight onto it, in PowerShell `Get-Clipboard > E:\key.txt`: an editor keeps copies of its own. The command writes only the public halves into the repository; commit them.
- **Trying out a backup:** `go run ./cmd/release key` asks for a key without showing it and says which one it is.
- **Getting it back,** on a new computer or with a new vault: try the backup out as above, then `claude-secrets setup secret …` as above, typed in by the owner from the backup. Nothing changes in the program.
- **Main key lost or stolen:** `go run ./cmd/release keys -lost main`. The spare key becomes the main one, a new spare key is made. Put the former spare key into the vault under the same name and make the
  other backups, commit the file, and publish a release. It is signed with the key that all installations know already, so it reaches also those that have skipped some, and from then on they no longer take the old key.
  If it was stolen, do that at once: until an installation has that release, it takes what the thief signs, if they also have the account on GitHub.
- **Spare key lost or stolen:** `go run ./cmd/release keys -lost spare` makes a new one; the next release brings it to everybody.
- **Both lost:** no installation takes an update any more. Everybody has to download the next version by hand.
- `sign` refuses a key that the release before does not know: those who have it would refuse the new one.

What this does not protect:

- **The first download,** and every later one by hand. A browser knows nothing of the signature, so whoever has the account on GitHub can put another program there for new people. The same goes for a newer download that
  „Aktualisieren“ puts in the place of the old one.
- **The owner's computer.** Whoever controls it can change the source, the command or what it shows, wait for the next approval, or read the key while it is used.
- **The source itself.** `check` proves that a release was made from the source here, not that the source is good. What was merged from GitHub unread is signed with it.
- **No news.** With the account on GitHub one can hold back updates or delete releases; an installation then stays as it is.

**Licences** (`cmd/notices`): Mail-Tools is under the MPL 2.0 ([`LICENSE`](../LICENSE)). „Einstellungen › Programm“ says so, links to the source and to the licences of everything from others in
the program file, `packages/ui/public/lizenzen.txt`. After a change of `go.mod`: `go run ./cmd/notices`; its test fails when the file is out of date. What does not come as a Go module
(PDFium with its libraries, the npm packages of which parts were ported) has its texts in `cmd/notices/texts`.

**No personal data:** `go test . -run Personal` looks for a list of words in the program file, in all files in Git and in their names. The list is kept outside the repository, beside the rule folder that
`git config mailtools.rules` names, or in the file `MAIL_TOOLS_WORDS`; without one the tests are skipped.

## Product page

`site/` is the page that presents Mail-Tools, for GitHub Pages at `https://amerlander.github.io/mail-tools/`. It is plain HTML, CSS and
JavaScript without a build or a library; `.github/workflows/pages.yml` publishes the folder when it changes on `main`. To look at it, serve the
folder with any static web server, such as `python -m http.server -d site 4860`; opened as a file it shows only its pictures.

The page begins with a film, drawn live with WebGL2, that tells in six steps what Mail-Tools is: a clean inbox, and an archive of all mails that belongs to the reader.

| Step | In `index.html` | Shows |
| --- | --- | --- |
| 1 | `#top` | the flood; one letter is yellow, the one from Nina |
| 2 | `#look` | the dry run: the letters line up and get their stamps |
| 3 | `#sort` | the tidy shelf, with the button that takes the run back |
| 4 | `#copy` | only the archive, filling year by year. That these are copies is said by the text, and there is only one yellow letter in the picture |
| 5 | `#find` | the search, which one can try |
| 6 | `#file` | the letter as a file, `.eml` and `.md` |

An ordinary page follows: what happens to every new mail and the choice for each mailbox, the check of the backup, the AI (which is not in the film), and the rest. The film comes
back once at the end („One mail left. Go and answer Nina.“).

The page stops at the steps itself (`js/page.js`), without the browser's scroll snapping, which jumped back after slow swipes and pulled the page up further down:

- One swipe, one stroke on the touchpad, one flick of the wheel or one key is one step, however long it glides on. The next one counts only once the film has arrived.
- Turning back is possible at any time, and the dots at the edge lead anywhere.
- Between two steps the film runs at its own pace, never on the finger. `SCRIPT` in `js/film.js` says which second shows which place in it, `STEPS` where it stops.


| File | Holds |
| --- | --- |
| `index.html`, `js/words.js` | the English texts, the German ones; in `js/words.js` also the mails and rules one can try („You can always see why …“) |
| `js/page.js` | the steps and the scrolling, texts, the search, the Undo button, the choice for each mailbox, the rule of a mail, the tour of the program |
| `js/film.js` | the camera, the light and the way of the letters, all from the place in the film (`SCRIPT`, `SHOTS`, `LIGHTS`) |
| `js/world.js`, `js/shaders.js` | the renderer: letters, shelf, archive, shadows, depth of field |
| `js/mails.js` | the invented senders and mails; the search runs over them |

The program uses the last two rows and `js/math.js` as well, for its opening film (`packages/ui/public/auftaktfilm.js`, there under `welt/`): `go test .` says if a change here took something
away from it. After a change to the renderer look at both.

`?lang=de` or `?lang=en` picks the language, `?level=0` to `3` pins the quality of the picture (0 is the best) that otherwise adapts to the
computer. With reduced motion, after the pause button, or on a computer that is too slow for it, the steps become stills; without WebGL2 or JavaScript the pictures
`img/top.jpg` and following stand for it, one for each step and `download.jpg` for the end (`-tall` for phones). They are screenshots of the film without its texts, in English, 1600 × 1000 and
720 × 1410, and need taking again when a scene changes. `share.jpg` (1200 × 630) is the picture that others see when they get a link to the page.

`?film=1` keeps the film moving where the page would show stills because the processor draws alone or the picture is too slow, as in a browser without a window; reduced motion and the
pause button still count. It needs WebGL2 all the same: a device without a suitable one, such as the Android emulator, shows only the pictures, with `?film=1` and with `?level` too.

Two commands are for whoever works on the film. They serve `site/` themselves, without a demo, and need only Chrome or Edge:

```
go run ./cmd/shots -film            the pictures of all steps and of the end, in both sizes
go run ./cmd/shots -film copy find  only these; the names are the ids of the chapters in index.html
go run ./cmd/shots -film -out <f>   into another folder, to look at them
go run ./cmd/shots -film -check     swipes through the film and checks that each swipe is one step
```

The pictures are stills, as with reduced motion. If the browser cannot draw the film, the command says so and leaves the old pictures. `-check` uses the wheel in a desktop window and
a finger on a phone-sized page: once forwards through the six steps to the page below, once back, and two swipes in a hurry, which are one step. It prints for each swipe where it
led and ends with an error when that is not the next step. That takes about a minute, without a graphics card ten or more. It says nothing about Safari, whose engine (WebKit) it cannot drive: try that by hand.

The screens of the program (`img/*.webp`) stand in `index.html` in both languages, the English ones as `*-en.webp`. `style.css` displays those in the language of the page, and the browser
only loads what is displayed; so the script in the head sets the language before the first picture is there, and changing it loads each picture once at most.

They and the pictures of the guide (`docs/guide/*.png`, the English ones `*-en.png`) are taken by a command, without anything to install but Chrome or Edge:

```
go run ./cmd/shots                  all of them in both languages, in about three minutes
go run ./cmd/shots overview rules   only these, in both languages; -list shows the names
go run ./cmd/shots -lang en         only those in English
go run ./cmd/shots -out <folder>    into another folder, to compare
```

It starts the demos it needs (below) with fresh data folders, goes to each view, waits until it is there, and ends what it started. Which picture shows what, at which size,
is the table in `cmd/shots/table.go`. If a view does not come up, for example because a button is called something else now, the command says which picture and what it waited
for, leaves the old one, takes the others and ends with an error. `wahl` needs Claude Code and Codex installed and signed in (it only asks for that and uses
nothing of the limit), `umziehen` Windows.

The texts talk to the reader: “you” for what one does or gets, “we” for those who make Mail-Tools, but never so that it sounds as if we saw anybody's
mails. First come the clean inbox, the backup and the tools around them. An AI is a help one may switch on, and the page says that nothing needs it.

## Demo

`go run ./cmd/demo` startet Mail-Tools zum Vorfuehren, ohne echte Konten und Daten: zwei IMAP-Testserver im Speicher mit den Konten
info@beispiel.de und privat@beispiel.de und ein paar Beispielmails (INBOX und weitere Ordner), dazu ein frischer Datenordner
`%TEMP%/mt-demo-*` mit `accounts.json`, Tresor (Master-Passwort `demo-master`, keine Abfrage) und Backup-Ordner `MAIL/` darin.
Auf stdout steht genau eine Zeile `Demo läuft: http://localhost:<port>/?token=<token>`, Hinweise auf stderr; Strg+C beendet.

- `--port` (Standard 4792, ist er belegt, ein freier), `--dir <ordner>` statt des Temp-Ordners (leer, neu oder von einer frueheren Demo).
- Geschrieben wird nur im Datenordner: kein Browser, kein Tray-Symbol, kein Autostart, nie der bisherige Backup-Ordner; Variablen wie
  `MAIL_CORE_VAULT` oder `MAIL_SEARCH_INDEX` gelten fuer die Demo nicht. Der Ordner bleibt nach dem Beenden liegen.
- Die Testserver leben nur im Speicher: jeder Start beginnt mit denselben Mails, auch mit `--dir`.
- `--lang en` starts it in English, with English mails, senders and folders (`cmd/demo/english.go`: a new or changed mail of the demo gets its English text there, a test names what is missing).
  What `--leer`, `--gewachsen`, `--doppelt`, `--mails` and the like add stays German, and so does what stands in the attachments.
- A fresh data folder comes with 30 days of earlier runs (`cmd/demo/verlauf.go`), one day of them with 2,243 mails, some days without a run and
  one undone run: for the chart and the list of runs under „Postfächer“. The schedule sorted both accounts every two hours, single mails came in between, and two runs were by hand. Their mails exist only in the log, so undoing such a run finds none.
- `--benutzt` shows Mail-Tools after some use (`cmd/demo/benutzt.go`): it makes own rules, four of which only suggest (for „Zum Durchgehen“), and syncs twice before „Demo läuft“
  appears, after 6 to 17 seconds. The overview then has mails of five new senders under „Unbestätigt“, among them „Bank Lindenau“ with a failed check, and „Töpferhof
  Lindenau“ without a rule under „Braucht dich“. „Vielleicht kein Spam“ has four mails of three senders, one of them a machine in one's own network. On a busy computer it takes longer, and so it does with
  many mails (`--mails 1000`: about a minute): the command waits as long as something goes on, here and with `--abgleich` and `--agent`. If a run fails (it does with `--geloescht verweigert`) or nothing new is to be seen for two minutes, it ends and says why. It does not go with `--leer`, `--update`, `--umzug` or `--download`. With `--dir` on the folder
  of an earlier demo the rules are not made twice; the unconfirmed mails shown are then those of that demo and lie in the inbox again, so take a new folder to judge them.
- `--abgleich` starts with the backup of an earlier version that differs from the mailbox (`cmd/demo/abgleich.go`), for the full match. In „Info“ 20 mails were moved as in a mail program after
  the backup, and old ones deleted. „Jetzt synchronisieren“ matches both accounts: „Privat“ without a question, „Info“ asks on the overview and at the mailbox before anything moves. In „Privat“ two mails were sorted by the rules in the backup only and
  go back. To see mails vanish, delete some in the mailbox of the demo with a mail program and take „Jetzt alles abgleichen“ under „⋯“ on „Postfächer“; with `--mails 400` there are enough for the question about more than 100 at once.
- `--backup-sortieren` is `--benutzt` with „Privat“ on „Backup sortieren“ (`cmd/demo/backupsortieren.go`). After its mails were filed in the backup, one was moved, one deleted and one marked as spam in the mailbox, and three new ones have
  come, one of them in the spam folder that the rules would take for a receipt. „Jetzt synchronisieren“ files the two others and leaves the rest where it lies. In „Info“ three old mails are only in the backup, and one receipt was moved to „Archiv“ by hand: make a rule for `ebon@rewe.de`, and the hint
  on „Regeln“ and the overview counts the receipts on the server, in the backup of „Privat“ and only in the backup of „Info“, not the one moved by hand. „Ansehen“ moves them in one run.
- `--methoden` has one mailbox for each method (`cmd/demo/methoden.go`): that is `--backup-sortieren` with a third account, „Verein“, that is only backed up. The rules know the senders of three of its mails, and leave them where they are.
  It does not go with `--doppelt` or `--abgleich`.
- `--gewachsen` is `--benutzt` with own rules that have piled up over 13 months (`cmd/demo/gewachsen.go`): one is doubled, one has no hits, and of one four mails were moved by hand.
  Then „Assistent › Regeln optimieren“ has something to tidy up.
- `--ordner-regeln` adds rules for a folder (`cmd/demo/ordnerregeln.go`): mail of a customer goes from the inbox of „Info“ to „Kunde Muster“, and a rule for that folder takes the invoices on. „Zur Buchhaltung“ and
  „Bitte einsortieren“ hold mails the user dragged there, for a rule for all mails of a folder and for another default folder. With `--benutzt` three mails of the customer arrive after the runs, so that the dry run shows the chain.
  Of the mails in „Kunde Muster“ two are older than 30 days, for a rule by the age that moves them to „Archiv“. „Töpferhof Lindenau“, for whom there is no rule, sends an invoice as well, for a chain made by the assistant or an agent.
- `--neue-regeln` starts with the supplied rules of the end of December 2026 (`cmd/demo/neueregeln.go`, from `internal/rules/testdata`), so that „Regeln“ says what is new and better since. The user has changed a rule and a
  list, switched one rule off, deleted two and made one of their own.
- `--datum` adds mails whose date does not fit their delivery: one from the future, one dated far back, and a genuine one that was held up on its way (`demoDated`).
- Codes and links to sign in lie in the first inbox, on both sides of their limits (`demoSignIn`): the PayPal code waits for the first five minutes after the start, that of Kickstarter for twelve, that of ChatGPT for thirteen; a dry run after that sorts them.
- `--umzug` shows the first start of the downloaded program instead (Windows only): it builds the exe into `Downloads` of an invented user's
  folder under `%TEMP%/mt-demo-*` and starts it there, without data. The new folder and the start menu (`Startmenü`) are in there too. The
  program runs on after the command has ended, until it is closed with its symbol in the notification area.
- `--download neuer` (or `gleich`, `aelter`) shows a download started beside an installed Mail-Tools 1.0.0 with the demo accounts (Windows
  only): 1.1.0 offers to update it, 1.0.0 and 0.9.0 only open it. With `--laeuft` the installed one runs meanwhile; stderr says where. If
  the command is not ended with Ctrl+C, end `mail-tools.exe` in both folders as well.
- `--leer` starts a new installation without accounts, for the assistant („Interface“). `info@beispiel.de` has a full inbox of some years and a folder „Rechnungen“ of its own (“Invoices” with `--lang en`)
  (`--mails` says how many mails) and has written to Anna Berger, Lisa and „Steuerbüro Hansen“, so after the first backup „Braucht dich“ asks only about „Töpferhof Lindenau“, and the spam rules, which would take a mail of Anna for a fraud, leave it alone from the first count on; other addresses lead to each of its dead ends; stderr lists them. The password is always `geheim`. Windows
  Hello is invented there, so the real one is never asked: `--hello da`, `fehlt`, `abbruch` (cancelled the first time) or `wartet` (its first window lies behind the browser until „Nach vorn holen“; also without `--leer`, see „Tresor“). Leave the assistant,
  end the demo and start it again with `--dir` to see it go on where it was. `privat@beispiel.de` is meant as the second account, and „Mit Windows starten“ is
  invented there too, so that „Nächste Schritte“ can be ticked off to the end. For „KI einrichten lassen“ the stand-in without AI suggests a folder for „Töpferhof Lindenau“; `--leer --claude`
  starts the installed Claude Code instead and `--leer --codex` the installed Codex (one to a few minutes, some of your limit, on the invented mails), both options together let you choose;
  `--leer --ohne-claude` shows what the choice says where neither is installed.
- `--ki-regeln` is `--leer` after „KI einrichten lassen“ (`cmd/demo/kiregeln.go`): before „Demo läuft“ appears it connects `info@beispiel.de` and `privat@beispiel.de`, chooses „Postfach sortieren“ for both, lets the stand-in
  suggest, applies its draft, moves the mails and ends the setup. The page opens the overview, and „Regeln“ has the rule of the assistant for „Töpferhof Lindenau“ with a folder of its own.
  If a step fails, the command ends and names the step and what the server said; it also ends if nothing new is to be seen for two minutes, but waits as long as something goes on. On a busy
  computer it took 98 seconds until the address appeared, with `--mails 300` 53. It needs a new data folder: open that of an
  earlier demo with `--leer --dir`. It does not go with `--claude`, `--codex`, `--ohne-claude`, `--benutzt`, `--gewachsen`, `--update`, `--umzug` or `--download`.
- Who checks the senders, with `--leer` in the assistant and then under „Postfächer“, „⋯“, „Bearbeiten …“: at `info@beispiel.de` the provider, at `privat@beispiel.de` Mail-Tools, at
  `werbepost@beispiel.de` Mail-Tools only in part, because that provider changes the mails, and at `neu@beispiel.de` it is „noch nicht sicher“. 20 seconds after that was found, 24
  more mails arrive there (stderr says so), and after the next backup the provider is found to check. Without `--leer` the first two are there from the
  start, „Privat“ is known after the first run, and `neu@beispiel.de` can be added in the settings.
- `--update` starts the program itself as version 1.0.0 (Windows only), with the demo accounts and a server that stands in for GitHub:
  version 1.1.0 is offered, and „Jetzt suchen“ then finds 1.2.0. Both are signed with a key made for this demo. The 1.3.0 that comes next is signed by somebody else: it is not
  installed, and „Einstellungen › Programm“ says why. If the command is not ended with Ctrl+C, end `mail-tools.exe` in the data
  folder as well.
- `--geloescht neu` starts with „Bestellungen und Belege“ deleted in the first account while its server still lists it, as the level above
  „Rechnungen“: sorting creates it again. With `verweigert` the server refuses that.
- `--doppelt` adds a third account, `verein@beispiel.de`, whose server separates the levels of its folders with “.”, with a backup of an earlier version in which two
  folders are there twice. Build the index under „Mail-Archiv“ to see them, then back up „Verein“: each is there once. The re-sorting run of 40 days ago can still be undone.
- `--mails 6000` puts that many more mails into the first inbox, to try long lists.
- `--alte 400` puts that many more old, signed mails into the folder „Haus“ of the second account and makes the DNS slow, to watch the check of old
  mails: back up, then see „Stand …“ under „Mail-Archiv“. Cancel it there, or end the demo and start it again with `--dir` (it then goes on after a minute). Last comes „Ihr
  Angebot vom Herbst“, there without the option too: from „Nicht geprüft“ it turns to „Domain bestätigt“, and after the next update of the index
  „Solarthermie“, a word that stands only in its PDF, is found.
- On the page „Assistent“ a stand-in without AI answers (`internal/assistant/standin`): „Posteingang ansehen“ asks where the mails of „Töpferhof Lindenau“ should go and leaves a real
  draft; „Ordner vorschlagen“ makes a folder for them at once, and because „Privat“ has a folder „Töpferhof“, „Regel-Entwurf“ then asks whether the two are one. Of sentences it understands
  „Mails mit „Termin“ im Betreff sollen im Posteingang bleiben.“ and, for a chain of two rules, „Alles von Töpferhof in einen Ordner, die Rechnungen davon weiter.“ `--claude` starts the installed Claude Code there instead, `--codex` the installed Codex, with your own sign-in and on the invented mails; that uses a little of your limit. Both options together show the choice „Wer dir hilft“. `--voll 12000` puts that many
  mails of about 1,300 senders into the first account, to see what a large mailbox uses (stderr shows it after every run). With `--fallen` the page the stand-in builds on „Regel-Entwurf“ has a script, a picture
  from outside, a form and a link at its end, which must all do nothing.
- `--agent` backs up, switches the access for agents on and adds an agent for both accounts; stderr shows its `claude mcp add` command. Set up the
  passkey at the `localhost` address (it is called „Mail-Tools Demo“ in the password manager). Notifications appear on stderr.
  To see changes, ask the agent for a rule for the mails of „Töpferhof Lindenau“ (none sorts them yet), to sort, and to undo that; a rule for the
  subject „Freispiele“ shows the warning about spam. With `--ordner-regeln`, ask for a rule for all mails in „Zur Buchhaltung“, for a chain into „Archiv“, or for everything from „Töpferhof Lindenau“ into a folder of its own and the invoices on from there. For drafts, ask it to answer Anna Berger's request for a workshop; „Info“ has a drafts folder
  marked by the server, „Privat“ one that is found by its name. The next backup makes the draft appear in the search.
- Second copy and file check: under „Backup“ choose a folder for the copy (stderr suggests one), back up, change a few characters in
  an `.eml` under `MAIL/` in the data folder, then „Jetzt prüfen“. „Unversehrte Fassung zurückholen …“ repairs it from the copy.
- Hot and cold: with such a copy, choose 3 months for „Auf diesem Rechner“ under „Wie lange Mails bleiben“; the four mails in „Rechnungen“ leave `MAIL/`. Rename the
  folder of the copy to see what happens while it is out of reach.
- Attachments: back up, then search for „Wärmepumpe“, a word that stands only in PDF attachments. Three mails are found; the PDFs of an
  unconfirmed sender and in spam hold the word too and are not read, one PDF is damaged and one picture has no text. „Stellfläche“ stands only in a Word file, „Badezimmer“ in a table, „Ölleitung“ in a
  scan, „Typenschild“ in a photo. By their names all are found: „Kontoformular“ is a ZIP of an unconfirmed sender, „Montageplam“ has a typing error.
- Opening them: open „Ihr Angebot 4711“ in the search: a PDF and a picture open in a tab, the others are downloaded.
- „Unbestätigt“: the demo is an installation from before the switch „Neue Absender ohne Bestätigung“, so it is on (with `--leer` it is off). Press „Jetzt synchronisieren“ under „Postfächer“ twice, or start with `--benutzt`. The first backup tells whom one knows, the second run sets mails of new senders aside, one of
  them with a failed check. In the account „Privat“ the provider notes nothing, so Mail-Tools checks the signatures itself (keys from an invented DNS): „Paketdienst Nord“
  and „Umfrage Zentrum“ go, the signed ones stay, and so do „Chor Lindenau“ (old) and „Kita Regenbogen“ (DNS disturbed), both „Nicht geprüft“.
- Spam and trash: „Postfächer“, „⋯“, „Neu sortieren …“, „Welche Mails“, „Spam“. In the account „Info“ three mails of Anna Berger and Werkstattbedarf Kühn are ticked; a fake invoice, mails that forge the owner, their domain or Anna, one that
  is not confirmed and one of a machine in one's own network stay under „Bleibt im Spam“. In „Papierkorb“ only Anna's unread mail is ticked.
- `--nachzuegler`: after the first run that sorts one more mail arrives, „Einladung zum Kunstpreis 2027“ of a new sender. Compare with „Neu sortieren …“ and
  move its mails: this one is in „Unbestätigt“ and not backed up yet, so „Ansehen“ offers to load it from the mail server.
  It also shows „Bilder im Backup“: its logo lies on the internet. The demo stands in for the internet and names on stderr every picture it is asked for.
- `--vermerke`: now that provider does note who is genuine, which Mail-Tools has to learn first. After the first backup the notes count for old mails as
  well: „Danke für Ihren Besuch“ (120 days old) is „bestätigt“, and so is „Kita Regenbogen“. `sender-notes.json` in the data folder says what was learned.
- Rules that combine signs: switch „Spam und Betrug“ on under „Regeln“, then make a dry run. „Rechnung 2026-4471“ is a fake and goes to
  the spam; „Rechnung 2026-0193“ looks the same but its sender is confirmed, „Druckerei Sommer“ is unsigned but names itself, and the
  newsletter about invoices stays, as a newsletter is no invoice.
- Spam rules and people one knows: back up once, so that Mail-Tools learns whom one knows, then switch that group on and make a dry run.
  „Das Haus meines Onkels“ from Anna Berger and „Dein Paket liegt bei uns“ from the parcel shop at the domain of Werkstattbedarf Kühn stay, with the reason
  beside them. The same parcel shop with a failed check and a stranger with that name go to the spam.
- Newsletters: back up first, the page takes its senders from the search index. Requests to unsubscribe go to a sender on this computer
  (`internal/unsub/unsubtest`), never to the internet; stderr names a page that lists what arrived there. „Technikmarkt Volt“ does not
  confirm, „Gartenwelt“ goes on after unsubscribing.
- Adding an account: `neu@beispiel.de` with the password `geheim` is found and works, on a third test server. For any other domain the demo
  asks the internet like the real program.
- `--altbestand` is `--methoden` with mails of twelve years in each of the three mailboxes, some with a star (`cmd/demo/altbestand.go`), for the periods: under „Backup“, „Wie lange Mails bleiben“, choose one for a mailbox „Auf dem Server“, read the question and take „Jetzt synchronisieren“.
  What is older than five years is no longer on the server, except for the mails with a star: choose „5 Jahre“ for the last place, with a second copy (stderr names a folder for it) or without, and a few seconds later the overview asks whether those mails may go.
  With `--langsame-kopie 400ms` each mail takes that long on its way to the second copy: to watch the copying, stop it, and choose a period while it is not finished.
- Copying to another account: compare „Info“ with „Privat“ under „Postfächer“, „⋯“, „Mails übertragen …“, or add `neu@beispiel.de` as above and take that
  one, an empty account. Compare again afterwards: nothing is missing any more.
- Restoring: under „Backup“, „Wie lange Mails bleiben“, keep the mails of „Info“ on the server for only one year and synchronise, which takes the four mails in „Rechnungen“ off the server, then restore that folder.
  With 2 years only one of the four goes, and „Nur Mails, die auf dem Server fehlen“ brings back just that one.

## Languages

The interface speaks German and English: pages, messages of the server, the menu beside the clock, notifications, and what the assistant writes. At the first start it takes the
language of the system (German on a German one, else English); under „Einstellungen › Programm“ and on the first page of the assistant for a new installation it can be changed at any time. The
choice is `language.json` in the data folder.

The German text stands in the source, where it is said, and is the key to the English one (`internal/lang`). There are two catalogs:

- **Pages** (`packages/ui/public`): `packages/ui/en.json`. The pages need no function around their texts. When the interface is in English, the texts of a `.js` or `.html` file are exchanged
  as it is read out of the program. A text is a whole literal or a whole piece of HTML, with the `${…}` in it; the English one uses the same ones, in its own order. `in` holds what one file
  says differently, `code` what looks like a text and is none. What a script compares or uses as a class is left alone (`pages.go`), so never compare with a text that is shown.
- **Go**: `internal/lang/en.json`, asked by `lang.T("… %s", x)`, `lang.Errorf`, `lang.Error` (also for variables of a package) and `lang.Word` (for constants and tables). Dates have a layout in the
  catalog too, numbers go through `lang.Number`.

A new or changed text therefore needs its line in the catalog. `go run ./cmd/texts` names every text without one, every line nobody uses any more, and `%s` or `${…}` that do not fit; `go test .` fails
with the same. To look at it: `go run ./cmd/demo --lang en`. The guide is there twice, as a page in each language (“Handing it on” above).

**The target folders** get their names once, at the first setup: “Reading”, “Orders and receipts”, “Unconfirmed” in English, „Lesen“, „Bestellungen und Belege“, „Unbestätigt“ in German. As long as there is
no account and nothing was sorted, choosing the language on the first page renames them too. After that they are folders on a mail server, and the language changes none of them
(`internal/rules/foldernames.go`). The English names are lines of `internal/lang/en.json` like every other text; `rules/` stays one set, because rules name only keys.

The instructions in the rule folder go with it the same way: `GUIDE.md` in English, `ANLEITUNG.md` in German, until anything was sorted. A folder that exists keeps the one it has.

German in both languages: what stands in a log already, and the commands in the terminal.

Why not a library such as Wuchale, Paraglide or Intlayer: they all come as a step of a JavaScript build, and there is none here. The idea of the first, to leave the texts where they are and to
find them there, is the one used.

## Interface

- **The opening film** (`auftakt.js`) comes before the first page of a new installation, also before the question for a fixed folder, and only once per browser (`mt-auftakt` in its
  storage). It is skipped with a click, Esc or Enter, left out without 3D or on a computer that is too slow, and with reduced motion only its closing picture is shown. „Einstellungen › Programm“ plays it
  again. To look at single moments, open a new installation with `?standbild` and call `auftakt.zeige(12)` in the console, with the second wanted; to see it anew, delete `mt-auftakt`. What
  it is for and has to keep to is in [`DESIGN.md`](../DESIGN.md).
- **The assistant** opens by itself on an installation without accounts (`#einrichtung`, `einrichtung.js`, `internal/server/einrichtung.go`) and leads
  from connecting mailboxes to the first sorted mails, with „Rückgängig“ there too. „Später weiter“ leaves it
  at any point, the overview then offers „Einrichtung fortsetzen“; how far it got is in `setup.json`. Whoever has accounts already never sees it.
  - First one or several accounts are connected. **Each is asked for its method** right after it, „Was soll mit diesem Postfach geschehen?“, with the one chosen last ticked beforehand (`method` in `setup.json`; the first time „Postfach sortieren“). The answer is
    set at once and can be changed until the setup is done, but no run sorts there before, neither on the server nor in the backup. Where every mailbox is only backed up, the setup is done with that; the AI may still suggest rules, for later.
  - Then the user chooses: **„KI einrichten lassen“**, where an AI writes a draft of folders and rules for all of them, or **„Selbst einrichten“**,
    where each account goes through first look, suggestions, preview and moving, one after the other. A `setup.json` from before this choice has no `way` in it and goes on by hand.
  - With the AI the setup is on „Assistent“ and „Regel-Entwurf“, with a strip above them instead of the sidebar: it suggests, the user checks and changes, takes the rules over, then moves the mails.
    „Selbst einrichten“ in the strip changes the way at any point: a draft stays, rules taken over apply, and the count by hand uses them. A draft thrown away leads back to the choice.
    An account with a folder that fits gets it here as well („dein Ordner“), one without gets the names of the account before; „Anderer Ordner …“ in the folder's row changes that. The switch for new
    senders stands last among the rule groups. After „Nicht verschieben“, „Doch nur sichern“ ends the setup and sets the mailboxes to „Nur sichern“.
    What the AI needs and sees is under „The assistant“ below. If the AI is missing or signed out, the choice says how to get it and both ways stand side by side.
  - **With „Backup sortieren“** the steps are the same, but nothing is moved: folders and rules are chosen, the preview shows which mail goes into which folder of the backup, and the first sync files them there. **With „Nur sichern“** there is nothing to go through.
    The AI looks at all mailboxes, whatever their method. On „Regel-Entwurf“ only those sorted on the server have mails to move; one sentence says what the rules do in the others.
  - No account is sorted by a run until its first mails were moved here, or there was nothing to sort. It is backed up.
  - It says what a provider wants before a password is typed (app password, IMAP switched on, no way in at Microsoft: `internal/provider`). If signing in fails,
    neither account nor password is kept. The vault is made along the way: Windows Hello, or the Windows account where Hello is not set up.
  - By hand all steps speak of the same mails, because there is one dry run behind them, over the whole inbox and without the limits of other dry runs, with every
    rule group on. The ticks only decide which of its mails are shown and moved. They are the switches of „Regeln“
    (`rule-groups.json`). One bar in the colours of the folders goes through all of them: grey stays, pale would move, full colour has moved, which the server counts for each
    folder (`folders` in `GET /api/sorter/job`). After 60 minutes or a restart it counts again and keeps the ticks. Below them stands the switch for new senders nobody confirms („Unbestätigt“), off
    and without a number: it only begins to count after the first backup.
  - Whom the user knows, the assistant asks the mailboxes themselves, because there is no backup yet and the spam rules leave these senders alone („Sortieren und Regeln“ below). By hand and with the AI it
    first reads, headers only, the recipients of the newest 5,000 sent mails and the senders of 5,000 mails that have lain in a folder for 30 days (500 per folder), of all accounts it is setting up. It keeps
    them in memory only. After 15 seconds it goes on with what it has. For 20,000 sent mails and 16,000 filed ones that took 1.6 s from a server on the same computer, 8.5 s over a simulated line with 50 ms
    and 2 MB/s, and the full 15 s with 150 ms and 200 KB/s. If the folder with the sent mails is missing or cannot be read, the count goes on, and the text of the spam group no longer promises that
    senders the user knows are left alone. (`internal/sorter/early.go`, `internal/server/vorab.go`)
  - Folders the mailbox has already are suggested where their name fits (`usual` in `folders.json`), marked „dein Ordner“; „Anderer Ordner …“ picks another or a
    new one without counting again. If two would fit, a new one is suggested. Mails that were in a folder stay, also with undo.
  - An account it entered has no date in `sorter.since`, and later runs take the whole inbox as well, unless the owner sets a date („Sortieren und Regeln“ below).
  - The first look also says who checks the senders here: the provider, Mail-Tools itself, or too few mails to tell yet. „Bearbeiten …“ of the mailbox under „Postfächer“ says
    the same („Absender geprüft“), and follows by itself what later runs find out ([`docs/suche.md`](suche.md), "Who checks here"). If there is nothing to sort, the assistant
    ends with a page that says so.
  - Where „Spam“ is the provider's own spam folder (`\Junk`), spam goes to „Spam-Verdacht“ instead (`notJunk` in `folders.json`, [`rules/CLAUDE.md`](../rules/CLAUDE.md)),
    because many providers empty theirs after some weeks.
- **„Nächste Schritte“** on the overview follow the assistant (`internal/server/schritte.go`): what it moved, with „Ansehen“ and „Rückgängig“, and what is open:
  back up, sort by itself, second account, a look at what is left in the inbox. What is set up ticks a step off, never a click, and a new account without a backup opens that step again. Sorting by itself
  is done with a schedule and the start with Windows; with a master password the schedule is enough, and the list says that nothing runs in the background then. The step says
  what that does with the methods of the mailboxes: only back up, sort in the backup, or sort the mailbox.
  While the list is there, „Noch nie gesichert“ is no problem but a step. „Liste schließen“ ends it for good. An installation without `setup.json` never has it.
  - **A second account** goes through the same assistant (`#einrichtung?konto=neu`, from the list). It gets the folder names of the
    account before once, even where a folder of its own would fit; the ticks count for all accounts anyway.
  - **„Posteingang ansehen lassen“** leads to the assistant (`#assistent?was=posteingang`) after the first backup, with the number of mails left in the inbox. It is done once the assistant
    has finished „Posteingang ansehen“ (`looked` in `setup.json`; what it did in the setup does not count), or once an agent of the user's own has made a call.
  - **An agent of the user's own** is connected under „Einstellungen › Programm“. The step links there (`#einstellungen/programm?erster`, `agentschritt.js`), and then „Einen KI-Agenten helfen lassen“ stands on top: what an
    agent is and who gets what it reads, then an access with its command, the passkey, and a first prompt with the number of mails left in the inbox. This
    access is set to „Vorschlagen“, so it saves and moves nothing without an approval for each change. It needs a backup, because rules are tried out on it.
    The command is shown once; as long as nobody has come in with it, the page gives a new one (`POST /api/agenten/{id}/befehl`) and the old one ends.
  - Before the first backup, „Backup“ says where it goes, how much space is free there and that nothing is deleted from the server.
- **„Übersicht“** (start page): about one screen. The heading says what waits („6 Absender warten auf dich“), after a problem if there is one, and „Alles läuft“ only if neither
  is there; below it the last and the next run. Then „Braucht dich“, what was sorted since the last look, and a button that runs
  everything, always with the same name: „Jetzt synchronisieren“. While it runs, the page says what is being done. Nothing counts what could be sorted, and what waits for the owner in an account that is not sorted is left out, since nothing there could be moved.
- **„Postfächer“:** the mailboxes with their method, how they stand and „⋯“, the schedule, the chart and all runs with undo („Die Seite „Postfächer““ below). **„Regeln“** and, while there is one,
  **„Regel-Entwurf“**. **„Newsletter“:** who sends them, unsubscribing. **„Mail-Archiv“:** all backed-up mails, with the search. **„Backup“**. Under „Einstellungen“:
  **„Programm“** with agents, the start with Windows, pictures in the backup, the protection of the passwords, language and version.
- **Sidebar:** a field that searches the archive, these pages, and at the bottom the mailboxes, one line each. A click on one opens its mails in the archive. Only where something is wrong, paused or not backed up yet does it say
  so in words, and leads there. Up to 900 px it is a drawer behind the menu button. The interface follows the light or dark setting of the system.
- **Folders** have a fixed icon and colour, the same on every page and for every account, always together with the name. They belong to the
  folder (`folders.json` of the rules); subfolders share the colour of their top folder. The accent colour is only for the main action.
- **„⋯“** holds the rarer actions of a row or page: test the connection, edit, change the password, remove; check a backup completely;
  undo a run; rebuild the index; download a mail, show it in the backup folder, restore it.
- **The mail window** (`mailfenster.js`) shows the mails something is about over the page, so that nobody leaves it to look at them: the list at the side, the open mail beside it, and the arrow keys go through the list.
  The subject in every list of mails opens it (`mailliste.js`: comparison, runs, rules, setup, drafts of rules, mails too old, requests of agents), so do the examples of a rule and „Ansehen“ on the overview and
  at the runs. Below the mail stands what the list has for it („Falscher Ordner“), and the way to the page that has more („Rückgängig machen …“, „Im Archiv weitersuchen“). Up to 900 px the list and the mail take turns.
  Where the mails of a list have ticks (comparison, setup, draft of rules), „Mit verschieben“ below the open mail is the same tick; in the list at the side the space bar sets it, and a mail that was taken out says „bleibt liegen“ there
  (`wahl` of a group). A mail that was not ticked from the start says „kommt mit“ once it is.
  A list names a mail by its Message-ID or its folder in the backup, and `GET /api/suche/stelle` finds it in the index. One that is not backed up yet comes from the mail server, but only on a click, stays unread there and is not
  saved (`POST /api/suche/holen`, `internal/server/mailansicht.go`). The dialog of „Unbestätigt“ and „Zum Durchgehen“ is the same window with something to decide.
- **Addresses:** a page is `#postfaecher`, a part of it `#postfaecher?laeufe` or `#postfaecher?automatik` (`data-teil` in the page; it is unfolded and scrolled to). Addresses of
  earlier versions (`#ablauf`, `#einstellungen/konten`, `#sortieren`, `#sortieren/laeufe`, `#zeitplan`, `#einstellungen/programm?zeitplan`, `#einstellungen/agenten`, …) still lead there, through `ALIAS` in `navigation.js`: tray, notifications and bookmarks use them.
- **List of runs** (under „Postfächer“, `GET /api/laeufe`, `internal/server/laufliste.go`): one row per run somebody started, with all its accounts, how many mails went to which folders, „Ansehen“ and
  „Rückgängig“, which takes back every account of the run. It joins `runs.jsonl` with `moves.jsonl`, so runs of the command line and corrections by hand are in it, too, and a run
  under way stands on top. What „Neu sortieren …“ moved in the backup alone stands in the same row and is undone with it, or has a row of its own („Nur im Backup“); so do the runs of earlier versions that sorted the backup (`<account>_sortlog.jsonl`). A run
  that only counted on the server says how many mails stayed there. A comparison is not in it.
  - **What ran by itself is put together** (`laufzeitraum.go`): the schedule, mails that had just come in, and runs whose starter nobody knows (the command line, and all but the last 500, which are all `runs.jsonl` keeps). The last seven days, today
    included, are one row each, what is older one row a month; the month the seven days reach into ends before them („1. bis 23. Dezember“). A run alone in its time keeps its usual row, and one under way stands alone. By hand, tray, agent and mails the owner moved: always a row each.
  - **A day** names each error once, with how often and when last, and is marked „Fehler“ only if its last run failed. „Rückgängig“ takes back all of its runs that were not taken back yet: with one sign-in for each account, the newest run first, so that a
    mail moved twice gets back to where it was at first. If one account fails, the others still go back. **A month** has no „Rückgängig“ for all of it, and no errors.
  - **„Ansehen“** of a row opens its mails in the mail window. „Rückgängig machen …“ there leads to the page of these runs; for what ran by itself on some days (`#postfaecher?zeitraum=2026-12-01..2026-12-23`) it has each run with its own
    undo, also those that moved mails in the backup alone. Where there are only such, „Ansehen“ opens that page at once.
  - **„Seit deinem letzten Besuch“** above the rows counts as the overview does (below) and opens the same mails.
- **Chart above the runs:** mails sorted per day in the last 30 days, read from `moves.jsonl` without undone runs, with what was filed in the backup, stacked by area: the top folders, in their colours. The legend has the
  numbers of all days, or of the day one points at; pressing an area leaves it alone in the chart, on its own scale. The scale follows the
  usual days; a bar far above them is cut, shows a gap and carries its number. Numbers of
  neighbouring cut bars move apart, with a line to the bar where they no longer stand over it; if they do not all fit, the largest stay.
  Arrow keys go through the days.
- **„… Mails sortiert“** on the overview: how many since the owner last looked, on the server or filed in the backup („Backup sortieren“, from `<account>_sortlog.jsonl`; `internal/backup/filed.go`), without undone runs, and one bar that shows how they divide among the areas, as the assistant does for the inbox. An area's subfolders are in its tooltip. „Ansehen“ lists these mails
  (`#postfaecher?seit=<offset>`), and once the list is there they count as seen; opening the overview
  changes nothing. Until the first look the count starts with the current day. The mark is a place in `moves.jsonl` (byte offset, in
  `seen.json` in the data folder; for what was filed in the backup, its time): the end of what the overview had read, not the time of the click, so mails that a run moves in between stay
  new. If the file is lost or does not fit the log, the count
  starts with the current day again.
- The address names the view (`#postfaecher?sortieren`), so reloading and the browser's back button stay in place. The former tab names
  (`#konten`, `#regeln`, `#backup`, `#suche`, `#zeitplan`) still lead to the right view.
- „Alles läuft“ gives way to a list of problems when a password is missing, the last sorting or backup failed, a backed-up mail is missing,
  damaged or changed, the second copy is behind or has damaged mails that cannot be replaced, an account was not backed
  up for 48 hours (or two schedule intervals, if longer; without a schedule once the backup counts as out of date), or the search index is behind.
- **„Braucht dich“** is one list of the senders that wait for a decision, each of them once, however many accounts the mails are in: first new ones that are not
  confirmed (below; a failed check or the owner's own address on top), then senders with at least 5 mails in the inbox that no rule matches, as of the account's last
  sorting run. People are left out, that is, every address the owner has written to, from whichever account: their mails stay in the inbox on purpose. Who that is comes from the sent
  mails in the backup, so an account that waits for its first backup reports no sender without a rule yet; one that is not backed up at all reports them. A sender who is both is asked about as a new one first. Five rows show, „… weitere anzeigen“ brings the others; a row has at most two buttons, the rest is under „⋯“.
  „Nicht mehr melden“ hides a sender there (that exact address, for all accounts) until „Wieder melden“; sorting does not change, a rule
  that matches still moves the sender's mails. The hidden senders are in `hidden-senders.json` in the data folder.
  „Als Spam markieren“ makes an own rule for that exact address (all accounts) to „Spam / Werbung & Gewinnspiele“, without asking; the
  next run moves the sender's mails, those already in the inbox too, and deleting the rule ends it.
- **„Zum Durchgehen“:** mails that are to be noticed but ask for nothing. They stay in the inbox after a run, because their rule only suggests its folder (`"suggest": true`, „Nur vorschlagen“ in the rule dialog) or because
  a rule waits until they are read; codes and links are here only once their time is over. The overview groups them by day, by folder or by both. „Wegsortieren“ marks a mail as read and moves it where its rule wants it, „Alle … wegsortieren“ does
  that for a whole group, and „Ansehen“ leafs through a group: each word on a mail shows the next one. The rows go at once and the server follows, so what is pressed meanwhile goes out together. „Rückgängig“ brings the last ones back, unread again if
  they were unread; all of them are runs under „Postfächer“ as well. They do not count as sorted since the last look, and the backup follows as after „Falscher Ordner“. „Im Posteingang lassen“ (under „⋯“) ends the suggestion for that mail, and no run moves it.
  A mail that was starred meanwhile stays. Each run writes the list to `suggestions.json` beside the logs, so the overview asks no mail server. (`internal/sorter/suggest.go`, `internal/server/vorschlaege.go`, `packages/ui/public/durchgehen.js`)
- **„Unbestätigt“:** sorting sets mails aside in a folder of that name, for two reasons. **Always** those of new senders whose check failed, and those where somebody forges the owner's own address: these are
  real warning signs. **Only with the switch „Neue Absender ohne Bestätigung“** („Regeln“, below the rule groups; for all accounts) also those of new senders whom nothing confirms, which hits
  genuine ones too, a customer's first mail say. In a new installation it is off, and the assistant offers it; one from before there was the switch goes on setting them aside until it is switched off.
  It is `neueAbsender` in `rule-groups.json`; a file that does not name it means on. Switching moves nothing: mails in the folder wait there, and the overview goes on asking about them.
  Not confirmed means: neither the owner's
  mail provider (DKIM, SPF, DMARC) nor, where that notes nothing, the signature Mail-Tools then checks itself ([`docs/suche.md`](suche.md), "Where a mail comes from"). A failed check or the owner's own
  address comes before the rules, which go by names; only own rules and spam rules come first. If the sender is just not confirmed, only mails no rule matches
  are set aside. Left alone are people written to, senders with filed mail older than 30 days (outside inbox and spam), machines in one's own network, and mails that are read,
  starred or without a Message-ID. Nothing is set aside before the first backup with sent mail, because it tells whom the owner knows, nor
  by the own check in a mailbox with too few signed mails to tell whether its provider changes them. The overview asks about each sender of the last 30 days, under „Braucht dich“. „Ansehen“ opens the sender's mails in a dialog, as the backup
  has them, with the same two answers below: „Absender ist echt“ moves the mails to the inbox and makes an own
  rule that keeps the sender there; „Spam“ moves them to the spam without a rule. Both are a run in `moves.jsonl` (rule `von-hand`), undone
  like any other. A mail that is not backed up yet (sorted, but no backup since) the dialog loads from the mail server on a click („Vom Mailserver laden“), just this one:
  it stays unread there, is shown by the same rules (cleaned HTML, no script, remote images blocked) and is kept only in memory. „Nicht Bestätigte ausblenden“ („⋯“ of the list) is remembered in `unconfirmed.json`, the mails stay in the folder. (`internal/sorter/unconfirmed.go`,
  `internal/server/unbestaetigt.go`)
- **The mails behind the numbers:** the dry run lists its mails by target folder and those that stay (no rule, an own rule for the inbox, a spam rule but a sender one knows, or a star). Without its tick
  a mail stays this time only; the next run moves it, unless it has a star by then. Moving applies exactly the dry run minus these mails.
  Every run lists its mails too, read from `moves.jsonl` („Mails ansehen“; `#postfaecher?run=<account>|<runId>`, repeatable).
- **„Falscher Ordner“:** beside every sorted mail in the lists of the runs stands the rule that moved it, and a button
  that moves it to another target folder or back to the inbox with one click. The mail then stays there: no run, no re-sorting of folders or of the
  backup moves it again, and the backup follows ([`docs/backup.md`](backup.md)). For the next ones the dialog offers a rule,
  filled in from the mail and with the folder it went to, the inbox too; if an own rule sorted it, that rule, because it would come first. In `moves.jsonl` a correction is a run of
  its own with the rule `von-hand`: undone like a run, not counted as sorted. Undoing the original run leaves the mail alone. It is found by
  its Message-ID in the folder where the log saw it last; without one, or if the owner has moved it in the mail program, the dialog
  says that it cannot be moved. (`internal/sorter/correct.go`, `POST /api/sorter/korrektur`)
- **Run history:** `runs.jsonl` in the data folder, one line for each run started from interface, tray, schedule or by an agent (when, started by what,
  mails moved, accounts backed up, errors, frequent senders without a rule), the last 500. The program can do without the file; it only
  feeds the overview and the list of runs. Runs of the command line are not in it, but what they moved is in the list all the same, from `moves.jsonl`.

## Konten: eine zentrale Liste

Alle Werkzeuge lesen die Konten aus `accounts.json` im Datenordner (nicht im Git, Vorlage: `accounts.example.json`):

```json
{ "info_example.de": { "label": "", "imap": { "host": "imap.example.de", "port": 993, "user": "info@example.de" },
  "method": "sort-server",
  "sorter": { "enabled": true, "sources": ["INBOX"], "folderPaths": {} },
  "backup": { "enabled": true } } }
```

- Der Schluessel (`info_example.de`) ist der Kontoname und zugleich der Schluessel im Tresor. Neue Konten bekommen ihn aus der Adresse
  (`@` wird `_`, kleingeschrieben).
- **Every account has one method** (`method`, `internal/accounts/method.go`), chosen under „Postfächer“ in its row (`methode.js`). Every run goes by it:
  - **„Nur sichern“** (`backup`): the mailbox stays as it is. New accounts start with it, also in the setup, until the question there is answered.
  - **„Postfach sortieren“** (`sort-server`): the inbox is sorted by the rules on the server too, after the backup.
  - **„Pausiert“** (`"paused": true` beside the method): neither of the two.
  - **„Backup sortieren“** (`sort-backup`): the mailbox stays as it is, and every new mail is filed by the rules in the backup when it is saved. There it stays, whatever becomes of it in the mailbox ([`docs/backup.md`](backup.md),
    “The rules at the backup”). Before there were methods, an account got it where the owner had sorted the backup, but not the mailbox; it also has it if its method was lost.
- **Only „Postfach sortieren“ can move on the server.** The connection itself refuses it for all others: `imapx.Dial` gets what the caller may do (`internal/imapx/access.go`), only reading if it does not say.
  That holds for every run, agents, the assistant, the command line, undo, „Falscher Ordner“, „Unbestätigt“ and „Vielleicht kein Spam“, and the page does not offer them there. Three things the owner asks for still
  add mails to any mailbox: restoring, copying to another account and the draft of an agent. One thing moves there: the former version of such a draft goes to the trash (“Agents”). One thing deletes there, with every method, and only once the owner has switched it on: the deletion period („Auf dem Server“ under „Wie lange Mails bleiben“, see “Backup”). Undoing an earlier run works again once the account is back on „Postfach sortieren“.
- **`sorter.enabled` and `backup.enabled`** are the two switches of earlier versions. They are written to match, so that such a version on the same folder sorts nothing it must not. If the fields contradict each other,
  because an earlier version or a hand changed them, the more careful one counts: without `sorter.enabled` nothing is sorted. `account-methods.json` beside it remembers the methods, because an earlier version drops the
  field when it saves an account. At the first start with methods each account got the one that matches what its runs did before.
- `sorter.sources` is the default folder, in which the rules apply that name no folder of their own ("Rules for folders" below).
- Passwoerter stehen nie in dieser Datei, sondern nur im Tresor, sonst `IMAP_PASSWORD`, sonst Abfrage (nur Kommandozeile).
- The interface and its messages call an account by its `label`, else by its address (label and address, if two accounts share a label).
- **Hinzufuegen und Pflegen:** unter „Postfächer“, „Postfach hinzufügen“ (E-Mail, Server, Port, Passwort, Methode, „Speichern & testen“).
  Im Menue „⋯“ des Postfachs „Bearbeiten …“ (Name, Beschreibung, Passwort, Verbindung testen, Ordner, Server), Pausieren und Entfernen (entfernt nur Eintrag und Tresor-Passwort, keine Mails oder Backups).
- **Copying to another account:** „Mails übertragen …“ under „⋯“ of a mailbox, for changing the provider or making one account
  out of two, on request also the mails that still arrive there later ([`docs/transfer.md`](transfer.md)).
- **The server finds itself:** once the address is filled in, Mail-Tools looks for the IMAP server and fills in server and port
  (`internal/discover`). It asks the provider's autoconfig file, the SRV records in the DNS, Mozilla's list of providers, the same for the
  providers the domain's mail goes to (MX records), and last tries usual names and the first four mail servers of the domain themselves
  (the way to Netcup's `mx….netcup.net`). Only a server that answers with a valid certificate counts.
  Nobody is sent the address, only its domain, and Mozilla only if the provider itself publishes nothing. A server typed in by hand stays.
- Fehlt `accounts.json`, gibt es keine Konten; das erste neue Konto legt die Datei an.

## Tresor

Verschluesselte IMAP-Passwoerter in `vault.json` im Datenordner (ueberschreibbar mit `MAIL_CORE_VAULT`), angelegt unter
„Postfächer“, solange es noch keinen gibt; den Schutz nennt „Einstellungen › Programm“. Drei Modi, beim Anlegen gewaehlt:

- **Windows Hello:** Schluessel im TPM, jeder Start fragt einmal nach PIN, Fingerabdruck oder Gesicht. Every new vault makes a key of its own
  (its name is in `vault.json`), so a second installation on the same PC leaves the first one's alone.
- **Master-Passwort:** AES-256-GCM mit scrypt, einmal pro Start abgefragt (Kommandozeile auch `MAIL_SORTER_MASTER`).
- **DPAPI:** an das Windows-Benutzerkonto gebunden, keine Abfrage.

On the Mac, Touch ID and the keychain take the place of Windows Hello and DPAPI (see „Mac“).

**While somebody is asked**, only what needs a password waits. Which accounts there are, and so every page, is there at once: the vault has one lock for the question and another for its file
(`vault.go`), and nothing may hold the second one while it waits for a person. After four seconds every page says at the top what is asked and that the window may lie behind the browser
(`GET /api/tresor`, `tresorfrage.js`), and the progress of a run says that it waits. „Nach vorn holen“ looks for the window of Windows Hello and brings it before the others (`front_windows.go`);
on the Mac and for the master password there is only the note. `go run ./cmd/demo --hello wartet` shows it: „Jetzt synchronisieren“ waits until the button is pressed.

Eine mit der frueheren Node-Fassung angelegte `vault.json` bleibt lesbar.

## Die Seite „Postfächer“

One list of all mailboxes (`postfaecher.html`, `postfaecher.js`). **„Jetzt synchronisieren“** does in each what its method says (“Konten” above), and **„Automatisch synchronisieren“** beside it says how soon that happens without anybody
(„Hintergrund, Tray-Symbol und Zeitplan“ below).

- **One mailbox alone:** the arrows beside its „⋯“ synchronise only this one (`syncknopf.js`; `POST /api/kurz/run` with `{account}`). The same button is in the sidebar, at „Deine Postfächer“ for all of them and at each mailbox, where it shows when one points or tabs to it, without a mouse always; it
  turns as long as its mailbox is being worked on. It is a run like any other, with `only` in `runs.jsonl`, but the schedule still counts from the last run of all, and the overview keeps what went wrong in the others.

- **How a mailbox stands:** „Neues und Verschobenes: heute 9:00“ for the fast sync, „Alles abgeglichen: Sonntag“ for the full match, with „Backup sortieren“ only „Neue Mails: heute 9:00“, and in a third line what the last run did there, or what came in since (`cameIn` in `GET /api/uebersicht`). The same row says what is wrong with
  the way to put it right: the password is missing, the last run failed, a chosen folder is gone, a question of the full match is open. The server names the account at every such problem (`internal/server/uebersicht.go`), so overview, sidebar and page say the same.
- **The method** opens as a dialog with the three of them; only the chosen one shows its settings: „Nur Mails ab“, how often everything is matched, and where vanished mails go. After a change the row says what holds from the next run on. Where something is left to tidy up, it offers
  „Ansehen, was umzieht“, now or later: „Neu sortieren …“ after a change to one of the sorting methods, the comparison of backup and mailbox when the rules had sorted the backup before. No mail moves without that.
- **„⋯“** has what one does with a mailbox: „Neu sortieren …“, „Jetzt alles abgleichen“, „Mails übertragen …“, „Bearbeiten …“, „Pausieren“, „Entfernen …“. What it is set to stands under **„Bearbeiten …“**: name, description (for agents, "Agents" below), password, test of the
  connection, target folders, default folder and server.
- **A question of the full match** turns into what becomes of the answer, in its place on the overview and in the row of the mailbox: „kommt gleich dran“, „wird verschoben“, done. So several can be answered right after one another; the server carries them out in their order, also
  after another job that is running (`abgleichantworten.go`, `GET /api/backup/match/answers`, `abgleichantworten.js`).
- **„Neu sortieren“ ends with „Fertig“:** how many mails moved and where, the way back to the mailboxes, „Rückgängig machen“ and „Weitere Mails sortieren“. Until the last one is pressed the sheet offers no comparison.
- **Views of the page:** the address says which one is open (`sicht.js`, `data-sicht`): `?run=…`, `?seit=…` and `?zeitraum=…` list mails of runs, `?sortieren` is „Neu sortieren“, `?abgleich` the comparison with the mailbox, `?uebertragen` copying to another account, otherwise it is the list. What is running
  stands on top in all of them.
- **The mailbox decides on the folders of the backup**, so the search names the folder where the mail is in the mail program. Only with „Backup sortieren“ the rules decide on them, when a mail is saved.
- **„Neu sortieren …“** applies the rules of today to what is sorted already, with both sorting methods: in the menu of a mailbox, with „Welche Mails“ for the folders („Folders sorted again“ below). With „Postfach sortieren“ it moves
  the mails on the server, their copies follow, and then come the mails that are only in the backup; with „Backup sortieren“ it moves them in the backup alone. One comparison, one row in the list of runs, one undo.
- **The hint after a change of the rules** (`internal/server/hinweis.go`, `regelhinweis.js`): „5 Mails lägen nach deinen Regeln jetzt in einem anderen Ordner“, on „Regeln“ and the overview, with „Ansehen“, which starts that comparison. It is counted in the background from the
  backup, without asking a server, and counts only mails that lie where a rule put them, not those the owner filed or was asked about. „Ausblenden“ holds until the rules change again (`rules-hint.json` in the data folder).
  „Ansehen“ starts the comparison once and then leads back to it, with its ticks, as long as it can be applied (60 minutes) and the rules are the same (`GET /api/sorter/dryrun/{id}/gilt`). A sync meanwhile leaves it as it is; only a comparison of the inbox is over with a sync, which sorts those mails itself.
- **The result of a run** on the overview („Fertig: …“) stays until the owner puts it away with „Ausblenden“, starts the next run or closes the page.
- **The comparison** (`internal/server/vergleich.go`): one sentence says how many mails change folder, how many folders are created, and that nothing is deleted. The
  table has each folder with its mails now and afterwards; a folder that is new in an account is marked. A click on it shows the mails with a tick each. It also says what stays
  in the inbox and why: a star, older than the period, or put back by the owner.
- **A run** (`internal/server/ablauf.go`; by hand, from the overview, the tray or by schedule) goes in this order, so what changes on the server lies in the backup before.
  If the backup of an account fails, its mailbox is left alone in this run and the others go on. A paused account is left out.
- **There are no ticks for the steps any more.** `steps` in `schedule.json` stays for an earlier version on the same folder and is written to match the methods: `server` is on as long as an account has „Postfach sortieren“.
  If such a version takes it off, no account is sorted from then on, until the owner chooses the method again.
- **Neither the schedule nor the setup sorts a mailbox by itself:** the owner chose the method, in the setup or here. After „Rückgängig“ for what the setup moved, the mailbox is only backed up, otherwise the next run would sort it again.

## Sortieren und Regeln

Mit der Methode „Postfach sortieren“ sortiert jeder Lauf den Posteingang per IMAP nach Regeln in Ordner, ebenso „Neu sortieren …“ und `mail-tools sort`. Bei diesen beiden kommt zuerst der Vergleich, ein Probelauf;
„… Mails auf dem Server verschieben“ bzw. `--apply` verschiebt, jede Verschiebung steht im Protokoll, und jeder Lauf laesst sich rueckgaengig machen. Mails mit
Stern werden nie angefasst. Fehlende Zielordner legt das Verschieben selbst an.

- **Which mails:** the whole inbox, in every account and every run, or the default folder chosen for an account, and the folders that have rules of their own ("Rules for folders"). Whoever wants to leave older mails alone in an account sets a date there, „Nur Mails ab“ at the method
  (`sorter.since` in `accounts.json`). It counts in every run, also for `mail-tools sort` (`--since` sets another one for a single run); „Neu sortieren …“ starts with it for the inbox, and the result says so. The date for all accounts of earlier
  versions (`since` in `schedule.json`) went into the accounts. Without a date nothing is left out.
- Regeln: `folders.json` (Zielordner), `common/*.json` (alle Konten) und `accounts/<konto>/*.json` (ein Konto) in einem Regelordner, Format und Arbeitsweise in
  [`rules/CLAUDE.md`](../rules/CLAUDE.md), Schema `rules/rules.schema.json`, `rules/kinds.schema.json` and `rules/lists.schema.json`, Beispielfaelle `rules/fixtures.json`.
  Pattern lists that several rule files need stand once, in `lists.json` (`internal/rules/lists.go`); a rule folder without that file works as before.
- **The rule folder** (`<data folder>/rules`, `internal/rules/folder.go`) belongs to the user. The first start fills it with the general rules (`rules/` here), their test
  cases, the schemas and instructions for the user and their agents (`GUIDE.md`, in a German installation `ANLEITUNG.md`); own rules and switches that lay beside it move in. No update ever changes it by itself ("Newer supplied rules" below). If it cannot be
  created, the rules that applied before go on applying, and the next start tries again.
- **It has versions:** the folder is an ordinary Git repository, written without a Git program (`internal/versions`). Mail-Tools sorts by the last version taken over,
  never by the files as they lie there, so a typo stops nothing. „Regeln“ says when files were edited; „Prüfen und übernehmen“ makes them the next version. A
  file that does not load is refused with the reason and the line. A test case that would go elsewhere is shown with the rule that takes it now, and adapted if the user
  agrees. Own rules, switches, „Als Spam markieren“ and agents make versions, too, and never take unchecked edits along. „Verlauf“ lists all of them; „Zurückholen“ makes a new version with the content of an
  earlier one.
- **A draft** („Regel-Entwurf“, begun under „Regeln“) is a copy of the rule folder in `<data folder>/rules-draft/rules`, to try changes before they apply. Its dry run takes the whole inbox of every
  account and compares with the rules of today. The page shows its folders with these numbers, and in each the folder of every account, the rules with their reasons and example mails. A second try
  reads only what is new on the server; the texts read for it are kept in memory for an hour.
  - **Changes by hand:** rename a folder, choose another one for an account, take out a folder or a rule, switch a rule group that is off. „Behalten“ and „Wie heute lassen“ bring back a rule of
    today that the draft takes out, switches off or changes: at its place, with its lists, its folder and its test cases (`internal/rules/draftkeep.go`). The dry run then starts by itself, and
    the page says what is different from before.
  - **Questions** come from Mail-Tools, by names and senders: folders of the accounts with similar names, a folder of that name with mails of others in it, a spam folder that belongs to the
    provider in one account only. An open one keeps nothing back. „Zusammenlegen“ says where mails go from now on; what lies in the other folder stays there.
  - **Rule groups that are off,** spam above all, stand apart with the mails they would take.

  Nothing of it applies before „Regeln übernehmen“, which makes rules, test cases and folder choices one step: a version in „Verlauf“, or nothing at all. Moving the mails of the same dry run is a step of its own, which can be left out; „Rückgängig“ brings them back.
  What changed in the rules meanwhile (by „Falscher Ordner“, an agent, another window) is merged entry by entry and never lost; where both changed the same, the page asks which one counts.
  There is one draft at a time, it survives a restart, and throwing it away deletes `rules-draft`. Files edited in the rule folder itself start one with „Erst ausprobieren“.
- **With Git:** a commit on `main` applies as soon as it passes the check, until then the version before it does. Other branches do not count. Mail-Tools
  commits as „Mail-Tools“, runs no hooks and sends nothing anywhere.
- Once a data folder had rules of its own, the general ones never apply there again: if the folder or its versions are missing, nothing is sorted and a message says what
  is wrong.
- `check` and `sort` take another set with `--rules <folder>`, to try it before it applies. Without `--account` they take the one account the set has rules
  for, else the only account that is sorted.
- **Rules that combine signs:** beside sender, recipient, subject and text a rule can ask what is known about the sender (`origin`), whether
  answers would go to another domain (`replyTo`), whether the text names the sender's domain (`senderInText`), where
  the links lead (`links`), whether one shows another web address than it opens (`disguisedLink`), whether a domain is spelled to look like another
  (`linkSpelling`, `senderSpelling`), whether the sender's name or the subject has look-alike letters (`nameSpelling`, `subjectSpelling`) and what kind of mail it is
  (`kind`: invoice, newsletter, …, defined in `kinds.json` of the rule folder), and can want a number of several signs (`atLeast`). So an
  unsigned invoice that nobody answers for goes to the spam, while the same signs mean nothing with a newsletter. „Regeln“ says it in
  sentences, and the check there takes „Antwort an“ and „Herkunft“ too. The rule dialog and the agents have two of them, the kind of mail and whether the sender is confirmed; the rest is for rules edited as text.
- **Codes and links wait:** a sign-in code from a bank, PayPal, a shop or an account service (Google, ChatGPT, GitHub, LinkedIn …) stays in the inbox for 15 minutes after it arrived on the mail server, a link to reset a password or
  to confirm an address for 24 hours. The first run after that sorts it like the other mails of its sender. General rules say so with `youngerThan` (`rules/common/09-anmelden-fristen.json`). The dry run, `sort` and
  `check` (`--age 20m` for a mail that has been there for 20 minutes) name the time and the folder after it. From senders whose other mails are advertising (Kickstarter, Canva …) they
  go to the notifications after that, never to the newsletters; their discount codes are advertising and do not wait. Codes of unknown senders stay until they are read (next point).
- **Notices that are done with once they were read:** a confirmed cancellation, a changed password, address or passkey and a sign-in from a new device stay in the inbox so that nobody overlooks them. The first run after the owner has read
  one files it, cancellations with the contracts, the rest with the notifications. So do codes (after 15 minutes at the earliest) and links (after 24 hours) from senders without a rule. Rules say so with `read`
  (`rules/common/98-gelesen.json`). The mail server only says whether a mail is read, not since when. What still wants something stays after reading: a locked account, a failed payment, a deadline,
  a cancellation with an open amount or a device to send back, a link that is good for days. A star or „unread“ keeps any of
  them in the inbox. The dry run, `sort` and `check` (`--read` for a mail that was read) say „wartet, bis du sie gelesen hast“ and where it goes then.
- **Rules that only suggest** (`"suggest": true`): no run moves their mails out of the folders where mails arrive, read or not. They stay until the owner sorts them away under „Zum Durchgehen“ on the overview. The dry run, `sort` and `check` say
  so. The rule still decides: no later one takes the mail. Where the owner sorts a folder again on purpose, and with „Backup sortieren“, it sorts like any other. None of the general rules only suggests.
- **Rule groups:** the general rules come in five groups, which „Regeln“ shows as switches: newsletters, orders and invoices, money,
  notifications, spam and fraud (off at first). The choice holds for all accounts and is in `rule-groups.json` in the rule folder; a file that cannot
  be read stops every run. The rules of a group that is off still match, but move nothing: the mail stays, the dry run, `check` and `sort` say „Gruppe
  ausgeschaltet“, and its sender does not count under „Braucht dich“. Switching moves nothing by itself, the next run goes by it; what a run
  moved before comes back with undo. Own rules belong to no group. A rule set whose `folders.json` names no groups applies as a whole. Last in the list stands a switch that is no group, „Neue Absender ohne Bestätigung“ („Unbestätigt“ under „Interface“).
- **Spam rules leave people you know alone:** many of them go by a name or a few words, and „DHL Paketshop Müller“ may be a genuine shop. If the owner has written to the sender
  or has had filed mail from it for 30 days (outside inbox and spam; except with freemail providers its whole domain counts), a rule that sorts into a spam folder counts as not matching,
  and the next rule has its turn. If none takes the mail, it stays, and the dry run, `sort` and the check under „Regeln“ say „du kennst den Absender“ with the rule. Not so if
  the sender check failed, the mail uses one of the owner's own addresses, or somebody at the owner's own domain is not confirmed. Two kinds of rules always apply: own rules (with „Als Spam
  markieren“) and rules that name the sender's address or domain, for they are about just this sender: a shop whose orders are filed can have its advertising in the
  spam. Before the first backup with sent mail nobody is known, except to the assistant for a new installation (“Interface”); people written to since then are read from the server. All this holds with the group for spam switched off as well: it keeps none of their mails back. `check --known` tries a mail as if its sender was known. (`internal/search/spare.go`)
- **Own rules** are made in the interface: „Neue Regel“ under „Regeln“, „Regel aus dieser Mail“ in the dry run (mails that
  stay in the inbox) and in the menu of a mail in the search, „Regel anlegen“ and „Als Spam markieren“ at a sender under
  „Braucht dich“. Conditions are sender, the sender's domain with its subdomains, recipient, subject, the kind of mail („ist“ or „ist nicht“), whether the sender is confirmed, whether the date fits the delivery („das Datum liegt in der Zukunft“ or „weit zurück“), how old the mail is („das Alter, älter als 30 Tage“), whether you have read the mail („Lesestatus“), and the account; „Gilt in“ says in which folder the rule applies ("Rules for folders"). The
  dialog shows which mails in the backup match and which other rules have sorted them so far. The search index knows neither the kind (unless the subject says it)
  nor the confirmation, so the preview reads the headers of the newest 2,000 mails that may match and says so if there are more. For a rule by the date it reads those of all, which takes some seconds in a large archive. It counts the hits from senders the owner knows, and warns when a rule goes by one weak sign alone: „Rechnung“ is only what a
  mail claims to be, and own rules come before the spam protection. The target is a folder or „Posteingang“: then the mails stay in the inbox, whatever the other rules
  and the spam protection say, and the dry run lists them under „Bleibt im Posteingang“ with the rule.
  A rule for mails that were read files them with the first run after that; until then they wait in the inbox, even if another rule would sort them at once. Only an own rule in front of it that puts mails among
  the spam goes first, as „Als Spam markieren“ does. That ends or changes with the rule (`internal/rules/hold.go`). The backup does not say what was read, so the preview counts all mails as the rule wants them.
  A rule by the age („älter als“, whole days, counted from the arrival on the mail server; `"not": { "youngerThan": "30d" }` in the file) keeps nothing back: until a mail is old enough the other rules have their turn, the
  spam protection too, and the rule gets what they leave where it is. The dry run says „wartet noch 18 Tage, dann „Archiv““, also of mails in a folder with rules of its own. The backup does not know the arrival, so the preview goes by the date of the mail: it counts
  those that are old enough, says how many are not yet, and which rules sort some of them before that. The age alone is a weak sign as well, except for a rule for a folder.
  Own rules are in `eigene-regeln.json` in the rule folder, apply before all rules above and everywhere alike: sorting, re-sorting the
  backup, `check` and `sort`. Saving moves nothing, the next run does. A broken file stops every run and names the mistake. File format: [`rules/CLAUDE.md`](../rules/CLAUDE.md).
- **The page „Regeln“** shows the rule groups as switches (the arrow unfolds what belongs to one), then „Deine Regeln“: those the owner made, changed or switched off. The
  rest is folded: all rules in the order they apply, with filter and search, „Ordner“, „Verlauf“ and „Eine Mail prüfen“. `#sortieren/regeln?alle`, `?ordner`, `?verlauf` and `?pruefen`
  open one of them. In the list of all rules, neighbours of a switched-off group stand folded under one heading. A set
  without supplied rules has only one list: „Deine Regeln“ then holds all of them, unfolded, in their order and with the filter.
- **What a rule is called:** its name (`id`) is internal. „Verlauf“, the dialogs and the lists of runs say in a few words what it looks for, „Absender „rewe“ und Betreff
  „ebon““ (`internal/rules/label.go`); the name stands in the tooltip there and in the details of the rule, and the search on „Regeln“ finds a rule by both. For a rule that is
  gone the words come from the last version that had it, and the tooltip says so. Titles of versions made before this are shown in the same words, the versions
  themselves stay as they are (`internal/rules/names.go`, `POST /api/regeln/namen`). Files and commands go on using the name.
- **Changing any rule:** every rule stands there as a sentence, with „Mitgeliefert“, „Mitgeliefert, geändert“ or „Von dir“ (by the supplied rules taken
  over last, at first the first version of the folder; a set that never had supplied rules shows none of these). „Bearbeiten“ opens the dialog where it can say all of the rule, else the rule as text in the format of the
  files with the lists it names, checked while typing, with the sentence beside it. A shared list (`lists.json`) is changed there for all rules that use it, in the same version, and the dialog says how many those are. „Ausschalten“ (`"off": true`) makes a rule count as not there, so a later one may take its mails; „Löschen“ removes it.
  Before saving, each says from the backup which mails would go elsewhere, and where. Test cases that belong to the rule are shown and then adapted, or deleted with it.
  The rest of the file, its order and layout stay (`internal/rules/change.go`, API in `internal/server/regelaendern.go`).
- **Newer supplied rules:** once the installed program brings new or better rules, a quiet line on top of „Regeln“ says how many. „Ansehen“ puts them in a draft, without an AI, and there they are
  tried, taken over or thrown away like any other. „Ausblenden“ hides the line until the next improvement (`supplied-hidden.json` in the data folder). Notes and test cases alone do not bring it up, nor do better
  versions of rules the user has deleted. While another draft is open, it says that this one comes first.
  - **Three states** are compared, entry by entry (`internal/rules/newer.go`): the supplied rules taken over last, those of the program, and what applies. What the user has not touched is renewed, what is new comes in with
    its folder, what is only switched off is renewed and stays off, what no longer comes with Mail-Tools goes. What the user changed stays, and so does what they deleted: the draft shows the better one beside it, to be chosen
    („Die neue nehmen“, „Doch nehmen“; `internal/rules/offer.go`). The same goes for folders, groups, word lists, kinds of mail and test cases. For a list the page names the rules that go by it. Own rules and names of folders stay.
  - **The supplied rules taken over last** are a second parent of the version that took them over: a commit „Mitgelieferte Regeln“ with nothing but their files (`internal/rules/supplied.go`). So the state moves on together
    with the rules or not at all, and „Zurückholen“ takes it back along with them. „Neu einrichten“ from the supplied rules moves it on, too. What the user takes out of the draft or does not choose comes up again only once it has been improved further.
  - A draft that changes nothing, because the user keeps their own everywhere, can be finished („Abschließen“), and then the line is gone as well.
  - A set that did not begin with the supplied rules never sees any of this.
- **What a version changed** folds out in „Verlauf“: the rules, folders, lists and cases that are new, changed, switched or gone, with the lines that differ (`internal/rules/compare.go`).
- **How many mails a rule sorted:** „Regeln“ says it at every rule, and its details list the mails, with „Falscher Ordner“ at each. The numbers come from
  `moves.jsonl`, so they reach back as far as the log, and the end of the list says since when. A mail counts once, for the rule that sorted it last; undone runs and
  mails that went back do not count, one the owner moved with „Falscher Ordner“ stays with its rule. At the rules of the program they are those of the account
  chosen above the list. A rule file that gives a rule another `id` starts its number anew.
- **Target folders** are in `folders.json` in the rule folder, with name, icon, colour and rule group. „Ordner“ on the page „Regeln“ makes a new one, changes one and deletes one; its
  rules are then deleted, too, or sort into another folder, as the user chooses. The key never changes, and nothing changes on the mail server: a new folder is created there with
  the first mail, an old one keeps its mails. The folder „Als Spam markieren“ sorts into cannot be deleted.
- **Rules for folders** (`internal/rules/place.go`, `internal/sorter/folderrules.go`): a rule applies in the default folder of an account, or in the folder it names („Gilt in“, `sources` in the file), and only there. So everything of one
  customer can go into a folder where further rules sort it finer (a chain), and a mail dragged into a folder in the mail program goes on from there, at once or with the next run („Automatisch synchronisieren“ below). For a folder a rule may take all mails.
  - **A chain** is worked out before anything moves: the dry run shows the way („Posteingang → Kunde Muster → Rechnungen“), and the mail moves once, to where it ends up. No rule puts a mail back into a folder a rule took it out of, so nothing goes
    round in circles; if the owner drags it back, it counts as new. Folders sorted again follow the chains, too.
  - **Which mails:** those that come in after the rule was saved, however old they are. The dialog says how many lie there already and takes them along on request. For that the next UID of the folder is written down for each rule and account
    (`rule-folders.json`, below); for a rule changed in a file the next run does it. If the server gives new UIDs, counting starts anew and nothing moves.
  - **Every run looks through these folders again**, whatever the period, because a rule may ask for the age of a mail or whether it was read. A mail with which nothing can happen any more is remembered, and its text is not loaded again until the
    rules change. Mails with a star and those put there with „Falscher Ordner“ stay.
  - **The assistant and agents** make and change such rules too, within the same limits ("The assistant" and "Agents" below).
  - **Limits:** only accounts that are sorted on their server. Not spam, trash, sent mail, drafts and „Unbestätigt“. Such a rule cannot only suggest, and cannot leave mails in the inbox.
- **Default folder:** „Standardordner“ under „Bearbeiten …“ in the menu of a mailbox under „Postfächer“ (`sorter.sources`, `GET` and `PUT /api/konten/{name}/standardordner`). It takes the place of the inbox: with „Bitte einsortieren“ the
  inbox stays untouched, and only what is dragged there is sorted. A single rule can still name the inbox. „Unbestätigt“ and rules that only suggest go by the default folder; „Ist echt“ still puts mails into the real inbox. The dialog asks whether to sort the mails
  that lie in the new folder already, which is off at first.
- **Folders of an account:** „Zielordner“ under „Bearbeiten …“ in the menu of a mailbox under „Postfächer“ says for every target which folder the mails go to, one the
  account has or a new one; several targets may share one. It is in `accounts.json` as `sorter.folderPaths` (key of the target → exact IMAP path), and
  `sorter.newFolders` lists those that are created with the first mail. Sorting, „Falscher Ordner“ and re-sorting the backup go by it. Choosing moves nothing.
  Sent, drafts, trash and the provider's spam folder cannot be chosen.
  With „Backup sortieren“ too: the dialog then lists the folders of the backup beside those of the mailbox, new mails are filed in the one chosen, and the server never gets a new one (`internal/server/kontoordnerbackup.go`). There is no
  „Standardordner“ then, because in the backup the rules see the new mails of every folder.
- **A chosen folder that is gone** or was renamed holds up only its own mails: they stay in the inbox, and the overview, the dry run and `sort` name it until
  another one is chosen. `folders-gone.json` in the data folder remembers what the last look at the server found missing.
- **A deleted target folder that nobody chose** comes back with the first mail for it, at its old place. Many servers go on listing it while there are
  folders below it (`\Noselect`, `\NonExistent`); it counts as missing all the same. If the server does not create a folder, its mails stay, all others
  of the account move, and the run ends with an error that names the folder.
- **Which mails „Neu sortieren …“ looks at:** „Welche Mails“. The accounts are switches, and all their folders are one tree (`internal/server/ordnerbaum.go`, `ordnerbaum.js`): folders of the same name are
  one row with the number of accounts, standard folders also where they are only called differently, and a tick holds in every chosen account that has the folder. „Posteingang“, „Spam“, „Papierkorb“,
  „Einsortierte“ (folders in which a run has put mails) and „Alle Ordner“ (without spam and trash) set the ticks; it starts with the inbox. Sent mail, drafts and folders that only show mails of others are left out. The tree asks no server: `account-folders.json`
  in the data folder holds what each one listed when it was last asked, so it is there at once. „Welcher Zeitraum“ starts with the last 30 days once spam or trash is ticked.
- **Folders sorted again:** in ticked folders the rules see the mails as if they had just arrived. Those Mail-Tools sorted there are ticked, those that came there in another way (filed by the owner in the mail program or by a
  filter of the provider) are listed apart and not ticked. The log (`moves.jsonl`) tells them apart, so a mail sorted longer ago than the log reaches counts as one that came there in another way.
  The dry run says of each mail where it is now, and every one can be ticked or unticked (`internal/server/neusortieren.go`). Mails that are only in the backup, and those of an account with „Backup sortieren“, are in the same comparison (`internal/server/imbackup.go`),
  marked „nur im Backup“. If the backup cannot be read, the comparison says so and goes on without them.
- **Genuine mails in spam and trash** (`internal/sorter/rescue.go`): what the provider or another program put there is ticked only if no spam rule matches, the sender check did not fail, and the sender is both known and confirmed;
  in the trash the mail must also be unread, because what was read was deleted on purpose. It goes where its rule says, else to the inbox (rule `kein-spam` in the log). Everything else is folded away under „Bleibt im Spam“ and
  „Bleibt im Papierkorb“ with the reason, and can only be ticked one by one. Machines in one's own network cannot be confirmed, so they are never ticked. A wrong guess here puts phishing among the genuine mails: keep the conditions strict.
- **„Vielleicht kein Spam“** (`internal/server/keinspam.go`): every run, by schedule or by hand, ends with the same check on what is new in the spam folders, the provider's own too. The first look goes back 30 days and
  waits for the first backup with sent mail, because that tells whom the owner knows. It moves nothing. The overview lists what it found by sender: „Ist echt“ moves the mails where they belong (a run like any other, with undo) and, where no
  rule files them, makes an own rule for the inbox, so that no rule sorts the sender into spam from then on; „Ist Spam“ leaves them and never asks about the sender again; „Ansehen“ opens them. Machines in
  one's own network are listed too, with the note that nobody can check them. `maybe-genuine.json` in the data folder holds the findings, the answers and how far each folder was looked through.
- **The backup follows every run:** mails that are backed up already move in the backup too, whoever started the run, also those set aside in „Unbestätigt“. Undoing the run takes both back. The
  result says how many moved there, and the list of runs how many are still to come, because a file was open or the backup busy. A run of the command line is followed as soon as the
  program runs, within ten minutes. Nothing is deleted ([`docs/backup.md`](backup.md), "The backup follows every run").
- **It follows the mail program too:** a backup run sees what is new in every folder of the server. A mail the owner moved, deleted or marked as spam moves in
  the backup as well, however old it is, and the result says how many did. Emptying the trash deletes nothing in the backup (`docs/backup.md`, "The backup follows the mail program").
- **Everything matched once a week:** the full match goes through all mails of the mailbox, saves what is missing, moves in the backup what lies elsewhere, and puts mails that are gone from the server into the folder
  „Auf dem Server gelöscht“ of the backup. It goes along with a run when it is due. At its method each account has it weekly, monthly or never, and can leave the vanished mails where they were. For an existing
  backup the overview asks before the first one moves anything, and so it does if more than 100 mails and a tenth of the mailbox are gone at once. Nothing changes in the mailbox, unless the owner has set a deletion period (“Backup”).
  The row of the mailbox says when everything was matched last; „Jetzt alles abgleichen“ under „⋯“ does it at once (`docs/backup.md`, "The full match").
- The same on the command line, for single folders: `mail-tools sort --source "Lesen"` (repeatable, with `--account`, `--since`, `--limit`).
  The rules see the mails as if they had just arrived; what they place elsewhere moves there, and what a run once moved
  there but no rule matches any more, or an own rule wants in the inbox, goes back there. Everything else stays, also what the owner put there with „Falscher Ordner“
  and mails without a Message-ID (undo could not find them). `--apply` shows the plan and asks before moving.
- Undo finds a mail by its Message-ID. One without it stays in its target folder; the dialog before and the message after say how many.
  It goes folder by folder in packages of 200, and cancelling takes effect after the running one. Of several mails with the same Message-ID in the
  folder all go back. A target folder that is gone from the server (deleted, renamed) counts like mails that are no longer in it: the others go back.
  If the folder a mail came from is gone, it goes into the inbox, and the message after and the list of runs say how many; the folder is not created again.
  The rules go on applying: what went back to the inbox the next run on the server may move again, and the dialog says so before. In the backup it is different, there the automatic
  runs leave the mails of an undone run where they are ([`docs/backup.md`](backup.md)).
- Protokoll (`moves.jsonl`, `undone.jsonl`): `state/sorter/` im Datenordner, ueberschreibbar mit `MAIL_SORTER_STATE_DIR`.
  `rule-folders.json` holds per account and folder from which UID on each rule for the folder applies, which mails are done there, and which mails of the default folder wait to get older or to be read; if it cannot be read, nothing is sorted.
  Beside them lies `suggestions.json`, the mails to go through and which of them are to stay in the inbox. Without the file the next run writes a new one; if it cannot be read, nothing is sorted, because nobody would know what is to stay.
  A line of `undone.jsonl` names the mails that went back (`mails`, Message-IDs) and which of them into the inbox (`toInbox`). With `"partial": true` the undo broke off: the run does not
  count as undone, and another attempt brings back the rest.

## Newsletters

„Newsletter“ lists who sent newsletters in the last 6 months (mails with a `List-Unsubscribe` header, without trash and sent mails), one row per
sender and account, because a link unsubscribes only the address it was sent to: how many mails, the latest one, its folder in the backup.

- **„Abmelden“** sends the sender one request (RFC 8058): over HTTPS, without cookies or anything about the owner but the link itself, never into
  the home network, without following redirects and without a second try. Nothing is sent without a click, neither by schedule nor by tray.
- Who gets one: only confirmed senders, and only if a valid signature of the sender's domain covers the link
  ([`docs/suche.md`](suche.md), “Newsletters”). Other confirmed senders have „Abmeldeseite öffnen“: their page opens in the browser, and the
  owner says whether it worked. Unconfirmed senders and those whose newest confirmed mail is in spam get neither, only a rule. GitHub's
  notifications are turned down in GitHub's settings, so the page links there.
- Only a clear yes from the sender (HTTP 2xx) counts as unsubscribed. Otherwise the row says what happened, and the owner may try again.
- Mails sent within 3 days after unsubscribing may have been under way. Whoever still sends after that stands on top under „Schickt trotz Abmeldung
  weiter“, with an own rule as the way out.
- „Behalten“ takes a sender off the list, and so does an own rule that looks at the sender only („⋯ › Immer in einen Ordner …“, „Als Spam
  einsortieren …“).
- The decisions are in `newsletters.json` in the data folder, without the links. A request is noted there before it is sent, so a second click or
  a second window sends nothing.

## Backup

„Jetzt synchronisieren“ sichert alle Postfaecher; „Postfächer“ zeigt je Postfach, bis wann, „Backup“ die zweite Kopie, die Dateipruefung und das Wiederherstellen. Every run looks only at what is new in a folder of the server, which shows moved mails as well, however old, and loads only those the backup does not have. Gesichert wird je Mail als `.eml` und Markdown (`.md`, geladene Bilder in `assets/`, Anhaenge als ZIP). Das Backup hat dieselben Ordner wie das Postfach und zieht mit, wenn Mails dort umziehen.

**How long mails stay** stands on one sheet of the page „Backup“ (`fristen.js`): on the server for each mailbox, on this computer and in the second copy for all of them. Everything begins with „immer“. A period counts from the date of the mail. The row of a mailbox under „Postfächer“ says
what is set for the server and leads there; the dialog of the method points there too and says before saving when a change switches the period off.

**Freeing space on the server:** „Auf dem Server“ on that sheet keeps the mails of a mailbox there always or for 1, 2, 3 or 5 years. Off until the owner switches it on, for each mailbox by itself and with every method, but not with Gmail. Before that a question says how many
mails go at once and before which date. The next run then deletes them after the full match, for good, and later runs what has become old since. All of them stay in the backup, and only what is provably intact there goes; mails with a star and restored ones stay. The row of the mailbox says what was deleted
last, or why nothing was ([`docs/backup.md`](backup.md), “The deletion period”).

Datenordner, Zustand, Index und Dateiformate: [`docs/backup.md`](backup.md).

- **Images on the internet** that a mail refers to are not loaded, because their senders would see that the mail arrived; the `.md` keeps their addresses. „Bilder aus dem Internet laden“ under
  „Einstellungen › Programm“ switches it on (`backup-images.json` in the data folder). Even then none is loaded for spam and trash, and none from this computer or the home network.
- **Age and space:** the sheet „Alter und Speicherplatz“ on the page „Backup“ shows what space the mails of each year take, and how many mails and how much space are older than 1, 2, 3, 5 and 10 years (`alter.js`). What is only in the second copy is paler.
- **Second copy:** „Backup“ takes a folder on another drive or in the network. Every backup then goes there as well. The page shows how many mails and how much of the whole are there and about how long it still takes. „Anhalten“ stops it until „Fortsetzen“. Nothing in the
  copy is deleted unless you confirm it (“For good” below), and a damaged file never gets into it. If the folder is out of reach, the backup itself still succeeds, the overview
  says that the copy is behind, and Mail-Tools catches up by itself.
- **Hot and cold:** with a second copy, a period for „Auf diesem Rechner“ keeps only the mails of the last months there; the copy
  keeps the older ones. A mail leaves this computer only once its version in the copy was read and proved intact, so while the copy is out of
  reach, stopped or not finished yet, nothing goes. The search still finds the older mails and opens them from the copy. A longer period brings them back.
- **For good:** the last place (the second copy, without one this computer) may have a period of 1, 2, 3, 5 or 10 years too, in the copy never shorter than on this computer. By itself nothing goes: once mails are older than that and no longer on the
  server, the overview asks one question for all mailboxes, once a month at most, with their number, dates, size and mailboxes (`abgelaufen.js`). „Mails ansehen“ shows them and lets you leave out whole mailboxes, „Endgültig löschen …“ warns and wants a tick, „Später“ keeps everything.
  Exactly the list shown is deleted, everywhere in the backup. Whatever is on the server stays, and so does everything of a mailbox that is paused, removed or was not read as a whole for two months ([`docs/backup.md`](backup.md), “The period of the last place”).
- **File check:** once a week, or with „Jetzt prüfen“, Mail-Tools compares every backed-up file with its state when it was saved and reports
  mails that are missing, damaged or changed, with the place of the intact version in the second copy. A button puts that version back
  into the backup after a confirmation.
- **Check of the second copy:** weekly, monthly (the default) or quarterly, chosen under the folder of the copy, spread over many short
  portions. What is damaged or missing there is copied again from the backup, the damaged file is set aside. Reported is what has no intact
  version, above all mails that are only in the copy.

**Restore to the server:** „Mails auf dem Server wiederherstellen“ (a folder of the backup) or „Mails auswählen“ in the search (single
mails) puts mails back on the mail server, always into a new folder „Wiederhergestellt …“ and after a confirmation that names account,
folder and number. By default only the mails that are missing on the server come back: Mail-Tools first looks for them in all folders of the
account, without changing anything; trash and spam do not count. Or all of them, without looking.
„Wo fehlt etwas?“ checks the whole account at once and lists the folders of the backup with gaps, each to be restored from there; what the
deletion period took off the server is not counted. Existing folders and mails stay as they are, the mails keep their date, and the deletion period leaves restored ones alone.

## Suche

Die Seite „Mail-Archiv“, auch ueber das Suchfeld in der Seitenleiste: Sofortsuche ueber alle gesicherten Mails (alle Konten und Ordner), Spam standardmaessig ausgeblendet, mit Ordnerbaum,
Vorschau, `.eml`-Download und „Ordner zeigen“. Der Index aktualisiert sich nach jeder Sicherung und jedem
Nachsortieren von selbst (meist Sekunden, das erste Mal einige Minuten), auch bei Laeufen aus Tray-Menue und Zeitplan; „Index
aktualisieren“ braucht es nur noch, wenn das abgebrochen wurde oder scheiterte. Taste `/` springt von ueberall ins Suchfeld. Index-Datei:
`<Backup-Datenordner>/search-index.sqlite` (oder `MAIL_SEARCH_INDEX`). Ein Index der Node-Fassung wird beim ersten Aktualisieren einmal neu
aufgebaut. Details: [`docs/suche.md`](suche.md).

**An open mail names its rules** („Regeln“, below „Herkunft“; `internal/server/mailregeln.go`), in the search as in the dialogs of the overview. First comes what the log says: the rule that sorted it, or that the owner moved it; of a chain ("Rules for folders") each folder with its rule.
In a folder with rules of its own the rule that matches is one of those.
If no run has moved it, the rule that matches it stands there, and what that waits for. Below that stand the spam rules that match and do not count, with the reason: „du kennst den Absender“ or „Gruppe
„Spam und Betrug“ ausgeschaltet“. A rule is named by what it says about such a mail (`says`: „Im Namen steht eine bekannte Marke, die Adresse gehört aber nicht zu ihr“; all supplied spam rules have it), else by a label made from its condition, and then the `note`
of a spam rule stands under „Mehr zur Regel“. So a suspicious mail shows its signs although it was not taken for spam. They are named only up to the first rule that would sort the mail: the ones after it never had their turn
and are written for what the others leave (`search.Senders.Passed`). What matches is said by the rules, and by whom the owner knows, of today. Mails in „Gesendet“ and drafts have no such line.

**Attachments of an open mail** open with a click: PDFs, pictures and plain text in a new tab, everything else is downloaded. „Im Backup-Ordner zeigen“
beside them opens the folder with its attachments (in the backup, “The text and the attachments” in [`docs/backup.md`](backup.md)). A mail that is not backed up yet has no such button.

The search also covers the file names of all attachments, and the text in PDF, Office and text files, scans and photos: only those in the owner's own sent mails, from
confirmed senders, and from people the owner has written to; never those in spam or trash. A process of its own with limits reads them, scans and photos with the text
recognition of Windows or macOS; nothing leaves the computer. The search page says of how many attachments the text can be searched and why not of the others. An index of an older version is rebuilt once right after the program starts;
the search pauses until then.

## Access to the interface

The interface opens only with the token in the address that Mail-Tools prints and the tray icon opens. The browser then keeps it in the cookie
`mt-<port>` (`mt-4780` by default) until it is closed. Browsers do not keep cookies apart by port, but by name they do: two Mail-Tools at
`localhost`, such as a demo beside your own, work side by side.

- A browser sends this cookie to every other server opened at `localhost` as well, for example a development server. Whoever runs
  one could open the interface with it while Mail-Tools runs. A page there can change nothing, Mail-Tools refuses its requests. A value other than the
  token would not help, because it would open the interface just the same. A program on your computer usually finds the token in `state/mail-tools.json` anyway.
- Up to December 2026 the cookie was called `mt` at every port. A page that was open during the update goes on and gets the new cookie. After any
  other restart there is a new token, and an open page says that Mail-Tools has to be opened anew.

## The assistant

The page „Assistent“ lets an AI adapt the rules: „Posteingang ansehen“ looks for rules for what stays in the inbox, „Regeln optimieren“ for rules to tidy up, „Ordner vorschlagen“ for topics that
have no folder yet, or the user writes what they want; „Nächste Schritte“, „Neu sortieren“ and „Regeln“ lead there, too (`?was=…`, past a conversation whose draft was taken over or thrown away, such as that of the setup). It works in the draft of the rules (above),
asks what only the user can know, and ends with a dry run. „Neu einrichten“ goes through whole inboxes once more, as at the first start: from the rules that apply now or, if they
differ, from the supplied ones. Then changed and deleted supplied rules are in the draft as the program brings them today, and everything the user or the assistant added stays (`internal/rules/supplied.go`). It moves no mail and makes no rule apply; that stays with the user, on „Regel-Entwurf“.
The conversation goes on there under „Was soll anders sein?“, and with the next message the assistant hears what was changed by hand. Of what it wrote the page shows only the reasons of rules; the
numbers are always those of the dry run.

„Regeln optimieren“ is about rules that never get a mail because an earlier one takes them all, rules without hits for two months, and rules whose mails the user moved again. Mail-Tools counts
(`internal/server/regelbefund.go`), the assistant judges. The log of sorted mails (`moves.jsonl`) gives the hits and corrections and how far back they go; it does not know what was moved in the mail
program. For own and added rules without hits the backup is asked whether mails would fit and which rule takes them. Quiet rules against spam and fraud stay, and the tool that takes a rule out refuses them
unless the user asks for it in words. „Regel-Entwurf“ then shows each rule of today that goes or changes with these numbers, and before and after: how many of the mails moved by hand would arrive in the right folder.

- **What it needs:** Claude Code or Codex on this computer, with the user's own sign-in. Mail-Tools finds them also when they were installed after the sign-in to Windows, or by npm. If neither
  is there, or the one chosen is too old or signed out, or its limit is used up, the page says what to do.
- **Which of the two:** with both installed, „Wer dir hilft“ on „Assistent“ and in the setup lets the user choose; otherwise it is the one that is there. A conversation stays with the one it began
  with, also after a restart, and never goes on with the other.
- **Where the content goes:** senders, subjects and names of folders of the chosen accounts go to Anthropic with Claude Code and to OpenAI with Codex, which the page says before it starts, texts of single mails only with „Darf auch Mailtexte lesen“. Spam and trash never
  do. „Regeln optimieren“ also shows it a few senders and subjects of mails the user moved by hand. Of people at freemail providers who wrote once or twice only the number does, unless the assistant searches for one by name. Both keep their own record of the conversation, as always: Claude Code in the `.claude` folder of the user, Codex in `.codex`.
- **Closed off:** it can read and change the files of the draft and use the tools Mail-Tools gives it for this one run, and nothing else: no shell, no other files, no web, no other MCP
  servers, none of the user's settings and plugins. Mail-Tools compares what it says at its start with that and ends it at once if there is more. A version that does not know one of the
  switches for that is not started. `MAIL_TOOLS_REAL_CLAUDE=1 go test ./internal/assistant -run TestRealClaude -v` lets the installed version try to get out (it uses a little of the limit).
- **Codex is closed off further:** it reaches files only through a shell, so it gets none, and no tool of its own at all; the files of the draft are tools of Mail-Tools for it
  (`internal/server/assistentdateien.go`). Web search, connected apps, plugins and parallel agents are off. Codex does not say at its start what it has, so Mail-Tools finds out before it offers it: each
  version is started once a day against a stand-in for its model on this computer, which writes down the tools it would get. If there is one more than there should be, the page says so and Codex stays unavailable; if it
  uses one in a run, the run ends. One thing no switch keeps out is the user's own `AGENTS.md` in `.codex`: Codex reads it and it goes to OpenAI, as with everything they do with Codex, and Mail-Tools tells it that this
  does not count here. `MAIL_TOOLS_REAL_CODEX=1 go test ./internal/assistant -run 'TestRealCodex|TestCodexProof' -v` tries out the installed version (it uses a little of the limit).
- **The limits hold in Mail-Tools:** accounts and texts are checked at every call. The access is made for one run, is never written down and ends with it.
- **Rules for a folder:** „Alles von X in einen Ordner, die Rechnungen davon weiter“ becomes a chain of two rules ("Rules for folders"). The dry run shows it the whole way of a mail. The check of the draft also refuses
  what the sorter would only pass over: a rule in spam or trash, or in a folder no chosen account has. What lies in the folder already stays there once the draft is taken over (`orteNachEntwurf`); the user can tick it in the dialog of the rule afterwards.
- **Test cases** it writes hold invented mails; copies of mails from the inbox are refused or taken out.
- **A page about the proposal:** „Seite bauen lassen“ on „Regel-Entwurf“ has the AI build a page of its own design about what the draft changes, from the numbers of the last dry run. That is a run
  of its own without files and with one tool, which hands over the page; accounts the conversation leaves out stay out here, too. The page only shows something: no scripts, no forms, nothing loaded from any
  address, links do not open. Once the proposal or its numbers have changed, Mail-Tools says so beside it, with its age. It lies in `rules-draft/page.json` and goes with the draft.
- **Going on:** the conversation is in `assistant.json` in the data folder, so it goes on after a restart, „Abbrechen“ or a used-up limit. „Neues Gespräch“ deletes it; the draft stays.
- **What it uses:** it gets sums per sender instead of mails. „Posteingang ansehen“ with one question took 19,000 new tokens for the demo mailboxes and 27,000 for 12,000 mails of 1,300
  senders ([measurements](plan/assistant-plan.md#trials)). Claude Code runs with the model Sonnet, Codex with the one it uses by itself, thinking longer than usual.

## Agents

AI agents such as Claude Code can use Mail-Tools through MCP (Model Context Protocol) at `http://localhost:4780/mcp`: search the backup, read
mails, look at folders and rules, try a rule, make a dry run and fetch new mails. If the owner allows it, they also write drafts, change the owner's own
rules and sort by them. They never send or delete a mail. Off by default.

- **Setting up:** „Einstellungen › Programm“, section „Agenten“, switch on, „Agent hinzufügen“ with a name, its accounts and one choice. The page then shows the finished command for
  Claude Code (`claude mcp add …`) once; the data folder keeps only a hash of the token in it. „Passkey einrichten“ does the rest.
- **New rules:** `senders_without_rule` gives an agent in one call who sent the mails no rule applies to, with their number and a few subjects. Mails that stay for
  another reason (a group switched off, a star) are not in it, nor are senders the owner has hidden on the overview. People the owner has written to from the agent's accounts are left out
  and only counted; before the first backup nobody can tell who they are, so there they are in it. The list the assistant works with leaves them out as well, unless it looks for one of them.
- **One choice per agent** says what it may do. It can be changed at any time, and an approval for reading lasts one hour in each, in the mailboxes the agent asked for:

  | Choice | Search and read | Drafts, rules, sorting |
  | --- | --- | --- |
  | „Nur lesen“ | passkey, then free for 1 hour | off |
  | „Vorschlagen“ (recommended) | passkey, then free for 1 hour | passkey for each single change, which the approval page shows first |
  | „Eine Stunde frei arbeiten“ | one approval opens everything in these mailboxes for 1 hour | opened by the same approval |

  The choices are `Choices` in `internal/agents`. An agent whose levels are none of them shows „Eigene Einstellung“ with what holds. So do agents from before
  the choices with one hour for everything: they still ask twice, once for reading and once for the first change (`oneApproval` in `agents.json` is the
  difference). They keep their rights until the owner changes something.
- **Levels, folded under „Im Einzelnen“:** each toolset („Suchen und lesen“, „Entwürfe“, „Regeln“, „Sortieren“) is off, asks for the passkey every time, asks once and is then free for 15 minutes, 1 hour,
  4 hours or until Mail-Tools closes, or never asks. „Ohne Passkey“ turns the passkey off for the whole agent. With levels set one by one, „Regeln“ and
  „Sortieren“ are opened together, apart from reading: the first change asks, even if reading is free. „Entwürfe“ is opened together with reading; set
  it to ask every time to see each draft before it is written. Agents added before these toolsets existed have them off.
- **Mailboxes that are not sorted on the server:** `list_accounts` names the method of each, and only the user changes it. Reading, searching, drafts, rules and dry runs work everywhere, but `apply_dry_run` and `undo_run` are refused there, and so is a rule for mails in a folder. The error says why.
- **What an agent knows from the start:** name and address of its accounts, without an approval, and what the owner writes for them: what each account is for, as its „Beschreibung“ under „Postfächer“, „⋯“, „Bearbeiten …“
  (`accountNotes` in `agents.json`; an agent gets those of its own accounts only), and under „Was Agenten über deine Postfächer wissen sollen“ one text for all agents (`note`), for example that the mails of a club are not here. All of it stands in the instructions of the MCP server and with `search_mails` (`kontenText` in `internal/server/mcp.go`), so
  that it searches where a mail can be, or asks the user. Agents read them when they connect; while the access is off they get neither.
  For the same reason `list_accounts` never asks (`ohneFrage`), also without a passkey set up: it adds only the method and the time of the last backup. With „Suchen und lesen“ off there is no such tool.
- **Searching:** `search_mails` has to name the mailboxes it searches (`accounts`), and takes up to ten searches at once (`queries`), of which a mail has to fit one (`search.Params.AnyOf`), and a period.
  The approval page shows each mailbox and each search for itself, how many of the agent's mailboxes those are („2 von 6“, „alle 6“), and the period or that there is none („ohne Grenze“).
  Mailboxes that are closed to the agent stand there greyed with a no-entry sign („Gesperrt“), at every request that is about mailboxes, with a link to the dialog that opens them. The agent learns nothing of them. When its mailboxes change, its open
  requests end and it is told to ask anew.
- **An approval opens the mailboxes of its request and no others.** For any other the agent asks anew; the sentence above the buttons says which they are. Every tool says which mailboxes a call is about (`anfrage.konten` in `internal/server/mcp.go`,
  `Call.Accounts` in `internal/agents`), and the call goes through without asking only if all of them are free. The rule:
  - a call that names a mailbox, a mail, a run or a draft is about the mailbox of that (a draft that moves: about both);
  - one that names none is about all it would look into: `list_rules`, `list_folders`, `preview_rule` and `list_runs` about all mailboxes of the agent, `dry_run` and `senders_without_rule` about those sorted on the server, `fetch_new_mails` about those that are backed up,
    `dry_run_mails` about those of the dry run, `apply_dry_run` about those in which mails would move. The agent is told to name the mailbox, so that it need not ask for all;
  - a change of a rule is about the mailbox the rule is for, before and after the change, and a rule for all mailboxes about all.

  Each mailbox counts its own time from its approval, and „Einstellungen › Programm“ says which are free until when. A mailbox taken from the agent and given back asks again.
- **Approving:** a notification opens the page „Anfragen von Agenten“ with what the agent wants. „Mit Passkey freigeben“ opens the
  toolset for its time in the mailboxes of the request, „Nur dieses Mal“ approves this one request, „Ablehnen …“ refuses it. A call waits for 3 minutes; an approval that comes
  later counts for the same request for 15 minutes.
  - Every tool takes a `reason`: why the agent needs the call. Page and notification show it as the words of the agent. It is not in the log, because it may come out of a mail.
  - „Ablehnen …“ asks what the agent should know, and can decline its other open requests as well. The agent gets the note as the answer to its call, or with its next try if it no longer waits.
  - Several requests at once are one notification that says how many. Under Windows it stays on the screen until it is clicked away or nothing is open any more (`internal/desktop/toast_windows.go`), and the symbol in the
    notification area has an amber dot meanwhile. On the Mac the owner chooses in the system settings how long notifications stay.
- **What agents change:** they create, change and delete own rules, move the mails of a dry run and undo a run. The approval page shows
  exactly that: the rule in words with the mails it would catch (counted by Mail-Tools, with a warning if it takes mails out of spam; the agent hears nothing of
  that), or the mails by folder. An agent's rule can say what one made in the dialog can. One that goes by the kind of mail alone, or by the confirmation alone, is
  refused without asking the owner; they can still save it in the dialog. What was shown is done, or nothing: if the dry run has run out, or the rule was changed or the run undone
  meanwhile, the agent has to ask anew. A rule for all accounts needs an agent that has all accounts, and mails that the owner moved by hand stay the
  owner's.
- **Rules for a folder:** `applies_in` of `create_rule` and `change_rule` names the folder a rule applies in, `all_mails` makes it one for every mail there, and `applies_in_inbox` takes it back to the default folder. Two of them make a chain
  ("Rules for folders"). `list_rules` says of each rule where it applies, and which folders can be named; the limits are those of the dialog, and what they rule out is refused without asking the owner. The approval page says how many mails lie in the
  folder already. It asks the mail server for that, or the backup if the vault would have to be opened. They stay there unless the agent says `also_mails_already_there`, which it is to do only if the user wants it, and which the page then names.
- **New target folders:** `new_target_folder` of `create_rule` and `change_rule` (a name and one of `rule_groups` from `list_rules`) makes a target folder together with the rule that needs it (`internal/rules/ownfolder.go`), as „Ordner“ on the page „Regeln“
  does. One approval is for both, and the approval page names the folder and its group beside the rule; without it neither is made. For a chain into a new folder the agent saves the rule that makes the folder first, then the one that applies in it. Icon and colour are the plain ones,
  or the colour of the folders beside it. Changing and deleting target folders stays with the user.
- **Drafts:** a new mail or a reply lands in the drafts folder of the account, the one the server marks or one with a usual name. Without such a folder
  nothing is written. The owner checks it in the mail program and sends it from there. No attachments. The agent writes plain text; the draft holds it as text and as HTML
  with a line for each line (`internal/drafts/html.go`), because some mail programs edit a draft as HTML and lose the paragraphs of plain text. The approval page shows the whole
  mail with every address. A reply goes to the `Reply-To` of the mail, otherwise to its sender, and to all only when the agent asks for that; the page
  says so if the `Reply-To` is not the sender. The name in the sender field comes from the newest sent mail in the backup. If the connection breaks
  while a draft is written, Mail-Tools looks for it by its Message-ID before it writes it again (`drafts.json`), so there is one draft and not two. An
  agent cannot delete a draft.
- **Another version of a draft:** `change_draft` changes text, subject, recipients or the account of a draft the same agent wrote in the last 30 days, named by the `draft_id` it got or by the id the search gives the draft. The approval page shows the
  whole mail as it will be. A mail on the server cannot be changed, so the new version is written first and the former one then goes to the trash of its account (`internal/drafts/change.go`); without a trash nothing is changed. That works in every
  mailbox, whatever its method (`imapx.PutAway`). Once the owner has edited the draft, it is theirs: the agent is refused. A mail program may save it under another Message-ID then, and Mail-Tools no longer finds it.
- **Looking at a draft:** in the log „Entwurf ansehen“ shows it in the mail window, as the agent wrote it last (`GET /api/agenten/entwuerfe/{key}`, from `drafts.json`, so nobody has to open the vault). What the owner has
  changed since is only in the mail program. „Mails ansehen“ does the same for the mails an agent moved.
- **Into another mailbox:** in the log each draft has „In anderes Postfach …“ at its newest change. It goes there as it lies in the mail program, with what the owner has changed or attached; only the sender becomes that of the other mailbox. An agent whose
  accounts do not include that one can no longer change it.
- **Taking it back:** every change gives a notification, also in the free time and without a passkey. A click on it opens the log under „Einstellungen ›
  Programm“ with the changes alone. There a new rule is deleted, a changed one gets its former version back, a deleted one returns to its
  place, and a run is undone. That goes as long as the rule is still what the agent made of it. A target folder
  made with the rule goes back with it. If another rule sorts into it or applies in it by then, only the first rule goes, and the folder has a button of its own there once no rule needs it. A folder the user has changed is theirs and stays. A draft is deleted in the mail program, and from the log it can go into another mailbox.
- **Ending it:** „Jetzt sperren“ ends the free time of an agent, „Entfernen“ (menu „⋯“) cuts it off at once, and switching the access off, on the page or in
  the tray menu, or restarting Mail-Tools ends all approvals. What loosens the protection (another agent, more accounts, a choice or level
  that allows more or asks less, another passkey) needs the passkey itself.
- **What agents do not see:** accounts they were not given, spam and trash, attachments (only name, type and size). What they read goes to the
  provider of their AI.
- **What the passkey does not protect:** it guards this access, not the computer. An agent that may run programs and read files, as Claude Code
  usually does, can also read the mails in the backup folder and the address with the token of the interface in `state/mail-tools.json`. For such an
  agent the choice is a clear rule, not a lock.
- **Passkeys only work at `localhost`,** not at `127.0.0.1`. The interface therefore opens at `http://localhost:4780`; the old address goes on
  working and leads there for the passkey. Mail-Tools listens on `127.0.0.1` and `::1`, so that no other program gets the token.
- **Lost passkey:** close Mail-Tools, delete `passkeys.json` in the data folder, start it again and set up a new passkey. Until then agents that
  need the passkey are refused; they keep their accounts and levels.
- Files in the data folder: `agents.json` (agents and levels), `passkeys.json`, `agents-log.jsonl` (the last 1,000 calls and, counted
  apart, the last 1,000 changes with the former version of a rule; without mail text; the page shows them under „Protokoll“; of a new draft it holds
  recipients and subject, which the agent wrote itself), `drafts.json` (the drafts of the last 30 days with their text and Message-ID,
  so that a change of one part keeps the rest and an edit of the owner is noticed).

## Hintergrund, Tray-Symbol und Zeitplan

Unter Windows zeigt sich Mail-Tools als Briefumschlag im Infobereich der Taskleiste (Win 11: evtl. unter „^“, dauerhaft sichtbar über
Einstellungen › Taskleiste › Andere Symbole). Klick öffnet die Oberfläche; das Menü (Rechtsklick) hat „Jetzt synchronisieren“ wie die Übersicht (bzw. bricht
den Lauf ab), zeigt Zeitplan und letzten Lauf, schaltet „Mit Windows starten“ und „Zugang für Agenten“ und beendet Mail-Tools. Das Ergebnis eines Laufs aus dem Menü oder
dem Zeitplan kommt als Windows-Benachrichtigung. Für die Meldung, dass ein Agent fragt, trägt sich Mail-Tools unter `HKCU\Software\Classes\AppUserModelId\MailTools` ein (Name und Bild), sonst zeigt Windows sie nicht. Läuft Mail-Tools für den Datenordner schon, öffnet ein zweiter Start nur dessen Oberfläche.

- **„Automatisch synchronisieren“** under „Postfächer“: backing up and sorting by themselves, in each account what its method says. One choice, kept as two fields in `schedule.json` in the data folder (with the last run): `intervalHours` for how often a **whole run** goes through all folders, `between` for whether
  new mails come in **without waiting for it**. „sofort“ is a whole run once a day and `now`, „alle paar Minuten“ the same with `minutes`; „jede Stunde“, „alle 4 Stunden“ and „einmal am Tag“ are whole runs alone (`never`), „nie“ is 0. In earlier versions these were two settings: at the start, new mails beside a whole run every few hours become a whole run once a day (`onceADay`); other hours alone stay and are shown.
  - **A whole run** counts from the last one (also one by hand); one that was missed comes shortly after the next start. Sorting takes the whole inbox, or the mails from the date set in the account; only a deletion period deletes on the server (“Backup”).
  - **The full match** of backup and mailbox is neither of the two: it comes with a whole run, for each mailbox every week or month (its method says so).
- **New mails at once** (`internal/server/between.go`, `internal/lookout`): as long as Mail-Tools runs, a mail that comes in is **backed up first and then sorted**, in each account by its method. A mailbox that is only backed up gets it into the backup, with „Backup sortieren“ into its folder there.
  Mail-Tools looks at the default folder of each account and at the folders with rules of their own ("Rules for folders"), so a mail dragged into one of them in the mail program goes on from there without a click, and at inbox and sent mails. What lands in another folder is saved along with it, at the latest by the next whole run.
  - **`now`**, also where nothing is set, keeps one connection per account open, on the first of these folders (IMAP IDLE). When a mail arrives there or leaves, all these folders are looked at, because it may have been dragged into one of them; what changes
    elsewhere is noticed within five minutes. Never more than this one connection: providers limit them, and the mail program needs some. If the server knows no IDLE or refuses a connection, Mail-Tools looks every five minutes instead, and the page says so.
  - **`minutes`** asks each folder every five minutes how far it has got (`STATUS` with `UIDNEXT`) and signs out again. Earlier versions also had `hourly`, which only sorted: it is read as a whole run every hour.
  - **The search takes it in at once** and says nothing about it (`comesIn` in `GET /api/suche/status`): no progress and no note push the results down for a mail or two, they simply appear.
  - **If a mail cannot be saved, it does not move**, and the next look tries again. An account that was never backed up is only sorted until its first whole run: that one may take hours.
  - **Only what just came in moves**, not what lay there before. How far each folder has been looked through is in `state/sorter/between.json`, so what came in while Mail-Tools was closed is sorted once it runs again; without the file, looking begins anew from then on.
  - **What it moves is in the log like any other run** („between“ in `moves.jsonl`; in the list it is part of its day), with undo, and the backup follows. It does not count as a run of the schedule. After undo the mails stay until the next whole run; so does a mail
    somebody moves back three times within an hour (another program with rules of its own, say).
  - **Never a question by itself:** while the vault is locked (Windows Hello, Touch ID, master password), nobody looks, until a run or a click has opened it.
- **Mit Windows starten:** Schalter unter „Einstellungen › Programm“ oder im Tray-Menü. Trägt `Mail-Tools` unter `HKCU\...\CurrentVersion\Run` ein:
  `conhost.exe --headless "<Datei>" --hintergrund` (ohne Fenster und ohne Browser, nur das Tray-Symbol). Nur mit der gebauten Datei, nicht mit `go run`.
- `--hintergrund` startet ohne Browser und fragt kein Master-Passwort ab (es gäbe kein Fenster dafür). Für Läufe im Hintergrund daher den
  Tresor mit Windows Hello oder Windows-Konto anlegen. `--home <Ordner>` setzt den Datenordner wie `MAIL_TOOLS_HOME`.
- Ein echter Windows-Dienst ist das bewusst nicht: Dienste laufen ohne Anmeldung und ohne Bildschirm, damit gäbe es kein Tray-Symbol, kein
  Windows Hello und keinen Zugriff auf den DPAPI-Tresor des Benutzers.

## Aufbau

- `cmd/mail-tools`: das Programm (Oberflaeche und Befehle), `cmd/build`: Bauskript, `cmd/notices`: the licences of others.
- `internal/lang`: the language of the interface and its texts ("Languages"); `langcheck` compares the source with them.
- `embed.go` (Wurzelpaket, weil `go:embed` nur darunter einbetten kann) bettet die Oberflaeche `packages/ui/public` und die Regeln ein, for the opening film also the stage of the product page (`site/js`, served as `welt/`).
- `packages/ui/public`: `index.html` is the frame, each area a page of its own (`uebersicht.html`, `postfaecher.html`, `regeln.html`, `archiv.html`,
  `einstellungen.html`, `newsletter.html`, `agenten.html`, `einrichtung.html`) that `app.js` puts into it before the modules start: `navigation.js` (areas and views), `gemeinsam.js` (server
  requests, messages, dialog, shared state), `leiste.js` (sidebar), `syncknopf.js` (the button that synchronises one mailbox or all), `bausteine.js` (folder marks, bars, avatars, „⋯“ menu), `auftakt.js` (plays the opening film, which is `auftaktfilm.js`), `symbole.js` (icons),
  `diagramm.js` (chart), `mailliste.js` (lists of mails by folder), `mailvorschau.js` (an open mail, for the search and the mail window), `mailfenster.js` (that window, also for `unbestaetigt.js`, the dialog of „Unbestätigt“ and „Zum Durchgehen“) and one module per task (`uebersicht.js` with `durchgehen.js`, `postfaecher.js` for the mailboxes with `sicht.js` (which view), `methode.js`, `sichern.js`,
  `sortieren.js` and `zeitplan.js`, `neusortieren.js` with `ordnerbaum.js` for which mails are sorted again, `vergleich.js` for the folders now and afterwards, `newsletter.js`, `regeln.js`,
  `regeleditor.js` for the dialog of an own rule, opened from all of them and the search,
  `dateien.js` for second copy and file check, `fristen.js` for how long mails stay, `alter.js` for their age and space, `abgelaufen.js` for the question about mails that are too old for the last place, `abgleichfrage.js` for what the full match asks on the overview and at the mailbox, `abgleichantworten.js` for what becomes of the answers, `abgleichen.js` for the comparison of backup and mailbox with `nachsortieren.js`, `regelhinweis.js` for the hint after a change of the rules, `suche.js`, `konten.js` for adding and editing accounts, `kurz.js` for a run, `fassung.js` for a new version, `bilder.js` for the switch for images in the backup, `agenten.js` for the agents, `agentschritt.js` for the first one, `freigabe.js` for what they ask for, `passkey.js`).
- `packages/ui/public`: the interface; its look is described in [`DESIGN.md`](../DESIGN.md). The fonts in `schrift/` (Atkinson Hyperlegible
  Next and Mono) are under the SIL Open Font License, `schrift/OFL.txt`.
- `internal/server`: HTTP-API der Oberflaeche. `internal/accounts`, `internal/vault` (samt `hello-key.ps1`), `internal/home`
  (Datenordner): Konten, Tresor, Ordner. `internal/rules`: Regeln laden, pruefen, anwenden, im Hausformat zurueckschreiben, the user's rule folder (`folder.go`). `internal/versions`: a folder
  with versions as Git keeps them. `internal/ruledraft`: the draft of the rules on disk, with the folders chosen in it; `internal/rules` checks, merges and takes it over
  (`draft.go`, `merge.go`; `supplied.go` begins one with the supplied rules, `newer.go` one with what is new in them, `offer.go` has the choices there), `internal/server/entwurf.go` tries it, `entwurfsicht.go` makes the overview of it and changes it by hand,
  `entwurffragen.go` finds the questions, `entwurf.js` is its page. `entwurfseite.go` and `entwurfseite.js`: the free page the assistant builds about it, sealed off.
  Every look at a draft and every step on it checks the whole set (`rules.Inspect`), with some 2,400 cases against every rule. That was nine tenths of the time of a run of the assistant, so
  what a condition says about a case is kept in memory (`cases.go`), as are the compiled expressions (`pattern.go`): only a new rule or a new case is asked.
- `internal/proctree`: holds a started program together with everything it starts, to end them together (Claude Code, Codex, the demos and the browser of `cmd/shots`).
- `internal/assistant`: starts the AI program, closed off, behind the interface `Program`: Claude Code (`claude.go`), Codex (`codex.go`, with the check of what it would get in `codexproof.go`) and the stand-in for tests and the demo (`standin`). The conversation is in
  `internal/server/assistent.go`, what it is told in `assistentauftrag.go`, its tools in `assistentwerkzeuge.go` and, for „Regeln optimieren“, `assistentregeln.go`; `assistent.js` is the page, `gespraech.js` the conversation
  itself, which „Regel-Entwurf“ shows, too.
  `internal/sorter`: Probelauf, Verschieben, Rueckgaengig. `internal/imapx`: IMAP (go-imap v2) mit Zeitlimits und Abbruch, dazu ein
  Testserver im Speicher (`internal/imapx/imaptest`). `internal/lookout`: notices new mails in a few folders (IDLE, or looks every few minutes). `internal/mailparse`: Mails lesen wie mailparser. `internal/backup`, `internal/search`.
- `internal/sendercheck`: checks the DKIM signature of a mail itself, for providers that leave no note about the sender, and keeps the results in
  `sender-checks.jsonl` in the data folder (hash of the header, result, domain, day; no addresses), beside the
  self-test of each mailbox. Sorting, the step after the index and the check of old mails in the background check mails with it, everything else only reads the results ([`docs/suche.md`](suche.md),
  "Where a mail comes from"). `sendertest` signs mails and has their keys in an invented DNS, for tests and the demo.
  Where an unknown provider puts its own note is learned in `internal/search` (`learn.go`) and kept in `sender-notes.json` ([`docs/suche.md`](suche.md), "Learning the place").
- `internal/filetext`: reads the text of attachments (PDF, Office, text, images) in a process of its own (the same exe, started with `file-text`), PDFium as
  WebAssembly. A program that indexes with it calls `filetext.IsChild`/`ChildMain` first thing in `main`. PDFium translated for this
  processor is kept in `%LOCALAPPDATA%/Mail-Tools/pdf` (about 20 MB per version, can be deleted at any time).
- `internal/umzug`: the move out of the downloads folder; `umzug.js` is its page.
- `internal/discover`: finds the IMAP server of a mail address. `internal/provider`: what some providers want before a program may sign in.
- `internal/unsub`: the request to unsubscribe. Only this and the images of the backup (`internal/backup/images.go`, off by default) contact senders, and both connect through
  `internal/publicnet`, which keeps them out of the home network. The way around that for demo and tests is `internal/unsub/unsubtest`, which the program must not import (a test watches over it).
- `internal/agents`: who may do what: agents, passkeys, open requests, log. The MCP address and its tools are in `internal/server`
  (`mcp.go`, `mcptools.go`, `mcpaendern.go` for rules and sorting, `mcpentwurf.go` for drafts, `agentenlog.go` for the approval page and the log); whatever they read goes through `search.Scope`, which leaves out other accounts, spam and trash.
- `internal/drafts`: composes a draft or a reply and writes it into the drafts folder, once and not twice, and puts another version in its place.
- `internal/update`: looks for releases on GitHub, checks their signature (`sign.go`) and replaces the program file, also for `cmd/build -install`. `cmd/release` compares, signs and publishes them.
- `internal/desktop`: symbol, notifications and start at sign-in, for Windows (user32/shell32) and the Mac (AppKit), both without cgo.
- `internal/macapp`: the program as an app of the Mac: where it lies, unpacking an update, the move into the folder „Programme“.
- `internal/nodegold`: festgehaltene Ergebnisse der Node-Fassung fuer Vergleichstests mit festen Eingaben.

## Plaene

Plan-Docs fuer groessere Vorhaben liegen in `docs/plan/`:

- [`docs/plan/go-portierung-plan.md`](plan/go-portierung-plan.md): Mail-Tools nach Go portiert, eine Datei ohne Node.
- [`docs/plan/hintergrund-plan.md`](plan/hintergrund-plan.md): im Hintergrund mit Windows starten, Tray-Symbol, Zeitplan (heute „Automatisch synchronisieren“ unter „Postfächer“).
- [`docs/plan/overhaul-plan.md`](plan/overhaul-plan.md): overhaul in four areas (overview, sorting, archive, settings), own rules, restoring, second copy, PDF search;
  then a new look, a newsletters page, correcting wrongly sorted mails.
- [`docs/plan/mcp-agents-plan.md`](plan/mcp-agents-plan.md): MCP server for AI agents (search, rules, sorting, drafts), with toolsets per agent and a passkey.
- [`docs/plan/release-plan.md`](plan/release-plan.md): a public repository without personal data, releases and updates from them.
- [`docs/plan/onboarding-plan.md`](plan/onboarding-plan.md): onboarding for other people: rules and folders for others, an assistant up to the first
  sorted mails, next steps, AI agent.
- [`docs/plan/sender-check-plan.md`](plan/sender-check-plan.md): confirming senders at every mail provider: its own note learned, otherwise a DKIM check by
  Mail-Tools, and saying at setup who checks.
- [`docs/plan/assistant-plan.md`](plan/assistant-plan.md): a rule folder that belongs to the user, with versions, and an AI assistant (Claude Code or Codex)
  that works out folders and rules in a draft the user approves.
- [`docs/plan/archive-follows-plan.md`](plan/archive-follows-plan.md): the backup keeps the folders of the mailbox by itself: it follows every sorting run,
  its undo and what is moved in the mail program.
- [`docs/plan/mailbox-methods-plan.md`](plan/mailbox-methods-plan.md): one method per mailbox (only back up, sort the backup, sort the mailbox)
  that decides what a sync does there, a fast sync and a full match, a deletion period, one page „Postfächer“.
