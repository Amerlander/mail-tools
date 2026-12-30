# Plan: Overhaul of Mail-Tools

As of 2026-12-26, W1 to W11 done (W5 tried on the test server only). Basis: the idea “Overhaul mail-tools: feature review, UX/UI review and tool research”, with code and
docs read, the demo clicked through (desktop and phone width) and the real program folder only read.

Extended on the same day by W8 to W11: a new look and three functions other mail tools solve better, from the idea “What other mail
tools do better”.

## Goal

Mail-Tools shows at a glance whether everything runs, shows which mails it moves instead of only how many, and lets the owner create
sorting rules without editing files. For this the interface goes from six tabs to four areas, the weaknesses found in the review are
fixed, and what other tools solve better is taken over: a rule from a mail, restoring to a server, checking the backup, searching
attachments.

It also looks like a current mail program instead of an admin form (W8), and three more functions come over from other tools: unsubscribing
from newsletters (W10), correcting a wrongly sorted mail on the spot (W11), and what was sorted since the last visit (W9).

The safety rules stay: dry run, undo, never delete without being asked, passwords only in the vault. So does the Go core, without
Node and without a framework.

Not part of this plan: a full mail client (Mailbird does the reading and writing) and learning automatically from corrections
(Mail-Tools suggests a rule at most).

## Current state

Broken when the plan was written:

- **Updates did not arrive** (fixed). The `post-merge` hook installed to a drive that no longer exists, and only `dist/install.log`
  said so. It now installs to the folder where the program runs, and a failure opens a message window.
- **Search lagged behind** (fixed). Backups ran on schedule, the search index was only updated by a button. It dated from 2026-12-11
  and missed about 650 of 82,400 mails. The server now updates it after every run (`docs/suche.md`).

Function by function:

| Function | Good | Weak |
|---|---|---|
| Sorting | 32,913 mails moved, no undo in the log; 72 of 76 rules have matched | Dry run and earlier runs show numbers per rule, not which mails. The server knows sender and subject (`sorter.Item`, `moves.jsonl`) but does not send them |
| Rules | clean format, checked on loading, test cases | read-only, conditions shown as raw JSON; no rule from a mail |
| Backup | 5 of 5 accounts backed up that day, duplicates recognised, deletion well guarded | no restoring to a mail server; no check whether the files are intact; no second copy, 39 GB free on D: |
| Search | 4 ms in the demo, tolerates typos, safe preview; the best part of the interface | text in attachments is not searched |
| Accounts and vault | Windows Hello, connection test | the start page, although rarely needed; a password field in every row |
| Schedule and tray | runs daily | only the last run is visible, no history |

Usability (all fixed with W2):

- No overview: whether everything runs takes a walk through three tabs to answer.
- The six tabs follow the technology. Sorting and rules belong together, and so do backup and search.
- „Mails jetzt verschieben“ is red like a danger although it can be undone, while „Sortieren + Sichern“ moves without a preview.
- The same account is called „Info“ in one place and „info_beispiel.de“ in another.
- Reloading always jumps to „Konten & Tresor“.
- After the dry run the technical log stands above the result. It mentions Windows Hello even for a vault with a master password.
- Long explanations, above all in backup and schedule.

What other tools do better:

- [Fastmail](https://www.fastmail.com/help/articles/1500000278122): a rule straight from a mail or a search. From a search it shows
  the matching existing mails before saving and applies the rule to them on request.
- [SaneBox](https://www.sanebox.com/help/140-how-do-i-train-teach-sanebox): dragging a mail to the right folder is enough as a
  correction; plus a [digest](https://www.sanebox.com/help/170-daily-digest-how-to-guide) of the mails sorted away.
- [Open Archiver](https://github.com/LogicLabs-OU/OpenArchiver): searches attachments (PDF, DOCX) and checks that mails are unchanged.
- [imap-backup](https://www.rubydoc.info/gems/imap-backup/14.1.1): restores backed-up mails to a server.
- [Inbox Zero](https://docs.getinboxzero.com/essentials/bulk-email-unsubscriber.md) and
  [Clean Email](https://clean.email/unsubscriber): one list of all newsletter senders, with unsubscribe, keep or archive for each (W10).
  Inbox Zero is no replacement: its docs name only Gmail and Outlook, so the Netcup and Strato accounts would be left out.
- [Inbox Zero “Fix”](https://docs.getinboxzero.com/essentials/email-ai-personal-assistant.md): a wrongly sorted mail is corrected on the
  spot, and the rule learns from it (W11, where Mail-Tools only offers a rule).

What still made the interface look old after W2, which changed the structure and not the look (solved by W8):

- Everything is a white box with a grey line, and all boxes weigh the same. Headings are 14 to 16 px next to 15 px text.
- One blue does everything: navigation, buttons, links and checkboxes.
- Almost no icons; folders and accounts have no colour or sign of their own.
- Actions are rows of underlined links, four per account.
- Two rows of navigation, and much empty space below.
- The overview shows no trend, only text.

## Decisions

### Interface

- **Four areas** (owner), in this order, „Übersicht“ is the start page:
  - „Übersicht“: does everything run, what was sorted, what needs the owner.
  - „Sortieren“: dry run and earlier runs with the list of mails, and the rules.
  - „Archiv“: search first, backup behind it.
  - „Einstellungen“: accounts, vault, schedule.

  **Replaced on 2026-12-27 and 2026-12-28:** the sidebar names the pages themselves: „Übersicht“, „Assistent“, „Ablauf“, „Regeln“, „Regel-Entwurf“ (while there is one), „Newsletter“, „Suche“,
  „Backup“, and under „Einstellungen“ „Konten“ and „Programm“. „Ablauf“ has saving, sorting the backup, sorting on the server and the schedule as four steps, with the earlier runs below.
  Where this plan names „Sortieren › Probelauf“, „Sortieren › Frühere Läufe“ or „Zeitplan“, it is „Ablauf“ today.
- Rejected: keeping the six tabs and only fixing weaknesses (less work, but still no overview and rules apart from sorting).
- **No framework.** `app.js` and `index.html` are split by area, still without a build step.
- Details of the design are settled with the demo of the package concerned. The drafts the owner chose from showed:
  - *Übersicht*, top to bottom: a green box „Alles läuft“ with „5 von 5 Konten heute gesichert“; „Heute sortiert: 159“ with the
    largest folders and the link „Mails ansehen“; an amber box „Braucht dich“ („12 Mails eines Absenders ohne Regel“) with the link
    „Regel anlegen“; the button „Sortieren + Sichern“; the next run.
  - *Dry run*: „7 Mails würden verschoben“, the mails grouped by target folder with a ticked checkbox, sender and subject each; then
    „Bleibt im Posteingang“, each mail there with „Regel aus dieser Mail“; at the end a blue, not red, button „7 Mails verschieben“.
  - *New rule*: „Wenn der Absender enthält“ with the value filled in, „+ Bedingung“, „Dann verschieben nach“ with a folder list, a
    preview „Trifft 38 Mails im Archiv, 3 davon sortiert bisher eine andere Regel“, „Regel speichern“.

### Look: “Mail program”

Since 2026-12-26 Mail-Tools shares its look with the program Transcribe, at the owner's request; [`DESIGN.md`](../../DESIGN.md) describes it.
That replaces the colours, the type and the “thin lines instead of boxes” below. The sidebar, the lists, the folder colours, the „⋯“ menu
and the chart stay as decided here.

Chosen by the owner. The four areas and their order stay, only their form changes; W10 adds an entry of its own for the newsletters
between „Sortieren“ and „Archiv“.

- **One sidebar** with icons holds the areas, their sub-pages and the accounts with their status. It replaces both rows of navigation and
  folds away at phone width.
- **Lists look like a mailbox:** letter avatar, sender, subject, folder.
- **Every target folder has a fixed colour and icon,** the same everywhere. Colour never stands alone, the name is always there too.
  There are 21 target folders, more than colours one can tell apart, so subfolders share the colour of their top folder
  („6 Benachrichtigungen“, „Spam“).
- **One accent colour for the main action only.** Rarer actions move into a „⋯“ menu instead of rows of links.
- Clear type sizes in Segoe UI Variable (comes with Windows 11, otherwise Segoe UI), light and dark.
- The overview gets a chart of the mails sorted in the last 30 days, from the move log.
- The sketch the owner chose from, as a starting point; W8 settles the details in its demo:
  - *Colours* (light): warm white `#fbfaf8` as background, sidebar `#f1eee8`, text `#22252b`, quiet text `#666159`, lines `#ebe7df`, accent
    `#2456b5`. Thin lines between rows instead of boxes, page title about 18 px and semibold.
  - *Overview*, top to bottom: „Alles läuft“ as the title with „5 von 5 gesichert“ below it, the chart as plain bars with the last day in the
    accent colour, then the sorted mails as rows with avatar, sender and folder.
  - *Newsletters*: the number of senders below the title, then one row per sender with name, number of mails, folder and the buttons.
- Rejected: new colours and type on the same structure (less work, but it stays a web form at heart); a dense dark tool with a command
  field (a lot for a program that mostly runs by itself).

### Newsletters

- **Mail-Tools sends the unsubscribe request itself** (owner), only after the owner's click and only to confirmed senders. It is the first
  function that contacts senders. Nothing is ever sent without a click, not by schedule or tray either, and never repeated by itself.
- **Confirmed** is what the owner's mail provider says about the mail, as for attachments (`note` in the search index). Never for mails in
  spam: there it would only prove that the address is alive.
- **One-click request** after [RFC 8058](https://datatracker.ietf.org/doc/html/rfc8058): only over HTTPS, never to addresses in the home
  network, without cookies or anything else about the owner, and redirects are not followed.
- **Confirmed senders without one-click:** the button opens their unsubscribe page in the browser. If they only accept unsubscribing by
  mail, the page offers a rule instead, because Mail-Tools does not send mail.
- **Unconfirmed senders** are in the list too, but without „Abmelden“: neither request nor link, only a rule.
- **GitHub is a special case:** `notifications@github.com` alone sent 1,982 of the mails below. That is better turned down in GitHub's own
  settings, so the page links there instead of offering „Abmelden“.
- Basis, from the backup since 2026-06-26 without spam, trash, sent mails and drafts: 2,836 of 7,038 mails carry an unsubscribe header. They
  come from 172 senders, 140 of which offer one-click unsubscribing.
- Not in the first version: how often the owner reads a sender. The backup does not record it.

### Corrections and „Seit deinem letzten Besuch“

- A correction moves one mail and offers a rule. Mail-Tools never makes the rule by itself.
- The overview shows what was sorted since the last visit; there is no digest by mail.

### Not taken over

- Holding back mail from new senders ([HEY](https://hey.com/features/the-screener/), [Clean Email](https://clean.email/screener)): 762 of
  1,054 senders wrote only once in six months. That would mean several decisions a day, and important mail would wait.
  **Replaced on 2026-12-27** by „Unbestätigt“ (`docs/program.md`): mails of new senders whom nothing confirms can be set aside. It is a switch, off in a new installation. Mails of new senders
  whose check failed, or that forge the owner's own address, are always set aside.
- AI that sorts by itself: it would send mail contents to an AI provider. Claude already maintains the rules in the repository.
  **Replaced in part:** AI is there by choice, since 2026-12-26 as agents ([MCP plan](mcp-agents-plan.md)) and since 2026-12-27 as the assistant that drafts rules
  ([assistant plan](assistant-plan.md)). Mails are still sorted by rules only, and the user decides what an AI may read.
- Snooze, reply reminders, tracking blocker: they belong in a mail client.

### Own rules

**Replaced on 2026-12-27** by the [assistant plan](assistant-plan.md) (W1, W2): there is one rule folder, `<data folder>/rules`, with versions. It belongs to the user and starts with the supplied
rules, and each of them can be changed, switched off or deleted. The points below that this replaces say so.

- **Rules in two places** (owner): own rules are made in the interface and live in the data folder; Claude goes on maintaining the
  rules in the repository. **Replaced:** all rules are in the one folder; those in the repository only fill it in a new installation.
- They are in a file of their own, `eigene-regeln.json`. The folder `rules/` in the data folder does not serve for this: it replaces
  the built-in rules completely (`rules.Locate`).
  **Replaced:** `eigene-regeln.json` lies in the rule folder and has versions like the other files.
- They apply before all repository rules. When a rule is created, the preview says how many mails another rule has sorted so far, one
  against phishing for example.
- Format and checks are those of the repository rules. The editor offers only the simple conditions: sender, recipient, subject, account.
- Repository rules are readable in the interface but cannot be changed there.
  **Replaced:** the interface changes every rule, also one it did not make, as text if need be.
- They apply everywhere alike: sorting, re-sorting the backup, `check` and `sort`. The rule fingerprint of re-sorting
  (`backup.RulesFingerprint`) counts them too, but must stay the same byte for byte as long as there are no own rules.
- A broken file stops the run with a clear message instead of sorting silently without it.

### Searching attachments

- **Only for selected senders** (owner): confirmed senders, the owner's own sent mails, and people the owner has written to.
  Rejected: confirmed senders only (leaves out almost a third of the normal mails), everything but spam and trash (relies on the spam
  rules alone), no attachment search.
- Why the selection: in a sample from the backup (400 recent mails with attachments each) 69 % of the normal mails carried a note that
  the sender domain is confirmed (DKIM), but only 2.5 % of the spam mails. Confirmed means the domain is genuine, not that the
  attachment is harmless. Hence the following limits on top.
- PDF only: no Office files, no archives, no programs.
- Reading happens in a process of its own with limits for time, memory and file size. If it hangs or crashes, the file is skipped and
  counted.
- Nothing is executed, nothing is loaded from the network. Only plain text enters the index.
- Spam and trash always stay out.
- Only the note of the owner's own mail provider counts as confirmation. A sender can write such a note into the mail too, so W7 has
  to tell them apart for each provider.
- “People the owner has written to” are the recipients of the mails in the sent folders of all accounts. A sender address can be forged:
  if such a mail carries a note that the check failed, its attachment is not read.
- A hit inside an attachment is shown as such. The index status counts the attachments passed over, so that a gap is noticeable.

### Backup and index

- The index updates itself after every backup and every re-sorting.
- Restoring puts mails only into a new folder of its own on the server, never over existing ones, and only after confirmation.
- The second copy goes to a folder of the owner's choice, a network drive for example.

## Order

| Package | Size | Needs |
|---|---|---|
| W1 | small | – |
| W2 | large | W1 |
| W3 | medium | W2 |
| W4 | large | W3, W8 |
| W5 | medium | W2 |
| W6 | medium | W2 |
| W7 | medium | W1 |
| W8 | large | W3, W5, W6 |
| W9 | small | W8 |
| W10 | large | W4, W8 |
| W11 | medium | W4, W8 |

After W2, the packages W3, W5 and W6 can run side by side. W5 and W6 both extend the backup part of „Archiv“, so whichever lands second
merges there.

W8 waits for W3, W5 and W6 because all three change the same pages. W4 waits for W8, so that the rule editor is built in the new look
straight away. After W8, W4 and W9 can run side by side, then W10 and W11.

## Workstreams

Each package updates the `docs/program.md` and the docs of what it changes (`docs/backup.md`, `docs/suche.md`, `rules/CLAUDE.md`), and `cmd/demo`
where its sample data does not show the new function yet.

- [x] **W1:** Updates arrive, index updates itself. The hook installs to the program folder through `cmd/build/post-merge.sh` and reports a
  failure in a window. After every backup, applied re-sorting and its undo the server starts the index update
  (`internal/server/indexauto.go`), also for runs from tray and schedule and for a backup that broke off but saved mails. An update
  started this way makes way for the next backup or re-sorting and starts again after it, so it never makes one fail. The open search
  tab follows by itself.
  Done when: the current version runs in the program folder, and a mail just backed up is found without pressing a button.
- [x] **W2:** Four areas, overview and run history. New navigation with the four areas, `app.js` and `index.html` split by area,
  reloading stays where one was, the tray's link `#zeitplan` and the key `/` still lead to the right place, and messages that name a
  tab (such as „Sortieren › Frühere Läufe“) name the new one. The overview as in the draft. A run history, kept in a file of its own in
  the data folder (`schedule.json` keeps its format), records each run: when, started by what, mails moved, accounts backed up, errors,
  and frequent senders without a rule for „Braucht dich“. Also the usability points above: one name per account everywhere, moving no
  longer red, the result above the log, no mention of Windows Hello for a vault with a master password, password field only on request,
  shorter texts.
  „Sortieren + Sichern“ stays one click without a preview; its result leads to the run, where it can be undone.
  As built: history in `runs.jsonl` (`internal/server/laeufe.go`), overview from `GET /api/uebersicht` (`internal/server/uebersicht.go`),
  areas and views in `packages/ui/public/navigation.js`. W6 reports there with a further entry in `problems`. Until the later packages,
  „Heute sortiert“ links to the runs (W3: to their mails) and a sender under „Braucht dich“ to the search (W4: „Regel anlegen“).
  Done when: the start page alone answers whether everything runs, and everything the six tabs could do is still reachable, on a phone
  width as well.
- [x] **W3:** The mails behind the numbers. The dry run lists the mails by target folder with sender and subject, and those that stay in
  the inbox; single mails can be unticked and are then not moved. The server applies exactly the dry run minus the unticked mails.
  Earlier runs list their mails from `moves.jsonl`; „Mails ansehen“ on the overview leads there. The lists stay usable with thousands
  of mails. Unticking holds for this run only, the next one (the scheduled one too) would move the mail; the interface says so and
  names the star, which keeps a mail in place for good.
  As built: lists from `internal/server/sortmails.go`, apart from the job that the interface polls; shown by
  `packages/ui/public/mailliste.js` with one filter field over all of them. W4 puts „Regel aus dieser Mail“ on the rows under „Bleibt im
  Posteingang“. The numbers per rule and sender are folded in below the mails.
  Done when: before and after moving one can see which mail goes where, and an unticked mail stays in the inbox.
- [x] **W4:** Readable rules and own rules. Rules are shown in plain sentences instead of JSON. Own rules can be created, edited and
  deleted, also from a mail in the dry run, in the search or from „Braucht dich“ on the overview, with the preview over the mails in the
  backup. All five places that load rules today (`internal/server/sorter.go`, `internal/server/sortjobs.go`, `internal/backup/resort.go`,
  `cmd/mail-tools/check.go`, `cmd/mail-tools/sort.go`) go through one shared loader that puts `eigene-regeln.json` first.
  To solve here: the repository expresses a rule's account by its folder, the single file needs its own way (extend schema and loader
  together); and IDs of own rules must never collide with a later repository rule, because a duplicate ID stops the run.
  As built (`rules/CLAUDE.md`, section “Own rules”): `rules.Locate` returns a `rules.Source` that everything loads through; a rule names its
  account with the key `account`, and the ID prefix `eigene:` is reserved for the own file. Both are errors in repository files. API in
  `internal/server/regeln.go` (list, create, change, delete, preview), dialog in `packages/ui/public/regeleditor.js`: W9 and W11 open it
  with `oeffneRegel({ from, to, subject })`. The preview searches the index and compares the newest 500 matches with the other rules. It
  warns when a rule would take mails out of spam. A new rule goes to the front of the file; reordering, “or” and “does not contain” are
  not in the editor. Sentences come from the server (`internal/rules/sentence.go`).
  Done when: a rule made from a mail sorts the next one alike in dry run, re-sorting, `check` and `sort`, a broken file stops the run
  with a message, and a test proves the fingerprint unchanged without own rules.
- [x] **W5:** Restore to the server. Selected mails or a folder from the backup are put into a new folder on the mail server, after a
  confirmation that names account, folder and number. The original date is kept (whether a mail was read is not in the backup), and
  existing folders and mails are never touched. The riskiest package, because it writes to the mail server: it is tried only on the
  test server (`internal/imapx/imaptest`) until the owner releases a real attempt.
  To solve here: a later backup run with a deletion period judges by the date of the mail and would delete restored old mails from the
  server again.
  As built (`internal/backup/restore.go`, `docs/backup.md`): each run makes a folder of its own, „Wiederhergestellt JJJJ-MM-TT HH-MM“, for
  one account; mails are ticked in the search. Every mail is recorded in `<konto>_restored.jsonl` before it is sent, and a deletion period
  leaves out what stands there. All mails arrive marked as read. The interface has no lock for real accounts, only the confirmation.
  Added since (`internal/backup/missing.go`): by default a check of the whole account comes first, and only the mails missing on the server
  come back.
  Done when: on the test server mails lost there are back in the new folder, and a second run or a cancelled one damages nothing.
- [x] **W6:** Second copy and file check. The backup is also copied to a freely chosen folder; if that is not reachable, the backup
  itself still succeeds and the overview says that the copy is behind. A check finds backed-up mails that are missing, damaged or changed
  and reports them on the overview; for this the state of each file is recorded when it is saved, and once for those that exist already.
  A damaged file must not replace an intact one in the copy, and nothing is deleted in the copy without being asked, also when
  re-sorting moves mails in the backup.
  As built: `internal/backup/upkeep.go` (background run that makes way for backup and re-sorting), `filestate.go`, `check.go`, `copy.go`,
  API in `internal/server/upkeep.go`, page module `dateien.js`; details in `docs/backup.md`. A mail moved by re-sorting is moved in the
  copy too. The check runs once a week by itself. Repairing from the copy stays manual. W5: mails put back on a server are not touched by
  any of this; whatever else moves mail folders in the backup has to call `StateLog.Moved`.
  Done when: a file damaged on purpose is found, and the intact version is still in the copy.
- [x] **W7:** Search text in PDF attachments. The index reads the PDFs of confirmed senders, sent mails and people the owner has written
  to, in a process of its own with limits (`internal/pdftext`, PDFium as WebAssembly, pure Go). A hit says „in PDF-Anhang“ and names the
  file; the search page counts the attachments passed over, with the reason. Whose confirmation note counts is laid down per provider
  (Netcup, Strato, Gmail) by the place of the note in the header, read off all 82,749 backed-up mails (`docs/suche.md`, “Text in PDF
  attachments”). Index format 3: the server rebuilds an older index once right after its start, and the search pauses until the mails
  are in; the PDFs follow while it works again.
  Done when: a word that occurs only in the PDF of a selected sender is found, attachments of other senders, spam and trash are not
  read, and a PDF that hangs or crashes the reader does not stop the index.
- [x] **W8:** Design “Mail program”. Every page gets the look laid down under “Look”: the sidebar, lists like a mailbox, folder colours and
  icons, the „⋯“ menu, type sizes, light and dark, and the 30-day chart on the overview. No function is added or dropped apart from the
  chart. The demo shows overview, dry run, search and accounts first; the owner settles the details of the look there.
  All addresses inside the app keep working (`#archiv/suche`, the former tab names, the tray's link to the schedule, the key `/`), and so do
  keyboard and screen reader in the sidebar and the menus.
  To solve here: colour and icon belong to the folder key in `internal/rules/folders.go`, so that every page and every account shows the same
  one, but the text of `FoldersJS` must stay the same byte for byte, because the rule fingerprint contains it. And the chart has to stay
  readable next to outliers: a usual day has 50 to 150 mails, 2026-12-25 had 2,243, and there are days without a run. Undone runs do not count.
  As built: icon and colour in `internal/rules/folders.go`, served by `GET /api/ordner` (`internal/server/ordner.go`) and looked up by path in
  `packages/ui/public/bausteine.js`, where letter avatars and the „⋯“ menu (`mehrMenue`) are too; icons in `symbole.js`, sidebar in
  `leiste.js`, chart in `diagramm.js` with the days from `/api/uebersicht`. New pages (W10) build on these: `ordnerMarke`, `avatar`,
  `kontoKopf`, `mehrMenue`, the class `stapel` for tables that become blocks where there is no room. The entries of the sidebar
  stand in `index.html`. Selected states are neutral, so that the accent stays with the main action. Eight folder colours cannot
  all be told apart by colour-blind readers, so icon and name always come with them. An outlier in the chart is cut, with a gap and its number.
  Since then: the chart stands under „Sortieren“ and is stacked by area in the folder colours; the overview has one bar in them.
  Done when: every page has the new look, light and dark, and everything is still reachable, at phone width too.
- [x] **W9:** „Seit deinem letzten Besuch“. The overview shows what was sorted since the owner last pressed „Gesehen“, by folder, with the
  way to the mails (the lists from W3). It takes the place of „Heute sortiert“. Only the button moves the mark, not opening the page; until
  it is pressed for the first time, the count starts with the current day.
  To solve here: the mark has to say up to where the page had shown the move log, not the time of the click. Otherwise mails that a run moves
  between loading the page and the click would never be shown. The run ID alone does not do either, because it is the start time of a run
  that may still be moving mails.
  As built: the mark is a byte offset in `moves.jsonl` (`internal/sorter/seen.go`), which only grows at its end. `GET /api/uebersicht` says from
  where to where it counted (`sorted.from`, `sorted.upTo`), and `POST /api/gesehen` stores that `upTo` in `seen.json`
  (`internal/server/gesehen.go`). W11: a correction must not be counted in `sorter.MovesFrom` (overview and its list) nor in
  `sorter.MovedSince` (chart); mails sent back to the inbox (`BackRule`) are left out there already.
  Done when: the overview shows exactly what was sorted since „Gesehen“, also if a run was under way at that moment.
  Since then: the button is gone. „Ansehen“ moves the mark, once the list of these mails is there; the overview only has their number and the folders.
- [x] **W10:** Newsletters page, an entry of its own in the sidebar. One row per sender: how many mails, the latest one, the folder they go to.
  Actions: „Abmelden“, „Behalten“, always to a folder, spam; the last two make an own rule (W4). Who gets a request and how is laid down
  under “Newsletters”. Afterwards the page remembers when the owner unsubscribed, shows who keeps sending anyway and offers a rule. That
  state is kept in a file of its own in the data folder.
  The numbers come from the search index, which does not hold the unsubscribe headers yet. The new columns raise `SchemaVersion`, and the
  server rebuilds the index once by itself (as with W7).
  To solve here:
  - `note` = 1 is not enough for a request. It can rest on DMARC through SPF alone, which says nothing about the headers. RFC 8058 asks for a
    valid DKIM signature that covers `List-Unsubscribe` and `List-Unsubscribe-Post` (its `h=` tag); without it the sender counts as one
    without one-click.
  - The home network has to be ruled out for the address actually connected to, not only for the name in the link, because a name can point
    to an address at home. Loopback and link-local count too.
  - The tests need a server on this very computer, which that check forbids. Demo and tests get a way around it that the real program cannot
    be switched to.
  - The link identifies the owner to the sender: it does not go into logs or messages.
  - A double click or a second tab must not send twice. Without a clear success from the sender, the page says so and records nothing as
    unsubscribed.
  - Mails that were already under way after unsubscribing must not count at once as „schickt trotzdem weiter“.

  As built (`docs/program.md` “Newsletters”, `docs/suche.md` “Newsletters”): `docs.unsub` in the index (format 4), request and address check in
  `internal/unsub`, API and `newsletters.json` in `internal/server/newsletter.go`, page in `packages/ui/public/newsletter.js`. A row is a sender in
  one account, because a link unsubscribes one address. The signature has to be of the sender's own domain, stricter than RFC 8058, at no cost in
  the backup. 3 days after unsubscribing count as under way. Devices at home with public IPv6 addresses are ruled out by the /48 of this computer.
  A page opened in the browser is recorded only when the owner says it worked. The way around the address check for demo and tests is the package
  `internal/unsub/unsubtest`. W11: `oeffneRegel` takes a `folder` as well.
  Done when: on a test server, a click sends exactly one correct request, and unconfirmed senders and spam never get one.
- [x] **W11:** „Falscher Ordner“. Every sorted mail in the lists of earlier runs and on the overview says which rule moved it. One click
  moves it to another folder or back to the inbox and offers a rule for the next ones, filled in from the mail (editor from W4). The
  correction can be undone like a run.
  To solve here:
  - The move log keeps no number that finds the mail in its new folder, only the Message-ID. A mail without one cannot be corrected, and
    the interface says so instead of failing. If the owner has moved the mail meanwhile, it is not there any more; that is said too.
  - A correction in the log looks like the move of a rule. Re-sorting folders (`sort --source`, `ReadOrigins`) sends mails that a run moved
    there and no rule matches back to the inbox; corrected mails have to stay where the owner put them. They do not count as sorted on the
    overview either, neither in the chart nor in „Seit deinem letzten Besuch“.
  - Undoing the original run after the correction leaves the corrected mail alone.
  - A mail that is already backed up stays in its old folder in the backup, because the backup does not save it twice. Whether the search
    then shows the old folder or the backup follows is to be decided and written down in `docs/backup.md`.

  As built: `internal/sorter/correct.go` writes a correction as a run of its own with one line and the rule `von-hand` (`ManualRule`), so the
  existing undo works on it. A mail whose last move that counts is such a line stays where it is: in the inbox (the rule still matches it), with
  `sort --source` and when the backup is re-sorted. The backup follows (`internal/backup/follow.go`; decision and reason in
  `docs/backup.md`). API in `internal/server/korrektur.go`: it answers at once instead of starting a job, so that a dry run on the page stays.
  Dialog in `packages/ui/public/korrektur.js`. After „back to the inbox“ it offers an own rule for „Posteingang“ (`rules.InboxKey`, added
  afterwards), which keeps the next ones there too.
  Done when: on the test server a corrected mail is in the right folder, the next one follows the new rule, and undo works.
