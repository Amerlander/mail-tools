# Rules of Mail-Tools

This folder holds the rules by which Mail-Tools sorts your mails. It is yours: no update changes anything in it. You can edit the files yourself
or ask an AI agent to do it. This guide is for both.

Most of it is easier in Mail-Tools under “Rules”: creating rules, changing, switching off and deleting any rule, also those that came with Mail-Tools, and creating, renaming
and deleting folders. Before you save, it shows what changes for your mails. You need the files for many changes at once, for new rules with combined conditions, for the order of the rules and
for kinds of mail.

## How a change takes effect

1. Change the files and save them. **Mails are still sorted by the last version**, so a typo does no harm.
2. Check them, in the program folder (mostly one level above this one):
   `mail-tools.exe rules`
   The command reads the files as they lie here now and says what is wrong (in German). It changes nothing. If the data folder is somewhere else: `mail-tools.exe rules "<this folder>"`.
3. In Mail-Tools, under “Rules”, click “Check and apply”. Only then does the change count, from the next run on.

Every change you apply is a version. Under “History” on the same page, “Bring back” restores an earlier one. That does not move mails that are sorted already.

For agents: step 3 is the user's. After the check, say what you changed and which mails it concerns, and ask them to apply it.

### Trying it out before it counts

The easiest way is a **rule draft**: under “Rules”, “Start a rule draft” (or “Try it out first” if you have changed something here already)
makes a copy of this folder; the page says where it is. Change the files there. The dry run shows for all accounts which mails would go somewhere else with the draft
than today. Then you apply it, or you discard it and nothing has happened.

Without a draft there are commands, too:

`mail-tools.exe check --rules "<this folder>" --from "Shop <news@shop.example>" --subject "Offer"` says which rule matches a mail. Without `--rules` the
command takes the rules that apply now. More options: `--to`, `--body`, `--account`, `--origin`, `--reply-to`, `--source`, `--age 20m` (the mail arrived 20 minutes ago, otherwise just now) and
`--dated +3d` (dated 3 days after the delivery, `-30d`: 30 days before it).

`mail-tools.exe sort --rules "<this folder>"` makes a dry run with the real mails on the server and shows what would go where. It moves mails only with `--apply`: never use that
unless you were told to.

## Limits

- **When in doubt, no rule.** One mail too many in the inbox is better than an important one nobody sees. Mails from people, authorities and banks, payment reminders, deadlines, codes
  and security notices stay in the inbox.
- Never rename keys: the `key` of folders, groups and kinds, the `id` of rules. Your own rules, switches and logs depend on them. You may change names and paths.
- No passwords and no real mails in these files, and none in the test cases either.
- Mail-Tools never touches flagged mails (with a star), and it deletes no mail, it only moves them.

## What is where

| File | Content |
|---|---|
| `folders.json` | the folders mails are sorted into, and the groups to switch on and off |
| `common/*.json` | rules for all accounts |
| `accounts/<account>/*.json` | rules for one account only (the folder is not there until you create it) |
| `lists.json` | lists of patterns for all rule files (if it is missing: none) |
| `kinds.json` | kinds of mail that rules can use, such as “an invoice” |
| `fixtures.json` | test cases: example mails and the folder they belong in |
| `eigene-regeln.json` | your own rules, the ones made in Mail-Tools itself. Better change them there |
| `rule-groups.json` | which groups are on and off, and with `neueAbsender` whether mails of new senders without confirmation are set aside (if it is missing: yes). Better change it in Mail-Tools |
| `*.schema.json` | description of the format. With it, editors such as VS Code check while you type |

`<account>` is the account as it stands under `key` in `accounts.json` in the data folder, such as `info_shop.example`.

All files are JSON in UTF-8. JSON has no comments: reasons stand in `note` (of a rule) and `about` (for the whole file). You need not care about indentation and line
breaks, Mail-Tools formats the files itself when a change is applied.

## Rules

```json
{
  "$schema": "../rules.schema.json",
  "about": "Messages from services",
  "lists": {
    "important": { "note": "Has to be seen", "patterns": ["security", "/expired|abgelaufen/i"] }
  },
  "rules": [
    {
      "id": "service-messages",
      "folder": "dev",
      "note": "Everything but what has to be seen",
      "when": { "from": "<info@service.example>", "not": { "subject": "@important" } }
    }
  ]
}
```

- `id`: unique across all files, `folder`: a `key` from `folders.json`, `when`: the condition. `note` and `sources` are
  optional. With `sources` the rule applies in certain folders, see “Rules for a folder”.
- `"off": true`: the rule is switched off. It counts as not there, so a later one can take its mails. With a group that is switched off (below), the mails stay in the
  inbox instead.
- `"suggest": true`: the rule only suggests, see “Only suggesting”.
- `says` (optional): what stands out about a mail the rule matches, in one short sentence for the person who reads the mail: `"says": "The name is that of the bank, but the address isn’t one of theirs"`. It
  stands beside the open mail in the line “Rules”. Without it, words made from the condition stand there, which say little about a search pattern. It is worth it above all for rules for spam. In both
  languages of the interface: `{ "de": "…", "en": "…" }`. `note`, in contrast, is for whoever maintains the rules. If you change the condition, check the sentence too.
- `$schema` is for editors, in files below `accounts/<account>/` one level deeper: `"../../rules.schema.json"`.
- **The first rule that matches decides.** The order: your own rules, then `accounts/<account>/`, then `common/`, each by file name and in it from top to bottom. So what is more
  specific has to come first.
- If no rule matches, the mail stays where it is, so mostly in the inbox.
- **Rules for spam folders do not apply to senders the user knows** (has written to, or has filed mails from): then it is the next rule's turn. They do apply if the
  check of the sender fails or the rule names their address or domain. So if the advertising of a shop you also order from is to go to spam, the rule has to go by the shop's domain,
  not only by its name. Your own rules always apply. `check --known` shows what happens with a known sender.

### Conditions

Several keys side by side must all match.

| Key | Matches |
|---|---|
| `from` | the sender, name and address: `Shop <news@shop.example>` |
| `to` | the recipients (To, Cc and the address it was delivered to) |
| `subject` | the subject |
| `listId` | the ID of a mailing list |
| `header` | a header: `{ "list-unsubscribe": "/./" }`. Known are `list-id`, `list-unsubscribe`, `precedence`, `message-id`, `reply-to`, `x-original-to`, `delivered-to`, `x-spamd-result` |
| `since`, `before` | the date: `"2026-01-31"` |
| `youngerThan` | mails that have not been there for this long yet: `"15m"`, `"24h"`, `"7d"` (minutes, hours, days), see “Rules for a time” |
| `read` | `true`: mails the user has read, `false`: unread ones, see “Read first, then sort” |
| `kind` | a kind from `kinds.json`: `"invoice"` or a list of them |
| `body`, `bodyScore` | the text, see below |
| `all`, `any`, `not` | all, one or none of the conditions in it |
| `atLeast` | at least this many: `{ "min": 2, "of": [ … ] }` |

### Patterns

- `"shop"`: text that occurs somewhere, in capitals or not.
- `"/invoice \\d+/i"`: a regular expression as in JavaScript, with the flags `i`, `m`, `s`. In JSON, write every backslash twice.
- `["a", "b"]`: one of them is enough.
- `"@important"`: the list of this name in the same file, or else in `lists.json`. A list that several files need stands only there, in the same form under `lists`, and a change to it counts for all of them.
  A list of the same name in the file itself goes first there; the check in step 2 then says so. The lists in `lists.json` may use each other, but none of a rule file, and `kinds.json` has only its own. A text that itself begins with `@` or `/` is therefore written like this: `{ "text": "@service.example" }`.
- `"/@([^>]*\\.)?service\\.example>/i"` matches a whole domain and nothing else. The text `"service.example"` alone would also match `my-service.example`.
  Written exactly like this, Mail-Tools shows it under “Edit” as “the sender’s domain”. A rule with other expressions can only be edited there as text.

### Rules for a time

A sign-in code is only worth something for a few minutes. For that long it should be in the inbox, and afterwards where the sender's other mails are:

```json
{ "id": "service-code", "folder": "posteingang", "when": { "from": "<info@service.example>", "subject": "code", "youngerThan": "15m" } }
```

The rule stands before the one that otherwise sorts the sender. After 15 minutes it no longer matches, and the next run takes the later one. There is no timer for this: the mail stays where it is until
that run. What counts is when the mail arrived at the mail server, not the date the sender writes into it.

- `"folder": "posteingang"` is the inbox. Outside your own rules it is only possible with `youngerThan` or `"read": false`. If a mail is to stay in the inbox for good, except it from the rule that sorts it away.
- While the mail waits, no other rule gets it, and it does not go to “Unconfirmed” either. The dry run and `check` say until when it waits and where it goes then.
- `common/09-anmelden-fristen.json` does this for banks, payment services, shops, hosting providers and accounts such as Google, ChatGPT or GitHub: codes 15 minutes, links to reset or confirm something 24 hours. If you add
  a sender to `10`, `30`, `40`, `45`, `50` or `70` that is sorted by its address alone, it belongs in the list `absender` there.
- Senders that also advertise (`60-werbung.json`) wait there by rules of their own, and afterwards their codes and links go to the notifications, never to the newsletters. “Your code” alone does not count with them, it is mostly a
  discount. A new sender in `60` belongs in the list `werbung-absender` in `lists.json`, too, otherwise its codes stay in the inbox for good.
- The other way round, `"not": { "youngerThan": "30d" }` only matches once the mail is older than 30 days, to clear out a folder, for example (see “Rules for a folder”). Such a rule holds nothing back: until then the other rules have
  their turn, and it gets what is still there. Under “Edit” it reads “the age, older than 30 days”. That takes whole days, and nothing else in the `not`.
- A test case says the age with `"age": "14m"`. Without `age` nobody knows when the mail arrived, and `youngerThan` does not match.

### Read first, then sort

Nobody should miss a confirmed cancellation or “Your password was changed”, but once it is read it is done with. `"read": true` matches as soon as the user has read the mail:

```json
{ "id": "club-cancellation", "folder": "konten", "when": { "from": "<info@club.example>", "subject": "cancellation confirmed", "read": true } }
```

Until then the rule does not match, the mail stays in the inbox, and the first run after it was read sorts it. If another rule already sorts everything from this sender, it goes the other way round: a rule before it with
`"folder": "posteingang"` and `"read": false` holds the mail back until it is read, then it is the other one's turn.
In `eigene-regeln.json` this is not needed: there a rule with `"read": true` holds back its unread mails itself, also before all other rules.

- The mail server only says whether a mail is read, not since when. So “an hour after reading” is not possible. With `{ "not": { "youngerThan": "24h" } }` beside it, a mail stays for at least a day, even if it is read.
- What counts as read is what the mail program marks as read. To keep such a mail, mark it as unread or give it a star.
- The backup does not know what is read. There every mail counts as read, also in the numbers for a rule.
- `common/98-gelesen.json` does this for confirmed cancellations, changed passwords and account data, sign-ins from new devices, and for codes and links of senders without a rule of their own. The file stands at the end, every other
  rule goes first. What still needs something after reading (a locked account, an open payment, a deadline) stays. With cancellations and links it also looks at the text: an open amount, something to send back, data to save or a link that is good for several days keep the mail in the inbox.
- A test case counts as unread, with `"read": true` as read. It is good to have both side by side.

### Only suggesting

Some mails you want to notice without having to do anything: “Gym closed on Thursday”, “Backup successful”. With `"suggest": true` no run moves them by itself:

```json
{ "id": "club-messages", "folder": "lesen", "suggest": true, "when": { "from": "<info@club.example>" } }
```

They stay in the inbox and are listed on the overview under “To go through”. “Sort away” marks them as read there and moves them to the folder of the rule, one by one or a whole group.

- Compared with `"read": true`: there it is enough to read the mail anywhere, then the next run clears it away. With `suggest` it is always the user who decides, also about mails that are read. Mails that go by themselves once they are read are listed under “To go through” until then, too.
- The rule decides all the same: no later one takes its mails.
- Until then the backup has the mail in the inbox too. It does not work with the folder `posteingang`, where the mails stay anyway.

### Rules for a folder

A rule applies in the default folder of the account. That is the inbox, unless the user chooses another one under “Mailboxes”. With `sources` it applies in the folder named there, and only there:

```json
{
  "rules": [
    { "id": "club-everything", "folder": "club", "when": { "from": "<info@club.example>" } },
    { "id": "club-invoices", "folder": "rechnungen", "sources": ["Club/Circulars"], "when": { "subject": "invoice" } },
    { "id": "for-bookkeeping", "folder": "rechnungen", "sources": ["For bookkeeping"], "when": {} }
  ]
}
```

The first two are a **chain**: everything the club sends goes to its folder, here “Club/Circulars” (below under “Folders”), and from there the invoices go on. The run works that out beforehand and puts the mail where it ends up straight away. The third is for mails the user
**drags into a folder** in the mail program: the next run takes them on.

- The folder is written as people see it, with `/` between its levels. `"INBOX"` is the inbox, even if the default folder is another one. The folder need not be in `folders.json`; on accounts that do not have it the rule does nothing.
- In a folder only the rules that name it apply, in the usual order. All others leave its mails alone.
- `"when": {}` takes all mails of the folder. That works only with `sources`.
- The rule applies to mails that come into the folder after it was added or changed, however old they are. What was there before stays. In the rule dialog the user can have it taken along.
- Every run looks through these folders again. So `"read": true` or an age (`"not": { "youngerThan": "30d" }`) also works on mails that have been there for a while.
- No rule puts a mail back into a folder that a rule took it out of. If the user drags it back, it counts as new again.
- Mails with a star and those put there with “Wrong folder” stay.
- There is no `posteingang` and no `suggest` here. Spam, trash, sent mail, drafts and “Unconfirmed” cannot be in `sources`.

### Rules for the text

```json
{ "id": "advertising-text", "folder": "spamWerbung", "when": { "all": [
  { "bodyScore": { "patterns": ["field test", "/results\\s*may\\s*vary/i", ["discount", "voucher"]], "min": 3 } },
  { "not": { "body": "/invoice number/i" } }
] } }
```

`body` searches the beginning of the text, `bodyScore` asks for at least `min` different matches. Rules with `body`, `bodyScore`, `senderInText`, `links`, `disguisedLink` or
`linkSpelling` only get their turn when no other rule matches, whichever file they are in. A single word is never enough to prove spam: ask for several
and except business mail.

### Signs of fraud

Each says little alone and much together. Combine them, and think of the genuine mail that looks just the same: small firms send invoices without a signature, too.

| Key | Values |
|---|---|
| `origin` | what is known about whether the sender is genuine: `confirmed`, `unsigned`, `foreign` (only somebody else's domain has signed), `unconfirmed` (one of these two), `failed` (did not pass the check), `unchecked` (not checked, says nothing against the mail) |
| `replyTo` | where an answer would go: `none` (not given), `same`, `other` (another domain), `freemail` |
| `senderInText` | `false`: the text nowhere names the sender's domain |
| `links` | where links lead: `none` (there are none), `same` (at least one to the sender), `other` (none to the sender) |
| `disguisedLink` | a link shows one address and leads to another: `fromSender`, `toSender`, `other`; `none`: there is no such link |
| `linkSpelling`, `senderSpelling` | deceptively similar letters in a domain: `mixed` (mixed scripts), `case` (a capital I instead of a small L), `foreign` (another script) |
| `nameSpelling`, `subjectSpelling` | the same in the sender's name and in the subject: `mixed`, `case` |
| `datedAhead` | the sender dated the mail later than it was delivered, by more than `"24h"` |
| `datedBack` | they dated it much earlier, by more than `"7d"` |

The date of a mail is written by the sender, the delivery by your own mail server. `datedAhead` and `datedBack` compare the two. Do not take smaller values: a wrong time zone makes up to 14 hours, and
mail servers keep trying for up to 5 days. Mails that were held up on their way or copied from an old mailbox do not match either. Both are rare and nearly always spam, but most forgeries have a date that fits.

Always put `origin` and the conditions for the text last: for them Mail-Tools has to load more of the mail, and it does so only if everything before them matches.

## Folders (`folders.json`)

```json
{ "key": "club", "path": ["Club", "Circulars"], "usual": ["Club post"], "icon": "megafon", "color": "gelb" }
```

- `path`: one name per level. If the folder is missing in the mailbox, Mail-Tools creates it while sorting. Changing the path does not move old mails.
- Several keys may lead to the same folder, as `dev`, `server` and `konten` do in the rules that came with Mail-Tools. Give them paths of their own to separate them, without touching a rule.
- `icon`: `glocke`, `buch`, `paket`, `beleg`, `euro`, `gesperrt`, `ordner`, `archiv`, `megafon`, `projekt`, `code`, `server`, `schluessel`, `gespraech`, `schild`, `blitz`, `herz`,
  `sanduhr`, `brief`, `newsletter`, `konto`, `zeitplan`, `sicherung`, `pille`.
- `color`: `blau`, `braun`, `gelb`, `grau`, `gruen`, `pink`, `rot`, `tuerkis`, `violett`. Subfolders have the colour of their top folder.
- `usual` (optional): what else people call such a folder. If a new account has exactly one of them, Mail-Tools suggests it.
- `notJunk` (optional): the path used instead where `path` is the provider's own spam folder in a mailbox, which the provider empties by itself.
- `spamWerbung` has to be there: “Mark as spam” sorts into it.
- `"language": "en"` at the beginning of the file: this installation was set up in English, so folders that Mail-Tools names itself have English names (“Unconfirmed” instead of „Unbestätigt“).
  Leave it there: without it a second folder with the German name would be added.
- **`groups`**: the switches under “Rules”. Every folder belongs to exactly one group, so a new one has to be added there. `"on": false` means: off at first.

## Kinds of mail (`kinds.json`)

A kind is a condition with a name. It says what a mail claims to be, not whether that is true.

```json
{ "key": "invitation", "name": "an invitation", "when": { "subject": ["einladung", "/\\binvitation\\b/i"] } }
```

`name` has its article, because Mail-Tools puts it into a sentence: “the mail is *an invitation*”. A kind may use the kinds before it.

## Test cases (`fixtures.json`)

```json
{ "from": "Service <info@service.example>", "subject": "New message", "expect": "dev" },
{ "note": "Has to be seen", "from": "Service <info@service.example>", "subject": "Password expired", "expect": null }
```

- `expect` is a `key` from `folders.json`, `null` means: stays in the inbox. Optional: `to`, `account`, `headers`, `origin`, `age`, `dated` (`"+3d"`, `"-30d"`) and `body` (links as `[text](address)`).
- Every new rule needs at least two cases: the mail it is for, and a genuine one that looks like it and is to stay. Make mails up, do not copy them.
- The cases check the rule files only. Your own rules and groups that are switched off do not count there. Cases of a rule that is switched off (`"off": true`) stay and do no harm: a case
  is also right if it is right with all rules switched on.
- If a case goes somewhere else after a change, Mail-Tools shows it with the rule that matches it now, and adjusts it if that is what you want. If a rule is deleted, its cases go with it.

## Git

The folder is an ordinary Git repository, every version a commit on the branch `main`. You do not need Git, but you can use it:

- A commit of your own on `main` applies at once if it passes the check. Otherwise the version before it goes on applying, and the page “Rules” says why.
- Other branches do not count. You can work something out there and merge it into `main` in the end.
- Mail-Tools never runs hooks in this folder. Nor does it send anything to another place by itself.
- For agents: do not rewrite the history (no `rebase`, `reset --hard`, `--force` on `main`) and do not commit unless you were told to, because the commit applies at once.
