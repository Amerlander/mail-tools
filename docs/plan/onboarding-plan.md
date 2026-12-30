# Plan: Onboarding, from an empty program to a tidier inbox

As of 2026-12-27, W1 to W7 are built; the trial with a first person (W6) is open. Basis: the idea “Onboarding: guided first account, first rules and AI agent intro”, with its sketches,
and the code read. Nothing was tried with a new user's mailbox yet.

## Goal

Someone the owner knows gets Mail-Tools and, without help and in one sitting, goes from an empty program to a tidier inbox: account
connected, a look at what is in it, first rules, a first move that can be undone. After that an AI agent can help with the rest.

The owner's own sorting does not change by a single mail.

The safety rules stay: dry run, undo, never delete without being asked, passwords only in the vault.

A public download may follow later, and nothing here should stand in its way. Not part of this plan: a signed exe, an English
interface and sign-in for Microsoft mailboxes. Publishing the source, with a new git history, and updates that arrive by themselves are in
the [release plan](release-plan.md).

**Replaced on 2026-12-28:** there is an English interface (`docs/program.md` “Languages”).

## Current state

- **First start:** the overview says „Noch nicht eingerichtet“ and links to the accounts page: create a vault, fill in a form. Nothing leads
  on from there.
- **The data is beside the exe** (`home.Resolve`). Whoever starts it from the downloads folder gets accounts, vault and backup there.
- **Mail server:** the card “Add account: auto-discover mail server” finds it from the address (`internal/discover`) and says when a
  provider only allows OAuth. Committed on its branch, not on `main` yet.
- **The supplied rules are the owner's.** All 124 are in the exe (`embed.go`) and always on. Personal are not only the obvious files
  (`33-familie`, `35-projekte`, `93-spam-catchall`, everything under `rules/accounts/`): single rules in general files are too, such as in
  `08-phishing`, `10-server`, `30-dev`, `40-konten-dienste`, `90-spam` and `96-spam-inhalt`.
- **Some rules are personal only in effect.** `spam-zufallsadresse-jede-domain` in `90-spam` takes every recipient outside the owner's
  domains for a stranger. With another user that is every mail to them.
- **Folders are fixed:** 22 target folders in `internal/rules/folders.go`, some with the names of the owner's projects and leaked addresses.
  The commands `check`, `sort` and `undo` have the owner's account as their default.
- **An existing folder can stand in** for a target folder, but only through `folderPaths` in `accounts.json`. Re-sorting the backup ignores
  that (`TargetMailbox`), and if such a folder is renamed on the server, every run of the account fails.
- **Several accounts:** the general rules already sort every account into the same folder names. Nothing in the interface says so.
- **To build on:** dry run with the mails behind the numbers, moving with undo, own rules with preview, frequent senders without a rule,
  newsletter senders, restart into another exe. A `rules` folder in the data folder already replaces the built-in rules (`rules.Locate`).
- **AI agents:** nothing of the [MCP plan](mcp-agents-plan.md) is built yet.

## Decisions

### For whom, and how

- **For a few people the owner knows** (owner), who set it up without help.
- **An assistant up to the first move, then a checklist on the overview.** Rejected: a checklist only (sends newcomers across four pages)
  and an assistant only (too long with backup, schedule and agent in it).
- **The path:** a home for the program; connect; first look; suggestions; preview and move; overview with „Nächste Schritte“. It can be left
  at any point and continued from the overview.
  **Replaced on 2026-12-27** by W6 of the [assistant plan](assistant-plan.md): all accounts are connected first, then the user chooses between setting up with AI and by hand.
  The path above is the one by hand.
- **Only for a new installation.** Where accounts exist already, as with the owner, neither assistant nor checklist appears.
- **Works without AI.** Suggestions are worked out on this PC.
- **The interface stays German.**
  **Replaced on 2026-12-28** by an interface in German and English (`docs/program.md` “Languages”). The target folders of a new installation follow the language, too, and since
  2026-12-29 the instructions in its rule folder.

### The owner's rules and those for others

- **One exe for all.** It holds only the general rules and the folders for others. The install step puts the owner's set into the `rules` of their data folder.
  **Replaced on 2026-12-27** by the rule folder with versions in every data folder (W1 of the assistant plan): the owner's set is changed there, and no install step touches it.
  The code of that step was removed on 2026-12-29.
- **The owner's rules, folder names and cases have a repository of their own,** only on the owner's PC (owner), because this repository becomes public.
  Claude goes on maintaining them there. Rejected: a private repository on GitHub, and the program folder without a history.
- **Folder names become data** that comes with the rules, instead of a list in the program.
- **Folders for others,** without numbers in the names. „Aktion“ and „Warten“ are left out because no rule fills them.

| Rule group | Folder | At first |
|---|---|---|
| Newsletters | „Lesen“ | on |
| Orders and invoices | „Bestellungen und Belege“, below it „Rechnungen“ | on |
| Money | „Geld und Verträge“ | on |
| Notifications | „Benachrichtigungen“ | on |
| Spam and fraud | „Spam“ | off, its rules were learned from the owner's mail |

- **A group that is off leaves its mails in the inbox.** Its rules still match, they only move nothing. Otherwise the mails would slide to
  the next rule: with “Spam and fraud” off, a forged bank mail would end up in „Geld und Verträge“. It also keeps the numbers of the groups
  independent of each other, so that ticking one does not change the others.
- **The groups are the same for all accounts** and hold everywhere alike: sorting, schedule, re-sorting the backup, `check`.

### Folders

- **Look first, then suggest the pattern using folders that already exist** (owner). Each suggestion can be changed or left out.
- Rejected: the same pattern for everyone (a second folder system beside an existing one).
- Rules read from the user's own folders are left for later: large, because rules must then be able to point to any folder.
- **Never into the provider's own spam folder** (`\Junk`). Many providers empty it after some weeks, and Mail-Tools never deletes.

### Limits people will meet

- **Microsoft mailboxes** (Outlook.com, Hotmail, Microsoft 365) only allow a sign-in Mail-Tools does not have. The assistant says so right
  after the address is entered, before a password is typed.
- **Gmail** needs an app password. The assistant shows how to get one.
- **Windows may warn** about an unknown program at the first start, because the exe is not signed. The guide shows the way past it.
- **Updates:** installed releases bring themselves up to date ([release plan](release-plan.md)). Whoever has an exe from before there are
  releases downloads the new one and starts it: it finds the one that is there and offers „Aktualisieren“.

### Agent step

- It comes with the MCP access: the finished connect command plus a first prompt.
- Rejected for now: a prompt with a sender list for any chat, with the answer pasted back. It sends senders and subjects to the provider of
  that chat and needs a safe import. Only if MCP takes long.

### Sketches

What the owner saw with the idea, as a starting point; the packages settle the details in their demos, within
[`DESIGN.md`](../../DESIGN.md). The numbers are invented.

- *Connect* (step 1 of 4): „Nichts wird ohne deinen Klick verschoben oder gelöscht.“, address, below it „Mailserver gefunden“, password with
  „Bleibt verschlüsselt auf diesem PC, geschützt mit Windows Hello. Ändern“, one button „Verbinden“.
- *First look* (2 of 4): „4.812 Mails im Posteingang“ as the title, one bar in the folder colours, below it newsletters, orders and
  invoices, notifications and „Bleibt im Posteingang“ with their numbers, then „Nur angesehen, nichts verändert.“
- *Suggestions* (3 of 4): one row per folder with a tick, the name, „neu“ or „dein Ordner“, the number of mails and „anderer Ordner“; spam
  and fraud without a tick and „Erst die Vorschau ansehen“; one button „Vorschau zeigen“.
- *Overview after the first move:* „3.609 Mails sortiert“ with „Ansehen“ and „Rückgängig“, below it „Nächste Schritte“: first account
  (done), back up, sort automatically, second account („Gleiche Ordner, gleiche Regeln“), AI agent.

## Order

| Package | Size | Needs |
|---|---|---|
| W1 | large | – |
| W2 | medium | W1 |
| W3 | small | – |
| W4 | large | W2, W3, the card “Add account: auto-discover mail server” |
| W5 | medium | W4 |
| W6 | medium | W4 |
| W7 | small | W6, W1 and W2 of the [MCP plan](mcp-agents-plan.md) |

W1 and W3 can run side by side, later W5 and W6. The exe goes to the first people once W5 and W6 are done; W7 can follow without holding
that up. The main risk is W1, because it touches the owner's sorting.

W1 and W2 of the MCP plan also show folders and rules. Whichever plan gets there second takes them from the data of W1 here, not from a
fixed list.

## Workstreams

Each package updates the `docs/program.md` and can be shown with `cmd/demo`, without real accounts. The texts of the interface are German.
**Since 2026-12-28** each of them also has its line in English (`docs/program.md` “Languages”).

- [x] **W1:** Rules for others. General and personal rules are separated in the repository, the folder names come as data with the rules,
  and the exe holds only the general part. `-install` puts the owner's complete set into the `rules` of their data folder.
  **Replaced on 2026-12-27:** `-install` replaces only the program (“The owner's rules and those for others” above).
  To solve here:
  - **The order must hold.** The first matching rule wins, and personal rules stand between and inside the general files. Merged, they have
    to come out in the same order as today.
  - **Never the general rules by mistake.** If the owner's `rules` folder is missing or incomplete, the exe must not fall back to the
    general ones: it would sort five accounts into new folders. The install puts the rules in place before the exe, and an installation
    that had a rules folder once stops with a clear message without it.
  - **The running program reads rules afresh at every run.** After an install the old exe works with the new files until it restarts, so
    they stay readable for it, and it never sees a half-copied folder. The rules folder then follows every landing, as the exe does today.
  - **Several folder keys can lead to one folder:** the general rules use `dev`, `server`, `konten` and `community`, others get only
    „Benachrichtigungen“. Lists, the rule editor and „Falscher Ordner“ show folders, each once. Icon and colour come with the folder data;
    `TestOrdnerBilder` checks both sets.
  - **Folder keys written into the program,** such as `spamWerbung` for „Als Spam markieren“ (`internal/server/regeln.go`, `newsletter.js`),
    have to exist in both sets.
  - **Rules personal in effect** are looked for by hand, not only by name: recipients compared with the owner's addresses, people and small
    projects as senders. New rule cases with an invented user of another domain prove that genuine mail to them stays out of spam.
  - **Advertising of genuine shops** (`60-werbung`) is spam for the owner but a newsletter for most others. Proposal: „Lesen“ for others.
  - **The fingerprint of re-sorting** stays the same if possible. If the file names have to change, the owner sees once „Die Regeln haben
    sich seit dem letzten Nachsortieren geändert“; the handover says so.
  - **Working on the owner's rules stays as easy as it is:** `check`, `sort` and the rule cases run against the owner's set at its new place,
    and it is clear there where a new rule belongs. The tests here use the general rules and an invented user.
  - The demo gets the general set, so its mails and its history (`cmd/demo/verlauf.go`) no longer use the owner's projects.

  Done when: all existing rule cases, and a comparison over the backed-up mails before and after (read only), give the same rule and folder
  with the owner's set; and a test that searches the built exe finds no personal name, address or domain, comments in the embedded files
  included.

  Built: a rule set is a folder with `folders.json`, `common/`, `accounts/` and `fixtures.json` (`rules/CLAUDE.md`). `rules/` is the general one, with an
  invented user in its cases; the owner's lies in the folder that `git config mailtools.rules` names. `rules.Install` checks a set, writes
  it with a list of checksums beside the old one and swaps the folder; `rules.Locate` accepts it only as a whole and remembers in
  `rules-folder.json` that this data folder has rules of its own. `cmd/build -install` puts the rules there first, then the exe, and stops where nobody said
  which rules belong to an installation in use. `cmd/rules` checks and installs a set; `check` and `sort` take one with `--rules`. The names that the
  search of the exe looks for are kept with the owner's rules (`embed_test.go`). All 85,540 backed-up mails got the same rule and folder as before, and
  the fingerprint is the same. Personal names in other tests, the docs and the git history are left to the release plan.

  **Replaced on 2026-12-27** by the rule folder with versions (W1 of the assistant plan). `rules.Install`, its list of checksums, `cmd/rules -install` and the part of `cmd/build -install`
  for the rules were removed on 2026-12-29, because nothing used them any more. `git config mailtools.rules` stays: it says where the owner's rules and the list of names lie.
- [x] **W2:** Rule groups to switch on. Every general rule belongs to one of the five groups. „Sortieren › Regeln“ shows them as switches,
  with what each group does in a sentence and the folder it fills. The choice is a file of its own in the data folder.
  To solve here:
  - Dry run and lists say why a mail stays: „Gruppe ausgeschaltet“ instead of “no rule”. Such senders do not count under „Braucht dich“.
  - Switching a group off moves nothing back by itself. The page says how to undo a run.
  - Re-sorting the backup would take the mails of a switched-off group back to the inbox, away from where they are on the server. It leaves
    them where they are.
  - The owner's set has no groups: there everything is on and no switches appear.
  - The choice counts in the fingerprint of re-sorting, and leaves it alone where there are no groups.

  Done when: in the demo a group is switched off, the next dry run leaves exactly its mails in the inbox and changes no other number, and
  the schedule and `check` do the same.

  Built: `folders.json` names the groups and their folders (`rules/CLAUDE.md`), `rule-groups.json` in the data folder holds the choice
  (`internal/rules/groups.go`), `GET` and `PUT /api/regeln/gruppen` read and switch it. W4 can set the groups through the same call. `rules.Source.Load`
  marks the rules that are off, so every run, `check` and the agents go by it. A choice that cannot be read stops sorting, as broken own
  rules do.

  **Since 2026-12-27** `rule-groups.json` lies in the rule folder and has versions like the rules.
- [x] **W3:** A home for the program. Started from the downloads folder, a temporary folder or straight out of a ZIP, a program without data
  offers to move to a folder of its own, copies itself there and goes on from there. „Hier lassen“ is possible.
  To solve here:
  - **Which folder:** proposal `Mail-Tools` in the user's folder, to be changed before moving. Not under a synchronised folder such as
    OneDrive, because the backup can grow to many gigabytes, and not `%LOCALAPPDATA%/Mail-Tools`, which holds files that may be deleted at
    any time.
  - **Finding it again:** an entry in the start menu; the tray symbol alone is gone after the next restart of Windows.
  - If there is a Mail-Tools in that folder already, it is opened, never overwritten together with its data.
  - The step into the new exe uses what the change to a new version does today (`cmd/mail-tools/fassung.go`), so that the open page goes on
    working. The instance file and the start with Windows have to name the new place.
  - An installation with data is never moved.

  Done when: a copy of the exe started from a downloads folder moves on one click, the page goes on by itself, the start menu entry opens it
  after quitting, and nothing but the exe is left in the downloads folder.

  Built (`internal/umzug`, `umzug.js`): the question comes before anything else is loaded, so nothing is written into the old folder. W4 follows
  after it. The choice is noted in `home.json` in the data folder, which also counts as data. Synchronised folders are those
  registered with Windows (`SyncRootManager`) and the usual names. A second start of the download leads to the place in the start menu entry;
  a newer download can take the place of the program there. Demo: `go run ./cmd/demo --umzug`, `--download neuer`.
- [x] **W4:** Assistant up to the first move: connect, first look, suggestions, preview, move, with „Rückgängig“ in plain sight. The
  suggestions are the rule groups with their folders and the number of mails each would move. A folder with the same name is used already;
  choosing another one comes with W5. The demo can start empty, with a mailbox full enough for the first look.
  To solve here:
  - **Windows Hello:** creating a vault today replaces the key `mail-core` of the same Windows user (`ReplaceExisting` in `hello-key.ps1`).
    A second installation on one PC would make the first vault unreadable, the owner's too when trying this out. Each new vault gets a key
    name of its own; the name is in `vault.json` already.
  - **Vault along the way:** with Windows Hello, or the Windows account where Hello is not set up, found out before the password is asked
    for. „Ändern“ also offers the master password. If the user cancels the Hello dialog, the page says how to go on.
  - **A failed connection leaves nothing behind:** no account without a working password. The message tells a wrong password from a provider
    that wants an app password or IMAP switched on first.
  - **The whole inbox:** new accounts sort only mails from 2026-01-01 on (`accounts.Add`), a dry run moves at most 5,000 mails and reads the
    text of at most 5,000. First look, suggestions and move have to speak of the same mails, and a larger inbox must come to an end without
    the user starting again and again.
  - **First look:** numbers per group, who writes most, which folders exist. It reads only and leaves every mail unread. A large inbox takes
    time: progress is shown, and it can be cancelled.
  - **Spam:** if „Spam“ is the provider's own folder on this account, the group needs another one (see “Folders”).
  - **Leaving and coming back:** the overview offers „Einrichtung fortsetzen“. A dry run ends after 60 minutes or with the program; then the
    assistant counts again and keeps the ticks.
  - **Nothing to sort:** an empty or already tidy inbox gets a sentence of its own and goes straight to the overview.

  Done when: in the demo that starts empty, someone goes from the first page to sorted mails and undoes them again without leaving the
  assistant; the same with leaving after every step and coming back; and an Outlook address, a wrong password and a missing Windows Hello
  each lead to a page that says what to do.
  Built (`internal/server/einrichtung.go`, `einrichtung.js`; `docs/program.md` “Interface”): one dry run over the whole inbox stands behind all steps,
  with every group on; the ticks only filter it, so ticking needs no new count. State is in `setup.json`, the ticks in `rule-groups.json`. What providers
  want is in `internal/provider`. Where „Spam“ is the provider's own folder, the group goes to „Spam-Verdacht“ (`notJunk` in `folders.json`).
  Demo: `go run ./cmd/demo --leer`. Not tried: the real Windows Hello dialog with a key name of its own, and a real mailbox of a new user.
  For W5: the assistant takes the folder of a target from `sorter.ResolveFolders` and shows it as „neu“ or „dein Ordner“, so a path in `folderPaths`
  already counts there; like those paths, „Spam-Verdacht“ is not known to re-sorting the backup yet.
  For W6: a broken-off move offers „Den Rest sortieren“ in the assistant. „Ansehen“ and „Rückgängig“ are on its last page; the overview
  shows only the ordinary list of runs so far.
- [x] **W5:** Suggestions that use existing folders. Folders of the account that fit are suggested with „dein Ordner“, and „anderer Ordner“
  lets the user pick any other or a new one. The same choice is later under „Einstellungen › Konten“, for every account.
  To solve here:
  - **What fits:** by name, with a list of usual names per target („Newsletter“, „Rechnungen“, „Invoices“, „Bank“ …), also below other
    folders. In doubt a new folder is suggested. Sent, drafts, trash, spam and archive never are.
  - **The backup follows:** re-sorting and „Falscher Ordner“ use the chosen folder too. Until now they ignore `folderPaths`
    (`docs/backup.md`). The owner's accounts have to be checked first: a path set there would move mails in the backup.
  - **A folder that is gone or renamed** no longer stops every run with a message about `accounts.json`: the overview names it and leads to
    the choice. Until then nothing is sorted into it.
  - A folder that already holds mails: its mails stay untouched, and undo takes back only what Mail-Tools moved there.
  - Two targets may lead to the same folder. Numbers and lists then show it once.

  Done when: in the demo an account with a folder „Rechnungen“ of its own gets it suggested, the mails go there on the server, and
  re-sorting the backup puts them into the same folder.

  Built (`internal/server/kontoordner.go`, `ordnerwahl.js`, `sorter.Suggest`; `docs/program.md` “Konten” and “Interface”): the names are data, `usual` in
  `folders.json`; if two folders fit, neither is suggested. The assistant writes what it suggests into `folderPaths` at the count, so everything goes by
  one place; an existing account only gets it offered in the dialog. `newFolders` in `accounts.json` tells a folder still to be created from one that is gone
  (`folders-gone.json`). „Spam-Verdacht“ is written down as well, so re-sorting knows it for accounts from the assistant.
  The owner's accounts had no path in `folderPaths` (checked 2026-12-27), so their backup and its fingerprint stay as they were.
- [x] **W6:** „Nächste Schritte“ on the overview, second account, guide. After the first move the overview shows the result with „Ansehen“
  and „Rückgängig“ and the open steps: back up, sort automatically, second account. Each leads to its page and is ticked off by what is
  really set up, not by a click; the list can be closed. A second account goes through the same assistant with the groups and folder names
  chosen already. `cmd/build` makes what is handed on: the exe with a short German guide.
  To solve here:
  - Today a new account is a problem at once („Noch nie gesichert“). As long as the step is open, it is a step and no alarm.
  - Before the first backup: where it goes and how much space is free there. Nothing is deleted from the server.
  - Sorting automatically needs a running program, so the step also offers „Mit Windows starten“. With a master password it says that runs
    in the background cannot open the vault.
  - The guide: how to get past the Windows warning, app password for Gmail, where the data is, how to update, how to undo a move, how to
    remove Mail-Tools. Short, with pictures from the demo.

  Done when: in the demo the steps tick themselves off, a second account is sorted into the same folders, and somebody who has not seen
  Mail-Tools gets from the handed-on package to sorted mails with the guide alone. The last one is the owner's to try with the first person.

  Built (`internal/server/schritte.go`, `uebersicht.js`; `docs/program.md` “Interface”, “Startbare Datei”): the list is part of `GET /api/uebersicht` (`next`) and computed from
  backups, schedule, start with Windows and accounts on every call; `setup.json` only knows the accounts that went through the assistant and whether the list is closed.
  Undone from the overview, an account can go through the assistant again. The schedule leaves an account alone until the assistant has moved its mails, otherwise it would
  sort without a preview. After it has, switching the schedule on asks whether it is to sort the mailbox too, since 2026-12-29 (`docs/program.md` “The question after the setup”).
  `cmd/build -package` makes the ZIP; the guide is `docs/guide/anleitung.html`, in English `guide.html`. Smart App Control lets nobody past an
  unsigned program, the guide says so. **Still open:** the trial with the first person.
  For W7: a step is an entry in `liste` in `zeigeSchritte` and a field in `naechsteSchritte`.
- [x] **W7:** Agent step. „Einen KI-Agenten helfen lassen“ in „Nächste Schritte“ leads to „Einstellungen › Agenten“ (since 2026-12-27 „Einstellungen › Programm“) and there shows the
  finished connect command and a first prompt to copy, with the number of mails left in the inbox. The prompt, in German: “Look at the
  senders in my inbox that have no rule. Suggest at most ten rules, show me the preview of each and ask before saving. Do not move
  anything.”
  To solve here:
  - Before the command it says what an agent is, that what it reads goes to its AI provider, and that everything works without one.
  - For this step the agent needs only “Search and read” and “Rules”. “Sort” stays off, so that “Do not move anything” does not depend on
    the prompt. (Since then the step uses „Vorschlagen“ like the page: moving is possible, but each move needs an approval of its own.)
  - The prompt has to work with the tools of the MCP plan as they are then: whether an agent can get the senders without a rule in one call
    is to be checked with Claude Code.

  Done when: in the demo Claude Code, connected with the shown command, answers the prompt with rules and previews, saves one after the
  approval, and no mail has moved.

  Built (`agentschritt.js`, `agentSchritt` in `internal/server/schritte.go`, `toolOhneRegel` in `mcptools.go`; `docs/program.md` “Interface”, “Agents”).
  Found out while building:
  - With the tools of the MCP plan an agent could not get the senders without a rule in one call. Claude Code read the whole inbox page by page (nine
    calls for 408 mails) and all rules, and still suggested rules for mails that stay only because their group is switched off. The new tool
    `senders_without_rule` answers from one dry run; the same prompt then needs 9 turns instead of 28.
  - A rule is tried out on the backup, so the step comes after the first backup and says so.
  - The number of mails left is that of the backup, with its time, so that opening the page never asks for the vault.
  - The command with its token is shown once. Whoever loses it before using it gets a new one in the step.

  Changed on 2026-12-29: the step is „Posteingang ansehen lassen“ now and leads to the built-in assistant, which does the same without a command and a passkey. Connecting an agent
  stays under „Einstellungen › Programm“, linked from the step (`docs/program.md` “Interface”).
