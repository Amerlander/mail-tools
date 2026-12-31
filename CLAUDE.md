# mail-tools: Hinweise fuer Claude

Go-Programm ohne Node (Ueberblick: `docs/program.md`). Regeln weiterentwickeln ist der haeufigste Auftrag; dafuer gilt
[`rules/CLAUDE.md`](rules/CLAUDE.md).

**Whose rules?** `rules/` holds only general rules, for everybody: stable and powerful defaults to start from. After that the rules are the user's, who has
full control and can maintain every one; updates need not touch them. The owner's own set (rules, folders, cases) is in a repository of its own, whose
folder `git config mailtools.rules` names, with instructions beside it. A rule for the owner's mail belongs there: their own Mail-Tools uses only that set.
Never bring names, addresses, customers or projects of real people into this repository, it is public.

- Bauen und pruefen im Wurzelordner: `go build ./...`, `go vet ./...`, gezielt `go test ./internal/<paket>`. Starten:
  `go run ./cmd/mail-tools` (Datenordner = aktueller Ordner; mit `MAIL_UI_NO_OPEN=1` ohne Browser). Bauen der Datei:
  `go run ./cmd/build`.
- Vorfuehren und von Hand pruefen: `go run ./cmd/demo` (`--port`, Standard 4792; `--dir`; `--benutzt`: after two runs, with unconfirmed mails and own rules, for views and pictures that need them, ready after 6 to 17 s, on a busy computer later: it waits as long as something goes on; `--gewachsen`: that with rules for „Regeln optimieren“; `--ordner-regeln`: rules for folders, best with `--benutzt`; `--abgleich`: a backup that differs from the mailbox; `--backup-sortieren`: `--benutzt` with an account whose rules sort only the backup; `--methoden`: that with a third account that is only backed up, so one mailbox for each method; `--altbestand`: that with mails of twelve years, the oldest only in the backup, for all periods of „Wie lange Mails bleiben“; `--langsame-kopie 400ms`: a second copy that takes its time, to watch and stop it; `--neue-regeln`: an older rule folder, for which there are newer supplied rules; `--datum`: mails whose date does not fit their delivery; `--agent` legt einen Agenten an; `--leer`: a new installation with the assistant; `--hello wartet`: the first question of an invented Windows Hello stays open until „Nach vorn holen“; `--ki-regeln`: that already set up with the AI, with rules and folders of the assistant and sorted mails, ready after up to two minutes, sooner with `--mails 300`; `--lang en`: in English).
  Startet IMAP-Testserver mit zwei Demo-Konten und die Oberflaeche auf einem frischen Datenordner unter %TEMP%, ohne Tresor-Abfrage; die URL steht in der einzigen
  stdout-Zeile „Demo läuft: …“. Kein eigenes Test-Harness dafuer schreiben und Demos nie auf den echten Datenordner starten.
- Quelltext (Go, JS) nur mit dem Edit-Tool aendern, nie mit `sed -i`, Heredoc oder `bash -c`-Inline-Code: Backslashes, `\n`
  und Anfuehrungszeichen werden sonst zerlegt. Laengere Shell-Ablaeufe als Skriptdatei schreiben und ausfuehren.
- Tests of `internal/server` wait with `warteBis` (`warten_test.go`), never until a fixed deadline: several workers may keep the computer busy, and then everything takes many
  times as long. It gives up only when nothing new was to be seen for two minutes.
- Kein Node, kein npm: keine `package.json`, keine JavaScript-Abhaengigkeiten. Die Oberflaeche in `packages/ui/public` ist
  einfaches HTML, CSS und JavaScript ohne Build-Schritt und wird mit `go:embed` eingebettet (`embed.go`).
- Look of the interface: [`DESIGN.md`](DESIGN.md). Colours only through the variables at the top of `style.css`.
- The interface stays simple, clear and uncluttered: few options, short texts, clear steps. Something new or decorative comes in only if it is useful and
  does not make the page more complicated.
- `site/` is the product page for GitHub Pages (`docs/program.md` „Product page“), also without a build or a library. What it says about the program has to stay
  true: a change to what it describes changes the page, in English (`index.html`) and German (`js/words.js`).
  Its texts are direct and personal, never in the style of an AI: the reader is “you” („du“), we are “we” („wir“), instead of impersonal sentences about “it” or the program.
  When a view changes that a picture there or in the guide (`docs/guide`) shows, take that picture anew with `go run ./cmd/shots <name>` (`-list` shows the names;
  one of the guide is taken in both languages). For the film at the top of the page it is `go run ./cmd/shots -film` (the pictures that stand for it, when a scene changes) and
  `go run ./cmd/shots -film -check` (whether a swipe is still one step). The guide exists in German (`anleitung.html`) and English (`guide.html`): change both.
  Each is the guide for Windows and for the Mac: where they differ, `<!--windows-->PC<!--mac Mac-->` (`docs/program.md` “Handing it on”).
- The interface speaks German and English (`docs/program.md` "Languages"). Texts are written in German in the source, as ever; every new or changed one also gets its line in
  `packages/ui/en.json` (pages) or `internal/lang/en.json` (Go, said through `lang.T`, `lang.Errorf`, `lang.Error` or `lang.Word`). `go run ./cmd/texts` names what is missing. Look at a changed
  view in English too: `go run ./cmd/demo --lang en`.
- Die HTTP-API (`internal/server`) und die Dateien im Datenordner (`accounts.json`, `vault.json`, Protokolle, Backups, Suchindex)
  sind mit der frueheren Node-Fassung kompatibel; Formate nicht ohne Not aendern. Kommentare wie „wie in Node“ oder
  „wie planAccount“ verweisen auf die Node-Fassung (nicht mehr in diesem Repository).
- Vergleichstests mit festen Node-Ergebnissen (`internal/nodegold`, `testdata/node-*.json`) lassen sich nicht neu erzeugen: deren
  Eingaben nicht aendern, neue Faelle als gewoehnliche Tests schreiben.
- Echte Daten liegen im Programmordner, den `git config mailtools.install` nennt (exe, Konten, Tresor, Backup unter `MAIL/`), nicht im Repo. Die exe dort
  muss nach jeder Programmaenderung die aktuelle Fassung sein: nach jeder Landung ersetzt sie (nur sie, nie die Regeln dort) ein `post-merge`-Hook
  (`go run ./cmd/build -install <Programmordner>`, `docs/program.md` „Startbare Datei“; scheitert er, meldet es ein
  Fenster); wo der Hook nicht greift (Commit direkt auf `main`, Rebase statt Merge), diesen Befehl selbst ausfuehren.
- Echte Daten nur lesen, ausser der Nutzer verlangt es. Nie
  vom Mailserver loeschen, nie ohne Rueckfrage sortieren (`--apply`), nie Passwoerter in Dateien oder Logs.
- The backup never deletes a mail without an explicit confirmation by the owner, for exactly the mails shown (`internal/backup/expire.go`). Everything else only moves mails, also when one goes to trash or spam
  on the server or is deleted there ([`docs/plan/archive-follows-plan.md`](docs/plan/archive-follows-plan.md)). No agent can set a period or confirm a deletion.
- **This repository is public** ([`docs/plan/release-plan.md`](docs/plan/release-plan.md)): no personal data in files, commit messages and pictures, only invented names and
  `*.example`. `go test . -run Personal` searches for the words of a list outside of it. Only `main` is pushed, never another branch, and tags only for releases.
- After a change of `go.mod`: `go run ./cmd/notices` (licences of others, shown in the program).
- Releases (a tag `v1.2.3`) update themselves, builds of one's own never do (`docs/program.md` „Releases und Updates“). The workflow only makes a draft; `go run ./cmd/release` checks, signs and
  publishes it, each step only when the owner asks for it. Never show, read or store a release key: the owner types it into the vault, `sign` gets it from there through `secret_run`.
- Groessere Vorhaben bekommen ein Plan-Doc in `docs/plan/`.
