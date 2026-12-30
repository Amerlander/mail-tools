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

- **Sorts by rules you can read.** It starts with a dry run that moves nothing. Every run can be undone, and each mail says why it went where it
  went. About a hundred rules come with it; you change, switch off or add your own.
- **Backs up every mail** as a plain file with its attachments, into a folder you choose, on request also to a second drive. It checks the files
  every week.
- **Finds everything again,** in all mailboxes at once, typing errors included, also in attachments and without internet.
- **Unsubscribes** from newsletters with one click, sets aside mails whose sender fails the check, puts lost mails back and copies a mailbox to
  another provider.
- **Lets an AI help, if you want:** an assistant that suggests rules (Claude Code or Codex), and access for agents (MCP) that you grant and
  approve with a passkey. No agent can send or delete a mail.

It needs a mailbox with IMAP. Outlook.com, Hotmail and Microsoft 365 don't work yet. Linux builds, but nobody has tried it out.

**Your mail stays with you.** Mail-Tools talks to your mail server directly, and we never get to see anything. Your password lies in a vault on
your computer. What else goes out is listed on the [product page](https://amerlander.github.io/mail-tools/).

## Auf Deutsch

Mail-Tools hält dein Postfach sauber und sichert alle deine Mails, auf deinem eigenen Computer und nach Regeln, die du lesen kannst. Das Programm
und die Anleitung gibt es auf Deutsch, ebenso die [Produktseite](https://amerlander.github.io/mail-tools/?lang=de).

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
