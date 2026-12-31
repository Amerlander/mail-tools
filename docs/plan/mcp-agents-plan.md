# Plan: MCP server for agents, with toolsets and passkey

As of 2026-12-27: W1, W2 and W3 are built, the plan is complete. Basis: the idea “MCP server for agents, with toolsets and passkey unlock”, with the
code read and the libraries and Claude Code's documentation looked up. “Current state” describes the time before W1.

## Goal

AI agents such as Claude Code can use Mail-Tools through MCP: search mails, add rules, sort, prepare drafts and replies. The owner
switches this on and off in the interface, chooses what each agent may do, and decides whether a passkey protects it: for a whole agent,
only for some toolsets, or not at all.

The safety rules stay: dry run, undo, never delete without being asked, passwords only in the vault.

Never offered to agents: sending, deleting from the server, restoring, accounts and passwords, and the settings for agents themselves.

Not part of this plan: that the interface itself asks for the passkey before moving, restoring or deleting (a possible later card, see
“Limit”), and sorting by an AI on its own.

## Limit: what the passkey does not protect

- It guards the MCP tools. It is no wall against an agent that has a shell on this PC, as Claude Code usually does.
- Such an agent can read the backed-up mails in the backup folder as plain files. It can also read the address with the token of the
  interface from `state/mail-tools.json`, and with it do everything the interface can. That is already so today.
- The passkey protects fully against agents that only have MCP. For the others it is a clear rule, not a lock. `docs/program.md` and the page for
  agents say so.

## Current state

- **No MCP, no drafts and no sending.** Mail-Tools runs in the tray at `127.0.0.1:4780`; every request needs the one token of the
  interface (`zugriff` in `internal/server/server.go`).
- **Search** covers the backup, not the live inbox. The backup runs once a day, so new mails can be missing for up to 24 hours. The index
  follows every backup by itself (`internal/server/indexauto.go`).
- **Rules:** own rules can be created, changed, deleted and previewed (`internal/server/regeln.go`).
- **Sorting:** moving works only from a dry run, which is kept in memory for 60 minutes and can be applied once
  (`internal/server/sortjobs.go`). Every run can be undone.
- **Drafts:** restoring already puts mails on the server by IMAP (`appendMail` in `internal/backup/restore.go`). A draft takes the same
  way, into the drafts folder.
- **Vault:** Windows Hello asks once per start. Its dialog only comes to the front when its window does.
- **Notifications** come from the tray symbol (`Tray.Melde`). A click on any of them opens the start page.
- **Mailbird** has
  [its own MCP server](https://nextsupport.getmailbird.com/hc/en-us/articles/40033560742167-Connect-Claude-ChatGPT-and-OpenClaw-to-Mailbird-Next-MCP-Server-Setup)
  that reads mails and drafts replies. It could not be reached when this was looked into, so how it protects access is unknown. It
  overlaps on drafts; there was no sign of rules or sorting.

## Decisions

### Toolsets and protection

| Toolset | Tools | Unlocked together | Default |
|---|---|---|---|
| Search and read | search, read a mail, list folders and accounts, list and preview rules, dry run, fetch new mails (a backup without deleting) | reading | passkey, then free for 1 hour |
| Drafts | new draft, reply as draft | reading | passkey, then free for 1 hour |
| Rules | create, change, delete own rules | changes | passkey, then free for 1 hour |
| Sort | move the mails of a dry run, undo a run | changes | passkey, then free for 1 hour |

- **Since then: listing the accounts never asks** (`list_accounts`), so that an agent can choose where to search before it asks for anything.
- **The default is the owner's choice,** for reading as well as for changes. Asking every time was the alternative for changes: more
  control, more requests. It can still be set.
- **Each toolset is set per agent** to *off*, *no passkey*, *passkey for a while* (15 minutes, 1 hour, 4 hours, until Mail-Tools closes) or
  *passkey every time*.
- **Since then: one choice instead of four levels** (`docs/program.md` “Agents”). „Nur lesen“, „Vorschlagen“ (recommended, now the default: each change is approved on its own)
  and „Eine Stunde frei arbeiten“; the levels are folded under „Im Einzelnen“. In „Eine Stunde frei arbeiten“ one approval opens reading and changes together,
  which the next point rules out for levels set one by one: the owner chooses it knowingly, it needs the passkey, and the approval page names all that it opens.
- **Two separate unlocks per agent,** one for reading and drafts, one for changes. Otherwise a passkey given for a search would also allow
  an hour of moving mails. The first change therefore asks again and shows its content.
- **Since then: an unlock is for the mailboxes of the request,** no longer for all of the agent (`docs/program.md` “Agents”). The page offers no choice between these and all (owner).
- **Different times within one unlock:** each toolset counts its own time from the approval. A toolset set to *every time* neither opens
  the others nor is opened by them. The approval page names what it opens and for how long.
- **Without a passkey:** none has to be set up (owner). A switch per agent, „Ohne Passkey“, turns it off for all its toolsets. The page
  then says plainly that this agent works without asking. An agent with a passkey level needs one that is set up: adding the agent leads
  there, and while there is none its calls are refused, never let through.
- **Loosening needs the passkey** once one is set up: adding an agent, giving it more accounts, lowering a level, turning the passkey off,
  adding or removing a passkey. The server checks this, not only the page.
- **Lost passkey:** passkeys are in a file of their own in the data folder, `passkeys.json`. Deleting it resets them; the `docs/program.md` says how.
  The agents stay in `agents.json` with their levels.

### Agents

- **Each agent has its own access** with name, toolsets and accounts. The page shows the finished `claude mcp add …` command once; the
  file keeps only a hash of the token. Removing the agent cuts it off at once.
- **An agent's access never opens the interface,** and the token of the interface does not open the MCP address.
- **Off by default.** The switch is under „Einstellungen › Agenten“ (since 2026-12-27 „Einstellungen › Programm“), and the tray menu has it too. Switching off ends all unlocks and open
  requests, and so does a restart. Switching on asks for nothing: it only brings back what the owner had set.
- **Accounts:** an agent sees only its accounts, everywhere: search, folders, rules, dry runs, runs. A rule for all accounts can only be
  made or changed by an agent that has all accounts.
- **Spam and trash stay out** of what agents see. The dry run may still say that a mail in the inbox would go to spam.
- **Mail text is marked as foreign content,** because a mail can contain instructions meant for the agent. Attachments: name, type and size
  only.
- **What an agent reads goes to its AI provider.** The page says so when an agent is added. The [overhaul plan](overhaul-plan.md) ruled
  this out for automatic sorting; here the owner allows it per agent and account.

### Approval

- **Approval page in the browser.** It shows exactly what the agent wants (the rule with its matches, the mails to move, the draft) and
  then asks for the passkey. It works with Windows Hello, phone or security key. Mail-Tools checks the signature itself, so an agent
  cannot fake a click.
- Rejected: the Windows Hello dialog directly. It would reuse code that exists, but can end up hidden behind other windows and says little
  about what is being approved.
- **Since 2026-12-29:** agents know their accounts, what each is for and a note of the owner before the first call, give a reason with each call, and get a note when the owner declines; the
  notification stays until it is answered (`docs/program.md` “Agents”). Before, an agent sent eleven searches for mails of a club that has a mailbox of its own, and nobody saw the five seconds of the notification.
- **Three answers:** „Mit Passkey freigeben“ opens the unlock, „Nur dieses Mal“ approves this one request (passkey too), „Ablehnen“.
- **If the owner is away:** a Windows notification and one page collect all requests. A call waits about 3 minutes, then tells the agent
  to come back later. An approval given after that stays valid for 15 minutes for exactly that request; the free time starts at the
  approval. The same request again joins the open one instead of making a second.
- **Changes stay visible during the free time:** each saved rule and each move gives a Windows notification and an entry in the log, from
  where the rule can be deleted or the run undone. The same goes without a passkey. Moving always needs a dry run first.
- **Log:** every call with time, agent, tool and how it was approved, on the page for agents, without mail text.
- The sketch the owner chose from, as a starting point; W1 settles the details in its demo:
  - *Agenten*: the switch on top; then a block per agent with name, accounts, „Lesen frei bis 15:40 · Jetzt sperren“, one row per toolset
    with its level to choose, or „Ohne Passkey“ with the amber note „Dieser Agent arbeitet, ohne dich zu fragen.“; at the end „Agent
    hinzufügen“.
  - *Approval*: „Claude Code fragt“, the title „Neue Regel speichern?“, the rule as a sentence, „Trifft 38 Mails im Archiv, 3 davon
    sortiert bisher eine andere Regel“, example mails, the sentence about what is free for how long, the three buttons.

### Drafts

- **Drafts are never sent.** They land in the account's drafts folder; the owner checks and sends them in Mailbird.
- Plain text, no attachments: an attachment would let an agent take any file from this PC into a mail.
- An agent cannot delete a draft. At first it could not change one either, a better version was a second draft. **Since 2026-12-30** it changes its own as long as the owner has not,
  and the owner brings a draft into another mailbox from the log (`docs/program.md` “Agents”).
- **Since 2026-12-30** a draft is text and HTML: a mail program that edits drafts as HTML made one paragraph of the plain text.

### Technology

- **Inside the running program,** at `/mcp` on the address of Mail-Tools. On and off is a real switch, and agents share the existing locks,
  so nothing sorts twice at once. Mail-Tools has to be running.
- Rejected: a separate process per agent session. It would work without Mail-Tools running, but has no common switch and bypasses the
  locks.
- **MCP library:** the official [`modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk), v1.9.1 (Go 1.25).
- **Passkey library:** [`go-webauthn/webauthn`](https://github.com/go-webauthn/webauthn), pinned to v0.18.0; from v0.18.1 it needs Go 1.26.
  In the browser the built-in WebAuthn functions are enough, no JavaScript dependency.
- The tools call the same functions as the interface, not its HTTP addresses. Where checks still sit in an HTTP handler
  (`sorterRun`, `sorterUndo`, `regelSpeichern`), they move into a function that both use.

## Order

| Package | Size | Needs |
|---|---|---|
| W1 | large | – |
| W2 | medium | W1 |
| W3 | medium | W1 |

W2 before W3: it adds no new way of writing to the mail server, W3 does. Both extend approval page and log, so side by side the one that
lands second merges there.

The open packages of the [overhaul plan](overhaul-plan.md) are independent of this one. Its W10 also adds an entry to the sidebar, and its
W11 changes the move log that W2 reads for its links to runs.

## Workstreams

Each package updates the `docs/program.md`, extends `cmd/demo` so that the new function can be shown without real accounts, and is tested over
the real MCP address with the client of the Go library. The texts of the interface are German.
**Since 2026-12-28** each of them also has its line in English (`docs/program.md` “Languages”).

- [x] **W1:** Access, passkey, search and read. The address `/mcp` with switch, agents, toolsets and levels; „Einstellungen › Agenten“ with
  the log; the switch in the tray menu; setting up the passkey; approval page with notification; the tools of “Search and read”. The other
  toolsets appear on the page only with their packages.
  To try first: a passkey on `http://localhost:4780` with Windows Hello, in the browser the owner uses. Passkeys do not work on the address
  `127.0.0.1`. If that fails, stop and ask the owner before building the rest.
  To solve here:
  - **`localhost`:** the interface opens at `127.0.0.1` today, and its cookie does not count for `localhost`. Simplest is to open
    everything at `localhost` (tray, instance file); the old address goes on working and leads there for the passkey. A browser may try
    `[::1]` first, so Mail-Tools listens there as well, otherwise another program on that port would receive the token.
  - **Other local pages** on `localhost` share the passkey name `localhost`. The server therefore accepts only its own origin including the
    port, and the passkey gets a random user number per data folder: with a fixed one, a demo would replace the owner's real passkey.
  - **Signature:** the challenge belongs to one request and one answer (free time or only this once), counts once and for a short time.
    User verification (PIN, fingerprint, face) is required.
  - **Waiting:** Claude Code gives up on an HTTP server that does not start to answer within 60 seconds or is silent for 5 minutes, and
    moves a call to the background after 2 minutes. So the answer starts at once and progress messages keep it alive. To be tried with
    Claude Code itself, also what it shows when access is off or the agent was removed, and whether it finds back after a restart of
    Mail-Tools.
  - **Accounts, spam and trash** are checked in one place for every tool. Neither the folder counts of a search, which cover all accounts,
    nor the number of hidden spam mails may pass, and reading a mail by its number checks nothing today (`Search.GetMessage`).
  - **Mail numbers** are those of the search index and change when it is rebuilt. What an agent gets must notice that instead of
    leading to another mail.
  - **Dry runs belong to the agent** that made them. The interface shows whose job is running, and an agent gets the usual message when
    something else is.
  - **Vault:** when a call needs the mail server and Windows Hello has not been asked since the start, the dialog would come out of
    nowhere. The notification says so first. In the background with a master password the call fails with a clear message.
  - **Restart by itself:** Mail-Tools changes to a new version when nobody uses the interface, which would end every unlock. Calls and
    open requests count as use (`untaetig` in `internal/server/neustart.go`); a free time alone does not, otherwise the new version would
    never start.
  - **Fetching new mails** waits until the index has them, up to a limit, then says that it is still running. A deletion period can never be
    passed.
  - **Notifications** get a target, so that a click opens the approval page.
  - **The approval page** shows text from agents and mails, always as plain text, never as HTML.
  - Long mails come in parts; Claude Code takes at most 25,000 tokens per answer.

  Done when: Claude Code, added with the shown command, finds and reads a mail in the demo after one passkey approval, goes on without
  asking within the hour, and is refused after „Jetzt sperren“, after switching off and after removing the agent. Tests prove that a wrong
  signature, a used one and one from another port are refused, and that no tool shows another account, spam or trash.

  Found out while building:
  - The passkey on `http://localhost:4780` works in the browser the owner uses, kept in a password manager.
  - A page reached by a redirect from `127.0.0.1` to `localhost` gets no `SameSite=Strict` cookie. Mail-Tools therefore answers that one
    request with a page that loads the start page itself.
  - Claude Code (2.1.358) waits through the approval: progress messages every ten seconds keep the call alive. A removed agent gets 403
    with a message, which Claude Code shows; 401 would make it look for a sign-in by OAuth. Access off is an ordinary tool answer.
  - Calls whose arguments the MCP library refuses by the tool's schema never reach Mail-Tools and are missing in the log.
- [x] **W2:** Rules and sorting. The toolsets “Rules” and “Sort”: create, change and delete own rules, move the mails of a dry run, undo a
  run. The approval page shows the rule as a sentence with its preview, or the mails to move by folder (lists from
  `packages/ui/public/mailliste.js`). Notification and log entry for each change, with „Regel löschen“ or „Lauf rückgängig machen“.
  To solve here:
  - Moving applies exactly the dry run the owner saw. If it has run out by the time of the approval, the agent has to make a new one.
  - Changing or deleting a rule replaces what the owner had written. The log entry keeps the former version, so that it can be brought
    back.
  - The preview is counted for the approval page, not taken from the agent. It covers only the agent's accounts, and warns when a rule would
    take mails out of spam, as the editor does.
  - The run history (`runs.jsonl`) knows interface, tray and schedule as starters; an agent becomes one more, with its name. Older
    versions of the file stay readable.
  - An undo can bring back thousands of mails. The approval page names run, date and number.

  Done when: on the test server an agent makes a rule, sorts by it and undoes the run; the first change asks although reading is free, the
  next one within the hour does not but appears as a notification and in the log; and the rule can be deleted from there.

  Found out while building:
  - Agents that existed before have the two new toolsets off; new ones get the default of one hour.
  - Undoing needs the runs, so “Search and read” has one more tool, `list_runs`. Moves the owner made by hand are not in it.
  - The preview on the approval page also counts the spam folders of the agent's accounts. Otherwise the warning would never appear, because agents do not see
    spam. The agent gets none of it.
  - A change is planned when the agent asks and carried out as planned. If something changed in between, the request is withdrawn and the agent told why.
  - The log keeps changes apart from the other calls, so that a lot of reading does not push out what can still be taken back.
  - A request without details (listing accounts, say) left the approval page empty, since W1. Fixed.
  - Undo finds a mail by its Message-ID; one without it stays where it is. The approval page says how many.
- [x] **W3:** Drafts and replies. The toolset “Drafts”: a new draft or a reply to a mail lands in the drafts folder of the account. The
  approval page shows account, recipients, subject and text. The riskiest package, because it writes to the mail server: it is tried only
  on the test server (`internal/imapx/imaptest`) until the owner releases one real draft per provider (Netcup, Strato, Gmail).
  To solve here:
  - The drafts folder is found by what the server says about it (`\Drafts`), otherwise by its usual names, as the search does
    (`internal/search/folders.go`). If there is none, nothing is written and the message says so.
  - A reply goes to `Reply-To`, otherwise to the sender, and to all only when asked. It carries `In-Reply-To` and `References` so that
    Mailbird shows it in the conversation, and quotes the mail. A mail without a Message-ID gets a reply without them.
  - The name in the sender field: Mail-Tools knows only the address. The newest sent mail of the account can tell it.
  - Line breaks in subject or addresses must not become further header lines; umlauts in name, subject and text have to arrive intact.
  - A connection that breaks off while writing must not lead to a second draft on the next try. If it is unclear whether the draft
    arrived, Mail-Tools looks for its Message-ID.
  - The next backup saves the draft like any other. Whether the finished mail then counts as a second one is to be checked and written down
    in `docs/backup.md`.

  Done when: on the test server a draft and a reply are in the drafts folder with the right recipients and nothing was sent, and after the
  owner's release one real draft per provider opens in Mailbird and can be sent from there.

  Built and tried on the test server. On 2026-12-27 also with real accounts: one draft each at Netcup (folder “Drafts”), Strato (“Drafts”) and
  Gmail (“Entwürfe”). The owner opened all three in Mailbird, sent them and received them.

  Found out while building:
  - “Drafts” is opened by the same passkey as reading (see “Two separate unlocks”). So after a search was approved for an hour, a draft within
    that hour does not ask; it gives a notification and a line in the log. Set to *every time* it asks for each draft.
  - The approval page says when a reply goes to a `Reply-To` that is not the sender, and which addresses of the mail had to be left out.
  - Before a draft is sent to the server, its Message-ID is noted in `drafts.json`, so that looking for it works after a restart too. The same draft
    asked for again within 7 days is not written twice as long as it lies there.
  - Whether the finished mail is a second one in the backup depends on the mail program: `docs/backup.md`, “Drafts”.
  - The log names recipients and subject of a new draft, which the agent wrote; of a reply only account and folder, because the rest comes from the mail.
