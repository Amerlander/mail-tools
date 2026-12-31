# Mail-Tools

Mail-Tools keeps your inbox clean and all your mail backed up. It is a program on your own computer, for Windows and the Mac, and it works with
the mailbox and the mail program you have. You don't need an account with us, or an AI.

![The overview of Mail-Tools, with invented mails](site/img/overview-en.webp)

**[Download](https://github.com/Amerlander/mail-tools/releases/latest)** · [What it does, in pictures](https://amerlander.github.io/mail-tools/)

| Your computer | File |
| --- | --- |
| Windows 10 or 11 | [Mail-Tools.zip](https://github.com/Amerlander/mail-tools/releases/latest/download/Mail-Tools.zip) |
| Windows on ARM | [Mail-Tools-arm64.zip](https://github.com/Amerlander/mail-tools/releases/latest/download/Mail-Tools-arm64.zip) |
| Mac, from macOS 12 | [Mail-Tools-Mac.zip](https://github.com/Amerlander/mail-tools/releases/latest/download/Mail-Tools-Mac.zip) |

Unpack the file and start the program. A short guide lies beside it, in English and German (`Guide.html`, `Anleitung.html`). The program isn't
signed, so your computer warns you at the first start: on Windows choose “More info”, then “Run anyway”; on a Mac allow it once under System
Settings › Privacy & Security. From then on, Mail-Tools updates itself from the releases here, unless you switch that off.

## What it does

- **Sorts by rules you can read,** in your inbox and in other folders too. It starts with a dry run that moves nothing. Every run can be undone,
  and each mail says why it went where it went. About a hundred rules come with it; you change, switch off or add your own.
- **Backs up every mail in open files:** the original (`.eml`), its text (`.md`) and the attachments beside them. So you can read and search
  your archive without Mail-Tools too, for example in Obsidian, which shows sender, date and folder as properties and opens the attachments.
  Notes you add to a text stay. You choose the folder, and a second drive if you want one. The originals are checked every week.
- **Does as much as you want, for each mailbox:** only back it up, sort only the backup, or sort the mailbox too. It runs by itself beside your
  clock, as often as you like.
- **Frees space on your mail server, if you want:** mails older than 1, 2, 3 or 5 years are deleted there and stay in your backup. It asks you
  first. With Gmail this doesn't work.
- **Finds everything again,** in all mailboxes at once, typing errors included, also in attachments and without internet.
- **Looks after the rest:** it tells you when a mail in new spam looks genuine, sets aside mails whose sender fails the check, unsubscribes from
  newsletters with one click, puts lost mails back and copies a mailbox to another provider.
- **Lets an AI help, if you want:** an assistant that suggests rules (Claude Code or Codex), and access for agents (MCP) that you grant and
  approve with a passkey. No agent can send or delete a mail.

It needs a mailbox with IMAP. Outlook.com, Hotmail and Microsoft 365 don't work yet. Linux builds, but nobody has tried it out.

**Your mail stays with you.** Mail-Tools talks to your mail server directly, and we never get to see anything. Your password lies in a vault on
your computer. What else goes out is listed on the [product page](https://amerlander.github.io/mail-tools/).

## Auf Deutsch

Mail-Tools hält dein Postfach sauber, nach Regeln, die du lesen kannst, und sichert alle deine Mails auf deinem eigenen Computer, in offenen
Dateien, die du auch ohne das Programm lesen und durchsuchen kannst. Das Programm und die Anleitung gibt es auf Deutsch, ebenso die
[Produktseite](https://amerlander.github.io/mail-tools/?lang=de).

## Problems and ideas

Tell us in the [issues](https://github.com/Amerlander/mail-tools/issues), in English or German. Issues are public, so leave out addresses, names
and mails of real people.

## Working on it

Mail-Tools is written in Go, with an interface in plain HTML, CSS and JavaScript: no Node, no build step.

```bash
go run ./cmd/demo     # try it out with invented mailboxes, nothing real is touched
go test ./...
go run ./cmd/build    # the program for your system, in dist/
```

[`docs/program.md`](docs/program.md) describes the whole program, in German and English; [`rules/CLAUDE.md`](rules/CLAUDE.md) the rules it comes with.

## Licence

[Mozilla Public License 2.0](LICENSE). You may use Mail-Tools for free, also at work, and change and pass it on; changed files of it have to stay open under
the same licence. What it contains from others has licences of its own: [`packages/ui/public/lizenzen.txt`](packages/ui/public/lizenzen.txt), also
in the program under “Settings › Program”.
