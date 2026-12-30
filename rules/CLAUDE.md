# Rules: instructions for Claude

These are the general rules, for everybody who uses Mail-Tools and for the public. They are built into the program, and every
new installation gets them as the first version of its rule folder. **From then on that folder is the user's: a change here reaches it only if they want it.** „Regeln“ then says that there are new or better rules, and they come as a draft (`docs/program.md` „Newer supplied rules“).
So keep the ID of a rule when you improve it: under another one it is a new rule beside the old one. The rest is mechanics in the Go program (`internal/rules`, `internal/sorter`). All commands run in the
root folder of the repository.

## Whose rules: where a new one belongs

- **Here** only what is right for every user: shops, services, known spam. No names, addresses, customers, projects or habits of anyone, in comments,
  notes and cases neither. A person's name is never a pattern, and a brand that is also a surname only matches as a sender domain. Rules for forgeries are the
  exception, they need the name: there it matches where a person's name does not have it, at the start or beside a word of the trade (`phishing-marke-fremde-domain`).
- **A user's own set** is the rule folder in their data folder (`<data folder>/rules`), laid out like this one, with instructions for them and their agents in
  the language of the installation: [`ANLEITUNG.md`](ANLEITUNG.md) or [`GUIDE.md`](GUIDE.md). One of them goes into every new rule folder, so they name no commands of this repository; `TestGuide`
  loads their examples. A change of the format has to go into both, and both are changed together (`TestGuidesAlike`).
- **On the computer of somebody who uses Mail-Tools and works on it here,** `git config mailtools.rules` names the folder of their own set: **a rule for that person's mail belongs there**, with
  the instructions in that repository. A rule added here never reaches them.
- **When in doubt, no rule.** Nobody here knows the user, so these rules are more careful than one's own can be: advertising of genuine shops
  goes to `lesen`, not to spam; money, contracts, deadlines, codes, security notices, cancellations and failed deliveries stay in the inbox.

Commands for any set, `<folder>` is `rules` for this one:

- `go run ./cmd/rules <folder>`: does it load for every account, house style, icons and colours of the folders, all cases (this one also with
  `go test ./internal/rules`). `-format` writes the house style first.
- `go run ./cmd/mail-tools check --rules <folder> --from "..." --subject "..." --to "..."` (also `--account`, `--source`, `--body`, `--reply-to`, `--origin`, `--known` as if the
  owner knew the sender, `--age 20m` for a mail that arrived 20 minutes ago instead of just now, `--dated +3d` or `-30d` for one dated that long after or before its delivery, and `--read` for one that was read): which rule matches.
- `go run ./cmd/mail-tools sort --rules <folder>`: dry run on the mail server.
- `go run ./cmd/rules -measure <data folder> <folder>`: how many mails of the backup there each rule sorts, by where they lie today (genuine, spam,
  phishing, trash), and how many no rule hits. It only reads: nothing is written, no server or DNS asked. All flags stand before `<folder>`:
  - `-rule <id>` (repeatable): this rule by itself, whatever comes before it: all its hits, how many no other rule has, and which rules have the rest.
  - `-when <file>`: the same for a condition that is no rule yet. The file holds only the object that would stand under `when`, without `"@list"`.
  - `-examples <n>`: up to n hits per group with sender, subject and path of the .eml. `-account <name>`: only this account.
  - `-against <older folder>`: compares two states of the whole set (so not with `-rule` or `-when`): how many mails have the same result, how many change only the
    rule but not the folder, and for each change „old rule -> folder => new rule -> folder“ (also from and to „keine Regel“) the numbers, the most first. `-examples` then
    shows mails per change of folder. The folder counts, with the ones chosen for an account, not the name of its key; a changed `notJunk` does not show.
  - When a mail arrived is not in the backup, so `youngerThan` never holds there: every mail counts as one that has waited long enough. Nor whether it was read: every mail counts as read.
  - What counts as phishing is said by the folders of the data folder's own rules. Sent mails and drafts are left out, own rules (`eigene-regeln.json`) do not
    take part, nor does it matter whom the owner knows ("Spam rules and people the owner knows"), and a mail about whose sender nothing is kept is `unchecked`.
    For 81,000 mails a rule by headers takes 12 seconds, a content rule 50, the whole set about a minute. `-against` took 4 minutes for them, on a computer
    that was fully busy; on one account it took 1.1 to 1.7 times as long as the set alone.
- `go run ./cmd/rules -cases rules <folder>`: tries the cases of these rules with a set of one's own and names every mail that these keep out of the spam and that one puts there; advertising (`lesen` here) is left out, because
  many call it spam on purpose, and so is every mail that stands in the cases of that set, too: what happens to it is decided there. `-all` names every mail that goes to another folder. It fails if it names any without `-all`.
- `mail-tools rules [<folder>]` is the same check without this repository, for users; without a folder it takes the one in the data folder.

## Workflow

1. Write the rule into the right file (below), with a `note` if the reason is not obvious, and with `says` if it sorts into the spam.
2. Add cases to `fixtures.json` (sender, subject, expected folder key; `null` = must stay in the inbox, for good or for a time): the mail the rule is for, and genuine mail that
   looks like it. Only invented people; the user of all cases is Mira Holt of `toepferei-holt.example`.
3. `go test ./internal/rules`.
4. A new rule that may hit many mails is measured before it is taken over, if there is a backup: `go run ./cmd/rules -measure <data folder> -rule <id> <folder>`,
   a mere idea with `-when`. Look at the genuine mails it hits with `-examples 10`. **Examples from real mails never go into the repository**, neither
   into cases, notes, docs nor commit messages, only the numbers do.
5. After changing, moving or deleting rules, see which mails would now go elsewhere. The older state has to be a folder of its own, the one with `folders.json` in it:

   ```bash
   git worktree add --detach <temp folder> main      # in the repository of the set; the state before the change
   go run ./cmd/rules -measure <data folder> -against <temp folder>/rules -examples 3 rules
   git worktree remove <temp folder>
   ```
   For a set that is the root of its repository, `-against <temp folder>`. It takes minutes (above): start it in the background and go on when it is done, instead of
   waiting with a long `sleep`; `-account` gives a first answer in seconds. Every change should be one you meant. What was said about examples applies here, too.

6. **A set of one's own learns nothing of a change here.** If `git config mailtools.rules` names one, run `go run ./cmd/rules -cases rules "$(git config mailtools.rules)"` after adding an exception or a case here. What it names is missing
   there: add it in that repository, by its instructions, or propose it to the owner.

**Every format that was ever handed out has to go on working:** no update brings a rule folder new files. `TestOldFolders` loads the sets in `internal/rules/testdata/folder-*.zip`,
each as a release handed it out. They are never changed; a release whose supplied rules use something new in the format gets a new one.

A corrected rule only affects new mail; mail it already sorted is put right with „Postfächer“, „⋯“, „Neu sortieren …“, or `sort --source "<folder>"` (`docs/program.md` „Sortieren und Regeln“).
Lines with the rule `von-hand` in `moves.jsonl` are mails the user moved with „Falscher Ordner“: they stay there, and they show which rule went wrong.

## Folders (`folders.json`)

```json
{ "folders": [{ "key": "dev", "path": ["Benachrichtigungen"], "icon": "glocke", "color": "blau" }] }
```
- Rules name only the `key`. `path` has one name per level, `icon` is a name in `packages/ui/public/symbole.js`, `color` one of `--f-<color>` in
  `style.css` (subfolders take that of their top folder). `spamWerbung` must exist, the program sorts into it itself.
- **Names in two languages** (`internal/rules/foldernames.go`): the names here are German. A new installation in English gets the English ones from `internal/lang/en.json`, and `"language": "en"` in its
  `folders.json`. So a new name in `path` or `notJunk` needs its line there; `go run ./cmd/texts` names what is missing, and `TestFixturesEnglish` runs all cases with the English
  names. The English name for a `notJunk` has to begin with “Spam”, because by that the program tells a spam folder. This file has no `language`, which means German.
- `unbestaetigt` is where the program sets new, unconfirmed senders aside (`docs/program.md` „Unbestätigt“). A set need not name it: without it the folder is „Unbestätigt“, with `"language": "en"` “Unconfirmed”.
  It is not part of the fingerprint. No rule should sort there. The IDs `unbestaetigt` and `pruefung-fehlgeschlagen` in `moves.jsonl` are not rules but this step.
  The first (new sender, nothing confirms it) happens only with the switch `neueAbsender`, which stands among the groups in `rule-groups.json` but is none: `folders.json` does not name it, every set has
  it, and it is not part of the fingerprint. Not named there it is on, as before there was the switch; the first version of a new installation's folder says `false`. The second (check failed, or the
  owner's own address forged) always happens.
- `notJunk` (optional) is the path used instead on an account where `path` is the mail provider's own spam folder (`\Junk`), which providers empty by
  themselves. Without it the rules sort there too.
- `usual` (optional) lists what people call such a folder („Newsletter“, „Invoices“). Where an account has exactly one folder with one of these names, also below
  others, it is suggested instead of a new one (`sorter.Suggest`). Only names that leave no doubt. Not part of the fingerprint.
- Several keys may lead to one folder (`dev`, `server` and `konten` do). The interface shows it once. So a set of one's own can give them folders of their own and
  keep the rules.
- The key goes into own rules and logs: never rename one. Order and paths are part of the fingerprint of the rules (`docs/backup.md`).
- **`groups`** (optional) divides the rules into groups to switch on and off: `key`, `name`, `text` (one or two sentences on what it does) and
  `folders`, `"on": false` where it is off at first. Each folder key belongs to exactly one group, and so does every rule through its folder; a new
  folder has to be added to one. The choice is in `rule-groups.json` in the rule folder, by `key`: never rename one. The rules of a group that is off
  still match (`Rule.Off`, not `Rule.Disabled`), so the mail stays instead of sliding to a later rule. Without `groups` everything applies, and only `neueAbsender` (above) can be switched.
- `sort --apply` creates missing folders itself (the dry run shows „Wuerde anlegen“).

## Which rules apply (`internal/rules/locate.go`, `folder.go`)

A data folder with `rules/` uses that folder only, and never again the ones here: `rules-folder.json` beside it remembers.

- **With versions** (`.git` in it, the normal case; `Create` makes it at the first start): the last version taken over applies, never the files as they lie there. Everything
  that changes rules goes through `Source.edit` and makes a version. The interface changes, switches off and deletes any rule (`change.go`) and any folder (`folderedit.go`): the text of
  the one rule is replaced, the rest of the file, its order and its layout stay, and the cases go along after asking (`editCases`). What a version changed says `compare.go`. A commit on `main` made with ordinary Git applies once it passes `Inspect`. If the versions
  cannot be read, everything that needs rules stops with a message.
- **Put there by hand,** without versions: the files as they are. If the folder is gone, everything that needs rules stops with a message, because the general rules would sort the mails to places nobody expects.

The files are part of the fingerprint of re-sorting, byte by byte. `$schema` counts as it stood before the schemas moved into this folder (`schemaAsBefore`).

## Regelformat (JSON)

Eine Datei je Gruppe: `rules/common/<nn>-<name>.json` (alle Konten) und `rules/accounts/<konto>/<nn>-<name>.json` (nur ein Konto).
Jede Regel ist reine Daten, Begruendungen stehen in `note` (Regel) und `about` (ganze Datei), nicht in Kommentaren (JSON hat keine).

```json
{
  "$schema": "../rules.schema.json",
  "about": "Maschinen-Meldungen von Servern und Monitoring.",
  "rules": [
    { "id": "dev-bots", "folder": "dev", "when": { "from": ["coderabbitai", "codesandbox"] } },
    { "id": "phishing-marke", "folder": "spamPhishing", "note": "Name der Marke, aber fremde Domain",
      "when": { "all": [{ "from": "/^[^<]*muster/i" }, { "not": { "from": "/@[^>]*muster\\.example/i" } }] }, "sources": ["INBOX"] }
  ]
}
```
- Regel: `id`, `folder`, `when`, optional `says`, `note`, `sources` und `off`. Andere Schluessel sind ein Fehler.
- `says` is what stands out about a mail the rule matches, in one short sentence (`internal/rules/says.go`). It stands beside an open mail instead of the label, which is made from the condition and says nothing where that is a pattern.
  **Every rule here that sorts into a spam folder has one**, as `{ "de": "…", "en": "…" }` (`TestSpamSays`); in a user's own set it may be a mere text, and rules without it show their label. It is written for whoever reads the mail, not for whoever
  maintains the rules (that is `note`): no terms like DKIM, no full stop, at most 120 characters, and true of every mail the rule can match, whichever of its conditions held. It names the sign and does not call the mail a fraud: beside a mail from
  somebody the owner knows it says why to look twice. A change of it is no better rule (`newer.go`), like one of `note`: it reaches users only along with other news. The dialog drops it when it changes the condition.
- `sources` names the folders a rule applies in, and only there (`internal/rules/place.go`); without it the rule applies in the default folder of the account (`sorter.sources` in `accounts.json`, the inbox to begin with).
  A folder is written as people see it, levels with `/`; `INBOX` is the inbox. With it `"when": {}` is allowed: all mails of the folder. `posteingang` and `suggest` do not go with another folder than the inbox. How it works for a user:
  `ANLEITUNG.md`, „Regeln für einen Ordner“. No rule here names a folder of the user, that would be a matter for their own set.
- `"off": true` switches a single rule off for a user: it counts as not there (`rules.Enabled`), so a later rule may take its mails, unlike with a group that is off. `Source.Load` leaves such rules
  out, `LoadAll` and `Source.Every` have them. No rule here has it: one that should not apply is removed.
- `when` (what a mail says beside that: "Combining signs"): `from`, `to` (To+Cc+Delivered-To, also auch Catch-All-Empfaenger), `subject`, `listId`, `header: {"name": muster}`,
  `since`/`before` (`"JJJJ-MM-TT"`), `youngerThan` ("Rules for a time"), `datedAhead`/`datedBack` ("Dates that do not fit the delivery"), `read` ("Once it was read"), `body`, `bodyScore` (siehe Inhaltsregeln), `all: []`, `any: []`, `not: {}`. Schluessel auf einer Ebene sind UND.
  `header` only sees the headers fetched for the rules: `list-id`, `list-unsubscribe`, `precedence`, `message-id`, `reply-to`, `x-original-to`,
  `delivered-to`, `x-spamd-result`. To add one, extend both `headerFields` (`internal/sorter/imap.go`) and `sorterHeaderNames`
  (`internal/mailparse/callers.go`, backup). `x-spamd-result` is the spam score of a mail server with rspamd, used by
  `92-spam-serverwertung`: genuine notifications reach high scores too, so never use the score alone, only with single findings like
  `R_DKIM_NA` with `DMARC_NA` (unsigned) or `HFILTER_HOSTNAME_UNKNOWN`. Many mails and providers have no such header.
  `to` is one text, "To, Cc, X-Original-To, Delivered-To": To and Cc in angle brackets, the other two bare. That shows a stranger as
  recipient, which alone proves nothing: forwarded voicemail notices and circulars look the same.
- Muster: Text = Teilstring ohne Gross/Klein; `"/regex/flags"` = Regex (JavaScript-Syntax, nur Flags `i`, `m`, `s`; im JSON jeden
  Backslash doppelt: `"/tan\\b/i"`); eine Liste davon = ODER. Text, der mit `/` oder `@` beginnt und so nicht gemeint ist: `{ "text": "@muster.example" }`.
  `"from": "/@([^>]*\\.)?muster\\.example>/i"` is a whole domain with its subdomains. Only written exactly like this does the rule dialog show it as „die Domain des Absenders“ (`rules.FieldDomain`), any other
  expression opens the text editor. The conditions of the dialog (`rules.Fields`) are also those of the agents' tools and of the assistant's instructions; `TestBedingungenUeberall` holds them together.
- Gemeinsame Musterlisten einer Datei stehen unter `lists` und werden mit `"@name"` eingebunden (Name aus a-z, 0-9, `-`):
  `"lists": { "sicherheit": { "note": "...", "patterns": ["/sperr/i", "/betrug/i"] } }`, dann `{ "not": { "subject": "@sicherheit" } }`.
  Steht `"@name"` in einer Liste, werden die Muster dort eingesetzt (auch in anderen Listen: `["@betrug-drohung", "/extra/i"]`).
- **A list that several files need stands once, in `lists.json`** beside `folders.json` (`internal/rules/lists.go`), in the same form under `lists`; every rule file uses it with `"@name"` like its own. A list for one file only stands in that file.
  - A list of the file goes before a shared one with its name, otherwise newer supplied rules could make a file of the user's unreadable. `mail-tools rules` names such lists, and says whether both look for the same. Here there are none:
    `TestSharedListsEverywhere` fails if two lists look for the same, if one of a file has the name of a shared one, or if fewer than two files use a shared one.
  - Shared lists see only each other, so they mean the same in every file. `kinds.json` has only its own lists. A set without `lists.json` works as before, and the file counts for the fingerprint only where it is.
  - A rule deleted in the interface takes the lists of its file along that nobody else names, never a shared one.
  - What is said below about a list without a file is about one in `lists.json`; its `note` there has the reasons.
- Reihenfolge: erst `rules/accounts/<konto>/*.json`, dann `rules/common/*.json`, jeweils nach Dateiname. Erste Treffer-Regel gewinnt.
  Spezifisches vor Allgemeinem (Beispiel: REWE-eBon in `50` vor REWE-Werbung in `60`).
  Spam rules for leaked addresses of one's own domain belong in a file of `common/` after those for genuine services, not in the account folder:
  there they would run before them and before phishing. `97-werbung-betreff.json` (subject alone) comes last on purpose.
- Before all of these come the owner's own rules from `eigene-regeln.json` in the rule folder (next section).
- Beim Laden geprueft (Meldung nennt Datei und Regel, der Lauf bricht ab): JSON-Syntax, unbekannte Schluessel und Matcher,
  Ordner-Schluessel aus `folders.json`, eindeutige IDs ueber alle Dateien, kaputte Regex, unbekannte Listen, `bodyScore.min`.
  Die Struktur beschreibt `rules.schema.json` in diesem Ordner (Editoren pruefen damit beim Tippen). Geprueft wird beim Laden in Go
  (`internal/rules/load.go`); wer das Format erweitert, passt Schema und Loader zusammen an.
- Formatierung (Hausformat, `rules.Format` in Go schreibt genau so; `go test ./internal/rules` prueft alle Dateien): zwei Leerzeichen
  Einrueckung; ein Objekt oder eine Liste auf einer Zeile, wenn die Zeile samt Einrueckung (ohne Komma am Ende) hoechstens 120 Zeichen hat,
  sonst umbrechen: Objekte ein Schluessel pro Zeile, Textlisten so viele pro Zeile wie passen, die `patterns` einer Liste unter `lists`
  je eins pro Zeile. Umlaute direkt schreiben (UTF-8).

## Rules for a time (`internal/rules/age.go`)

`"youngerThan": "15m"` (`m`, `h`, `d`) holds while the mail server has had the mail for less than that. With it, and only with it, a rule here may have the folder `posteingang` (`rules.InboxKey`):
the mail waits in the inbox, and once the rule does not match any more, the next run sorts it by the rule that has its turn then. Nothing else is needed, no timer and no list of waiting mails.

```json
{ "id": "anmelden-code", "folder": "posteingang", "when": { "all": [
  { "from": "@absender" }, { "subject": "@code" }, { "youngerThan": "15m" }, { "not": { "origin": "failed" } }
] } }
```
- It counts from the arrival on the server (IMAP INTERNALDATE), never from the `Date` header, which the sender writes. Where the arrival is not known it does not hold: in the backup, and
  in a case without `age`. After exactly 15 minutes the mail is no longer younger.
- The loader refuses `posteingang` where the condition could hold for an old mail, too, as in an `any` with a branch without `youngerThan`. `youngerThan` may also stand in rules that sort. `"read": false` will do instead (next section).
- While such a rule matches, no later rule and no content rule sees the mail, and it is not set aside in „Unbestätigt“. The dry run, `sort` and `check` say until when it waits and where it goes after that.
- Folders sorted again are left alone by these rules (`rules.WithoutWaiting`): nobody waits for a code there. In the inbox they apply as always.
- `09-anmelden-fristen.json` uses this for the senders in 10, 30, 40, 45, 50 and 70 that are sorted by their address: codes 15 minutes, links 24 hours, and what could be either 24 hours. **A sender added
  there by address alone belongs into its list `absender`, too**, if one can sign in there. A `bleibt` list goes before: what the later rule leaves alone stays in the inbox after the time as well.
  `TestNobodyFilesFreshCodes` tries codes and links with every sender in `fixtures.json`, so add a case for a new one.
- A code or a link never goes to `lesen`. So `07` and `95` except them with the list `anmelden` (from their senders they stay for good), and `60` and `70` have a rule of their own that puts them into `konten`. `anmelden` is made of
  `code`, `dein-code` and `link`, so a pattern added to one of them counts everywhere.
- „Sicherheitstoken“ and "login token" are codes, "token" alone is not: access tokens and those for an API are none. Where a pattern says „Passwort“, it says „Kennwort“, too.
- **Senders that also advertise** (`60-werbung.json`) wait by two rules of their own in 09, `anmelden-code-werbung` and `anmelden-link-werbung`, with the same limits; then `konten-werbung-anmeldung` in 60 takes the mail.
  - "Your code" (list `dein-code`, which `anmelden-werbung` in 60 leaves out) does not count with them: it is mostly a discount, which goes to `lesen` at once like their other advertising. So a real code needs one more sign, as in "sign-in code" or a number after it.
  - Security notices (list `sicherheit-meldung`), orders, bookings and payments (list `vorgang`) stay in the inbox for good, also with a word from `anmelden-werbung` in them ("Your booking confirmation code").
  - A sender added to `werbung-shops` or `werbung-dienste` belongs into the list `werbung-absender`, too. If it is missing there, its codes stay for good.
- After its time such a mail is filed by the sender alone, so that sender has to be the address, with the `>` behind it (`/[@.]dienst\.example>/i`): a forged „ChatGPT: verify your account“ stays outside then.
- `not origin failed`, against the advice below, is on purpose: a mail whose origin was not read or that nobody checked waits all the same, only a forgery does not. It stands last for the same reason.
- `fixtures.json`: `"age": "14m"` says how long ago the mail arrived. Add both sides of the limit, with `null` before it, and a notice that is sorted at once.

## Once it was read

`"read": true` holds once the owner has read the mail (IMAP `\Seen`), `"read": false` until then. The server says only whether, never since when. Where nobody can tell a mail counts as read: in the backup, with `-measure`, and in a
folder sorted again that is no source. In `check` and `fixtures.json` a mail is new, so not read, unless `--read` or `"read": true` says so.

`98-gelesen.json` files notices that stay in the inbox so that nobody overlooks them and are done with after that. It is the last file: every other rule and, while the mail is unread, the content rules go first.
**An exception in another file ("stays in the inbox") therefore holds only until the mail is read, if the subject is in a list there.** Lists:

- `passwort` (shared), `geaendert`, `geloescht`, `anmeldung` go to `konten`, `kuendigung` to `geld`, among the contracts. Only what has happened counts.
- `code`, `dein-code` and `link` are the shared ones, as in 09. Read or not, a code stays for 15 minutes and a link for 24 hours: whoever opens the mail on the phone may need it at the computer.
- `offen`, for all four rules: something is wrong or money is open, so having read it is not enough. `handeln`, not for codes and links ("Please confirm …"): what is still to be done or will only happen, and people who write about their own.
  In doubt a word belongs into these two: the mail stays, as before there was the file.
- `keine-anmeldung`, for codes and links: subjects that have the words but are no sign-in that is over. An order, a booking or a contract, a product key, a certificate for code signing, a pull request, a code for an interface, a tender,
  a course, a reminder.
- `text-kuendigung` and `text-link` look at the text: a cancellation with open money, a device to send back or data to save, and a link that is good for more than a day, has a deadline of days or that an order waits for, stay. So does a
  mail whose text says nothing of a cancellation or a confirmation, such as one of pictures only. So `gelesen-kuendigung` and `gelesen-link` are content rules and run after all others.
- `freemail`, `kein-dienst`: people and offers. "Kündigung" alone never counts, and neither does „Neue Anmeldung“: a member of a club and the web form of a course write that.
- Each case stands twice in `fixtures.json`, unread with `null` and read with its folder; for these two rules with a `body`. What stays although it was read has one case with `"read": true`.

`"suggest": true` beside `folder` is for mails somebody wants to notice although nothing is to be done: no run moves them, read or not, until the owner does it under „Zum Durchgehen“ on the overview. That is a matter of taste,
so no general rule has it; it belongs into the rules of an owner who asks for it. `fixtures.json` names the folder as for any other rule.

With `"read": false` a rule may have the folder `posteingang`, as with `youngerThan`: for a sender whose mails another rule files at once. No rule here needs it.
An own rule with `"read": true` keeps its unread mails in the inbox by itself, whichever rule would sort them (`internal/rules/hold.go`); one in a file here does not, `98-gelesen.json` lets every other rule go first.
The rule dialog („Lesestatus“) and the agents' `create_rule` (`read_status`) offer `read` as well; it alone is a weak sign (`rules.Weak`). Their preview takes the mails of the backup to be as the rule wants them.
They also offer the age („das Alter, älter als 30 Tage“, `older_than_days`) for `"not": { "youngerThan": "30d" }` in whole days. It keeps nothing back, and alone it is a weak sign, except for a rule for a folder. Their preview goes by the date of the mail.

The dry run, `sort` and `check` say of a mail no rule matches yet that it waits, and where it goes then (`search.Senders.AfterWait`). It does not count as one without a rule.
For a content rule, too: the dry run reads the text of every mail no rule matches anyway. Without the text (`check` without `--body`, mails beyond `sorter.MaxBodyChecks`, or while a rule of 09 still keeps the mail) it cannot name one.
Measured on 81,379 mails: 380 genuine ones that no other rule takes, 125 of them notices, 70 codes and 185 links. None of the first two was from a person or wanted something.
With `keine-anmeldung`, the two text lists and the reset password in `offen`, 40 of these mails stay after reading (32 genuine, 2 spam, 6 from the trash): 32 links, 4 cancellations, 2 notices, 2 codes. No mail changes in any other way.

## Trips that changed

A flight, train, bus or trip that changed, is late or cancelled stays in the inbox. The list `reise` says which subjects these are, for `50` (`bestellungen-omio`, `bestellungen-bahn`),
`55`, `60` (in `vorgang`) and `95` (mails with an unsubscribe header). `buchung-anders` is for bookings and tickets that changed, in `50`, `55` and `95`; in `60` the words „Buchung“ and "booking" are enough already.
A rule added for a sender of tickets needs the exception too.
Questions („Zug verspätet?“), prices and „free cancellation“ are left out as advertising. In doubt a subject belongs into the list: an advertisement in the inbox is a nuisance, a cancelled flight filed away is not.

## Money a shop waits for, questions of a project

Payment reminders, overdue invoices, failed payments and expiring cards stay in the inbox: list `zahlung-offen`, in `55` (else „Rechnung noch offen“ is filed with the invoices), `60` (in `vorgang`) and
`95` (mails with an unsubscribe header, from anybody). Questions („Karte abgelehnt?“), instalments, vouchers and points are left out as advertising.

A contract of one's own stays by the list `vertrag`, in `60` (in `vorgang`) and `95`. A phone line, a number or a SIM card that is switched off after it was cancelled stays by the list `anschluss`, because there
is a deadline for keeping the number. It is used in `40` (for Fonic), `45` (for o2), `60` and `95` (both in `vertrag`); a rule added for another phone company needs it, too. New lines, faster lines and
questions („Anschluss abgeschaltet?“) are advertising.

What a project on Kickstarter wants to know (address, survey, reward) and messages of its creator stay by the list `projekt-fragen`, in `60` and `95`, and only from the addresses in `projekte`:
advertising comes from others. News („Update zum Projekt Nr. 5“) goes to `lesen` before that, whatever words it has (`werbung-projekt-neuigkeiten`).

## Messages through a shop or a marketplace

What somebody wrote to the reader through a platform that also advertises (a seller, a dealer, another member, the service of the shop, somebody who answers a comment) stays in the inbox by the list
`nachrichten`, in `60` and `95`, and only from the addresses in `nachrichten-absender`. PAYBACK's notice of a refused redemption is there, too: a security notice,
which needs the same bond to the address.

- Platforms advertise in the words of a message („Kurze Frage“, „(K)eine neue Nachricht“, "A message from our founder"), and newsletters are signed by people. So a pattern describes nearly the whole subject, and
  the addresses stand there up to their end (`>$`), without the ones that send newsletters. Questions, prices and what the platform itself „asks“ („Dein Traumauto hat eine Frage an dich“) are left out.
- Members of eBay and Kleinanzeigen write from addresses without a rule for advertising. They need no exception.
- A new platform gets its address, its pattern and cases for both sides: with and without an unsubscribe header, the advertising that sounds alike, and a forgery with the genuine address as display name.

## Money and contracts with account services

The senders in `40-konten-dienste.json` (Google, Apple, OpenAI and others) write about one's own money, about news and with offers. Only the subject tells them apart, by four lists, `bleibt` and `chatgpt-bleibt` there and two shared ones:

- `bleibt`: single words that are enough by themselves, as invoice, payment, "Kündigung", expiry. LinkedIn, Chess and Splitwise do not have it: their subjects quote what people write.
- `geld`: a declined card, a failed payment, a refund, a cancelled order. It holds whatever else the subject says.
- `abo`: the subscription starts, ends, is cancelled or changed, or its price changes. It holds only without a word from `angebot`: „Your plan ends soon: 50% off“ is an offer.
- `chatgpt-bleibt`: plain words for the name ChatGPT, whose advertising `07-werbung-vorrang.json` has taken before. For the other senders they would hold back news, too.

News and offers go to `konten` as before, and so do changed terms and privacy policies (on purpose: nothing has to be done about them; only with the name ChatGPT they stay, by `chatgpt-bleibt`). A new pattern gets cases for both sides: the prices of a watched flight, a card in the wallet and a training plan that ended are the usual traps.

What is left in the inbox there must not become a newsletter because of an unsubscribe header. So `95-newsletter-header.json` leaves these senders alone, except for offers: **a sender added in 30 or 40 belongs into its list
`konten-dienste`, too** (`TestAccountServicesEverywhere`). That is more than the lists for anybody below: warnings, receipts and what expires stay, too.

Two more files use `geld`, `abo` and `angebot`:

- `30-dev.json`, for GitHub (`noreply@`), Vercel, WakaTime, GitKraken and CodeSandbox. Two lists of its own: `beleg` (an invoice, a receipt, a domain that expires or is renewed) and `projekt`, subjects that name a repository,
  a workflow or a deployment. The words do not count then, because projects are called "payment-api". `notifications@github.com` has no exception at all: people write there.
- `95-newsletter-header.json`, for anybody with an unsubscribe header. `nur-lesen` there takes back what newsletters say without meaning one's own contract: advice („How to …“), questions („Card declined?“), thanks for
  signing up to the newsletter, benefits of a shop that expire. A price that rises somewhere else („Preiserhöhung bei …“) cannot be told from one's own and stays. Changed terms go to `lesen`.

## Warnings about one's own account

Suspicious activity, a locked, suspended or deleted account, a changed address, phone number, passkey or second factor, and a changed password stay in the inbox when they come from the senders in `40-konten-dienste.json`,
also with the name ChatGPT. A plain notice of a sign-in goes to `konten`, codes and links wait as described above. Lists for it, `meldung`, `chatgpt-warnung` and `domain-name` there and the others shared:

- `warnung`, for all rules by sender, with `passwort` (a password that was changed, reset or stolen) in it. News and offers come through the same rules, so the words count only as a notice: at the start of the subject, or about
  "your account". `ratgeber` takes back advice and advertising („How to …“, "Account locked? Ask …").
- `meldung`: Google says "Security alert" for every sign-in and "Critical security alert" for a serious one, Nintendo says "New sign-in attempt" once somebody is signed in. From these two the plain words are filed.
- `chatgpt-warnung`: plain words for the name ChatGPT, whose advertising 07 has taken before by its own list `konto`.

- `eigenes`: what one has in the account, a domain, a project, an app, a website, a server, a database, a service, a hub or a codespace that was or will be deleted, suspended or removed („Ihr Projekt … könnte gesperrt
  werden“, "Your app could be removed from the App Store", "Autodesk Fusion Hub … Inactivity Reminder"). It counts only as a notice about "your app" or with the word at the start of the subject (a service only with "your"), for
  all rules but LinkedIn, Chess, Splitwise and Kleinanzeigen, and never for Trello, Google Docs and Drive. INWX writes "DOMAIN … DELETE INITIATED"; AUTO-CLOSE there means deleted within 24 hours, EXPIRE and PUSH that the domain is given up.
- `wartung`: a server that is shut down for maintenance or restarted is no loss, `eigenes` does not count then. The word in a name („wartung-muster.example“) is no maintenance.
- `domain-name`: the name of a domain alone with such a word ("[Cloudflare]: … has been deleted"), only from `domain-absender` (Cloudflare, INWX), because "index.html was deleted" looks the same.

`10-server.json`, `30-dev.json`, `60-werbung.json`, `70-lesen.json` and `95-newsletter-header.json` use `eigenes` and `wartung`, too, and `TestOwnThingsEverywhere` names the rules that do without, with the reason: Website Uptime
reports all day that "your website is no longer available". In 10 Hetzner's status page is left out, in 30 the subjects with a word of `projekt`, Vercel's forum and `notifications@github.com`. A sender added in 10 with `eigenes` belongs into
the list `hoster` in 95, too. The usual traps: product news with "Action required", what was removed *from* a project, an app on the device of a child, "nur einen Klick entfernt", "Your server has blocked 160 IPs".
Measured on 81,379 mails: 18 changed with the first version for 40, 9 more with the one for hosts and developer tools, all from a folder to the inbox.

What people wrote is no warning: subjects from Trello that name a card or a board, from Google Docs and Drive, and from YouTube unless they begin like a letter to the owner. The usual traps for a new pattern:
"New: connect your email", "Your account now has …", security news about a product, "Reset your password" (a link, not a change), a phone that was updated. It gets cases for both sides.

The same holds for the senders with a login in `10-server.json`, `30-dev.json`, `45-geld.json` and `50-bestellungen.json`: they and `95-newsletter-header.json` use `warnung`, `passwort` and `ratgeber`.
A rule added there for a sender with a login needs the exception, too, and outside 30 its sender belongs into the list `bank-host-shop` in 95; `TestWarningsEverywhere`
fails until then and names the rules that do without, with the reason. More lists:

- `kundenkonto`, in 10, 45, 50, 60, 70 and 95: an account with the bank itself („Dein Girokonto wurde eingeschränkt“; `warnung` leaves bank accounts out), a device linked to the banking app, a changed postal address, changed
  customer data. The address for a parcel is none.
- `zugang`, only in 30: an access token or a key that was added to one's own account or expires, a second factor that becomes compulsory, an attempt to sign in, a paused account, sites that are offline until one pays. „A third-party
  OAuth application has been added to your account“ is filed: GitHub says so with nearly every sign-in somewhere else. Subjects with a word of `projekt` are no warning, so a key of a repository is none.
- `ware`, only in 50: subjects that name what was ordered (`Bestellt: „Sicherheitsschlüssel USB-C“`).

What people write is no warning here either: `notifications@github.com`, Vercel's forum, sellers at `marketplace.amazon.de`. Measured on 81,379 mails: 108 change, all from a folder to the inbox, 70 of them about tokens, keys and the
compulsory second factor at GitHub.

From any other sender such a warning stays, too, although it has an unsubscribe header (`95`), and so it does from the senders in `60-werbung.json` and `70-lesen.json`. All of them also advertise, so there `warnung` and
`kundenkonto` (with `passwort` and `ratgeber`) count only without `warnung-werbung`, which these three use:

- `warnung-werbung` takes back questions („Konto gesperrt?“, but not "Was this you?"), advice, offers, news about the accounts and leaks of others („Datenleck bei …“), security news about a product, places („Ungewöhnliche
  Aktivitäten in Hamburg“), a new number or address of the sender, one's address on a mailing list, a new device one has bought, and data that somebody only asks for, as phishing does („Aktualisierung Ihrer Kontodaten erforderlich“).
- In doubt a warning stays: advice and news count only where the subject does not speak of "your account", so "Your account has been locked - here's how to unlock it" is a warning. An offer needs a price, a discount or a voucher:
  "free" and "save" alone are in warnings, too ("Your free account will be deleted: save your files").
- A warning with a link in it („Verdächtige Aktivität: Setze dein Passwort zurück“) waits like a link and then stays, instead of going to `konten`.

`TestWarningsEverywhere` asks for the exception in 60, 70 and 95, too. Measured on 81,379 mails: 5 change, all from `lesen` to the inbox, none of them advertising, spam or phishing.

What one has with any other provider (`eigenes`) stays in the same way: from anybody with an unsubscribe header (`95`), and from the services in `werbung-dienste` (60) and `tools` (70), where one can have a website, an app or
a project. `werbung-shops` does without: a shop that says "your app" means its own. There `eigenes` counts only without `ratgeber`, `wartung`, `warnung-werbung` and `eigenes-werbung`, which these three files use:

- `eigenes-werbung` takes back questions („Website abgeschaltet?“), the sender's own app or server („Unsere App wird abgeschaltet“), "your favourite app", an app or a hub that shuts down and is not called the reader's,
  the press („Server in Musterstadt abgeschaltet“, „Website-Sperrung: Gericht entscheidet“), products ("your project management tool"), a new law, and offers to make a website accessible.
- In doubt a notice stays: „Ihre Website wurde gesperrt“ from a stranger may be spam, but the content rules see it only if no rule here has taken it. Names are the trap: "Server hub-01 was deleted", "Database in project
  muster was deleted", "removed from the App Store" are no advertising. A name with a word of an offer in it ("Your project promo-site was deleted") goes to `lesen`.

Measured on 81,379 mails: 3 change, all from `lesen` to the inbox, all of them such notices. None from the senders in 60 and 70.

## Events and meetings that are cancelled or moved

An event, a meeting or an appointment that is cancelled, postponed or moved, or whose time or place changed, stays in the inbox when it comes from the senders in `40-konten-dienste.json`. Two shared lists:

- `termin`: a word for an event together with one for the change, for all rules by sender but Splitwise. It does not count for `termin-fremd` (Trello, Google Docs and Drive, YouTube), whose subjects quote
  what people wrote: a card is „verschoben“ every day.
- `termin-wort`: the word for the change alone, only for `termin-absender` (Meetup, Zoom, Google Calendar and Meet). The title of an event may have no word for it („Töpfern am Abend wurde abgesagt“).

`95-newsletter-header.json` uses `termin` and `termin-wort`, too, and leaves such a mail from these senders alone even if the title of the event has a word of an offer in it.
As with trips, a subject in doubt belongs into the list, and questions, advice („How to …“) and "cancel anytime" are left out as advertising. The usual traps: „Neu geplant“ and „Neuer Termin“ are new events at Meetup,
"Updated invitation" is all Google says when a meeting moves, "noise cancellation", the maintenance of a server, and recordings, notes and settings of a meeting. A new pattern gets cases for both sides.

From any other sender (a ticket service, a club, a theatre, an adult education centre) such a mail stays, too, although it has an unsubscribe header, and so it does from the senders in `60` and `70` that advertise and also run
webinars and courses. These two files and `95` use `termin` with two more lists that go with it:

- `termin-weitere`: more words for an event (a course, a performance, the summer party), „Absage Konzert …“ with the word before the event, the name of a mailing list in brackets before it, and „Das Töpfern am Samstag
  fällt aus“, where the day stands for the missing word.
- `termin-bericht` takes back what newsletters report about events in general („Festival abgesagt: was jetzt gilt“, "Conference moved online", "Events cancelled across Europe") and offers with a "new date". It holds only for
  what the press writes about, never for a course or a meeting, and not where a word for one's own is in the subject ("your", „unser“, „leider“, "ticket"). In doubt the mail stays: nobody can tell for sure from
  the subject alone whether a festival that is cancelled is one's own.

`97-werbung-betreff.json` has a short form of its own, so that „Event cancelled: Black Friday Dinner“ is no advertising there. A rule added for a sender of tickets or events needs the exception, too.

## Combining signs (`internal/rules/meta.go`, `kinds.go`)

Some signs mean nothing alone and much together, or with one kind of mail only. Fakes are unsigned, but so are the invoices of small firms;
newsletters are signed by the service that sends them, and web forms put the visitor into Reply-To.

```json
{ "all": [
  { "kind": "invoice" }, { "not": { "kind": "newsletter" } },
  { "senderInText": false },
  { "atLeast": { "min": 2, "of": [{ "origin": "failed" }, { "replyTo": "other" }, { "from": "@no-reply" }] } }
] }
```
- `origin`: what the owner's mail provider notes about the sender or, without a note, Mail-Tools' own check has found (`docs/suche.md`, "Where a mail comes
  from"), one value or a list: `confirmed`, `unsigned`, `foreign` (signed by another domain only), `failed` (never by the own check), `unchecked`; `unconfirmed`
  stands for `unsigned` and `foreign`. `unchecked` holds for old mails without a note and for new ones that could not be checked, also for signed ones: the rules
  here never count it against a sender, but for `spam-datum-passt-nicht`, where the date is the sign.
  Write it positively, not in `not`, and last: a mail whose origin was not read matches no `origin`, and reading it takes the whole header from the server
  and sometimes the whole mail, which happens only for mails that meet the conditions before it.
- `replyTo`: where an answer would go, by registrable domain: `none` (no such header), `same`, `other`, `freemail` (another domain, of a freemail
  provider; `other` includes it). One value or a list. In the backup measured, `other` came with genuine web forms far more often than with fakes.
- `senderInText`: `false` if the text nowhere names the domain the mail comes from (its main part, however it is spelled), as with a hijacked domain that
  writes in some firm's name. Freemail counts as named. It needs the text, so a rule with it is a content rule.
- `kind`: one or more keys from `kinds.json` beside `folders.json`, one of them is enough. A kind is `key`, `name` (for the sentence in the interface: „die Mail ist
  *eine Rechnung*“), `note` and `when`, a condition as in a rule, with the `lists` of that file and the kinds before it. It says what a mail claims to be, not whether that is
  true. A set without the file has the kinds built into the program, those of this folder; one with the file has only its own. An own rule uses those of the set. The
  file is part of the fingerprint, the built-in one only while a rule names a kind. Never rename a key: own rules hold it. Schema: `kinds.schema.json`.
- `links`, `disguisedLink`, `linkSpelling`, `senderSpelling`, `nameSpelling`, `subjectSpelling`: next section.
- `atLeast`: at least `min` of the conditions in `of` hold.
- In `fixtures.json` a case takes `origin`, `age` (above), `dated` (`"+3d"`, `"-30d"`), and Reply-To under `headers`. For every rule that combines signs, add the genuine mail that lacks just one of them.
- Whether the owner knows the sender is no condition, and must not become one: it depends on when one asks, so re-sorting would decide differently from sorting. The program
  goes by it outside the rules, for „Unbestätigt“ and for spam rules (next section).

## Dates that do not fit the delivery (`internal/rules/dated.go`, `internal/mailparse/dating.go`)

`"datedAhead": "24h"` holds if the sender dated the mail more than 24 hours after its delivery, `"datedBack": "7d"` if more than 7 days before it set out. `since` and `before` go by the date in the mail alone, `youngerThan` by the clock.

- **The delivery is the topmost `Received` line,** the one the owner's own server wrote, not INTERNALDATE. It is in the mail itself, so the rule decides alike on the server, in the backup and with `-measure`, and it stays when mails are copied
  to another provider, where INTERNALDATE is often the day of the copying.
- **`datedBack` counts from the earliest `Received` line:** a mail held up on its way, released late by a mailing list, or fetched from an old mailbox shows there that it set out when it says it did. The sender can invent such a line, and
  then the mail only looks harmless.
- Without a `Received` line (one's own mails, drafts) or without dates that can be read, neither holds.
- The rule dialog, the agents (`mail_date`) and the assistant use these two limits; any other is for rules as text. A wrong time zone makes up to 14 hours, a server tries to deliver for up to 5 days.

Measured on 81,404 mails, 39,684 of them genuine ones in inbox and folders:

| Limit | genuine | spam and phishing | trash |
|---|---|---|---|
| ahead of the delivery by more than 1 h | 6 | 15 | 33 |
| 6 h | 1 | 7 | 14 |
| 12 h | 0 | 4 | 8 |
| **24 h** | **0** | **2** | **7** |
| before the delivery by more than 24 h | 8 | 10 | 34 |
| 2 d | 1 | 8 | 14 |
| 3 d | 0 | 8 | 9 |
| **7 d** | **0** | **5** | **6** |

The genuine ones ahead of their delivery are wrong clocks and time zones, up to 7 hours. The farthest back of the genuine ones is 54 hours. Counted from the topmost line instead, 11 genuine-looking mails were more than 2 days back and 2 more
than 7, among them a mailing list with 5 days. In the trash all hits were spam but one: a genuine notice of an account service, dated exactly 14 days back. So the signs are nearly free of mistakes and rare: 20 mails in all, of which these
rules here left 10 without one before there was the next rule. A preview for them reads the headers of all mails that may match, because those dated far back are never among the newest (8 seconds for all).

**`spam-datum-passt-nicht`** (at the end of `92-spam-serverwertung.json`, after all rules for known senders) sorts them into the spam. What it leaves alone:

- What the provider confirmed (`origin`). That spares the one genuine mail of the 20 and loses one forgery with a valid signature.
- Replies and business (`geschaeft`), urgent notices (`dringend`: an account, a sign-in, money, something cancelled, deleted or running out), and devices whose clock is wrong because the battery is empty (`eigene`, `geraete`, a scan or a fax).
  No genuine mail in the backup asked for these, but they lose none of the spam either.
- `unchecked` counts here: 14 of the 20 have no note about the sender because they are old. With `unconfirmed` and `failed` alone the rule would hit 4.

By itself it hits 18 of the 81,404 mails: none of the 39,684 genuine ones, 7 in the spam, 11 in the trash, all of them spam. No other rule here has 9 of them. Compared as whole sets 11 mails change, none of them a genuine one:
10 only the rule, and one was filed in `lesen` as advertising.

## Spam rules and people the owner knows (`internal/search/spare.go`)

A rule here that sorts into a spam folder (its key begins with `spam`, or a level of its path with „Spam“, „Junk“ or „Unerwünscht“) **counts as not matching if the owner knows the sender**: has written to it,
or has had filed mail from it for 30 days (`search.Senders.Known`). The rules after it have their turn, the content rules too. The rule still has to be careful, for two reasons: on a new installation nobody is known, and
genuine first mails come from strangers.

- It applies all the same if the sender check failed, if the mail comes from one of the owner's own addresses, or from the owner's own domain without being confirmed.
- **A rule that names the sender's address or domain applies to people the owner knows, too** (`Rule.NamesSender`: it matches by the address with any name before it). It is a decision about just this sender.
  So „no advertising from this shop“ belongs into a rule by the domain of the shop, never by its name alone: whoever has filed an order of the shop knows it.
- Own rules always apply. A rule whose group is off counts as not matching either: the group holds back only what it would move if it were on.
- Measured in 2026 on one backup: of 3,693 mails in inbox, folders and spam that a spam rule matches though the sender is known, 3,276 are matched by the address, nearly all of them advertising of shops with
  filed orders, and 218 forge the owner's own domain; for these the rules go on applying. The 199 others are now left alone, 16 of which lie among genuine mail today.
- **Re-sorting** („Neu sortieren …“ with the folders ticked under „Welche Mails“, on the server or in the backup, and `sort --source`) asks the same question with what is known today. So a mail taken for spam when its sender was a stranger goes back once the owner knows the sender, which
  is wanted: on the server what a run moved, in the backup only what an earlier re-sorting moved there. The other way round is rare: people written to stay known; somebody known by filed mail alone is a stranger again once no such mail is left.
- The fingerprint of the rules knows nothing of it. `-measure` and the cases in `fixtures.json` show the rules without this exception.

## Links and lookalike domains (`internal/rules/links.go`, `spelling.go`)

Six signs, each one value or a list of them. Domains are compared by registrable domain. Mail-Tools only reads the addresses in the mail and never opens one.

| Sign | Value | It holds if |
|---|---|---|
| `links` | `none` | there is no web link |
| | `same` | at least one leads to the sender's domain |
| | `other` | there are links and none leads there |
| `disguisedLink` | `none` | no link shows one web address and leads to another |
| | `fromSender` | one shows an address of the sender and leads elsewhere (services that send newsletters do that) |
| | `toSender` | one shows somebody else's address and leads to the sender |
| | `other` | one shows somebody else's address and leads to a third domain |
| `linkSpelling`, `senderSpelling` | `mixed` | a word of the domain mixes scripts, or uses other letters to look Latin (`pаypal` with a Cyrillic `а`) |
| | `case` | a capital I among small letters or a small l among capitals (`paypaI`) |
| | `foreign` | the domain has letters of another script than Latin |
| `nameSpelling`, `subjectSpelling` | `mixed` | a word of the sender's displayed name or of the subject mixes scripts (`Bаnk` with a Cyrillic `а`) |
| | `case` | a word there has a capital I for a small l or the other way round (`OnIine-Finanzamt`, `lHK`) |

- A shown address counts only with `http(s)://` or `www.` before it: many genuine mails link a firm's name that looks like a domain. An address that passes on to the shown
  one and says so (as „Safe Links“ do) is not disguised.
- All but `senderSpelling`, `nameSpelling` and `subjectSpelling` need the text, so a rule with them is a content rule. The first 24 KB often end before the last link, so for a mail where a rule
  depends on that, up to 256 KB are read (`mailparse.LinkFetchBytes`). Put these conditions last: then only mails that meet the ones before are read again. In particular
  `links: other` and the values `none` need the whole text.
- `nameSpelling` and `subjectSpelling` are more careful than the check of domains, in doubt a word is genuine. `mixed` leaves out words wholly in another script (also
  those that only look Latin, as a Russian name may), a Latin beginning with a Russian ending (`QRкод`) and Greek signs (`5 μm`, `TNFα`). `case` counts an I
  after a small letter only before a vowel, a k or a second I (`WaIIet`), or after a vowel at the end (`PayPaI`): `McIntyre`, `GmbHIT`, `LinkedIn`, `SmartIoT`, `LehrerInnen`,
  `parseInt` and `BGBl` are none. So it misses some fakes (`GeId`).
- Links in `check --body`, in the interface and in `body` of `fixtures.json` are written `[shown text](address)`.

What they say alone and together, measured in 2026 on one backup of 81,000 mails (genuine 38,914, spam 11,354, phishing 600, the rest trash, which is not counted).
`-measure` with `-when` gives such numbers for any condition:

| Condition | genuine | spam | phishing |
|---|---|---|---|
| `links: other` | 10,631 | 6,138 | 475 |
| … and no newsletter, no reply | 4,070 | 3,493 | 421 |
| … and `senderInText: false` | 905 | 2,756 | 400 |
| … and `origin` unsigned or failed | 247 | 2,048 | 278 |
| … and `kind` invoice, parcel or account warning | 16 | 42 | 18 |
| `disguisedLink: fromSender` | 613 | 141 | 0 |
| `disguisedLink: toSender` | 239 | 341 | 0 |
| `disguisedLink: other` | 380 | 40 | 14 |
| … and no reply, `senderInText: false`, `origin` unsigned or failed | 3 | 1 | 4 |
| `linkSpelling: foreign` | 0 | 306 | 2 |
| `linkSpelling: mixed` or `case`, `senderSpelling`: any | 0 | 0 | 0 |
| `nameSpelling: mixed` | 0 | 4 | 21 |
| `nameSpelling: case` | 0 | 2 | 3 |
| `subjectSpelling: mixed` | 0 | 1 | 6 |
| `subjectSpelling: case` | 0 | 1 | 1 |

So `links` and `disguisedLink` are good for combinations only, and `foreign` stands by itself unless the user writes with people who use such a script.
`mixed` and `case` are sure signs that hardly ever come in a domain: fakes put these letters into the sender's name or the subject. There they stand by
themselves too, in 31 spam and phishing mails and 54 from the trash. The general rule `phishing-gemischte-schrift` uses them and found 11 mails that no rule by sender or subject had (rules by other headers or the text were not compared).
It leaves out `subjectSpelling: case`, which added none: a subject also holds names of other people („MarcI“ in a genuine notification was hit before the
check asked for a vowel). `foreign` is no value of these two: a name may well be Cyrillic.

`inhalt-link-fremde-schrift` (`96-spam-inhalt.json`) is the rule for them. The other rules had missed 215 of the 306 spam mails; it catches all of these, 100 more in
the trash, and no genuine mail. What it asks for besides the link, and why:

- Little text (1,000 characters), first of all: that loses none of the spam and spares long mails. Of the 36,600 mails no other rule matches, 1,026 are read again
  for their links, 6,360 without this condition. All catches had their link within the first 24 KB.
- No word in another script in the text, the subject or the sender (list `@andere-schrift`): whoever writes in Greek links to Greek domains.
- No reply, and a sender who is not confirmed: that leaves alone the friend in Athens who writes in German. All 215 were unsigned.

## Own rules (`eigene-regeln.json`)

The owner makes these in the interface; they live in the rule folder of the data folder (beside it where that has no versions), not in this repository. Do not write rules for the repository there,
and do not change the file unless asked to. When a mail is sorted differently from what the rules here say, look there first: `check` names
the rule, and an ID starting with `eigene:` comes from that file.

```json
{
  "rules": [
    { "id": "eigene:news-example-org", "account": "info_example.de", "folder": "lesen", "when": { "from": "news@example.org" } }
  ]
}
```
- Same format, checks and house style as the files here, plus `account` (one account, its key in `accounts.json`; without it the rule applies to all). The key is an
  error in the files under `rules/`, where the folder says the account.
- `"folder": "posteingang"` (`rules.InboxKey`) leaves the mails in the inbox, before all rules here and the spam protection. In the files under
  `rules/` that is possible for a time only ("Rules for a time"); to keep mails for good, narrow the rule there that matches too much. The mail then counts as one with a rule. `sort --source` and re-sorting the backup
  put what a run moved away back where it came from; what the owner filed in the mail program stays.
- An own rule with `body` or `bodyScore`, also one for the inbox, is a content rule like any other: it only sees mails that no rule without text matches.
- With `"read": true` it also keeps the mails its other conditions fit in the inbox while they are unread, before all other rules, also own ones in front of it, except one that puts them among the spam. `check` names the same rule twice then:
  it keeps the mail, and sorts it once it is read. A content rule does so only against other content rules.
- IDs start with `eigene:`. The prefix is an error under `rules/`, so an own rule can never collide with one added here later.
- They apply first, in file order; a new rule goes to the front. Those of the interface and of agents have `from`, `to` and `subject` (contains),
  `kind` (one key, or `{ "not": { "kind": … } }`) and `origin` (`"confirmed"`, or `["unconfirmed", "failed"]` for „nicht bestätigt“; always last), several
  joined with `all`. A rule by kind alone or by origin alone is weak (`internal/rules/signs.go`): the dialog warns, agents are refused. `"from": "<news@example.org>"`, with the brackets, is that exact address
  („Als Spam markieren“ writes it so). A rule written by hand may use the whole format; the interface opens it as text.
- A broken file stops every run with a message. `internal/rules/own.go` reads and writes it, `rules.Source` puts it before the rest;
  everything that loads rules goes through `rules.Locate` and `Source.Load`.

## Inhaltsregeln (Mailtext)

Fuer Spam, der nur am Text erkennbar ist (Advertorials mit Fantasie-Absendern, wechselnden Domains, harmlosen Betreffs).
Beispiel: `rules/common/96-spam-inhalt.json`.

```json
{ "id": "inhalt-x", "folder": "spamWerbung", "when": { "all": [
  { "body": ["diese e-mail ist eine werbeanzeige", "/storage\\.googleapis\\.com\\/\\S*unsub/i"] },
  { "bodyScore": { "patterns": ["praxistest", "/ergebnis\\s*variiert/i", ["rabatt", "garantie"]], "min": 2 } },
  { "not": { "body": "/rechnungsnummer/i" } }
] } }
```
- `body`: Muster gegen den Textanfang der Mail (Reintext, hoechstens 20.000 Zeichen; HTML-Mails als Text). Ohne Text: kein Treffer.
  Im Beispiel trifft eines der beiden Muster.
- `bodyScore: { "patterns": [...] oder "@liste", "min": n }`: mindestens `n` verschiedene Eintraege muessen treffen (ein verschachtelter
  Listen-Eintrag wie `["rabatt", "garantie"]` zaehlt einmal). `min` ist Pflicht und hoechstens so gross wie die Zahl der Eintraege.
- Text-Muster werden wie der Text gefaltet: ohne Gross/Klein, ä=ae ö=oe ü=ue ß=ss, Bindestriche wie Leerzeichen,
  Zeilenumbrueche/Mehrfach-Leerraum = ein Leerzeichen, weiche Trennzeichen/Nullbreiten und `*` entfernt.
  Regex-Muster laufen gegen den Text MIT Umlauten (nur Leerraum zusammengefasst, unsichtbare Zeichen und `*` entfernt): Flag `i` setzen, `[äa]`/`ü?e?` selbst schreiben.

**Zwei Durchgaenge (gewollt):** Eine Regel, deren `when` irgendwo `body`/`bodyScore` (or `senderInText`, `links`, `disguisedLink`, `linkSpelling`) enthaelt, ist eine Inhaltsregel.
Durchgang 1 prueft alle anderen Regeln (nur Umschlag/Kopfzeilen, wie bisher). Nur Mails, auf die dort KEINE Regel zutrifft,
bekommen ihren Textanfang nachgeladen (IMAP: BODY.PEEK, die Mail bleibt ungelesen; Backup: Anfang der .eml), und nur dann laufen
die Inhaltsregeln. Absender-/Betreff-/Header-Regeln gewinnen also immer, auch `95-newsletter-header`; Inhaltsregeln sind das
Auffangnetz. Die Dateireihenfolge zaehlt nur noch unter den Inhaltsregeln. Markierte Mails werden nie geladen oder angefasst.
Live-Sortierer: hoechstens 5.000 Textabrufe pro Lauf (neueste Mails zuerst, `sorter.MaxBodyChecks`), in Paketen zu 50, je Mail 24 KB. Only where a rule depends on links further down, up to 256 KB of that mail are read.

**Vorsichtsprinzip:** Lieber Spam im Posteingang lassen als echte Kunden-/Geschaeftspost wegsortieren (Museen,
Behoerden, Rechnung/Angebot/Lizenz/Vergabe). Deshalb: einzelne Woerter reichen nie. Allein genuegen nur eindeutige
Kennzeichnungen ("Diese E-Mail ist eine Werbeanzeige"); sonst `bodyScore` mit mehreren Signalen; Betrug (`spamPhishing`) nur ab
zwei bzw. drei Signalen; jede Inhaltsregel schliesst Geschaeftsmerkmale aus (Liste `@geschaeft`: Rechnungs-/Auftragsnummer, Aktenzeichen, Vergabe ...).

**Neue Inhaltsregel testen:** Erfundene Beispiele (nie echte Mails kopieren) in `rules/fixtures.json` mit Feld `body` aufnehmen:
mindestens ein Positivfall und Negativfaelle echter Geschaeftspost (`"expect": null`), die aehnliche Woerter enthalten.
`go test ./internal/rules` prueft dann beide Durchgaenge und, bei Positivfaellen, dass der Treffer aus einer
Inhaltsregel kommt. Einzelfall: `go run ./cmd/mail-tools check --from "..." --subject "..." --body "Textauszug"` oder im UI
(„Regeln“, Feld "Textauszug"). Vor dem ersten `--apply` mit neuen Inhaltsregeln immer einen Dry-Run ansehen.

## Sicherheitsregeln (nicht aufweichen)

- Standard ist Dry-Run. `--apply` nur nach Rueckfrage beim Nutzer oder wenn der Nutzer es ausdruecklich verlangt.
- Mails mit Flag `\Flagged` (Stern) werden nie angefasst. Nie loeschen, nur verschieben. Jede Verschiebung steht in `moves.jsonl` im Sortier-Protokoll
  (`state/sorter/` im Datenordner), `mail-tools undo` kehrt einen Lauf um.
- Im Zweifel keine Regel: lieber im Posteingang lassen als falsch einsortieren. Echte Menschen, Banken, Behoerden, Rechnungen nie per Regel wegsortieren.
  Exception: invoices of shops with a rule in `50`/`55` go to `rechnungen`, matched by sender domain; reminders and replies stay.
- Passwoerter nie speichern, loggen oder in Dateien schreiben (Tresor, Abfrage beim Start oder `IMAP_PASSWORD` in der Umgebung).
- Konten (Host, Port, Benutzer) stehen in `accounts.json` im Wurzelordner (nicht im Git).
