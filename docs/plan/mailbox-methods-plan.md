# Plan: One method per mailbox

As of 2026-12-30: W1 to W7 are built. “Current state” describes the program before W1. Basis: the idea “One method per mailbox: backup only, sorted locally or sorted on the server” with its decisions and sketches,
and the code read at `bc88ef1`. File names and formats, and everything under “To solve here”, are proposals; the package that builds it may find a better way.

The idea counted how far the owner's backup and mailboxes differ. Those figures stay on its card, since this repository becomes public.

## Goal

**Every mailbox has exactly one method, and it decides what a sync does there.** Ticks for steps, doubled switches and separate tools for matching go away. The app says
plainly what is matched at once and what only later.

| | „Nur sichern“ | „Backup sortieren“ | „Postfach sortieren“ |
|---|---|---|---|
| Server | stays untouched | stays untouched | the inbox is sorted by the rules |
| Folders in the backup | as in the mailbox | by the rules; without a match as when fetched | as in the mailbox |
| The owner moves a mail | the backup follows | the backup stays as it is | the backup follows |
| Full match | can be chosen; always on with a deletion period | not needed | can be chosen; always on with a deletion period |
| „Neu sortieren …“ | does not exist | in the backup | on the server first, then the backup follows |
| Deletion period on the server | can be chosen | can be chosen | can be chosen |

Not part of this plan:

- **Deleting anything in the backup.** It only ever moves mails, as before.
- **A method for all mailboxes at once.** Nothing is inherited, or one click on a global default could change the server of several mailboxes.
- **Reacting at once** when a mail arrives (IMAP IDLE). The schedule stays.

## Current state

- **What happens to a mailbox follows from four switches:** two per account (`sorter.enabled` and `backup.enabled` in `accounts.json`) and two for all (`steps.backup` and
  `steps.server` in `schedule.json`, the ticks „1 Sichern“ and „2 Sortieren“ under „Ablauf“).
- **The date „nur Mails ab“ is in two places:** `since` in `schedule.json` for all, `sorter.since` per account.
- **Four tools on the page „Backup“** do parts of a sync by hand: „Mit dem Postfach abgleichen“, „Backup nachsortieren“, „Vollständig neu prüfen“ and „Mails vom Server
  löschen“.
- **A backup run searches by the date of arrival** (`ComputeRange` in `internal/backup/service.go`): everything since `coveredUntil`, plus two days. It loads all these
  mails whole every time, also those saved long ago (`Fetch` in `internal/backup/imap.go`). An older mail that somebody moves, or copies in from another account with its
  old date, it does not see.
- **Comparing a whole mailbox exists** (`PlanReconcile` in `internal/backup/reconcile.go`). It reads header lines only, but runs only by hand. Mails that are no longer on
  the server are counted there (`Gone`) and stay.
- **Deleting on the server happens only by hand,** per run and after a question. Only the limit and the number are kept (`deletedBefore`, `deletedCount` in
  `<account>_state.json`), not the mails.
- **Who moved a mail** is in the log (`moves.jsonl`): Mail-Tools by a rule, or the owner in Mail-Tools. Every other move was made in the mail program or by the provider.
- **To build on:**
  - The backup follows every run and the mail program ([`archive-follows-plan.md`](archive-follows-plan.md), [`docs/backup.md`](../backup.md)): one path per folder,
    `Follow`, `look`, `known.jsonl`.
  - Reading only what is new by the numbers of the server is done twice already: for new spam (`SpamMark` in `internal/sorter/rescue.go`) and for mails that go along to
    another account (`Place` in `internal/transfer/follow.go`).
  - Re-sorting tells mailboxes that are sorted from those that are not (`KnownPlaces`), a basis for „Backup sortieren“.
  - The question „Auch im Postfach sortieren?“ after the setup (`undecided` in `schedule.json`) becomes the choice of the method.

## Decisions

### What the owner decided

- Only the method that sorts on the server changes anything there.
- After a change of the rules, mails are sorted again only after a confirmation, and only those Mail-Tools moved. „Neu sortieren …“ by hand takes all mails or chosen
  folders.
- The method decides the sync; the single steps go.
- Whether only new mails are synced or the whole mailbox as well is a setting, not a method. „Backup sortieren“ needs no look back.
- Deleting by a period: yes, per mailbox, „alles behalten“ at first, in the rarer full run. Every mail deleted that way is written down.
- All of this is set on the new page „Postfächer“.
- The app says what is matched at once and what later.
- Mails that vanished: moved into a folder or left where they are, as the owner sets it.

### The methods

- **„Backup sortieren“ is an archive of its own.** Every mail gets its place when it is fetched; what happens to it in the mailbox afterwards no longer counts. So what is
  deleted there later, or marked as spam, stays in its folder in the backup.
- **Sent mails, drafts, spam and trash keep their place** with „Backup sortieren“ too. Otherwise a phishing invoice would lie among genuine ones.
- **„Neu sortieren …“** takes all mails or chosen folders, always with a preview and undo. With „Postfach sortieren“ it also takes mails that are only in the backup by
  now.
- **Changing the method moves nothing at once.** The app shows what would change and offers to tidy up. Whoever leaves „Backup sortieren“ gets one full match for that.
- **New mailboxes:** the setup asks, with the last choice chosen beforehand.
- **„Pausiert“** per mailbox takes the place of “both switches off”. Sorting without a backup goes.

### Protection in one place

- Without „Postfach sortieren“ the connection to the server itself refuses every move, and every deletion but that of the deletion period. That holds for agents, the assistant, the command line,
  „Falscher Ordner“, „Unbestätigt“ and „Vielleicht kein Spam“ too.
- **Exceptions,** always asked for by the owner: restoring mails, copying mails to another account, filing the draft of an agent. All three only add something.

### Two runs: fast and full

| | Fast sync | Full match |
|---|---|---|
| Looks at | only what is new in a folder since the last run | all mails |
| When | by schedule, every hour for example | per mailbox: never, monthly or weekly; also by hand under „⋯“ |
| Saves and sorts new mails | yes | yes |
| Follows moved mails | yes, however old | yes, also what the fast one missed |
| Recognises vanished mails | no | yes |
| Deletes on the server by the period | no | yes, as the last step |

- **The number of days goes.** The server numbers the mails in every folder one after the other, and an old mail that was moved gets a new number in its new folder. If
  the sync remembers the last number per folder, “only what is new” shows every move as well. The one exception known is a mail archived at Gmail (W2).
- **That closes a gap in the backup:** old mails that somebody copies into the mailbox are saved, with all three methods.
- **If a server numbers its mails anew** (another UIDVALIDITY), the sync reads that folder whole once.
- **The full match is weekly at first.** „Nie“ means that vanished mails simply stay in the backup. With a deletion period there is no „nie“, because the full match does
  the deleting.
- **Order in the full match:** save what is missing, match everything, follow the moves, only then delete. So every mail lies in its final place before it leaves the
  server. If anything breaks off before, nothing is deleted in this run.
- **If the computer was off** when the full match was due, it goes along with the next sync.
- **Each line says so:** „Neues und Verschobenes: heute 9:00“ and „Alles abgeglichen: Sonntag“. Without a full match the second line is missing.

### Deletion period on the server

- Per mailbox: keep everything (at first), or 1, 2, 3 or 5 years. With every method (decided in W7: space on the server is short without sorting there, too), and not at Gmail, where deleting takes the mail out of the whole account.
- When it is switched on, a question says how many mails that concerns at once.
- Only what lies in the backup provably undamaged is deleted. Mails with a star and restored ones stay.
- **Every deleted mail is written down,** one line with key and time in a file per mailbox, before it is deleted. So not even after a crash does Mail-Tools take its own
  deletion for somebody else's.
- The limit is kept as well, as today: for the display („Mails vor dem … gelöscht“) and in place of the lines that earlier versions did not write.
- In the backup these mails stay where they were.

### Vanished mails

With „Nur sichern“ and „Postfach sortieren“, where the full match is on:

- **Moved to the trash:** the same in the backup, as today. The fast sync sees that already.
- **Gone altogether, and not deleted by Mail-Tools,** to be chosen per mailbox:
  - **moved into the folder „Auf dem Server gelöscht“** (at first). The former folder is written down, so that restoring knows it.
  - **left where it was last.** It is written down all the same.
- **Gone from trash or spam:** it stays there. Drafts never count, they vanish with every save.
- **Missing mails are looked for once more** at the end of the same run. If a folder could not be read, none counts as vanished.
- **If conspicuously many are missing at once** (more than 100 and more than 10 % of the mailbox), nothing is moved and nothing deleted, and the overview asks. That
  protects against a fault at the provider or a hijacked account.

Weekly, 100 mails, 10 % and “moved” at first are proposals and easy to change later.

### After a change of the rules

- New rules hold for new mails and, with „Postfach sortieren“, for the inbox.
- For mails sorted earlier there is a quiet hint: „312 Mails lägen jetzt woanders. Ansehen“. No dialog with every change, because „Falscher Ordner“ and agents change
  rules too.
- Only mails that Mail-Tools moved last are offered. What is older than the log counts as filed by the owner.

### The page „Postfächer“

It takes the place of „Ablauf“ and „Einstellungen › Konten“: every mailbox with its method, how it stands and a menu, below that the schedule and the earlier runs. Old
addresses still lead there.

```
Postfächer
[Jetzt synchronisieren]
Von selbst: jede Stunde ▾

Werkstatt                                   ⋯
  Postfach sortieren ▾
  ✓ Neues und Verschobenes: heute 9:00
  ✓ Alles abgeglichen: Sonntag
Verein                                      ⋯
  Backup sortieren ▾
  ✓ Neue Mails: heute 9:00
Privat                                      ⋯
  Nur sichern ▾
  ✓ Neues und Verschobenes: heute 9:00
  ✓ Alles abgeglichen: Sonntag

Frühere Läufe
  Heute 9:00 · 9 Mails · Rückgängig
```

„⋯“: Neu sortieren, jetzt alles abgleichen, Ordner wählen, Passwort, Pausieren, Entfernen.

A click on the method opens the choice: three methods with one sentence each, and only the chosen one unfolds its settings.

```
(•) Nur sichern
    Dein Postfach bleibt, wie es ist. Das Backup hat dieselben Ordner.
      Alles abgleichen: jede Woche ▾
      Findet auch Mails, die vom Server verschwunden sind.
      Diese im Backup: in den Ordner „Auf dem Server gelöscht“ ▾
( ) Backup sortieren
    Dein Postfach bleibt, wie es ist. Neue Mails werden im Backup nach deinen Regeln sortiert.
( ) Postfach sortieren
    Neue Mails kommen auch auf dem Server in ihre Ordner. Das Backup folgt.
      Nur Mails ab: ganzer Posteingang ▾
      Auf dem Server behalten: 24 Monate ▾
      Alles abgleichen: jede Woche ▾
      Löscht danach, was älter ist als 24 Monate.
      Vom Server verschwundene Mails: in den Ordner „Auf dem Server gelöscht“ ▾
```

- **Goes:** the ticks 1 and 2, the switches Sortieren and Sichern, „Mit dem Postfach abgleichen“, „Backup nachsortieren“, „Vollständig neu prüfen“, „Mails vom Server
  löschen“ as a tool of its own, and the date for all (it becomes a setting of the mailbox).
- **Stays:** the preview when a mailbox is tidied up for the first time, when the method changes and with „Neu sortieren“; undo, draft of rules, search, second copy, file
  check and restoring. Agents keep their dry run; applying one works only with „Postfach sortieren“.

### Rejected

- **Four methods:** „Nur sichern“ with and without a look back differ only in how far the sync goes. That is a setting now.
- **Sorting the backup first and the mailbox later, as a method of its own:** „Postfach sortieren“ with „Neu sortieren“ once does that.
- **Comparing the last 7, 30 or 90 days:** the sync by numbers sees more and needs no setting.
- **A full match with every sync:** the rarer one is enough, works with code that is there, and keeps the deleting in one place.
- **Writing down only the periods that were deleted:** saves hardly anything and is inexact. Old mails with a star, or restored ones, stay on the server. If the owner
  deletes one of them later, it would look like the period.
- **Keeping „Ablauf“ and the method under „Konten“:** spreads setting and result over two pages.

## Effects on the rest

- **[`archive-follows-plan.md`](archive-follows-plan.md):** “the backup always follows, without a setting” no longer holds with „Backup sortieren“, and “a mail that is
  nowhere on the server stays where it is” becomes a setting. “Nothing is deleted in the backup” stays (since 2026-12-30: nothing without an explicit confirmation). The package that replaces something there says so in that plan.
- **Second copy:** new files that only grow go along like the logs. A mail that is only in the second copy keeps its folder there, also when it vanished from the server.
- **Restoring:** „Wo fehlt etwas?“ cannot tell today which mails a deletion period took off the server. With the line per mail it can.
- **Counting without sorting** („28 Mails könnten auf dem Server sortiert werden“) goes with the tick of step 2. A mailbox that only backs up is not measured by the
  rules.

## Risks

- **An older version of the program on the same data folder.** `accounts.json` keeps its old fields for it, so that with „Backup sortieren“ it never touches the server.
  But it writes an account back without the fields it does not know (`entry` in `internal/accounts/accounts.go`), so the method can be lost. See W1.
- **Deleting for good.** Only W7 does it by itself, which is why it came last.
- **The numbers of the servers.** Most of it rests on them. They were tried at the owner's providers, Gmail among them, and do what is expected of them (W2).
- **The first full match of an existing backup** moves many mails at once. So there is a preview for each mailbox before it, and the schedule does not get ahead of the
  answer (W3).

## Order

W1 to W7, one after the other: they change the same files. Each can land alone and leaves a working program. The idea had five packages; the second and the fourth are cut
in two here, because each would have been about twice as large as the others:

| Package of the idea | Here |
|---|---|
| 1. Method per mailbox, protection | W1 |
| 2. Fast sync and full match | W2, W3 |
| 3. „Backup sortieren“, „Neu sortieren …“, hint | W4 |
| 4. Interface | W5, W6 |
| 5. Deletion period | W7 |

What each package changes in the interface before W5 goes to today's pages, as plainly as possible. `docs/program.md`, `docs/backup.md`, the English texts, the guide and the product
page have to be true after every landing, so each package changes what it makes untrue; W6 goes through all of it once more.

**The owner's mailboxes** all sort and back up today. With W1 they become „Postfach sortieren“, with the date of the schedule and „alles behalten“; with W3 the weekly
full match joins. Part of their backup lies elsewhere than on the server, most of it because only the backup was sorted. The first full match would put these mails back
to their place in the mailbox. Before that comes the preview for each mailbox, with the offer to sort the server again first.

## Workstreams

- [x] **W1:** Method per mailbox, and the protection in the connection. Every account has a method instead of the two switches, every run goes by it, and only „Postfach
  sortieren“ can move or delete on the server. The method is chosen under „Einstellungen › Konten“ for now; the ticks 1 and 2 and the switches Sortieren and Sichern go.
  The date „nur Mails ab“ is one per mailbox (`sorter.since`), the one in `schedule.json` goes into it.
  To solve here:
  - **In the file:** a new field for the method and „Pausiert“ beside the old ones, which are written to match: `sorter.enabled` only with „Postfach sortieren“,
    `backup.enabled` unless paused. `steps` in `schedule.json` stays for an older version too.
  - **If the fields contradict each other,** because an older version or a hand changed the file, the more careful one counts: without `sorter.enabled` nothing is sorted
    on the server, whatever the method says. If the method is missing although this version had written one, the backup of the mailbox is not moved to another order
    before the owner has chosen again.
  - **Changing over** goes by what a run does today, not by the switch alone. Nobody's server is sorted afterwards that was not before:
    - sorted and backed up, with step 2 ticked: „Postfach sortieren“
    - only backed up, or step 2 not ticked: „Nur sichern“
    - not sorted, but the owner had the backup sorted by the rules: „Backup sortieren“. Until W4 it behaves as such an account does today and is not offered in the
      choice.
    - both off: „Pausiert“
    - sorted without a backup, which will no longer exist: „Postfach sortieren“, and the page says that the mailbox is backed up from now on.
  - **The protection:** `imapx.Dial` gets what the caller may do: only read (the default, so a forgotten caller can do nothing), add, move, delete. Every move and every
    deletion opens the folder for writing first (`Conn.Select`), so that is the place to refuse; a server moves nothing out of a folder opened with `EXAMINE`. Creating
    folders and adding mails need no open folder and have to ask themselves. Callers today: `sorter.Connect` (server and command line), `backup.Connect`, restoring,
    copying to another account, drafts of agents, the connection test.
  - **What cannot be done is not offered:** „Falscher Ordner“, „Unbestätigt“, „Zum Durchgehen“ and „Vielleicht kein Spam“ leave these mailboxes out, and so does „Mails
    vom Server löschen“ until W7, instead of ending in an error.
  - **Undoing a run on the server** after the method changed: refused as well; the list of runs says why, and that switching back makes it possible.
  - **The setup** moves mails before anybody chose a method. Until W6 it sets „Postfach sortieren“ when the owner lets it move, and the question „Auch im Postfach
    sortieren?“ stays; its answer sets the method.
  - **Agents** see the method in `list_accounts`; `apply_dry_run` and `undo_run` say plainly why they are refused.

  Done when: tests show for every way to the server (run by hand, schedule, tray, agent, assistant, command line, „Falscher Ordner“, „Unbestätigt“, „Vielleicht kein
  Spam“, undo) that with „Nur sichern“ the test server gets no command that moves or deletes, and that the three exceptions still work; a data folder of today behaves
  after the change as before, for each of the cases above; the version before this one, started on the new files, sorts only what has „Postfach sortieren“.

  Built: `internal/accounts/method.go` (the method and how it settles contradictions), `internal/imapx/access.go` (what a connection may do) and `internal/server/methode.go`
  (changing over, who is sorted, why something is refused), described in the `docs/program.md` under “Konten” and “Der Ablauf in drei Schritten”. Decided on the way:
  - **The methods stand twice:** in `accounts.json` (`method`, `paused`) and in `account-methods.json` beside it. An older version drops the fields it does not know when it
    saves an account, and only the second file tells that from an account that never had a method. An account whose method is lost altogether counts as „Backup sortieren“:
    neither the server nor the order of the backup changes.
  - **`steps` in `schedule.json` is written to match** (`server` is on while an account has „Postfach sortieren“). If an older version takes step 2 off, these accounts
    become „Nur sichern“ at the next start.
  - **A run by hand sorts every account with „Postfach sortieren“.** The schedule leaves out those whose question „Auch im Postfach sortieren?“ is still open, as before.
  - **The setup** connects an account as „Nur sichern“. It becomes „Postfach sortieren“ only once the owner lets it move and at least one mail was moved, and goes back when all of
    that is undone.
  - **Agents may still try the rules** on a mailbox that is not sorted if they name it: a dry run only reads. Applying and undoing are refused with the reason.
  - **The date „Nur Mails ab“** is set under „Einstellungen › Konten“, „⋯“, „Bearbeiten“.
  - **„28 Mails könnten auf dem Server sortiert werden“** is gone already, with the tick it depended on. Old runs in the history keep the number.
  - **An account that was sorted without a backup** says for 30 days that it is backed up from now on.
  - **Undo:** the reason stands once above the list of runs, and the rows concerned have no button.
- [x] **W2:** Fast sync by the numbers of the server. A run looks per folder at what came after the last number, loads only what is really missing, and follows every
  moved mail, however old. The search by date and „gesichert bis“ minus two days go. This holds for all methods.
  To solve here:
  - **What is remembered** per account and folder: UIDVALIDITY, the next number, and single mails before it that could not be saved, as `SpamMark.Open` does. A file of
    its own in the backup folder (`<account>_sync.json`, say). The number moves on only once everything before it is saved, so that a cancelled run misses nothing.
  - **Header lines first:** the key of each new mail as in `readFolderKeys`, then only those whole whose key the index does not know, or whose entry no longer exists. If
    the index names a draft or a version in the trash, the mail has to be loaded as well, because `SaveIfNotExist` compares its content (“Drafts” in `docs/backup.md`).
  - **The first run after the change** knows no numbers and reads the header lines of all folders once. It saves what earlier runs missed. It must not move everything
    that lies elsewhere in the backup: that is for the preview of W3.
  - **Moves** go through `look` as today, also the question whether the mail still lies in its old folder (`Holds`): a copy is not a move.
  - **After sorting,** the mails Mail-Tools moved have new numbers in their new folders. The next run sees their header lines once more; the log has the last word, as
    today.
  - **Gmail:** a mail that is archived leaves the inbox without getting a new number anywhere, as it was in „Alle Nachrichten“ before. So the fast sync does not see it.
    The full match does, and leaves the mail where it is today (`Archived`), because a view is no place. A star or „Wichtig“ gives a new number in a view, which is no
    place. Find out what else is different there.
  - **At the real providers:** a check that only reads, run by the owner against their accounts, says per folder whether the numbers do what this plan expects of them:
    they grow, they stay the same after signing in again, and a moved old mail gets a new one. For the last the owner moves one mail by hand.
  - **What reads the period today:** „Zuletzt gesichert“ and „gesichert bis“ on the overview, `ComputeRange`, `NextState`, the deletion by hand, which needs the old mails
    too. The state file stays readable for the version before.

  Done when: on the test server an old mail moved by hand, one copied in with an old date and one brought back from the trash are in the right folder after the next run,
  each once; a second run loads no mail; after a new UIDVALIDITY and after a run cancelled half way nothing is missing and nothing is there twice; the tests for drafts
  and trash pass; the owner has seen the check at their providers.

  Built: `internal/backup/sync.go` (the numbers), `fetch.go` (the run) and `numbers.go` with `mail-tools numbers` (the check), described in
  [`docs/backup.md`](../backup.md) (“The fast sync”). Decided on the way:
  - **The numbers move on last,** after the moves too, and only once the mails and the index are safely on the drive. So a failed follow is caught up on as well.
  - **One mail that cannot be saved holds up no other:** it stays under `open`. So does a mail the log of the moves had the last word on.
  - **The first run follows what the old version would have followed** (arrived from two days before `coveredUntil` on), so nothing moved in those days is lost. The rest is for W3. A folder numbered
    anew is treated the same way. A folder new to the account has only new mails, so a renamed one takes its mails along.
  - **A run with a deletion period and „Vollständig neu prüfen“ look at everything** and follow it all, as before.
  - **„Gesichert bis“ is gone from the page.** The state file keeps `coveredUntil` for the version before.
  - **Undoing a comparison:** the next backup no longer puts the mails back, only another comparison does. The same holds for what only the backup was sorted by when an account changes to „Postfach sortieren“:
    nothing moved on the server, so it waits for the preview of W3.

  **At the real providers** (the check run by the owner on 2026-12-29, for Gmail and two other providers): in every folder the numbers stayed the same after signing in again, and a mail moved by
  hand got a new one in its new folder. At Gmail the archived mail kept its number in „Alle Nachrichten“ and got no other, as expected, and a star gave one in the view only.

  Different at Gmail, and what W3 has to do because of it:
  - Every label is a folder with numbers of its own, so a new label is a new number: seen. A label taken off is a mail that leaves a folder without a new number anywhere: not seen.
    That holds for archiving, and for a mail with label and inbox (a filter set the label) that leaves the inbox later. The old search saw the second within two days of arrival; now it waits for the full match.
  - Every mail is in „Alle Nachrichten“ as well. The run reads one header line for that copy and loads nothing.
  - „Wichtig“ comes and goes by itself, so mails turn up in that view and leave it without anybody having moved them. A view that a mail left says nothing about its place, and W3 must not take it for a vanished mail.
  - A mail brought back from the trash to nowhere but „Alle Nachrichten“ stays in the trash of the backup, because a view is no place.
  - Not known: what the numbers do if the owner changes the limit for the size of IMAP folders in the settings of Gmail. If older mails turn up with low numbers, only the full match finds them.
  The same is true at any provider for a mail that lay in two folders and is deleted from one of them.
- [x] **W3:** The full match by schedule, vanished mails, and a line for every mail deleted on the server. Per mailbox never, monthly or weekly (at first), or by hand at
  once. It builds on `PlanReconcile`, saves what is missing, follows, and says when everything was matched last. „Mit dem Postfach abgleichen“ and „Vollständig neu
  prüfen“ become this run.
  To solve here:
  - **The first one of a mailbox that has a backup** only makes the preview, and the overview asks: how many mails would move, how many of them because only the backup
    was sorted, with the offer to sort the server again first. The schedule moves nothing of that before the answer; what the fast sync does goes on. Afterwards the full
    match moves without asking.
  - **Who can vanish:** a mail that was found on the server before (`<account>_known.jsonl`) and is in no folder now. What was gone before the first full match stays
    where it is, or everything the owner ever deleted would move at once. Not counted either: mails of the new file of deletions, and those before `deletedBefore`, for
    deletions by earlier versions. That limit is only the one of the last run.
  - **Looked for once more:** by Message-ID, or by reading again the folders that changed since. A mail moved while the run was reading may have been in neither folder.
  - **The folder „Auf dem Server gelöscht“** is one of the backup only. Decide its name in an English installation, what happens if the server has a folder of that name,
    and that no match and no re-sorting takes it for an ordinary one. The move is written down as usual (`sortlog`, `sortmap`) with a rule name of its own, so the former
    folder is in there; restoring proposes it.
  - **Left where they are:** a line that the mail vanished, so that it is not looked for again in every run. If it turns up on the server again, it goes to where it lies
    there, with both settings.
  - **Too many at once:** the question on the overview, with its two answers (they are really gone; something is wrong, look again) and what the next runs do until it is
    answered.
  - **The line per deleted mail** (`<account>_deleted.jsonl`, say) is on the drive before the deletion starts, for the deletion by hand as well, which stays until W7. If
    the server refuses the deletion, the mail is still there although the line names it: the next full match that sees it takes the line back, or a later deletion by the
    owner would count as ours.
  - **How long it takes:** measure it on a mailbox with tens of thousands of mails. It must not keep a fast sync waiting for long, and has to begin again sensibly after
    it was cancelled or the connection broke.
  - **When it is due:** it goes along with the next sync. After a failure not again with every hourly sync.

  Done when: on the test server the full match finds a mail that vanished, one archived and one moved while it was reading, and treats each as laid down above, with both
  settings; with 101 of 500 mails gone at once, or an unreadable folder, nothing moves and the overview says so; a crash between line and deletion leaves no mail taken
  for vanished; an existing backup is not touched before its preview was answered; the owner has looked at the preview of a real mailbox.

  Built: `internal/backup/match.go` (the run, its state and when it is due), `gone.go` (deleted and vanished mails), `reconcile.go` (the comparison), `internal/server/abgleich.go` (the schedule and the
  questions), `abgleichfrage.js` on the overview, and `mail-tools match`, which only looks; described in [`docs/backup.md`](../backup.md) (“The full match”). Until W5 the choice is under „Einstellungen › Konten“,
  and „alles abgeglichen …“ in the table under „Backup“. Decided on the way:
  - **Looked for once more by the numbers:** a mail that moved while the run read has a new number in its new folder, so the run asks every folder for new ones until there are none.
  - **The name in English is “No longer on the server”.** One with “Deleted” would be a trash folder for the search. If the server has a folder of the name, or the backup one of its own, a number is added. An account keeps its folder.
  - **Gone from trash or spam** does not count as vanished, nor does any mail at Gmail while „Alle Nachrichten“ is hidden from mail programs: there an archived mail would look like a deleted one.
  - **Too many** is counted without what the owner has already accepted. The question goes away by itself if the mails are back; „Noch einmal nachsehen“ is the main button.
  - **The preview of real mailboxes** was made with `mail-tools match`, by the owner. Most of the mails it would move (about two thirds) were sorted by the rules in the backup alone, so the offer to sort the server first matters.
  - **It asks again** like the first time after „Backup nachsortieren“ or after a match was taken back, since the next one would undo that.
  - **A deletion by hand** now runs the full match first and deletes nothing if that asks, fails or is cancelled.
  - **As a step of „Ablauf“** it comes last. After two minutes no further mailbox is begun, the others are due with the next sync. After a failure it is due again a day later.
  - **It takes** 3 to 4 s for 20,000 mails on the test server, where the fast sync needs 0.3 s; the time grows with the number of mails. With a provider the answers decide: one per 1,000 mails, one or two per folder.
  - **Restoring** names the former folders of vanished mails („Lagen vorher in“). It still puts them into one new folder, like everything it restores.
  - **For W7:** „Wo fehlt etwas?“ does not read `<account>_deleted.jsonl` yet. It still leaves out what a deletion period took by the date alone.
- [x] **W4:** „Backup sortieren“, „Neu sortieren …“ and the hint after a change of the rules. The second method can be chosen: every new mail is filed by the rules when
  it is saved and stays there. „Neu sortieren …“ is one action for both sorting methods and takes the place of „Backup nachsortieren“ and of sorting folders again on the
  server.
  To solve here:
  - **Which mails the rules file when saving:** all but those from sent mails, drafts, spam and trash. Re-sorting takes only those from the inbox today
    (`sorter.sources`); decided is that only these four keep their place, so mails from folders of the owner are sorted too, and without a match stay in that folder.
  - **What the rules ask that nobody knows when saving:** whether a mail was read, how old it is, whether its sender is confirmed. Re-sorting counts every mail as read
    and old enough; saving has to come to the same result, or „Neu sortieren“ would move mails although no rule changed.
  - **If the rules cannot be read,** the mails are saved all the same, in the folder they came from, and filed later.
  - **Changing to „Backup sortieren“:** what is still open in `<account>_follow.json` is followed first, then never again. **Leaving it:** the offer of one full match,
    also if that is set to „nie“.
  - **„Neu sortieren …“ with „Postfach sortieren“:** on the server first, then the backup follows, then the mails that are only in the backup. For these, being known on
    the server once no longer means that they stay (`KnownPlaces`), only being filed by the owner does, unless their folder was chosen. One preview, one row in the list
    of runs, one undo for all of it.
  - **The hint:** the number is worked out from the backup in the background after a change of the rules, without asking the server. It counts mails that lie where
    Mail-Tools put them last (`ReadOrigins`: not by hand, not set aside), in `sortmap` for „Backup sortieren“. Decide where it stands (page „Regeln“ and overview), and
    that putting it away lasts until the next change.
  - **Earlier runs** of re-sorting and matching stay in the list and can still be undone.

  Done when: in the demo a mailbox with „Backup sortieren“ files new mails by the rules, a mail moved, deleted or marked as spam in the mailbox afterwards stays where it
  is in the backup, and a phishing mail in the spam folder stays there; „Neu sortieren“ right after that finds nothing to do; with „Postfach sortieren“ it moves a mail on
  the server, its copy in the backup and one that is only in the backup, and undo takes all back; after a changed rule the hint names the right number and leaves out a
  mail the owner had moved.

  Built: `internal/backup/byrules.go` (where the rules want a mail, one answer for all three), `filing.go` (new mails), `internal/server/imbackup.go` („Neu sortieren …“ in the backup, in the same job as the server), `hinweis.go` and
  `regelhinweis.js` (the hint); described in [`docs/backup.md`](../backup.md) (“The rules at the backup”). To look at it: `go run ./cmd/demo --backup-sortieren`. Decided on the way:
  - **Filed at the end of the run,** not mail by mail: only then the sent mails are there too, which say whom the owner knows. `<account>_unfiled.jsonl` names what is still to be filed, before the mail is written.
  - **A mail waits** while a rule asks where it comes from and the sender check is not through. A later run files it. „Neu sortieren …“ and the hint leave it out as well.
  - **Own folders:** with „Backup sortieren“ mails from folders of the owner are filed when they are saved. With „Postfach sortieren“ what lies there without a rule is only an offer, unticked, in the backup as on the server.
  - **„Alle Ordner“** is a new choice in step 2 of „Ablauf“, without spam and trash. „Neu sortieren …“ in the menu of an account leads there, with the account chosen; the hint leads to „Einsortierte“ and starts the comparison at once. So no page of its own was needed, and W5 has one thing to move.
  - **The hint** stands as one line on „Regeln“ and the overview. „Ausblenden“ holds until the rules change again, for both. The mails of a run that was taken back do not count: whoever does that wants them where they were. Mails in the inbox a new rule would match are not counted, „Alle Ordner“ finds them.
  - **„Mit dem Postfach abgleichen“** does not offer an account with „Backup sortieren“: it would undo the method.
  - **If the backup cannot be read,** the comparison says so and shows only the server.
  - **For W6:** the setup and the assistant do not offer „Backup sortieren“ yet, and the run by schedule says how many new mails it filed in the backup, but the chart and „… Mails sortiert“ count only what moved on the server.
- [x] **W5:** The page „Postfächer“ in place of „Ablauf“ and „Einstellungen › Konten“, as sketched above: mailboxes with method, how they stand and „⋯“, the choice of the
  method with its settings, the schedule and the earlier runs.
  To solve here:
  - **What else the two pages have** needs a place: „Je Konto“, the comparison before sorting with „Welche Mails“, „Mit Windows starten“ with its hints, the chart, adding
    an account, „Verbindung testen“, server and address, „Mails übertragen“, who checks the senders. Few options, short texts: what is rarely needed goes under „⋯“ or to
    „Programm“.
  - **How a mailbox stands:** the lines from “Two runs”, and the same place says what is wrong: password missing, provider not reached, a question that is open.
  - **Changing the method** shows what would move and offers to tidy up, now or later.
  - **Old addresses** (`#ablauf` with its `?run=` and `?seit=`, `#einstellungen/konten`) lead to the new page, also from notifications and links in texts.
  - **The sidebar** has a group „Postfächer“ with the accounts already. One of the two needs another name, or they become one.
  - **The page „Backup“** loses what became part of the sync and keeps restoring, second copy, file check and, until W7, the deletion by hand.
  - Look by [`DESIGN.md`](../../DESIGN.md), also narrow, dark and with the keyboard.

  Done when: in the demo everything that „Ablauf“ and „Konten“ could do is reachable or was dropped here on purpose, listed in this plan; each of the three methods can be
  chosen and says afterwards what it did; the old addresses lead to the right place; the page works in German and English.

  Built: `postfaecher.html` with `postfaecher.js` (the list), `sicht.js` (the views), `methode.js` (the dialog of the method and what the row says after a change); `ablauf.html` and `ablauf.js` are gone. Described in the
  [`docs/program.md`](../program.md) („Die Seite „Postfächer““). To look at it: `go run ./cmd/demo --benutzt`, `--backup-sortieren`, and `--abgleich` for the question at a mailbox. Decided on the way:
  - **One page, several views.** „Neu sortieren“, the comparison of backup and mailbox, „Mails übertragen“ and the mails of a run take the place of the list while they are open, each with an address of its own and a way back. What is running stands on top in all of them.
  - **The sidebar and the page became one:** the mailboxes stand below „Postfächer“ in the sidebar, a click leads to their row. The group „Einstellungen“ has only „Programm“ left.
  - **What is wrong at a mailbox comes from the server** (`internal/server/uebersicht.go` names the account), so overview, sidebar and row always say the same.
  - **The offer after a change of the method** is only there if something can lie elsewhere, that is when the backup is or was sorted by the rules, or the mailbox is sorted from now on. It stands until the owner looks or presses „Später“, in this browser only.
  - **What the last run did** stands in the row. For it the run history keeps for each account how many mails were new and how many moved in the backup. A mail that only came into another folder is not new.
  - **„Postfach“ and „Konto“** both stay: the page says „Postfach“, what is about address, server and password still says „Konto“. One word for both is for W6.

  Where it went:

  | „Ablauf“, „Einstellungen › Konten“, „Backup“ | now |
  |---|---|
  | „Jetzt ausführen“, „Jetzt sichern“, „Alle Konten sichern“ | „Jetzt synchronisieren“ |
  | How often, the next run, the question after the setup | „Von selbst“ at the top of the page |
  | „Mit Windows starten“ with its hints | „Programm“, „Start“, with a link from the page while it is off |
  | The comparison before sorting with „Welche Mails“ | „⋯“, „Neu sortieren …“ |
  | Method, „Nur Mails ab“, how often to match, where vanished mails go | the dialog of the method |
  | Name, address, server, port, folder in the backup, who checks the senders | „⋯“, „Bearbeiten …“ |
  | Password, connection test, folders, default folder, pausing, removing, „Mails übertragen“ | „⋯“ |
  | „Backup ganz mit dem Postfach abgleichen“ | „⋯“, „Jetzt alles abgleichen“ |
  | The vault | created on the page while there is none, afterwards „Programm“, „Passwörter“ |
  | Adding an account, the chart, all runs with undo | the page, below the list |
  | Second copy, file check, restoring, „Mails vom Server löschen“ | still „Backup“; deleting has a short form of its own there |

  Dropped on purpose:
  - **„Je Konto“ and backing up one account alone:** the list is per mailbox, and a run does all of them. Who wants to leave one out pauses it. „Jetzt alles abgleichen“ still takes one account.
  - **The steps with their numbers, and backing up without sorting** as a button: the method decides that. Only the deletion by hand still runs a backup alone.
  - **„Nur vergleichen“:** the first match of a backup asks and shows the mails before it moves any. The comparison itself is still there, for that question and after „Backup sortieren“.
  - **The list of earlier matches on „Backup“:** they are in „Frühere Läufe“ with their undo.
  - **„Letzter Lauf“ and „Zuletzt … verschoben“:** each row says it for its mailbox; what failed stands there too.
- [x] **W6:** The method everywhere else: setup, overview, tray, agents, guide and product page.
  To solve here:
  - **Setup:** asks for the method of each mailbox, by hand and with the AI, with the last choice chosen beforehand. That takes the place of „Auch im Postfach
    sortieren?“. The assistant may propose folders and rules for a mailbox that is only backed up as well, but moves nothing there. What the first sorted mails look like
    with „Backup sortieren“.
  - **Overview and tray:** one button, „Jetzt synchronisieren“, instead of the names of the steps; messages by method. The overview no longer counts what could be sorted.
  - **Agents:** what the tools say about mailboxes that are not sorted on the server, and what the page for agents says about it.
  - **Texts:** every place that names „Ablauf“, a step, „Sortieren“ or „Sichern“ as a switch, or one of the four tools, in the interface, notifications, `docs/program.md`, `docs/`,
    the guide in both languages for Windows and the Mac, and `site/`. The pictures anew with `cmd/shots`.
  - **The demo:** three mailboxes or a switch, so that each method can be shown; `CLAUDE.md` and `docs/program.md` name it.

  Done when: a new installation reaches each of the three methods without the owner looking for a setting, by hand and with the AI; a search for the old names finds them
  only where the past is told; the pictures of guide and product page show the program as it is.

  Built: the question „Was soll mit diesem Postfach geschehen?“ in `einrichtung.js` and `internal/server/einrichtung.go`, `internal/backup/filed.go` for what the rules filed in the backup, `cmd/demo/methoden.go`. Described in the
  [`docs/program.md`](../program.md) (“The assistant”, „Die Seite „Postfächer““, “Agents”). To look at it: `go run ./cmd/demo --leer` for the setup, `--methoden` for one mailbox of each method. Decided on the way:
  - **The question comes right after a mailbox is connected,** one by one, before the way (by hand or with the AI) is chosen: the same for both, and the choice shows what each mailbox got, with „Ändern“. The first time „Postfach sortieren“ is ticked, after that the last answer.
  - **No run sorts a mailbox the setup is still at,** on the server or in the backup. So the method can be set at once, and still nothing happens before it was shown.
  - **„Backup sortieren“ in the setup** has the same steps up to the preview. Nothing is moved there: the first sync files the mails, and the page says so. Undoing is not needed, since nothing happened yet.
  - **Only „Nur sichern“ everywhere** ends the setup with the question. The AI is offered second, for rules that lie ready.
  - **„Doch nur sichern“** takes the place of „Ohne Sortieren fertig“, and undoing what the setup moved sets the mailbox to „Nur sichern“ as well. Otherwise the next run would sort it all the same.
  - **The question at the schedule is gone** with `undecided` in `schedule.json`; a file of an earlier version with it only backs up until a method is chosen. The schedule says in one sentence what it does by the methods.
  - **„… Mails sortiert“ and the chart count what was filed in the backup** too, so a mailbox with „Backup sortieren“ is not silent. The list shows them without „Rückgängig“ and „Falscher Ordner“, which only work on the server.
  - **A run is „Jetzt synchronisieren“ everywhere,** in the tray as well. What it is doing at the moment is said in words, not as a step with a number.
  - **Agents** hear the method of each mailbox from `list_accounts` and cannot change it. A dry run works everywhere, moving and undoing only where the mailbox is sorted on the server.
  - **One word: „Postfach“,** in English “mailbox”. „Konto“ is left for an account elsewhere (Google, Windows, Claude, ChatGPT), and in the log and the command line. `docs/`, the API and the names in the files keep “account”.
- [x] **W7:** The deletion period as a setting of the mailbox. The full match deletes as its last step what is older; „Mails vom Server löschen“ goes as a tool
  of its own.
  To solve here:
  - **Switching it on:** the question says how many mails go at once and before which date, and that they stay in the backup. The number comes from the server. With „nie“
    for the full match, it becomes „jeden Monat“ or „jede Woche“; the page says so.
  - **Provably undamaged:** the `.eml` is read and matches its recorded checksum (`<account>_files.jsonl`), in the second copy if it is only there. If the copy is out of
    reach, the mail stays (`Unsafe`).
  - **The very same mail:** header lines do not prove that, because some senders use one Message-ID for several mails. As today, a mail is loaded whole before it may be
    deleted. New is that it is compared with what is saved, by what a reader sees, since some servers write the source anew. That happens once per mail, as it is gone
    afterwards.
  - **The star** is asked for right before deleting, as is whether the mail still is in its folder.
  - **The order changes:** today the backup follows the mailbox after the deletion, so that nobody changes the index while it decides (`look.go`). From now on it follows
    before. What may be deleted has to be worked out after that.
  - **What stops it:** a match that broke off or was not complete, too many vanished mails, an open question or preview, a method other than „Postfach sortieren“, Gmail.
    Then nothing is deleted, and the line of the mailbox says so.
  - **Leaving the method** switches the period off, and coming back does not switch it on again by itself.
  - **A longer or shorter period** later: a shorter one asks again.

  Done when: tests show that a star, a restored mail, a damaged or missing `.eml`, a second copy out of reach, another mail under the same Message-ID, an incomplete match
  and a cancelled run each keep the mail on the server; every deleted mail has its line, also after a crash in the middle; the next full match takes none of them for
  vanished; in the backup none has moved; the owner has read the question on a real mailbox before the first deletion.

  Built: `internal/backup/clear.go`, `internal/server/loeschfrist.go`, `loeschfrist.js`, `cmd/demo/altbestand.go`. Described in [`docs/backup.md`](../backup.md) (“The deletion period”) and the [`docs/program.md`](../program.md) (“Backup”). To look at it: `go run ./cmd/demo --altbestand`.
  The question on a real mailbox is for the owner to read once this is installed: until it is answered there, nothing is deleted. Decided on the way:
  - **With every method,** not only „Postfach sortieren“, and 5 years beside 1, 2 and 3: the owner asked for both while it was built. With „Backup sortieren“, which has no match, a run that looks through all mails comes before the deletion, once a week.
  - **Old is what is old by its date and by the day it arrived.** The date alone is what the sender says.
  - **The match has to have moved everything, too.** If a file was open, the mail stays on the server where the next match sees it.
  - **A match that asks or fails is no reason to report twice:** the row of the mailbox says that the old mails wait for it; only what the deletion itself met is an error of its own, tried again after a day.
  - **The period is off after another server or user** was entered for the mailbox, and an unknown value in the file counts for nothing.
  - **Without UIDPLUS** nothing is deleted in a folder where another program has marked mails, because the server would delete them along.
  - **A star that comes while mails are being deleted** counts up to the last question to the server, asked for every 50 mails.
