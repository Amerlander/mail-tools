# Plan: a public repository with releases, and updates from them

As of 2027-01-02: the repository, the releases 1.0.0, 1.0.1 and 1.1.0 (the first signed one) and the product page are public. W1 to W5 are done; the owner still tries the update in an account that has never seen Mail-Tools, and announces the page (“Before publishing”). Basis: a look through all files and the whole history of this repository, and
Transcribe, which already updates itself from its releases.

## Goal

Mail-Tools has a public repository on GitHub. A tag there makes a release, and every installed release brings itself up to date from it.
Nothing about the owner, the people they write with or their accounts is in the repository, its history or the program file.

## What the look through the repository found

Before the clean-up, in the old history:

- **No secrets:** no passwords, keys or tokens, no real mails, no account data. The vaults under `internal/vault/testdata` are made up.
- **Personal data in the files:** names and addresses, most of them in `rules/`, the rest in tests, the demo, the defaults of `check`, `sort` and
  `undo`, `CLAUDE.md` and the plan docs.
- **The same in the history,** also in files that are long gone (`packages/`).
- **The program file contains the rules** (`embed.go`), so that a release gives the names away even if the source stays private.

## Decisions

- **One public repository, `Amerlander/mail-tools`,** like Transcribe (owner). Under the owner's own account, since Mail-Tools belongs to
  none of their other products. Rejected: a private repository with a public one for the releases only; a private one, where every update needs a login.
- **Only after a clean-up, with a new history, and with the owner's rules kept elsewhere** (owner). Until then nothing is pushed, not even
  to a private repository: whoever makes that one public later publishes the history with it.
- **Updates install themselves,** unless switched off under „Einstellungen › Über Mail-Tools“ (since 2026-12-27 „Einstellungen › Programm“). That is how a new version has always
  arrived after a landing. Without a click the change waits until nothing runs and nobody uses the page.
- **Builds of one's own never look for updates.** On the owner's computer everything stays as it is: the `post-merge` hook installs every
  landing into the program folder (`git config mailtools.install`). Such a build has no version, so a release never replaces it by itself; only „Aktualisieren“ in
  a newer download does.
- **A program still in the downloads folder waits** with updates until it has moved or the owner chose „Hier lassen“.
- **Windows and the Mac** get releases and updates; Linux is not tried out ([`docs/program.md`](../program.md) „Mac“ for what is special there).
- **The program files are not signed for Windows and macOS.** Windows may warn at the first start, a Mac wants the app to be allowed once in its settings. An
  Apple developer account (about 99 € a year) would end that; the owner decided against it for now, to be looked at again at the first release.
- **Updates are signed with a key of the owner** (owner, 2026-12-30). Up to 1.0.1 the update checked only what GitHub says about a file, so whoever could publish releases there could change every
  installation. Now it takes nothing without a signature over version, file names and check sums (Ed25519, from Go's standard library). The key is in the vault on the owner's computer, not on GitHub; the workflow
  only makes a draft, and `go run ./cmd/release` compares it with a build of one's own, signs and publishes it. A second, spare key is built in as well. How it goes, the backups of the keys, what to do when one is lost and what it does not protect:
  [`docs/program.md`](../program.md) “The signature”. Two-factor sign-in stays necessary, for the first download by hand above all.
  Rejected: signing in the workflow, where the key would be a secret of the account that it is to protect against; one key only, whose loss would mean that everybody has to download by hand.
- **A version for Nextcloud is not planned for now** (assessed on 2026-12-26). Mail-Tools as an app inside Nextcloud would be of medium effort. The assessment is
  not in this repository but beside the bundle with the old history (W4).

- **The licence is MPL 2.0** (owner, 2026-12-29), the Mozilla Public License 2.0. Its unchanged text from mozilla.org is [`LICENSE`](../../LICENSE).
- **A release has every program twice:** bare for the updates, which look for it by name, and as a ZIP with the guide, which the product page links to. For the Mac these are
  `mail-tools-macos.zip` and `Mail-Tools-Mac.zip`.
- **The assistant is offered as it is** (owner, 2026-12-29), with everybody's own, unmodified Claude Code or Codex and their own sign-in there.
- **The notes of a release are in German and English,** both on the release page, whichever language the program speaks. A tag whose text lacks one does not become a release.

## Before publishing

Everything that has to be true before the repository, the product page and the first release are public. Ticked is done, **open** can be done without a decision,
**owner** waits for one. The workstreams below say how.

Repository:

- [x] The owner's rules are elsewhere (W2).
- [x] `LICENSE` with the text of MPL 2.0.
- [x] `check`, `sort` and `undo` have no account of the owner as their default: without `--account` they take the only one that fits, or name the accounts there are.
- [x] No personal names in the files (W3).
- [x] New history, then the public repository (W4).
- [x] Two-factor sign-in is on for the GitHub account, since whoever can publish there decides what new people download, and before W5 could change every installation (owner, 2026-12-30).

Program:

- [x] The backup no longer loads remote images of every mail by itself, only if switched on in the settings. The product page says so under “What goes out”.
- [x] The program names its licence and where its source is, and brings the notices of what comes from others (W4, “Licence”).
- [x] It is decided whether a public version offers the assistant with the user's own sign-in at Claude Code and Codex: it does, as it is (“Decisions”).

Release:

- [x] The package with the guide is part of the release, and the product page links to it.
- [x] Notes in both languages.
- [x] A guide for the Mac, in German and English, in a package with the app. Written from the program and Apple's own pages; nobody has followed it on a Mac yet, which
  the first release built on GitHub makes possible (only that one is sealed).
- [x] The workflow has run on GitHub. The first run stopped at four tests that took the owner's computer for granted (time zone, an autostart entry, long folder names); nothing was published by it.
- [x] No Apple developer account for now (owner, 2026-12-30).
- [ ] **Owner:** 1.0.0 has updated itself on a computer or in an account that has never seen Mail-Tools. Download
  [its package](https://github.com/Amerlander/mail-tools/releases/download/v1.0.0/Mail-Tools.zip), start it and agree to the move into the suggested folder; no mailbox is needed.
  It then fetches the newest release by itself and restarts once the page has been unused for a few minutes. „Einstellungen › Programm“ shows the installed version.

Product page:

- [x] Read once more against the program right before it goes online (2026-12-30): what goes out, the providers, the methods, the number of rules, the check every week and the deletion period are as it says.
- [x] GitHub Pages switched on, after the first release (W4).
- [ ] **Owner:** the page announced.

## Order

W2 before W3, W3 before W4. W1 stands alone.

## Workstreams

- [x] **W1:** Updates and the release workflow. `internal/update` looks at the start and once a day, downloads, checks and replaces the
  file; the restart is the one there was already. Page „Über Mail-Tools“, `cmd/build -version`, `.github/workflows/release.yml`,
  `go run ./cmd/demo --update`. The address is `update.LatestURL`.
  Since 2026-12-29 it also publishes the packages with the guide and takes the notes in both languages (`cmd/build -notes`).
- [x] **W2:** The owner's rules leave the repository. That is W1 of the [onboarding plan](onboarding-plan.md), which has what was built.
  The list of personal words lies beside the owner's rules; `TestNoPersonalWordsInProgram` searches the built program file with it.
- [x] **W3:** Clean up the rest.
  - Tests, demo and examples use invented addresses, people, hosts and projects. Two fixed results of the Node version named a person and a domain
    (`internal/search/testdata/node-functions.json`, `internal/rules/testdata/node-errors.json`): the name was changed in input and result alike, by one letter, so that what
    the search has to find with typing errors stayed the same.
  - `check`, `sort` and `undo` have no account of the owner as their default.
  - Where the owner's program is says `git config mailtools.install`, no longer a file. Docs, `CLAUDE.md` and `.obeya/settings.json` name neither it nor the owner's accounts and other products.
  - **Two searches guard it,** with a list of words outside the repository: `TestNoPersonalWordsInFiles` (every file in Git, and its name) and `TestNoPersonalWordsInProgram`.
    The name of the GitHub account may stand in addresses on GitHub only. Names of shops and public services in the general rules stay.
  - **What no list knows** was looked for once, on 2026-12-30: all addresses, names and subjects of the owner's backup against all files. Found were only automatic senders and standard subjects of
    companies, nobody the owner writes with.
- [x] **W4:** Publish. Every step here is the owner's to approve, since it cannot be taken back.
  - [x] **At a quiet time:** no other card is being worked on, because every branch and workspace hangs on the old history.
  - [x] **Keep the old history:** `git bundle create <outside the repository>/mail-tools-history.bundle --all`, check it with
    `git bundle verify`, keep it with the backups.
  - [x] **New history:** one first commit with the files of `main`, `main` set to it. Then only `main` is pushed. Old branches and tags go from
    the local repository, or somebody pushes them one day. Check with a fresh clone: one commit, and the search of W3 finds nothing.
    The assessment for Nextcloud (“Decisions”), which is only on a branch, is saved as a file beside the bundle.
  - [x] **Licence:** MPL 2.0, [`LICENSE`](../../LICENSE). „Einstellungen › Programm“ names it and links to the source (MPL 2.0, 3.2) and to the notices for what comes from others: all Go modules,
    PDFium with its libraries, the fonts, and the npm packages of which parts were ported (`cmd/notices`, whose test fails when a module is missing).
  - [x] **Repository:** `gh repo create Amerlander/mail-tools --public`, secret scanning with push protection on. The README is for people who want
    to use Mail-Tools, with the download first; the description for whoever works on it is [`docs/program.md`](../program.md).
  - [x] **Landing:** work lands on the local `main` as before (`"land": "main"` in `.obeya/settings.json`; with a repository on GitHub it would otherwise become a pull request), and with `"push": true`
    Obeya then pushes `main`, never forced. The `post-merge` hook goes on installing into the program folder.
  - [x] **Product page:** in the repository's settings, Pages gets "GitHub Actions" as its source; `.github/workflows/pages.yml` then publishes `site/`
    (`docs/program.md` "Product page"). Its download links lead to the newest release, for Windows to the package with the guide, so the page is announced only after the first one.
  - [x] **First release,** then a second one: a downloaded first version has to update itself to the second from the real GitHub. 1.0.0 did so on the owner's computer, in an empty
    folder (2026-12-30): after „Jetzt suchen“ it downloaded and checked 1.0.1, which changes nothing else, restarted, and the open page went on with it.

  Done when: that second step has worked on a computer or in an account that has never seen Mail-Tools. The owner tries that later and closed the workstream without it
  (2026-12-30); until then it is an open point under “Before publishing”.
- [x] **W5:** Signed updates (“Decisions”).
  - [x] The program takes only signed releases (`internal/update/sign.go`), and says why it refuses one. `go run ./cmd/demo --update` shows both.
  - [x] `go run ./cmd/release` and a workflow that only makes a draft. Tried with the published 1.0.1: all six files are the same when built here, the app for the Mac but for its seal.
  - [x] The two keys are made (`go run ./cmd/release keys`) and backed up, and the main one is in the vault (owner, 2026-12-31).
  - [x] **Owner:** the next release is published this way: 1.1.0 (`24c7581`), on 2027-01-01 with `go run ./cmd/release check` and `sign`, signed with the main key. 1.0.0 and 1.0.1 still take it, since its files
    have the same names; from then on every update needs the signature.

  Done when: an installed 1.0.1 has updated itself to the first signed release. It has, on Windows from the public release; so has a test build with a lower version that already checks the signature.
  The update to 1.1.0 was not tried on a Mac.
