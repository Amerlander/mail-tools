# Plan: The archive follows the sorting by itself

As of 2026-12-29: all of it is built, W1 to W5. Basis: the idea “The archive follows the sorting by itself” with its decisions, and the code read at `b6a5833`. File names and
formats, and everything under “To solve here”, are proposals; the package that builds it may find a better way.

Since then [`mailbox-methods-plan.md`](mailbox-methods-plan.md) changed two things: with the method „Backup sortieren“ the rules decide on the folders of the backup, and „Neu sortieren …“ took the place of „Backup nachsortieren“. There a mail that was once known on the
server no longer stays for that alone (`KnownPlaces`).

The idea counted how far backup and mailbox differ in a real backup. Those figures stay on its card, since this repository becomes public.

## Goal

**The rule:** the mailbox decides on the folders of the backup. The rules sort the backup only for accounts that are not sorted on the server, and mails that are only in the backup.

The backup keeps the same folders as the mailbox, by itself. Nobody has to know „Backup nachsortieren“, and the search shows every mail where it really lies. Nothing is
ever deleted in the backup for it.

Not part of this plan:

- **A setting or a tick.** The backup always follows.
- **Moving anything on the server.** The backup follows the mailbox, never the other way round.
- **Moving mails that are only in the second copy.** They keep their folder there, as today, and the result says how many.

## Current state

- **A backup run left a mail where it is** (solved with W3 for the mails of its period). A mail that is backed up already was not saved again, and it stayed in its old folder even if the run saw it in another one on
  the server (`SaveIfNotExist` in `internal/backup/save.go`, result `Duplicate`).
- **Every run of Mail-Tools is followed** (since W2, see there). Before that it was some moves only (`internal/backup/follow.go`, [`docs/backup.md`](../backup.md)):
  - „Falscher Ordner“ and decisions under „Unbestätigt“, always (`FollowMove`).
  - A run from „Sortieren › Probelauf“, if the tick „Auch im Backup nachsortieren“ is set (`PlanFollow`, `backupFolgtLauf`). Undoing it takes both back (`FollowBack`).
- **The rest was not followed** before W2: „Sortieren + Sichern“, the schedule, agents, the assistant for new users, the draft of rules, `mail-tools sort --apply` and
  `mail-tools undo`. What the owner moves in the mail program is followed since W3.
- **„Backup nachsortieren“ makes differences of its own.** It applies the rules of today to the backup, while the mails on the server stay where the rules of their day put
  them. Mails can end up under spam that way and vanish from the search, although they lie in an ordinary folder on the server.
- **One folder can have two paths in the backup** (solved with W1). `save.go` takes the path as the server writes it. If the server separates levels with “.”, a mail is saved in
  `Projekte.Alpha`, while re-sorting puts others into `Projekte/Alpha`. `PlanFollow` splits at “/” only and has the same fault. Followed runs would add to it.
- **Undoing was slow in large backups** (solved with W2). For every mail `follow` opened `sortlog` and `sortmap` anew, and `oeffneAnhaenger` read each of them whole to see its last byte.
- **Undoing could move too much** (solved with W2). On the server a mail stays where it is if it has left the folder of the run since. `FollowBack` did not learn of that and moved it
  back in the backup. `undone.jsonl` only said how many mails went back, not which.

- **Since the page „Ablauf“** (steps save, sort the backup, apply to the server, repeat) every run started there, by schedule, from the tray or by an agent is followed, without a tick.
  W2 added the rest. „Backup nachsortieren“ was step 2 there until W5, and „Sortieren › Probelauf“ step 3; since W5 there are three steps (save, sort the mailbox, repeat).

## Decisions

### What the owner decided

- **The backup always follows,** without a tick and without a setting. The tick of „Sortieren › Probelauf“ went with W2.
- **It follows the mail program too,** also into trash and spam.
- **The mailbox decides on the folders** of every account that is sorted on the server; in one that is not, the rules may sort the whole backup, by hand (2026-12-29, see W5).
- **No mail is ever deleted in the backup without the owner's explicit confirmation.** Until 2026-12-30 it was “no mail is ever deleted in the backup”. Since then the owner may set a period for the last place, and what is
  older and no longer on the server goes once the owner confirmed exactly that list ([`docs/backup.md`](../backup.md), “The period of the last place”). Following the server and the runs, which this plan is about, still deletes nothing.

### What “nothing is deleted” means

- A mail deleted in the mail program moves to the trash folder of the backup and stays there, also after the trash on the server was emptied.
- A mail that is nowhere on the server stays where it is in the backup. (No longer the only way: since W3 of [`mailbox-methods-plan.md`](mailbox-methods-plan.md) it moves to the folder „Auf dem Server gelöscht“ of the
  backup, or stays, as the mailbox is set.)
- Mails are only moved by renaming their folder. If the name is taken, a number is added; nothing is overwritten.
- Only folders that became empty are removed, as re-sorting does today.
- The search shows the trash by default and hides spam; with „Spam ausblenden“ unticked it shows those mails too.
- The text of PDF attachments is not searched in trash and spam. It is read again when the mail comes back. The attachments themselves stay.

### Which move counts

- **Runs first, then the server.** What the log of the moves knows is followed first, with the ID of its run, so that it can be undone with it. What a look at the server
  finds afterwards is what the owner or a filter of the provider did.
- **Only a clear place counts.** Mails are compared by the key of the duplicate index.
  - In one ordinary folder: there.
  - In an ordinary folder and in trash or spam: the ordinary one.
  - In several ordinary folders: the mail stays where it is.
  - Views over other folders (`\All`, `\Flagged`, `\Important`) are no place. An archived Gmail mail that is only in „Alle Nachrichten“ stays where it is.
- **Folders made by restoring are no place.** A mail that is only in „Wiederhergestellt …“ on the server keeps its old folder in the backup, or every restore would tear the
  backup apart. `<account>_restored.jsonl` names these folders. Once the owner moves the mail out of there, its new place counts.
- **Drafts stay.** One Message-ID may stand for several versions (`drafts.go`), and the key does not tell which one was moved. The draft or sent copy of a mail that also lay
  in the inbox does not go along either, as today (`otherCopy`).
- **Half a look counts for nothing.** If a folder of an account cannot be read, or the run is cancelled, nothing of that look is moved in this account.
- **Following never spoils the run.** The mails on the server are moved already. What goes wrong in the backup is part of the result and is caught up on.

### Rejected

- **Applying the rules anew after every run:** that is what makes backup and server differ.
- **Leaving it at the tick:** „Sortieren + Sichern“, the most common way, would stay unsolved.
- **A tick or a setting:** see above.

## Effects on the rest

- **Search index:** updates itself after each of these runs, as after a backup (`indexauto.go`). For a moved mail only its place changes.
- **Second copy and file check:** follow by the same lines as with re-sorting (`<account>_files.jsonl`).
- **Agents:** the MCP tools move and undo through the same jobs, so they need nothing of their own. Their results name what happened in the backup.
- **Lists of runs:** what followed a run is undone with it under „Sortieren › Frühere Läufe“ (since 2026-12-28 on „Ablauf“) and is not in the list of re-sorting, as today.

## Risks

- **The wrong mail is moved.** Before every renaming the folder is checked to hold the expected mail (`pruefeMail`).
- **Trash and the deletion period.** While the index names a version in the trash, `SaveIfNotExist` takes only the same content for saved, because the trash may hold old
  versions of a draft. From W3 on many ordinary mails lie there too. Tests have to show that such a mail is not saved twice, also when it comes back from the trash and
  the server writes its source a little differently, and that none is taken off the server whose version is not backed up.
- **A crash between renaming and writing it down.** Before W2 the index then named a folder that was gone, and the next backup might save the mail again. W2 closed this gap, since
  following happens unattended from then on.
- **Old rules come back.** Where the server lies behind the rules, the comparison of W4 carries its state into the backup. So the folders on the server are sorted again
  first (see “Once, after W4”).

## Order

W1, W2, W3, W4, W5, one after the other: they change the same files. Each can land alone and leaves a working program. W1 comes first, or every followed run would put more
mails into doubled folders. The three steps of the idea are W1 and W2 (the backup follows every run), W3 and W4 (it follows the mail program), and W5.

**Once, after W4,** for backups that exist already, by the owner:

1. „Ablauf“, step 3, „Welche Mails“ with „Einsortierte“, so that the server is up to date with the rules. The backup follows.
2. „Mit dem Postfach abgleichen“ for every account: dry run, look at it, move.

## Workstreams

- [x] **W1:** One path per folder. A folder has the same path in the backup whatever its server puts between the levels, and folders that are there twice are brought together.
  One function turns the path on the server into the one in the backup: levels split at the server's delimiter, each made safe as in `TargetMailbox`. Backup, `FollowMove`,
  `PlanFollow` and the folders chosen for an account (`Rules.Chosen`) all use it.
  To solve here:
  - **Where the delimiter comes from:** `ListData.Delim` in a backup, `Plan.Delimiter` in a sorting run. The log of the moves has none, so the last known one is kept per
    account.
  - **„INBOX.“ as a namespace:** where all folders of an account lie below the inbox, re-sorting leaves that level out and `save.go` does not. Leave it out everywhere there.
    A real subfolder of the inbox at any other server keeps its path.
  - **Bringing together:** at the next backup of the account, before it fetches, since only then the list of folders is known. Only a folder that this list or the log of the
    moves names counts as doubled; any other dot is part of a name. Mail by mail and written down like re-sorting, so that index, search, file check and second copy follow.
  - **Runs from before** can still be undone afterwards: their lines name the old path.
  - **Capitals:** `alpha` and `Alpha` are one folder on Windows, two elsewhere (`pfadGleich`). Decide for the Mac.
  - Trash, spam, drafts and sent mail are recognised under the new path as before.

  Done when: with a test server that uses “.”, backup, re-sorting and a followed run put mails of a folder into the same one; a backup with doubled folders has one after the
  next run, with as many mails as before, and one more run moves nothing; an older run can still be undone; at a server with “/” nothing changes.

  Built: `folders.go` and `together.go` in `internal/backup`, described in [`docs/backup.md`](../backup.md) (“One path per folder”). Two things to know for W2 to W5:
  - The rule for “INBOX.” does not ask for the delimiter: a server with “/” that keeps *every* folder below the inbox loses that level in the backup too.
  - Where folders lie both below and beside the inbox, sorting puts the folders of the rules below it, while re-sorting uses their plain path. The comparison of W4 has to
    go by the server there.
- [x] **W2:** The backup follows every run. „Sortieren › Probelauf“, „Sortieren + Sichern“, schedule, agents, assistant, draft of rules and command line; undoing takes both
  back. The tick goes: `startApply` and `startUndo` always follow, and `anwenden.imBackup`, `backup` in the request and `imBackupAnders` are no longer needed. The result
  says how many mails moved in the backup, stayed in the second copy or are still to come.
  To solve here:
  - **How far the backup has followed** is kept per account in the backup folder (`<account>_follow.json`, say): a place in `moves.jsonl` as in `seen.go`, and one in
    `undone.jsonl`, with something to tell another log by, since `CheckPlace` only looks for the end of a line. If the place is unknown, or at the first start with this
    version, it is the end of the log: what lies before is for W4. Starting at the beginning would replay all moves ever made.
  - **Catching up:** before every backup, sorting run and undo, after the start of the program and with the upkeep every ten minutes. The command line does not touch the
    backup; the running program sees its lines in the log.
  - **In the order of the log.** A mail whose file is open in another program is kept in a list and tried again. A later move of the same mail waits for the earlier one, or
    it would be moved back.
  - **A busy backup does not stop sorting.** Today an index job started by hand refuses a run with the tick. From now on the run goes ahead and the backup follows later.
  - **After a crash** between renaming and writing down: if the mail is not at its old place but at the target under the same key, only the missing lines are written.
    Following twice changes nothing.
  - **Undoing exactly what went back:** `UndoRun` says which mails it moved, and which into the inbox, and `undone.jsonl` gets both as additional fields, so that an undo from
    the command line can be followed too. A run that was undone before the backup followed is not followed at all.
  - **Speed:** `FollowBack` opens log, map and records once for all mails, and `oeffneAnhaenger` reads only the last byte.
  - **Cancelling** a run keeps what is moved on the server so far, and the backup follows exactly that.
  - **Texts:** question before moving, result, history, `docs/program.md` and “Backed up first, sorted afterwards” in `docs/backup.md`, which says today that the owner is asked.

  Done when: in the demo a mail that is backed up and then sorted by „Sortieren + Sichern“ is found by the search in its new folder, and after undoing in the old one; tests
  show the same for schedule, agent and command line, for a backup that was busy, an open file and a crash; undoing a run with thousands of mails reads the logs once.

  Built: `internal/backup/follow.go` (`Follow`), `internal/sorter/follow.go` (`StepsSince`) and `internal/server/mitziehen.go`, described in [`docs/backup.md`](../backup.md) (“The
  backup follows every run”). To know for W3 to W5:
  - `Follow` replaces `FollowMove`, `FollowBack` and `PlanFollow`; everything goes through the logs. A look at the server (W3) can take its place in the log with `StepsSince` and
    run `Follow` before it.
  - A backup run follows after `AdoptCold` and before it fetches (`BackupAccount`), with the index it has open.
  - Undoing also takes back a mail that has no line of the run in the backup but lies in its folder there: it was saved after the run, or step 2 of „Ablauf“ had put it there.
  - A mail the owner moved in the mail program before its run was undone is not named in `undone.jsonl`, so the backup leaves it in the folder of the run. W3 finds it.
- [x] **W3:** The backup follows the mail program. Every backup run sees in which folder the mails of its period lie, mostly the last days, and moves those that lie elsewhere
  in the backup. `FetchAndBackup` notes key and folder of every mail it sees, also of those that are saved already. Once all folders are read, the places are worked out as
  under “Which move counts”.
  To solve here:
  - **When:** what the runs left open (W2) comes first. The moves from this look come last, after a deletion on the server, so that the decision what may be deleted rests on
    an index that nobody changes meanwhile. (Since W7 of the [methods plan](mailbox-methods-plan.md) it is the other way round: the deletion comes last and
    works out itself what may go.)
  - **A second copy may lie outside the period,** with another date on the server. Before a mail is moved, its old folder on the server is asked for its Message-ID; if it is
    still there, it lies in two folders and stays.
  - **The log moves on meanwhile,** by the command line. The place in the log is taken before reading; mails moved after it are left to W2.
  - **Trash:** see “Risks”. Settle how `SaveIfNotExist` tells an ordinary mail that was moved to the trash from an old version of a draft, and write it into “Drafts” in
    `docs/backup.md`.
  - **Written down** like a followed run, with a rule name of its own. There is no undoing: the next backup would see the same again. Whoever wants a mail back moves it in the
    mail program.
  - **Re-sorting leaves these mails alone,** as those of `StayPut`, or the two would move them to and fro until W5.
  - **The result** of the backup says in a few words how many mails moved.

  Done when: on the test server a mail moved by hand, one deleted, one brought back from the trash and one marked as spam are in the right folder after the next backup, each of
  them once; emptying the trash changes nothing; a mail in two folders, a restored one and a draft stay; a folder that cannot be read leaves everything where it is; the tests
  for drafts and deletion period pass unchanged.

  Built: `internal/backup/look.go`, described in [`docs/backup.md`](../backup.md) (“The backup follows the mail program”, and “Drafts” for the trash). To know for W4 and W5:
  - The look turns what it sees into steps for `Follow`, with the rule `wie-im-postfach` (`LookRule`). They are in `<account>_follow.json` under `open` before the first move, so W2
    catches up on them after a crash. `place` says which folder counts and can serve the comparison of W4 as it is.
  - A mail that only re-sorting took elsewhere („Nur lokal“, or step 2 of „Ablauf“ without step 3) stays there as long as it lies on the server where it was before
    (`resorted`; since W5 only in accounts that are not sorted). Otherwise the next backup would undo step 2 for the mails of its period. W4 has to decide this for the comparison, which is meant to follow the server.
  - A mail that lay right already leaves no line; W4 has to remember those.
  - An ordinary run asks the server for mails that arrived in its period. An older mail moved in the mail program is only seen by „Vollständig neu prüfen“ or by W4. (No longer: since W2 of
    [`mailbox-methods-plan.md`](mailbox-methods-plan.md) a run looks at what is new in a folder and sees every moved mail, however old.)
- [x] **W4:** „Mit dem Postfach abgleichen“. The same for all mails of an account, whatever their age: started by hand, with a dry run, and undoable.
  „Ganzes Konto prüfen“ (`readServerKeys` in `missing.go`) already reads the key of every mail in every folder and only has to remember the folder with it.
  To solve here:
  - **The dry run says** how many mails would move from where to where, how many into or out of trash and spam, and how many stay because they are in several folders, only in
    the second copy or no longer on the server. It advises sorting the folders on the server first if the rules changed since.
  - **Between dry run and moving** a mail may have been sorted. As in W3, moves in the log after the reading win.
  - **What is known is remembered:** which mails were found on the server, also those that lay right already. They leave no line in the `sortmap`, and W5 has to know them. A
    file of its own in the backup folder; every backup adds to it from then on. Once known stays known, also after the mail left the server.
  - **Undoing** takes the mails back as with re-sorting. The next backup follows the mails of its period again; the question before undoing says so.
  - **Place:** a section of its own under „Archiv › Backup“, where „Backup nachsortieren“ is today, with the earlier runs of both.
  - **Gmail:** a mail with several labels is in several folders. Count how many stay for that reason.

  Done when: in the demo a backup that differs from the mailbox agrees with it after dry run and moving, a second dry run finds nothing, and undoing restores the former state;
  an unreadable folder ends it before anything moves; the owner has looked at a dry run over a real backup before the first real one.

  Built: `reconcile.go` and `known.go` in `internal/backup`, `abgleich.go` in `internal/server`, `abgleichen.js` in the interface, described in [`docs/backup.md`](../backup.md) (“Match with the
  mailbox”). The look at a dry run over a real backup is still the owner's to take. To know for W5:
  - `ReadKnown` gives the mails that were found on the server (`Has`), and when the whole account was read last (`ComparedAt`, empty: never).
  - A mail that only re-sorting took elsewhere goes back to the folder of the server, unlike in a backup run (since W5 there too, if the account is sorted). The dry run counts those and advises sorting the server first.
  - The runs of the comparison are in the list of re-sorting (`ResortRun.Compare`), with the rule `wie-im-postfach` and without a meta line. So they do not change what step 2 of „Ablauf“ knows
    about the rules.
  - The section has the earlier runs of both. The menu „⋯“ of W5 belongs there.
- [x] **W5:** „Backup nachsortieren“ under „⋯“. It stays for mails that are only in the backup or were never sorted on the server, and becomes a rare action in the menu of the
  section from W4.
  To solve here:
  - **No mail whose place is known is touched:** known from the log of the moves (`ReadOrigins`; today only the moves by hand count), from a backup (W3) or from the comparison
    (W4). The dry run says how many it left out for that reason.
  - **An account that was never compared:** there only the log and the backups since W3 are known. The dry run says so and offers the comparison first.
  - **The hint „Die Regeln haben sich seit dem letzten Nachsortieren geändert“ goes,** and with it what only it needs. The fingerprint stays in the `sortmap`, whose format does
    not change.
  - **Texts** that send people to re-sorting: choosing folders for an account (`konten.js`), `docs/program.md`, `docs/backup.md`.
  - Not much code goes away: moving, log and undoing are needed by all of this.

  Done when: in the demo „⋯“ leads to the dry run, it moves a mail that is only in the backup and leaves one that lies on the server, also after a rule changed, and earlier runs
  can still be undone.

  Decided by the owner: **step 2 „Backup sortieren“ of „Ablauf“ goes,** with its tick in the automation. With known mails left alone it had nothing left to do after a backup.

  Decided by the owner afterwards (2026-12-29): **in an account that is not sorted on the server the rules may sort the whole backup,** still by hand under „⋯“. Before that nobody was thought to need this.
  In all other accounts the mailbox decides without exception, so the next backup also takes back what the old step 2 did to the mails of its period.

  Built: `KnownPlaces` in `internal/backup/known.go` and `LoggedMails` in `internal/sorter/correct.go`, described in [`docs/backup.md`](../backup.md) (“Backup nachsortieren”).
  - `StayPut` went: every mail the log names is known now, not only those moved by hand. Where the account is not sorted, `KnownPlaces` goes back to those moved by hand or set aside.
  - `look.unsorted` says that what re-sorting did stays (`resorted`). „Wird nicht sortiert“ of the account decides, not whether step 2 of the automation is ticked.
  - `steps.resort` in `schedule.json` is not read any more; a schedule with only that ticked backs up.
