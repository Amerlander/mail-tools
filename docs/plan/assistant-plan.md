# Plan: Rules that belong to the user, and an AI assistant that adapts them

As of 2026-12-28: W1 to W10 are built. Basis: the idea “Local LLM in the app: chat and ready-made actions for folders and rules” with its sketches and trials, and the
code read at `22f113e`. Folder names below `<data folder>` and everything under “To solve here” are proposals; the package that builds it may find a better way.

## Goal

Every user starts with strong rules that are entirely theirs, and an AI assistant in Mail-Tools adapts them. They connect their accounts, the assistant works out
folders and rules for all of them together, tests them and asks its questions. They check the proposal, change it and approve it, without a terminal.

Without AI everything goes on working as it does today.

The safety rules stay: dry run, undo, never delete without being asked, passwords only in the vault. The owner's sorting does not change by a single mail when their
rules move.

Not part of this plan:

- **Ollama** and other models on this computer: a project of its own later.
- **Gemini:** put off.
- **New supplied rules for folders that exist already.** They never arrive by themselves. Built since, without the assistant: a quiet line under „Regeln“ and a draft with them (`docs/program.md` „Newer supplied rules“).
- **Sending mail, or an AI that sorts by itself.** Sorting stays with the rules.

## Current state

This was the state before W1.

- **The supplied rules are fixed in the program** (`embed.go`): 97 rules, many against spam and fraud. Their 535 test cases (`rules/fixtures.json`) are not in it.
  They change with every update.
- **A rule folder in the data folder replaces them as a whole** (`rules.Locate`, `internal/rules/locate.go`). An installed one has a `manifest.json`; whoever edits a
  file there stops the sorting. Nothing creates such a folder for a user, and it has no versions.
- **Two files lie beside it:** `eigene-regeln.json` (rules made in the interface) and `rule-groups.json` (the switches of the groups).
- **„Sortieren › Regeln“** changes only own rules, and only those with simple conditions (`Rule.Simple`). The supplied ones can be read, not changed; the only switch
  is the one for a whole group.
- **The owner's instance:** 131 rules in a Git repository of their own, the folder that `git config mailtools.rules` names. A hook there copies every commit on `main` to
  the data folder of that instance, and `cmd/build -install` does the same after a landing here.
- **To build on:** `rules.Check` (loads, house style, cases), dry run with the mails behind the numbers, undo, preview of a rule, the assistant for new users (one
  account after the other, `internal/server/einrichtung.go`), folder suggestions per account (`sorter.Suggest`), the MCP tools for agents
  (`internal/server/mcptools.go`), among them `senders_without_rule`.
- **Missing:** creating the folder and keeping its versions, a dry run with rules that do not apply yet, starting a model, the pages for all this.
- The agent step (W7 of the [onboarding plan](onboarding-plan.md)) changes the same files and is on `main` already.

## Trials

On 2026-12-27, with invented mails, Claude Code and Sonnet:

- **Suggesting rules:** 28 seconds for 3 usable rules. Through the API that would cost $0.20.
- **Editing the rule set:** 30 seconds for 2 new folders, 2 rules and 6 cases, $0.32. The check of Mail-Tools passed afterwards with all 403 cases.
- With a subscription this counts against its limit. **Several full mailboxes need clearly more; that is not measured.**
- **Closed off:** no shell, and a file outside the folder stayed out of reach. Started with
  `claude -p --restricted --tools "Read,Edit,Write,Glob,Grep" --strict-mcp-config --setting-sources ""`. Tools of Mail-Tools were not part of the trial.
- **With W4** (Claude Code 2.1.358, Sonnet, `cmd/demo --claude`), „Posteingang ansehen“ and one answer to its questions; tokens as new + cached + written:

  | Mailbox | First run | After the answer | Through the API |
  |---|---|---|---|
  | Demo, 85 mails in two accounts | 22 s, 14,000 + 50,000 + 2,900 | 19 s, 4,500 + 44,000 + 2,400 | $0.14 |
  | 12,000 more mails of about 1,300 senders (`--voll 12000`) | 64 s, 18,800 + 78,000 + 4,400 | 62 s, 8,100 + 79,000 + 3,000 | $0.20 |
  | Demo, „Ordner vorschlagen“ (101 mails, W9) | 35 s, 17,000 + 31,000 + 4,600 | – | – |
  | Demo, a page about that proposal (W9) | 25 s, 7,100 + 10,800 + 3,400 | – | – |

  So the size of the mailbox hardly matters, because the assistant gets sums per sender, 80 of them at a time. All drafts passed the check, and one was taken over without a mail moved.
- **The tools of Mail-Tools work with `--restricted` and `--strict-mcp-config`,** also when a conversation goes on. The attempts to break out (`TestRealClaude`) were refused: files outside to
  read, search and write, a shell, the web, another MCP server and a hook in the folder.
- **Codex:** web search and connected apps stayed open. That has to be closed before Codex is offered. **Closed since W10:** with Codex CLI 0.170.0 everything `TestRealCodex` tries is refused, and it gets no
  tool of its own.
- **With W10** (Codex CLI 0.170.0, GPT-6-Luna thinking “high”, `cmd/demo --codex`, 2026-12-28, on a busy computer); tokens as new + cached + written:

  | Mailbox | First run | After the answer |
  |---|---|---|
  | Demo, „Posteingang ansehen“ | 47 s, 5,500 + 12,700 + 700 | 113 s, 9,300 + 98,000 + 3,300 |
  | Demo, „Ordner vorschlagen“ | 152 s, 9,200 + 88,000 + 2,000 | – |
  | Demo, a page about that proposal | 52 s, 3,800 + 2,000 + 1,700 | – |

  With the instructions of W4 as they are, „Posteingang ansehen“ mostly suggested nothing: five of seven runs, also with a longer time to think and with a mere encouragement. Since it gets steps to
  go through (`auftragMut`), it asked in all eight runs, once or twice, and every draft with rules that was looked at (five) passed the check. Drafts of „Neu einrichten“ and „Ordner vorschlagen“ passed it, too, and were taken over.
- **Git without Git installed:** `go-git` creates a repository with two versions in 0.2 seconds, ordinary Git reads the folder without an error. The program file
  grows by a few MB.

## Decisions

### The rules belong to the user

- **A folder of their own from the start** (owner): `<data folder>/rules`, filled once with the supplied rules, folders, kinds of mail and cases. From then on
  every rule can be looked at, changed, switched off and deleted, the supplied ones too: on the page „Regeln“, with the assistant or in the files.
- **Updates never touch it** (owner). An update replaces the program only.
- **Everything in one place:** the own rules and the switches of the groups move into the folder. It also holds instructions on the format, so that anybody can look
  after it by hand or with an AI agent of their own.
- **Versions, in Git** (owner): every change taken over is a commit with date and reason, such as „Neue Regel: Töpferhof“. The page shows the history and brings back any
  version. Mail-Tools brings Git along (`go-git`), so nothing has to be installed. Nothing is uploaded anywhere.
- **Only what was checked applies.** Sorting goes by the last version taken over, never by the files as they lie there. Whoever edits files sees „Änderungen prüfen und
  übernehmen“; a typo never stops the sorting.
- **A commit made with ordinary Git counts too, once it passes the check** (settled while writing this plan). The owner's rules are maintained like that, and
  today a commit there applies by itself as well. One that fails leaves the version before it in force, and the page says what is wrong.
- **The owner's instance is laid out like everybody's** (owner): their rule repository moves with its history to `<data folder>/rules`. Rejected: using it where it is
  (a special case), and going on copying it by hook (two copies that overwrite each other).

### The assistant works on a draft

The draft is a copy of the rule folder. Approving makes it the next version. Until then nothing changes, neither mails nor rules.

1. **Look:** senders, subjects and existing folders of all accounts.
2. **Draft:** folders and rules, entirely new folders too, starting from the supplied ones.
3. **Check:** Mail-Tools runs all cases and a dry run with the draft over all accounts; the assistant improves what comes out.
4. **Conflicts:** similar folders in several accounts („Rechnungen“ and „Invoices“), the same name with different content, spam folders of the provider.
5. **Ask:** a few questions, with answers to click.
6. **Overview:** folders, rules, numbers and example mails per account. The user changes things there or writes what should be different.
7. **Approve:** first take over the rules, then move the mails, each with a click of the user. What was moved can be taken back.

- **Its scope is setting up and configuring,** with more power than the tools for agents: it may write any rule, folder and case. The user checks, steers and approves.
- **It has a page of its own, „Assistent“** (owner), and one button each on „Probelauf“ and „Regeln“. Rejected: a side panel, and buttons only.
  „Probelauf“ is step 3 of „Ablauf“ since 2026-12-28.
- **Claude Code first, then Codex** (owner). Everybody uses their own installation with their own sign-in.
- **The overview is a fixed page of Mail-Tools;** the assistant writes the reasons in it. On request it also builds a free HTML page.

### Safety and privacy

- **The assistant reads mail of strangers, so it gets little:** it edits the draft and uses the tools of Mail-Tools. No shell, no other files, no web, no other MCP
  servers. A prepared mail can at worst lead to a bad proposal, which is seen in the overview.
- **No passkey:** the user starts it themselves, and it changes nothing without their approval.
- **Before the start it says** which accounts it sees and where the content goes: „Absender, Betreffs und Ordnernamen gehen an Anthropic.“ Texts of mails only with
  the tick „Darf auch Mailtexte lesen“, which is off at first.
- **Spam rules stay off at first,** as today, until their hits have been seen, because they err more often than the others. The setup shows the hits and suggests switching
  them on.
- **The free HTML page** is made on a click only, with the numbers of the dry run, and is sealed off: no scripts, no internet. Approving is possible on the fixed page only.
- **From Obeya,** the owner's program for directing agents, come the way of operating it and the experience with starting such programs, not the code (TypeScript).

### Sketches

What the owner saw with the idea, as a starting point; the packages settle the details in their demos, within [`DESIGN.md`](../../DESIGN.md). Names and numbers are
invented.

- *Regeln:* „Dein Ordner: Mail-Tools / rules · 91 Regeln“. Above the list, when files were edited: „2 Dateien wurden von Hand geändert“, „Sortiert wird bis dahin nach der
  letzten Version.“, button „Prüfen und übernehmen“. A row per rule, „**Gefälschte Paketmeldung** → Spam“ with „Mitgeliefert · an · Bearbeiten“ or „Von dir · an ·
  Bearbeiten“. Below, „Verlauf“: „Heute · Neue Regel: Töpferhof“, „Gestern · Vorschlag des Assistenten“ with „Zurückholen“, „20.12. · Mitgelieferte Regeln“ with
  „Zurückholen“.
- *After connecting:* „3 Konten verbunden“, a row per account with its number of mails. Then a card „KI einrichten lassen“ with „Claude Code schlägt Ordner und Regeln für alle
  Konten vor. Du prüfst alles, bevor etwas passiert.“, the tick for mail texts, button „Vorschlag erstellen“ and the sentence on what goes to Anthropic. Below it, quieter,
  „Selbst einrichten“.
- *Overview:* „Dein Vorschlag“, „5.940 von 7.582 Mails bekämen einen Ordner. Noch ist nichts verschoben.“ A row per folder: „**Rechnungen** · 412 Mails“ with „Dein Ordner in
  „Arbeit“, neu in „Privat““, „**Töpferhof** · 86 Mails“ with „Neu, für Kurse und Brenntermine“. A question with buttons: „„Invoices“ und „Rechnungen“ zusammenlegen?“, „Ja, in
  „Rechnungen““, „Getrennt lassen“. A field „Was soll anders sein? …“ and the button „Regeln übernehmen“.
- *Assistent:* „Claude Code · alle Konten“, then „Posteingang ansehen“ (Regeln für das, was liegen bleibt), „Regeln optimieren“ (Ohne Treffer, doppelt oder oft korrigiert),
  „Ordner vorschlagen“ (Für Themen, die nirgends passen), „Neu einrichten“ (Alle Konten noch einmal von vorn), and a field „Oder schreib, was du möchtest …“.

## Risks

- **The move:** W1 touches which rules apply. Hence the comparison over all backed-up mails before the owner's instance is switched over.
- **Rules grow old:** without updates the spam rules stay as they were on the day of the setup. „Regeln optimieren“ catches part of that, later the button for new rules.
- **Other people's use of Claude Code and Codex:** a public version offers the assistant as it is, with the user's own program and sign-in (owner, 2026-12-29).
- **Consumption:** a large mailbox can use up the limit of a subscription in the middle of the work. A broken-off run must lose nothing.

## Order

| Package | Needs | Agent work, estimated |
|---|---|---|
| W1 | – | 35–50 min |
| W2 | W1 | 30–40 min |
| W3 | W1 | 25–35 min |
| W4 | W3 | 35–45 min |
| W5 | W4 | 30–40 min |
| W6 | W5 | 25–35 min |
| W7 | W5 | 20–30 min |
| W8 | – | 20–30 min |
| W9 | W5 | 10–20 min |
| W10 | W4 | 20–30 min |

Together about 4 to 6 hours, plus the owner's approvals. W1 and W2 are useful without AI, too. The goal for new users is reached with W6.

W8 can run at any time, but should land before W1 or W6 reaches other people: a folder that has been created gets no new supplied rules afterwards. W2 and W3 can run side by
side; both change `regeln.js`.

## Workstreams

Each package updates the `docs/program.md` and can be shown with `cmd/demo`, without real accounts and, from W4 on, also without a real model. The texts of the interface are German.
**Since 2026-12-28** each of them also has its line in English (`docs/program.md` “Languages”).

- [x] **W1:** The user's rule folder. Mail-Tools creates `<data folder>/rules` with the supplied rules and cases, keeps versions and can bring one back; the owner's
  instance moves there. „Regeln“ gets the notice on edited files with „Prüfen und übernehmen“ and a plain list of versions with „Zurückholen“; the finished page is W2.
  To solve here:
  - **When it is created:** at the first start of a new installation. An existing installation that uses the built-in rules gets it once, at the first start of this
    version, with its own rules and switches moved in. The mails sort the same before and after. If creating it fails halfway, the old state still applies.
  - **The cases have to come along:** `embed.go` leaves out `fixtures.json` on purpose, and `TestEmbeddedRules` checks that. The two schemas and the instructions come too;
    `$schema` in the rule files points outside the folder today.
  - **The instructions** are for users and their agents, in German, without `go run` and without this repository. `mail-tools.exe` needs a command that checks a folder like
    `cmd/rules` does.
    **Since 2026-12-29** an installation in English gets them in English (`GUIDE.md` instead of `ANLEITUNG.md`).
  - **The rules are read from the last version taken over,** not from the files. `rules.Locate` runs at every request, so the read version is kept until another one applies.
    What `manifest.json` did falls away for these folders. If the versions cannot be read, sorting stops with a message, and nothing falls back to the built-in rules.
  - **What stops a change and what does not:** a file that does not load does. Wrong formatting does not, Mail-Tools writes the house style itself. A case that fails is
    shown with the rule that takes the mail now, and the user can take the change over with the case adapted.
  - **Everything that changes rules makes a version:** the rule dialog, „Als Spam markieren“, the switches, the agents (`ApplyOwn`; undoing from their log has to keep
    working). If files were edited meanwhile, such a change takes only itself over, never the unchecked edits.
  - **Bringing back** makes a new version with the old content; the history is never rewritten.
  - **Ordinary Git beside it:** only commits on the branch Mail-Tools created count, line endings are LF whatever `core.autocrlf` says (the fingerprint of re-sorting depends
    on the bytes), and a Git that is busy at that moment holds nothing up. Hooks in the folder are never run by Mail-Tools. The author of its commits is „Mail-Tools“, no
    name or address of the user.
  - **The fingerprint of re-sorting stays the same** although two files move (`RulesFingerprint` in `internal/backup/resort.go` names them).
  - **The list of files that count as data** (`internal/umzug`) and the texts that name the old places.
  - **Later formats:** a folder never gets new files from an update, so every later version of the program must go on reading the rules of today.

  The owner's instance, in this order:
  - **The landing alone changes nothing there.** The new program goes on reading an installed folder with `manifest.json`, and `cmd/build -install` and the hook go on working,
    until it is switched over.
    **Replaced on 2026-12-29:** it has been switched over, so the code for a folder with `manifest.json` and for copying rules with `-install` was removed.
  - In the repository `folders.json`, `kinds.json`, `common/`, `accounts/` and `fixtures.json` move up one level. History and instructions for Claude come along; the instructions
    in `rules/` there are outdated and are merged into those at the top.
  - **Comparison before switching,** read only: every backed-up mail gets the same rule and the same folder as before, and the fingerprint is the same.
  - **Switched over only after the owner's yes.** The old repository stays until the owner deletes it.
  - Afterwards the hook that copies is gone, `cmd/build -install` replaces only the program there, and `mailtools.rules` names the new place. The test for personal names
    (`embed_test.go`) looks for its list beside the rule folder and gets the new path.

  Done when: in the demo a new installation has the folder with a first version; a rule edited in a file applies only after „Prüfen und übernehmen“, a typo there leaves the sorting
  running, and an earlier version comes back with one click; ordinary Git reads the history; and the owner's instance sorts from its own repository, with the comparison
  without a difference.

  Built, as far as the next packages need it: `internal/versions` is the history (go-git's lower layers, no transports), `internal/rules/folder.go` the rule folder: `Create`, `Source.History`,
  `TakeOver`, `BringBack`; every change of the interface goes through `Source.edit`. What applies is the reference `refs/mail-tools/applied`, normally the tip of `main`. It stays behind while a commit made with
  Git does not pass the check. `TakeOver` answers with the cases that would go elsewhere and a token; the same call with the token adapts them. API: `GET /api/regeln/ordner`,
  `POST /api/regeln/ordner/uebernehmen`, `POST /api/regeln/versionen/{id}/zurueckholen` (`internal/server/regelordner.go`), page: `regelordner.js`. „Verlauf“ shows titles only; what a version
  changed is left to W2.
- [x] **W2:** Page „Regeln“. Every rule can be looked at, changed, switched off and deleted, the supplied ones too, and the history shows what changed in each version.
  To solve here:
  - **Rules the dialog cannot express:** most supplied ones have lists, patterns or several signs. They open as text in the format of the files, checked while saving, with the
    sentence and the preview beside it. What the dialog can express stays in the dialog.
  - **Switching off a single rule** needs a key in the format, in loader and schema. Proposal: the rule counts as not there, so a later one may take its mails, and before saving
    the preview says where they would go. The groups stay as they are: a mail of a group that is off stays in the inbox.
  - **Cases** that belong to a changed or deleted rule are adapted or deleted along with it, after showing which.
  - **„Mitgeliefert“, „Mitgeliefert, geändert“ and „Von dir“** come from the first version of the folder (now: from the supplied rules taken over last). The owner's folder has no supplied rules, so there is no such label.
  - **Folders:** a new target folder with name, icon and colour, and what becomes of rules whose folder is deleted. A key is never renamed.
  - The house style of the file and the order of the rules stay when one rule is changed.

  Done when: in the demo a supplied rule with a pattern is changed, another switched off and a third deleted, the dry run shows exactly that, and the history undoes all three.

  Built: `Source.DraftEdit`, `PlanEdit` and `ApplyEdit` (`internal/rules/change.go`) change one rule wherever it stands, `PlanFolder` and `ApplyFolder` (`folderedit.go`) a target folder,
  `Origins` and `ChangesOf` (`compare.go`) say where a rule comes from and what a version changed. `"off": true` is the new key; `Source.Load` leaves such rules out. A change that touches cases
  is answered with them and a token, as in `TakeOver`. The preview of a change compares two rule sets over the backup (`regelWirkung` in `internal/server/regelaendern.go`), which W3 can build on.
  Not possible on the page: a new rule as text, another order of the rules, the kinds of mail; that stays with the files, and the assistant.
- [x] **W3:** Draft. A copy of the rule folder that can be checked, tried in a dry run over all accounts, and taken over or thrown away. Without AI it is of use at once: changes
  made in files get a dry run before they are taken over.
  To solve here:
  - **More than the folder:** which existing folder stands for a target is per account in `accounts.json` (`folderPaths`, `newFolders`). The draft carries its choices along and
    writes them only when it is taken over.
  - **The dry run** takes its rules from the draft, over the whole inbox as the assistant for new users counts (`setupPlan`), and compares with today: newly sorted, goes
    elsewhere, stays. It cannot be applied while the draft is not taken over. Afterwards the same plan can move the mails, if rules and accounts are still the same.
  - **Repeated tries:** what the first pass has read from the server is kept for the next ones, or every improvement reads all accounts anew.
  - **Rules changed meanwhile,** by „Falscher Ordner“, an agent or a second window: the draft knows the version it began with. Nothing of that gets lost when it is taken over, and where
    both changed the same, the page says so.
  - **Taking over is one step:** rules, cases and folder choices together or not at all.
  - A draft survives a restart. There is one at a time. It lies outside `rules`, without the history in it.

  Done when: in the demo a draft with a new folder and a rule shows its numbers for two accounts, thrown away leaves no trace, and taken over is a version, after which the mails
  move and come back with undo.

  Built, as far as the next packages need it: `internal/ruledraft` keeps the draft in `<data folder>/rules-draft` (`rules/` is the copy, `draft.json` the version it began with, the folders
  chosen and what was decided): `Box.Start`, `Open`, `Discard`, `Choose`, `Decide`, `TakeOver`; a journal finishes or undoes a take-over that was cut off. `internal/rules/merge.go` merges by
  entry (rule, folder, group, case). `Draft.Try` gives the changes, conflicts, problems and cases, and `Tried.Source` the merged rules, which the dry run uses. `internal/sorter/kept.go` keeps
  what a pass has read. API (`internal/server/entwurf.go`): `/api/entwurf` (GET state, POST begin, PUT decide, DELETE throw away), `POST …/probelauf`, `GET …/mails`, `POST …/uebernehmen`,
  `POST …/verschieben`; `/api/konten/{name}/ordner?entwurf` chooses folders for it. Page: `entwurf.js`, view `sortieren/entwurf`. The plan holds only mails for which the draft makes a difference;
  what today's rules sort as well comes with the ordinary run. W4 lets the model work in `Draft.Dir`; W5 replaces the list of changes by the overview.
- [x] **W4:** Claude Code, closed off, and the page „Assistent“ with chat and questions. First action: „Posteingang ansehen“, rules for what stays in the inbox. The result is a
  draft; it is checked with what W3 shows, until W5 brings the overview.
  To solve here:
  - **Finding and starting it:** a program started at sign-in may know another `PATH` than the terminal, an installation by npm is a script, and no console window may
    flash up. Not installed, not signed in, too old, limit used up: each gets a sentence on what to do.
  - **The closed start** is that of the trials, in the folder of the draft. If the installed version does not know one of the switches, the assistant does not start. A test tries to
    reach a shell, a file outside, the web and the user's own MCP servers.
  - **The tools of Mail-Tools** come through the MCP server that exists, with an access made for this one run, which ends with it and is no entry under „Agenten“: folders of the
    accounts, senders with their numbers and some subjects, senders without a rule, check, dry run with the draft, ask the user. Reading a mail is only among them with the tick. Not tried
    yet: these tools together with `--restricted` and `--strict-mcp-config`.
  - **Senders in bulk:** the assistant gets sums per sender, not thousands of mails, or a full mailbox does not fit. This is where the consumption is decided; the package measures it with
    a large invented mailbox. What is spam or in the trash stays out, as for agents.
  - **The limits hold on the server side:** which accounts, and whether texts, is checked at every call and not left to the prompt. Subjects and texts are marked as foreign content.
  - **Cases contain invented mails only,** never copies of real ones.
  - **Chat:** progress in plain words, answers to click or to write, „Abbrechen“ ends the program with everything it started. After a restart or a used-up limit the
    conversation goes on where it was; the draft is kept.
  - **The start of the program is behind an interface** with a stand-in for tests and the demo, so that W10 can add Codex.

  Done when: in the demo the stand-in answers on the page, asks a question and leaves a draft; and with the real Claude Code, on the invented mails of the demo, „Posteingang ansehen“
  leads to rules that pass the check and can be taken over, with no mail moved and the attempts to break out refused.

  Built, as far as the next packages need it: `internal/assistant` has the interface `Program` (`Ready`, `Run` with a `Job`, events back), Claude Code behind it (`claude.go`: switches,
  comparison of what it says at its start; `find.go`; `proc_windows.go`: a job object, so that all of it ends together) and the stand-in. W10 adds a second `Program`.
  - **A run per message:** the program ends after each answer and goes on with `--resume`. `ask_user` ends the turn, the answer is the next message. So nothing waits in memory, and a restart
    loses nothing. If the program has forgotten the conversation, a new one gets what was said.
  - **Conversation:** `assistant.json` (`internal/server/assistent.go`), one at a time; accounts and tick hold for all of it. API: `/api/assistent` (GET state, POST begin with `action` or
    `text`, DELETE), `GET …/bereit`, `POST …/nachricht`, `…/weiter`, `…/abbrechen`. A further action is a case in `assistentNeu` and a text in `assistentauftrag.go`. While it works the draft can be
    neither taken over nor thrown away.
  - **Tools** (`assistentwerkzeuge.go`), at `/mcp` with a token for the run: `senders`, `folders`, `add_cases`, `check_draft`, `dry_run`, `dry_run_mails`, `ask_user`, and `read_mails` with the
    tick. A dry run of the assistant covers its accounts only; `partly` in `/api/entwurf` says when that is not all of them.
  - **Page:** `assistent.html`, `assistent.js`. The numbers at the end are those of the dry run. The list of changes on „Regel-Entwurf“ is folded under „Einzelheiten“ since W5.
  - **Open:** a limit that is really used up was only tried with an invented answer of the program.
- [x] **W5:** Overview for checking, changing and approving. A fixed page with folders, rules, numbers and example mails per account; „Regeln übernehmen“, then „Mails verschieben“.
  „Ordner vorschlagen“ and the buttons on „Probelauf“ and „Regeln“ come with it.
  To solve here:
  - **The numbers are those of the dry run,** never of the assistant. It writes only the reasons, which appear as text, not as HTML.
  - **Changing directly:** rename a folder, choose another one per account, take out a folder or a rule. The numbers follow; the assistant learns of it before it goes on.
  - **„Was soll anders sein?“** goes on in the same conversation, and the page shows what the answer changed.
  - **Conflicts between accounts** are found by Mail-Tools and put as questions: similar names, the same name with other content, the provider's spam folder. „Zusammenlegen“ decides where
    sorted mails go from now on; mails that already lie in the other folder stay there.
  - **The spam group** stands apart, off, with its hits and the suggestion to switch it on.
  - Moving is a step of its own, can be left out, and has „Rückgängig“ beside it.

  Done when: in the demo a proposal over two accounts is changed by hand and by a sentence, a question answered, the rules taken over, the mails moved and brought back.

  Built, as far as the next packages need it:
  - **Page:** „Regel-Entwurf“ (`entwurf.js`) is the overview, whether the assistant wrote the draft or a person. `gespraech.js` holds the conversation for it and for „Assistent“.
  - **Numbers:** `GET /api/entwurf` has them in `plan`: `targets` (folder, per account, rules with note), `groups` (off, or were until this draft), `since` (what the last message or change by
    hand made different; the numbers before it are kept in memory only). `internal/server/entwurfsicht.go`. Notes of supplied rules are not shown, they are for whoever maintains them.
  - **By hand:** `POST /api/entwurf/aendern` (`rename`, `folder`, `rule`, `group`) edits the files of the draft with the code of the rules pages (`internal/rules/draftedit.go`), and is refused while
    the assistant works. Each change leaves a note in the draft (`ruledraft.Note`), which goes in front of the next message and is dropped after a run without an error.
  - **Questions:** `entwurffragen.go`, answered with `POST /api/entwurf/frage`. An answer chooses folders per account; if all accounts get one name and the target came with the draft, the
    target is renamed instead. What was answered is remembered with the draft and does not come again.
  - **Actions:** a link `#assistent?was=posteingang|ordner` leads to the button; the run starts only there, where the accounts and what goes to the AI are shown.
  - „Ordner vorschlagen“ went with the real Claude Code, too, while W9 was built: two folders with reasons for the demo mailboxes (Trials).
- [x] **W6:** Setup with AI. The first start connects several accounts one after the other, then asks „KI einrichten lassen“ or „Selbst einrichten“; the latter is what exists today.
  „Neu einrichten“ on the page „Assistent“ starts the same for all accounts later.
  To solve here:
  - `setup.json` knows one account at a time, with its step. Installations in the middle of the assistant when the update comes have to go on.
  - **Without Claude Code** the choice says what is missing and how to get it, and „Selbst einrichten“ stands beside it on an equal footing.
  - **Leaving and coming back** at every point, as today; the schedule sorts no account before its first mails were moved with the user's approval.
  - **„Neu einrichten“** begins with the present rules and says so; starting from the supplied ones is a choice. What the user made themselves is never dropped unasked.
  - The guide (`docs/guide/anleitung.html`) gets the new way, with what goes to Anthropic.

  Done when: in the demo that starts empty, three accounts are connected and set up together with the stand-in, once with AI and once without; and the owner has gone through
  it with a real Claude Code on invented mails.

  Built, as far as the next packages need it:
  - **`setup.json`:** `way` is `choose`, `ai` or `self`; a file without it is from before and goes on by hand. The account whose turn it is stands on top as ever, the others in `waiting`. `taken`: the rules
    of the AI apply, the mails are still to be moved. `GET /api/einrichtung` says with `ai` where that way is (`talk`, `draft`, `move`). An account is done when its first mails were moved, by either way, or when
    nothing is to be sorted; the schedule leaves the others out. If the dry run ran out before moving, or mails were left behind, the rest goes on by hand with the new rules.
  - **First dry run:** nothing has sorted these accounts yet, so “today” counts as sorting nothing there (`first` in `entwurf.go`), and every mail that gets a folder is shown and moved.
  - **The same as by hand:** the first dry run gives each account the folders it has already (`ordnerFuerEntwurf` in `kontoordner.go`, `suggested` in `draft.json`), as choices of the draft that apply when it is
    taken over; so the question about similar names is left for those `sorter.Suggest` is not sure of. A folder of the account's own goes before the names of the account before it, unlike by hand. `newSenders`
    in `/api/entwurf` is the switch for new senders, and `{ "done": true, "all": true }` to `/api/einrichtung` finishes without moving.
  - **Pages:** „Assistent“ and „Regel-Entwurf“ themselves, under a strip with „Selbst einrichten“ and „Später weiter“ (`einrichtung.js`). There is no third page with the same content.
  - **„Neu einrichten“:** action `setup` of `POST /api/assistent`, with `supplied` for a draft that begins with the supplied rules (`internal/rules/supplied.go`, `ruledraft.StartSupplied`): changed and deleted
    supplied ones are as they came, what was added stays. Not possible while there is a draft.
  - **What the model is told:** `auftragEinrichten` in `assistentauftrag.go`: not more than a few folders for all accounts, people stay in the inbox, spam rules stay off and their hits are named.
  - **Demo:** `--leer` with the stand-in, `--claude`, or `--ohne-claude`.
  - **Tried with the real Claude Code** on the three invented accounts (2,125 mails, 2026-12-27): 54 seconds, 15 rounds, about 20,000 new and 4,800 written tokens. It added one rule, put the invoices into the
    folder „Rechnungen“ one account had already, left people in the inbox and named the 93 spam mails. **Open:** a run on real mailboxes, which are far more mixed.
- [x] **W7:** „Regeln optimieren“: rules without hits, rules that say the same, rules that are often corrected.
  To solve here:
  - **The findings come from Mail-Tools:** hits per rule from `moves.jsonl`, corrections (`von-hand` there), rules that never win because an earlier one takes everything. The assistant
    judges them and suggests.
  - **No hits proves little:** a spam rule may be right and quiet. How long the log reaches back is part of the finding, and rules against fraud are not suggested for deletion only because
    of that.
  - The result is a draft with the overview of W5, with the numbers before and after.

  Done when: in the demo a doubled rule, one without hits and one that was corrected several times lead to a proposal that names them with their numbers.

  Built:
  - **Findings** (`internal/server/regelbefund.go`), about the rules that apply today: per rule the mails sorted, the last one, those moved again and where to; an earlier rule with the same
    condition, in whatever order it is written (`Rule.Condition`); for own and added rules without hits for two months, up to 25 mails of the backup that fit and which rule takes them.
    A rule younger than two months, by the versions of the rule folder, counts as too early to tell.
  - **Tools:** `rule_findings` and `delete_rule`. Quiet rules against spam and fraud and supplied rules without hits are only counted. `delete_rule` refuses the former unless an earlier rule says the same
    or the user asked for it, and `check_draft` names those that went by way of the files.
  - **Overview:** `plan.rules` of `GET /api/entwurf` (`entwurfregeln.go`), for every draft that changes or takes out rules of today: their numbers, and of the mails moved by hand how many arrive
    where they are now, today and with the draft. That needs the backup; without a search index the overview has no such number, and a corrected rule that itself stays as it is does not appear.
  - **Limits:** the log knows only what was moved inside Mail-Tools. Rules that go by the text of mails are not tried on the backup, that would take minutes.
  - **Demo:** `--gewachsen`.
  - **Tried with the real Claude Code** on its invented mails (2026-12-27): about 70 seconds, 14 rounds, 14,000 new and 2,300 written tokens. It put a rule for „Rechnung“ with a number before
    the corrected one, took out the doubled one and the one for the market of 2024, named all three with their numbers and left the rest, with the reason. **Open:** a run on real mailboxes.
- [x] **W8:** Better supplied rules. What is general in the owner's rules goes into `rules/` here, with invented cases.
  To solve here:
  - Only what is right for every user (`rules/CLAUDE.md`): shops, services, known spam campaigns. No names, addresses, customers, projects or habits, in notes and cases neither;
    `TestNoPersonalWordsInProgram` has to stay green, and somebody reads through the change for what no list knows.
  - More careful than the owner's: advertising of genuine shops goes to „Lesen“, whatever may matter stays in the inbox.
  - The owner's rules stay as they are.

  Done when: the new rules pass with a genuine and a forged case each, and a list for the owner says what came along and what was left out for which reason.

  Status: done. Seven new rules and nine wider ones, measured with the supplied rules before and after on one backup of 81,000 mails. The list for the owner names their
  own senders and is therefore not in this repository. Three things that came out of it:
  - The strongest sign of the largest campaign is not in the owner's rules at all: how its program writes the Message-ID (`spam-zufallsadresse-message-id`).
  - What the owner tells by the sender alone (hijacked domains, leaked addresses) is told here by the text (`inhalt-potenzpillen`, `inhalt-geldmaschine`), so it helps everybody.
  - Bare brand names are only a sign with a word of the trade: branches, clubs and partner shops rightly write from domains of their own.
- [x] **W9:** Free HTML page on request. A button on the overview has the assistant build a page about the proposal.
  To solve here:
  - Shown in a sandboxed frame with a content policy that allows neither scripts nor any address outside; links do not open. It gets the numbers of the dry run and nothing it could
    approve with.
  - It says how old it is as soon as the proposal has changed.

  Done when: in the demo the page appears on a click, and one with a script, an outside picture and a form does nothing.

  Built, as far as the next packages need it (`internal/server/entwurfseite.go`, `entwurfseite.js`):
  - **A run of its own,** beside the conversation: `Job.NoFiles`, an empty folder, one tool `show_page`, and the numbers in the message. So the draft can be changed meanwhile. The accounts are
    those of the dry run without those the conversation about this draft leaves out.
  - **Sealed twice:** an empty `sandbox` and a policy with `default-src 'none'` and `sandbox`. What they leave open is taken out before (links, `<link>`, `<meta http-equiv>`, animations in an SVG, frames in
    the frame), and every page of Mail-Tools has `frame-src 'self'`, so that no frame can go to an outside address even then.
  - **Its age:** the page remembers rules, folders and numbers it was built from; undoing a change makes it fit again. `page` in `/api/entwurf`.
  - **API:** `/api/entwurf/seite` (GET is one being built, POST build), `POST …/abbrechen`, `GET …/ansicht` (the page itself). Demo: `--fallen`.
- [x] **W10:** Codex as a second model, to be chosen on the page „Assistent“ and in the setup.
  To solve here:
  - **Web search and connected apps have to be off** and proven to be, with the same test as in W4. As long as that does not work, Codex is not offered.
  - The sentence on where the content goes names OpenAI then.

  Done when: the attempts to break out of W4 are refused with Codex too, and „Posteingang ansehen“ leads to a draft that passes the check.

  Built (`internal/assistant/codex.go`, `codexproof.go`, `launch.go`; `internal/server/assistentdateien.go`):
  - **No tool of its own.** Codex reaches files only through a shell, so it gets none. The files of the draft are tools of Mail-Tools for it (`list_files`, `read_file`, `write_file`, `edit_file`,
    `search_files`), confined to the draft. Switching features off is not enough: its catalog of models brings parallel agents, a code mode and patches back, so it runs with a catalog of ours.
  - **Proven, not believed.** Codex does not say what it has. Mail-Tools starts each version once a day against a stand-in for its model on this computer, which gets the list of tools. One too many, and
    Codex is not offered. In a run everything it uses is watched, and anything foreign ends it.
  - **What stays:** the user's own `~/.codex/AGENTS.md` cannot be kept out. It goes to OpenAI, as in all their work with Codex, and Codex is told that it does not count here.
  - **The choice** „Wer dir hilft“ shows only with both installed, on „Assistent“ and in the setup. The sentence on where the content goes follows it. A conversation keeps its program: if that is gone,
    Mail-Tools says so instead of handing the conversation to the other vendor.
  - **More careful than Claude Code.** With the instructions of W4 alone, Codex mostly suggested nothing. It thinks longer now (`codexEffort`) and gets a paragraph of its own (`auftragMut`). The plan of the
    account decides which models it may use; the trials ran with the small one.
