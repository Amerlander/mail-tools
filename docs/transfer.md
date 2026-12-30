# Copying mails to another account

„Mails übertragen …“ in the menu of a mailbox under „Postfächer“ copies the mails of one account into another: when changing the provider, or to make one account out of two.
Code: `internal/transfer`, `internal/server/transfer.go`, `packages/ui/public/uebertragen.js`.

## What it does and what it does not

- **It copies.** The account the mails come from is only read (`EXAMINE`, `BODY.PEEK`): nothing is moved, deleted or marked as read there. Emptying
  or cancelling it is up to the owner, once everything has arrived.
- In the other account it creates folders and adds mails; it changes nothing that is there.
- A mail arrives byte by byte, with the date it had in its folder, read or unread, star, answered, and the tags of mail programs if the server
  keeps them.
- Only mails. Contacts, calendars, filters and forwarding at the provider are not part of IMAP.

## Steps

1. **Compare.** Both accounts are read at the same time (the header lines of every mail, not the mails). A folder that cannot be read ends it with
   an error; half a result would leave mails behind.
2. **Choose.** One row for each folder: where it goes, how many mails are there already, how many are missing. Trash and spam are not ticked at first.
   - *Same folders:* inbox to inbox, and „Sent“ to „Gesendet“, by the server's mark (SPECIAL-USE), else by name. Other folders keep their
     name; an existing one is used in whatever case. What separates levels on the new server becomes „-“ within a name.
   - *One folder of its own:* everything below it, „Info / Posteingang“, „Info / Gesendet“. Keeps two accounts apart when merging.
3. **Copy.** The comparison is good for one hour and one run.

## When is a mail already there?

- The key is Message-ID and date; without a Message-ID date, sender, recipient and subject. A Message-ID alone does not do: some senders use the same
  one for every mail.
- It counts in every folder of the same group, so that mails that were sorted since are found. Groups are sent, drafts, trash, spam, and all
  others together. A mail from one account to the other is in „Gesendet“ here and in the inbox there; both stay.
- Every mail there counts for one mail here: of two copies in two folders, both are copied.
- `transferred.jsonl` in the data folder records what was copied. What the owner deleted in the new account since does not come back, unless ticked.

So a transfer can be repeated at any time. That is how an interrupted one goes on.

## New mails go along

With „Auch neue Mails mitnehmen“ ticked, what still arrives in the old account is copied by itself after the transfer, until the owner ends it
on the same page. Code: `internal/transfer/follow.go`, `internal/server/transferfollow.go`.

- Every 15 minutes while Mail-Tools runs, the first time two minutes after the program starts, and with „Jetzt prüfen“. It begins where the
  comparison read the accounts, so nothing in between is missed, but only if the transfer went through.
- For every folder, `transfer-follow.json` in the data folder keeps up to where it was read (UIDVALIDITY and UID). Only later mails are looked at,
  and the new account is asked only if there are any.
- All folders take part, new ones too, except those the owner left out, trash and spam (unless ticked), and drafts.
- What is already there does not come again, nor does a mail that was copied once and has only been moved in the old account since.
- If it fails, it tries again after 15 minutes, then less often, down to every 4 hours. After three failures in a row the overview says so. A mail the new
  account refuses is not tried again; overview and page name it until the accounts are compared again.
- If one of the two accounts leads to another server or user by now, it stops with a message instead of copying a different mailbox.
- Like the schedule, it needs a vault that can be opened in the background (not one with a master password).

**Forwarding at the provider** does the same and works with the computer off, so the page recommends it. Mail-Tools cannot set it up: IMAP has no
command for it, and each provider has its own settings page. A forwarded mail that arrives first is recognised if the provider keeps
its Message-ID and date.

## Gmail

Folders are labels there. „Alle Nachrichten“ holds every mail; only those without another label are taken from it, into the archive. „Markiert“ and
„Wichtig“ are left out, the star goes along with the mail. A mail with two labels is copied into both folders.

## When something goes wrong

- A broken connection is made again, up to four times in a row. If it breaks before the server confirmed a mail, the folder is searched for it
  first, so that it is not there twice.
- A mail the server refuses (too large, say) is named with the reason and the next one follows. After five in a row, or if the account is full, it
  ends.
- After copying, the interface offers to compare again. That is the proof that all has arrived.

## Together with the rest

- Sorting treats copied mails in the inbox like any others, or, if a date is set for the account, those from that date on.
- A backup of the new account saves them like any others, and with a deletion period takes the old ones off the server later. It goes by the day a mail arrived as well: copied ones that kept their old day are old at once.
- Nothing else that uses the accounts runs meanwhile (sorting, backup, restoring).
