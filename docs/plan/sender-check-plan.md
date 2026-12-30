# Plan: Confirm senders at every mail provider

As of 2026-12-27, all of it is built: Mail-Tools learns where a provider puts its note, and wherever none counts it checks new mails itself, and the old ones in the backup once. While setting up and in the list of accounts it says who checks. “Current state” is that of before. Basis: the idea “Confirm senders at every mail provider, and say at setup what the account supports”, with
its measurements and sketches, and the code read. No mailbox at a provider other than Netcup, Strato and Gmail was available.

## Goal

Whether a sender is confirmed (the line „Herkunft“ in the preview, the folder „Unbestätigt“, rules with `origin`) works at every mail provider, not
only at three. While setting up an account, and later in its settings, Mail-Tools says who checks the senders there and what does not work.

Not part of this plan:

- **Checking SPF.** That needs the address of the sending server from the `Received` line, which every provider writes differently. Until then
  a forged address of the owner's own goes unnoticed where the provider leaves no note (see “Limits”).
- **Sending mail,** test mails to oneself included.

## Current state

- **Three providers.** `providerFor` in `internal/search/authnote.go` knows Netcup, Strato and Gmail. At any other server every mail is
  `unchecked`: nothing is set aside (`HasOrigins` even keeps `Service.Senders` from telling who is new), and rules that ask for `confirmed`,
  `unsigned`, `foreign` or `failed` never match.
- **More hangs on the same note:** which PDF attachments are searched (`docs.note` = 1), and the one-click unsubscribing of newsletters
  (`signedUnsub`).
- **Sorting reads only headers** for the origin (`FetchHeads`), and only of mails for which it matters. Checking a signature takes the
  whole mail.
- **The origin is worked out in six places,** always from the header and the server's name: sorting (`plan.go`, `unconfirmed.go`), re-sorting the
  backup and trying out rules (`internal/backup/resort.go`), index (`indexer.go`), preview (`senders.go`), link of a newsletter
  (`newsletters.go`).
- **The assistant knows no origin.** Its count (`setupBlick`) gives the dry run neither a server nor known senders.
- **Notes of other providers** (GMX, Web.de, T-Online, iCloud …) are unknown: no such mailbox is in the backup, and a short web search
  brought no real examples.

## Measurements

On 2026-12-27, read only: 81,352 backed-up mails without sent mail and drafts, DKIM checked with the keys in the DNS of that day.

**Own check of mails whose sender the provider had confirmed:**

| Age of the mail | Mails | own check confirms too |
|---|---|---|
| up to 7 days | 278 | 99.6 % |
| 7 to 14 days | 426 | 99.3 % |
| 14 to 30 days | 990 | 98.7 % |
| 30 to 90 days | 3,542 | 95.2 % |
| 90 days to 1 year | 4,134 | 88 % |
| over 1 year | 31,717 | 63 % |

- In the last 30 days the own check confirmed no sender that the provider had rejected or noted as unconfirmed.
- With old mails it is mostly the key that is missing, withdrawn or replaced. That supports “old and not checkable means `unchecked`”.
- About 8 % of the matching signatures expire within a week.
- Mails have 25 KB on average, 99 % are below 0.9 MB.

**Learning the place of the note:**

- “Every mail carries the note” is not true even at Netcup: in one account only 50 % of the newest 30 mails do. Mails forwarded internally
  and those Netcup's spam filter has repackaged have none in the usual place.
- Counting only mails the server got straight from outside, it is 100 % at Netcup and Strato (867 of 867, the newest of each account).
  At Gmail it is 100 % without this filter.

**What it changes for the owner's accounts:**

- *New mails:* little. In the last year 73 mails outside spam and trash had no note that counts; the own check would confirm 49 of them.
- *Old mails:* 8,561 outside spam and trash are „Nicht geprüft“ today. 2,586 of them could still be confirmed on 2026-12-27, fewer as
  time goes on.

## Decisions

### Who checks

- **The provider's note first, else Mail-Tools itself** (owner), for old and new mails alike.
- **Netcup, Strato and Gmail** stay as they are, with their rules in `authnote.go`.
- **For all others the place of the note is learned** from the mails in the mailbox. No test mails while setting up (owner).
- **Where no note counts, Mail-Tools checks the DKIM signature** if the mail is new, and keeps the result (owner). The DNS queries this
  takes are fine, without a switch (owner).
- Rejected: test mails to oneself. Such mails are often not checked at all, a forged one would have to come from a foreign server, and
  Mail-Tools would have to learn to send.
- Rejected as the main way: entering more providers by hand, because each needs real mails. It remains the way out where learning fails.

### Learned note

A place counts only if all of this holds:

- **It stands where only the provider writes:** above the topmost `Received` line or directly below it. Directly below, the name in the note has
  to fit the server of that line. Providers with an internal line on top (like Gmail) need a variant of their own.
- **Practically all mails delivered straight from outside carry it,** at least 20 mails from 8 domains (starting values, estimated).
  Spam and trash do not count.
- **It agrees with the own check** of new mails. A forgery would thus need valid signatures of many foreign domains.
- **Only from the day on since when it is there without a gap.** At Netcup it was often missing until March 2021.

### Own check

- **New means up to 14 days** after delivery, measured by the provider's line, not by the sender's date. Only then may the result be „nicht
  bestätigt“. A valid signature confirms at any age.
- **Old mails without a note:** a missing key or a failed check means `unchecked`, never `unconfirmed` (owner).
- **Never `failed`** („Prüfung fehlgeschlagen“). That sets mails aside before the rules. A broken signature only counts as not confirmed.
- **DNS disturbed or offline:** `unchecked`, nothing is kept, the next run tries again. Only the clear answer “does not exist” counts as a
  missing key.
- **The whole mail is loaded** only if it carries a signature of the sender's domain and its origin matters.
- **An expired signature** cannot be checked: the mail stays `unchecked`. That concerns mails checked late.
- **The result is kept** in a file in the data folder, by a hash of the header lines. The Message-ID will not do: a forger could take that of a
  genuine mail. The header has the provider's own `Received` line in it, so a second delivery has another hash.
- **Self-test:** if strikingly many signatures of a mailbox do not check out, its provider changes the mails. Then the check only confirms
  and never says „nicht bestätigt“.
- **Mailing lists** count as signed by somebody else, as today.
- **Library:** [`emersion/go-msgauth`](https://github.com/emersion/go-msgauth) (MIT, pure Go), the one used for the measurement.

### Old mails in the backup

- **Checked once in the background** (owner), after the index and at low priority. The run can be cancelled and goes on later.
- It can only confirm; everything else stays `unchecked`. Confirmed senders then count for the PDF search and newsletters too.

### What the owner sees

- **Three cases,** while setting up and per account in the settings: the provider checks; Mail-Tools checks; too few mails to tell yet. In the
  third Mail-Tools checks itself and learns later. The second and the third say that old mails can stay „Nicht geprüft“.
- The sketches the owner saw, as a starting point; W4 settles the texts in its demo:
  - *Provider checks* (green, tick): „Absender werden geprüft“. „Dein Anbieter prüft bei jeder Mail, ob der Absender echt ist. Mail-Tools
    übernimmt sein Ergebnis, auch für alte Mails.“
  - *Mail-Tools checks* (green, tick): „Mail-Tools prüft Absender“. „Dein Anbieter vermerkt nicht, ob ein Absender echt ist. Mail-Tools prüft
    neue Mails deshalb selbst.“ Below, quiet: „Ältere Mails können „Nicht geprüft“ bleiben.“
  - *Too few mails* (amber): „Noch nicht sicher“. „Im Postfach liegen zu wenige Mails, um zu erkennen, ob dein Anbieter Absender prüft. Bis
    dahin prüft Mail-Tools neue Mails selbst.“
  - *Settings,* in the row of the account: „Absender-Prüfung“, „durch Mail-Tools“, below it „Alte Mails evtl. „Nicht geprüft““.

## Limits

- **A forged address of the owner's own** is found by a failed check today. The own check never says `failed`, so at a provider without a note
  such a mail is not set aside.
- **Confirmed means the domain is genuine,** not that the sender is honest. That does not change.
- **Learning is not proven** at a provider nobody has seen, until there is a real mailbox at GMX or the like. If it fails, the own check
  takes over.

## Order

| Package | Size | Touches | Needs |
|---|---|---|---|
| W1 | medium | new package, `go.mod` | – |
| W2 | medium | `internal/search`, `internal/sorter`, `internal/backup` | W1 |
| W3 | medium | `authnote.go`, new file in the data folder | W1 |
| W4 | small | interface, `internal/server`, demo | W2, W3 |
| W5 | small | index | W2 |

W1 comes first, because W3 measures itself by the own check. W5 follows soon after W2, because old keys vanish bit by bit. W2 and W3 can run side
by side; both change how `internal/search` asks for the provider, so whichever lands second merges there. The main risk is W2: it
decides which mails are set aside.

W4 changes the assistant, as W5 and W6 of the [onboarding plan](onboarding-plan.md) do; whichever lands second merges there too.

## Workstreams

Each package updates `docs/program.md`, `docs/suche.md` and `rules/CLAUDE.md` where they speak of what it changes. Tests ask an invented DNS, never the real
one, and use invented names. The texts of the interface are German.
**Since 2026-12-28** each of them also has its line in English (`docs/program.md` “Languages”).

- [x] **W1:** Own DKIM check with a store. A new package gets a whole mail and says: confirmed, by which domain and with which headers covered; not
  confirmed; or not checkable, with the reason. It keeps the results in a file in the data folder. Nothing uses it yet.
  To solve here:
  - **Go version:** go-msgauth needs Go 1.26 from v0.7.2 on, `go.mod` says 1.25. Preferred: raise it and take v0.7.3, the version
    measured, if build and tests hold. Otherwise v0.7.1 (Go 1.23), which lacks the limit on the length of a key; the DNS lookup then
    has to turn down oversized records itself.
  - **DNS errors on Windows:** for a disturbed DNS, Go reports an error there that is not marked as temporary, and the library makes “no key” of
    it. So the package brings its own lookup (`VerifyOptions.LookupTXT`): only `IsNotFound` is a missing key, everything else is passed on as
    temporary. The lookup needs a time limit of its own, and one key is asked for only once per run.
  - **Reasons told apart:** the library has one kind of error for expired, missing key and malformed. An expired signature leaves every mail
    `unchecked`, a missing key only an old one, so both have to be recognised.
  - **Whose signature:** the domain is compared as `fromOrg` and `rules.OrgDomain` do today, with exactly one `From`. The `d=` has to be plain ASCII,
    so that the name asked for is the name compared. The number of signatures checked per mail is limited.
  - **The file** holds hash, result, domain, covered headers that matter for unsubscribing and the day of the check; no addresses, no subjects. It
    must stay readable after a crash, take two runs at once, and be in the list of data files in `internal/umzug`.

  Done when: tests with own keys show each result, for a valid, a broken, an expired and a foreign signature, a missing key and a disturbed DNS;
  a disturbed DNS leaves nothing in the file; and a mail with a changed body or a second `From` is never confirmed.

  Built as `internal/sendercheck`, with Go 1.26 and go-msgauth v0.7.3. What the next packages need to know:
  - **It does not know the age of a mail.** A missing key is a result of its own (`no-key`); W2 makes “not confirmed” of it for a new mail.
    `broken` and `unusable` are “not confirmed” at any age, so for old mails W2 has to turn them into `unchecked`.
  - **Signatures of other domains are not checked,** their keys not asked for.
  - **Two DNS answers of Windows mislead** although the DNS works: a missing name asked for again within seconds comes back as a timeout, and a
    key behind two aliases as an empty answer. Without a clear answer Go's own resolver is asked as well.
  - **Compared with the notes of the providers** on 2026-12-27, mails of the last 30 days, read only: of 1,057 mails confirmed by their
    provider the own check confirms 948, 101 signatures had expired by then, 8 fail otherwise. It confirmed none of the 187 that failed at the
    provider and none of the 415 noted as unconfirmed.
- [x] **W2:** Sorting, preview, index and newsletters use the own check. All six places from “Current state” ask one function: the note, then the
  kept result. Only sorting and a step after the index check mails themselves. Mails are set aside at every provider.
  To solve here:
  - **Whole mails while sorting:** after `FetchHeads` those that need a check are loaded whole, without marking them read, with a limit for size and
    number per run. What is left over stays `unchecked` for this run. A slow DNS must not hold up a run; `ctx` ends it.
    One key may take 5 seconds, so without any DNS many keys add up.
  - **`unsigned` or `foreign`:** general rules send `unsigned` mails to spam under certain conditions, `foreign` ones not. A mail
    that carries only a signature of another domain is not loaded, so it counts as `foreign`. The preview must not claim then that this domain has signed.
  - **`HasOrigins`** means today that there is a note. It decides whether anybody is new and whether headers are read; both now hold for every
    server.
  - **Delivery time:** the topmost `Received` line. A mail without one, or with a time in the future, is not new; it can only be confirmed.
  - **Forwarded and repackaged mails** at Netcup, Strato and Gmail have no note that counts and are now checked too. A bad note of
    the provider still wins over the own check.
  - **Expired before it came:** a forger can write a signature with a date in the past and stays `unchecked` that way. “Expired” is meant for mails
    checked late, so where the date lies before the delivery the mail should count as not confirmed.
  - **Self-test:** from how many signatures on, and from which share, a mailbox counts as changing its mails. The measurement (over 99 % of the new ones
    check out) is the yardstick. It has to be known before the first mail is set aside.
  - **Newsletters:** a one-click request needs a valid signature of the sender's domain that covers both headers. The own check knows which headers
    are covered; the reasons in `docs/suche.md` “Newsletters” stay.
  - **Index:** `note` and `unsub` also come from kept results, so a rebuilt index loses nothing. Indexing itself asks no DNS. After it, new mails
    without a note or result are checked from the backup, because sorting checks only those whose origin matters, while PDF search and newsletters
    need the others too.
  - **Preview and re-sorting** ask no DNS either: what has not been checked yet is „Nicht geprüft“.
  - **Texts** that name the provider as the one who checks: preview (`suche.js`), „Unbestätigt“ on the overview (`uebersicht.js`), „Falscher
    Ordner“ (`korrektur.js`).

  Done when: on the test server, at an account without a note, a new unsigned mail of a stranger goes to „Unbestätigt“, a signed one stays, and an old
  one or one with a disturbed DNS stays as „Nicht geprüft“; the second run asks no DNS again; and a dry run over the owner's accounts
  shows which mails would be decided differently than before, which the owner looks at before this lands.

  Built as `search.Judge` (`internal/search/judge.go`), which everything asks and which never asks the DNS, and `search.Checks`, which checks the mails of one run for
  sorting (`internal/sorter/sendercheck.go`) and for the step after the index (`internal/search/sendercheck.go`, phase `absender`). How it decides is in
  `docs/suche.md`, “Where a mail comes from”. What the next packages need to know:
  - **`Judge.origin` starts with `originOf`,** the note. A learned note (W3) belongs in there; the rest follows by itself, the one-click unsubscribing too once
    `signedUnsub` knows it.
  - **A verdict goes by the day of the check** (`Kept.Day`), not by today. So an old mail checked in W5 can only be confirmed, and one checked in time keeps its word.
  - **The self-test** is kept per mailbox in the same file (`Store.Test`): `Decided` from 8 domains on, `Sound` from 80 % valid ones. W4 can read from it whether
    Mail-Tools may say „nicht bestätigt“ there. Small mailboxes stay undecided for long: of the owner's six accounts three have fewer than 8 domains in 30 days.
  - **The step after the index** takes only new mails (`uncheckedDocs`). W5 extends it; `updateNote` enters `note` and `unsub` without a rebuild.
  - **For demo and tests** `internal/sendercheck/sendertest` signs mails and is the DNS. In the demo the account „Privat“ is at a provider without notes.
  - **Remaining gap:** a signature that expires shortly after the delivery leaves a mail `unchecked` if sorting comes later than that.

  Dry run over the owner's accounts on 2026-12-27, read only, 2,858 mails of the last 30 days, as if each had been checked when it came:
  - *With the notes of the providers:* no mail is sorted differently. 14 without a note are confirmed now.
  - *As if no provider noted anything:* one mail is sorted differently, a forged one in a mailbox whose self-test is undecided; it would stay in the inbox. Of 1,834
    mails confirmed by a note the own check calls 12 not confirmed; 7 of them are spam, and no rule or „Unbestätigt“ would treat any of the 12 differently. For 184
    more the signature had expired by the day of the dry run, which says nothing about sorting in time. It confirmed none that failed or was noted as unconfirmed.
- [x] **W3:** Learn the provider's note. From the newest mails Mail-Tools finds where the provider puts its note, checks it as laid down under
  “Learned note” and keeps name, place and first day in a new file in the data folder. From then on that note counts as those of the three do.
  To solve here:
  - **Straight from outside:** how to tell that from the topmost `Received` line at a provider nobody has seen. Netcup and Strato are the pattern.
  - **The name can change** per server: Netcup's servers each sign with their own short name.
  - **Where the mails come from:** the backup if there is one, otherwise the newest mails on the server.
  - **Gmail's variant** with the internal line on top, as a second pattern to look for.
  - **When it stops:** if new mails no longer carry the note, or no longer in that place, it does not count for them, the own check takes over, and
    Mail-Tools learns anew. What was learned before stays valid for its time.
  - **Too few mails** is a result of its own, tried again after later runs.
  - The file belongs in the list in `internal/umzug` as well.

  Done when: with the fixed rules switched off, learning finds the places at Netcup, Strato and Gmail from the owner's backup (read only) and comes to the
  same origin for every mail from the learned day on; differences are explained in `docs/suche.md`. Tests show that forged notes in many
  mails, a note in the wrong place and too few mails do not lead to a learned place.

  Built as `Checks.Learn` (`internal/search/learn.go`) with `sender-notes.json` (`places.go`). How it decides is in `docs/suche.md`, “Learning the place”. What the
  next packages need to know:
  - **The three cases of W4** are `Learned.State` of `PlaceStore.Get(account)`: `learned`, `none`, `few`; empty means that nobody has looked yet, or that the DNS did not
    answer. Netcup, Strato and Gmail have no entry, the provider checks there. `Learn` takes headers and a function that loads whole mails, so the assistant can call it too.
  - **An account may have several places,** one per time without a gap. `applyPlaces` enters their notes in the index, for old mails too, before W5's run looks for mails
    without one.
  - **`go run ./cmd/demo --vermerke`** has a provider whose note is learned.
  - **Measured** with the fixed rules off, read only: found in five of the owner's six mailboxes, the sixth has too few mails. 56,401 mails compared, 20 differ, all of the one
    day by which the fixed rule for Netcup begins later. The spam showed a day in September 2026 on which Netcup noted nothing; only the learned place leaves it out.
- [x] **W4:** Say it while setting up and in the accounts. The assistant shows one of the three cases after connecting, „Einstellungen ›
  Konten“ a line per account.
  To solve here:
  - **When it is known:** the first look counts the inbox but reads no whole headers. It has to read those of the newest mails in addition, and some whole
    mails for the own check, without making the count noticeably longer. If the DNS is out of reach, that is no result.
  - **The self-test** can say that a provider changes the mails. The page then must not promise more than Mail-Tools can do there.
  - **The line follows** what is learned later, without the owner doing anything.
  - An account added in the settings instead of the assistant gets the line too, at the latest after its first run.
  - The demo gets an account for each case and an invented DNS, so that it needs no network.

  Done when: in the demo each of the three cases can be seen in the assistant and in the settings, on a phone's width too, and an account goes
  from „Noch nicht sicher“ to its result once enough mails are there.

  Built as `Service.WhoChecks` (`internal/search/whochecks.go`) and `sorter.LookAtSenders`; the words are in `packages/ui/public/absenderpruefung.js`. How it decides is in `docs/suche.md`,
  “Who checks here”. What differs from the sketches:
  - **A fourth case,** „Mail-Tools kann Absender nur teilweise prüfen“ (amber), where the self-test finds that the provider changes the mails. And „noch offen“ as long as nothing is known.
  - **The texts promise less:** the provider's result counts for old mails „mit diesem Vermerk“, and without a learned place the page says that there is no note one can rely on, not that there is none.
  - **With nothing to sort** the assistant used to jump to the overview; there it now ends with a page, because that is where a small mailbox would hear „Noch nicht sicher“.
  - **An account that is only sorted** learns from its first run too, even if no mail gives a reason to ask where it comes from. „Too few“ is tried again there once a day, with a backup after every run.
- [x] **W5:** Check old mails in the backup. Once the index is up to date, the step after it from W2 goes on once to the old mails: those outside spam and
  trash without a note that counts and without a kept result, the newest first.
  To solve here:
  - It makes way for backup, re-sorting and index jobs as the automatic index update does, and goes on afterwards, also after a restart.
  - **Every clear answer is remembered,** “no key” too, so that the run comes to an end. It is shown as `unchecked` all the same. A
    disturbed DNS is no answer.
  - Confirmed mails get their `note` and `unsub` in the index without a rebuild; their PDFs are read by the next update.
  - Mails that are only in the second copy (`docs/backup.md`, “Hot and cold”) wait while it is out of reach.
  - Progress is shown without being a nuisance, with „Abbrechen“.
  - Which result a mail gets that is confirmed neither here nor by a note: never `unconfirmed`, however new it was when it came.

  Done when: in the demo an old signed mail changes from „Nicht geprüft“ to „Domain bestätigt“ by itself, its PDF is found, and the run goes on
  after being cancelled and after a restart. In the owner's backup the number confirmed is compared with the 2,586 of 2026-12-27.

  Built as `internal/search/oldsenders.go`, a run of its own beside the index job, so that it holds up neither a restart nor the owner's own update. How it behaves is in
  `docs/suche.md`, “Old mails”. What the next packages need to know:
  - **What is done is in the index** (table `old_checks`), also for mails with a note that does not confirm. When other learned places count in an account,
    `applyPlaces` empties it there, so that mails left without a note are checked after all.
  - **The first result of the DNS stays.** A network that answers “does not exist” to everything would leave old mails unchecked for good.

  In the owner's backup on 2026-12-27, on a copy of the index, read only: 2,342 of 8,110 mails confirmed in two minutes. The 2,586 of the measurement contain 137 in „Deleted
  Messages“, which the index takes for trash, and 102 whose signature is valid but for its date, which stay `unchecked` by decision (“An expired signature”). That
  leaves 5. The plain library confirms none that the own check does not.
