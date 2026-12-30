package search

import (
	"strings"
	"testing"

	"mail-tools/internal/rules"
)

// Shapes as the providers write them, read off real mails, with made-up names and addresses. In each forged mail the
// sender wrote the note into the mail.

const (
	netcup = "mx2f44.netcup.net"
	strato = "imap.strato.de"
	gmail  = "imap.gmail.com"

	netcupTop = "Return-Path: <a@bank.example>\nX-Original-To: ich@example.net\nDelivered-To: ich@example.net\n" +
		"Received: from out.bank.example (out.bank.example [192.0.2.7])\n\tby mx2f44.netcup.net (Postfix) with ESMTPS id ABC\n\tfor <ich@example.net>; Tue,  1 Dec 2026 10:00:00 +0100 (CET)\n"
	stratoTop = "X-Envelope-From: <a@bank.example>\nX-Envelope-To: <ich@example.net>\nReturn-Path: <a@bank.example>\n"
	stratoEnd = "X-RZG-CLASS-ID: mi00\nReceived-SPF: pass\nReceived: from out.bank.example\n\tby smtpin.rzone.de (RZmta 51.0.0)\n\twith ESMTPS id x1; Tue, 1 Dec 2026 10:00:00 +0100 (CET)\n"
	gmailTop  = "Delivered-To: ich@gmail.com\nReceived: by 2002:a05:6402:1d:b0:5e7:aaaa with SMTP id q29csp1;\n        Tue, 1 Dec 2026 02:00:00 -0800 (PST)\nX-Received: by 2002:a17:907:1:: with SMTP id x;\n" +
		"ARC-Authentication-Results: i=1; mx.google.com;\n       dkim=pass header.i=@bank.example\nReturn-Path: <a@bank.example>\n" +
		"Received: from out.bank.example (out.bank.example. [192.0.2.7])\n        by mx.google.com with ESMTPS id z1;\n        Tue, 01 Dec 2026 02:00:00 -0800 (PST)\nReceived-SPF: pass (google.com: domain of a@bank.example designates 192.0.2.7 as permitted sender) client-ip=192.0.2.7;\n"
	from = "From: Bank <info@bank.example>\nSubject: x\n\nText"
)

func TestSenderNote(t *testing.T) {
	for _, c := range []struct {
		name, host, mail string
		want             int
	}{
		{"Netcup: confirmed", netcup, netcupTop + "Authentication-Results: mx2f44;\n\tdkim=pass header.d=bank.example;\n\tspf=pass (sender IP is 192.0.2.7) smtp.mailfrom=a@bank.example smtp.helo=out.bank.example\n" + from, noteConfirmed},
		{"Netcup: note above its own lines", netcup, "Authentication-Results: mx2f44; dkim=pass header.d=mail.bank.example\n" + netcupTop + from, noteConfirmed},
		{"Netcup: signature of another domain", netcup, netcupTop + "Authentication-Results: mx2f44; dkim=pass header.d=mailer.example; spf=pass smtp.mailfrom=x@mailer.example\n" + from, noteNone},
		{"Netcup: only SPF", netcup, netcupTop + "Authentication-Results: mx2f44; spf=pass (sender IP is 192.0.2.7) smtp.mailfrom=a@bank.example smtp.helo=x\n" + from, noteNone},
		{"Netcup: failed", netcup, netcupTop + "Authentication-Results: mx2f44; dkim=fail header.d=bank.example; spf=softfail smtp.mailfrom=a@bank.example\n" + from, noteFailed},
		{"Netcup: forged further down", netcup, netcupTop + "Received-SPF: none\nReceived: from x by y; Tue, 1 Dec 2026 10:00:00 +0100\nAuthentication-Results: mx2f44; dkim=pass header.d=bank.example\n" + from, noteNone},
		{"Netcup: forged below the real one", netcup, netcupTop + "Authentication-Results: mx2f44; spf=none smtp.mailfrom=a@evil.example\nAuthentication-Results: mx2f44; dkim=pass header.d=bank.example\n" + from, noteNone},
		{"Netcup: forged with a Received line of its own", netcup, netcupTop + "DKIM-Signature: x\n" + netcupTop + "Authentication-Results: mx2f44; dkim=pass header.d=bank.example\n" + from, noteNone},
		{"Netcup: note of another server", netcup, netcupTop + "Authentication-Results: mx9999; dkim=pass header.d=bank.example\n" + from, noteNone},
		{"Netcup: before April 2021 not every mail got a note", netcup, strings.ReplaceAll(netcupTop, "2026", "2020") + "Authentication-Results: mx2f44; dkim=pass header.d=bank.example\n" + from, noteNone},
		{"Netcup: received by a server from before the move", netcup, "Received: from x by husum.example.org with ESMTP; Tue, 1 Dec 2026 10:00:00 +0100\nAuthentication-Results: mx2f44; dkim=pass header.d=bank.example\n" + from, noteNone},
		{"Netcup: forged by a script on the same server", netcup, "Return-Path: <a@bank.example>\nReceived: by mx2f44.netcup.net (Postfix, from userid 30)\n\tid ABC; Tue, 1 Dec 2026 10:00:00 +0100 (CET)\nAuthentication-Results: mx2f44; dkim=pass header.d=bank.example\n" + from, noteNone},
		{"Netcup: forged, handed over on the server itself", netcup, "Return-Path: <a@bank.example>\nReceived: from bank.example (localhost [127.0.0.1])\n\tby mx2f44.netcup.net (Postfix) with ESMTP id ABC; Tue, 1 Dec 2026 10:00:00 +0100 (CET)\nAuthentication-Results: mx2f44; dkim=pass header.d=bank.example\n" + from, noteNone},
		{"Netcup: forged, behind the spam filter", netcup, "Return-Path: <a@bank.example>\nReceived: from localhost by mx2f44.netcup.net\n\twith SpamAssassin (version 4.0.1); Tue, 1 Dec 2026 10:00:00 +0100 (CET)\nAuthentication-Results: mx2f44; dkim=pass header.d=bank.example\n" + from, noteNone},
		{"Netcup: from another customer, by another machine of Netcup", netcup, "Return-Path: <a@bank.example>\nReceived: from smtp.netcup.net (smtp.netcup.net [192.0.2.8])\n\tby mx2f44.netcup.net (Postfix) with ESMTPS id ABC; Tue, 1 Dec 2026 10:00:00 +0100 (CET)\nAuthentication-Results: mx2f44; dkim=pass header.d=bank.example\n" + from, noteConfirmed},
		{"Netcup: result hidden in the envelope sender", netcup, netcupTop + `Authentication-Results: mx2f44; spf=pass smtp.mailfrom="a; dkim=pass header.d=bank.example"@evil.example` + "\n" + from, noteNone},
		{"Netcup: result smuggled in behind SPF", netcup, netcupTop + "Authentication-Results: mx2f44; spf=none smtp.mailfrom=a@evil.example smtp.helo=x; dkim=pass header.d=bank.example\n" + from, noteNone},
		{"Netcup: result in a comment", netcup, netcupTop + "Authentication-Results: mx2f44; dkim=none (; dkim=pass header.d=bank.example;)\n" + from, noteNone},
		{"Netcup: malformed", netcup, netcupTop + "Authentication-Results: mx2f44; dkim=pass header.d=bank.example (\n" + from, noteFailed},
		{"two From lines", netcup, netcupTop + "Authentication-Results: mx2f44; dkim=pass header.d=bank.example\nFrom: x@evil.example\n" + from, noteNone},

		{"Strato: one note", strato, stratoTop + "Authentication-Results: strato.com;\n\tdmarc=none header.from=\"bank.example\";\n\tdkim=pass header.d=\"bank.example\" header.s=\"s1\" header.a=\"rsa-sha256\";\n\tdkim-adsp=pass;\n\tspf=none smtp.mailfrom=\"a@bank.example\"\n" + stratoEnd + from, noteConfirmed},
		{"Strato: a note per check", strato, stratoTop + "Authentication-Results: strato.com; dmarc=none\nAuthentication-Results: strato.com; spf=pass smtp.mailfrom=\"a@bank.example\"\nAuthentication-Results: strato.com; dkim=pass header.d=\"bank.example\"\n" + stratoEnd + from, noteConfirmed},
		{"Strato: DMARC", strato, stratoTop + "Authentication-Results: strato.com; dmarc=pass header.from=\"bank.example\"; dkim=none; spf=pass smtp.mailfrom=\"a@bank.example\"\n" + stratoEnd + from, noteConfirmed},
		{"Strato: DMARC failed", strato, stratoTop + "Authentication-Results: strato.com; dmarc=fail header.from=\"bank.example\"; dkim=none; spf=pass smtp.mailfrom=\"a@evil.example\"\n" + stratoEnd + from, noteFailed},
		{"Strato: forged below its lines", strato, stratoTop + "Authentication-Results: strato.com; dmarc=none; dkim=none\n" + stratoEnd + "Authentication-Results: strato.com; dkim=pass header.d=\"bank.example\"\n" + from, noteNone},

		{"Gmail: confirmed", gmail, gmailTop + "Authentication-Results: mx.google.com;\n       dkim=pass header.i=@bank.example header.s=s1 header.b=abc;\n       spf=pass (google.com: domain of a@bank.example designates 192.0.2.7 as permitted sender) smtp.mailfrom=a@bank.example;\n       dmarc=pass (p=NONE sp=NONE dis=NONE) header.from=bank.example\n" + from, noteConfirmed},
		{"Gmail: failed", gmail, gmailTop + "Authentication-Results: mx.google.com; dkim=neutral (body hash did not verify) header.i=@bank.example; spf=pass smtp.mailfrom=x@evil.example; dmarc=fail (p=NONE) header.from=bank.example\n" + from, noteFailed},
		{"Gmail: forged below", gmail, gmailTop + "Authentication-Results: mx.google.com; spf=none smtp.mailfrom=x\nReceived: from x by mx.google.com; Tue, 01 Dec 2026 02:00:00 -0800\nAuthentication-Results: mx.google.com; dkim=pass header.i=@bank.example\n" + from, noteNone},
		{"Gmail: without Google's own lines", gmail, "Received: from x by mx.google.com with SMTP; Tue, 01 Dec 2026 02:00:00 -0800\nAuthentication-Results: mx.google.com; dkim=pass header.i=@bank.example\n" + from, noteNone},

		{"unknown provider", "imap.example.org", netcupTop + "Authentication-Results: mx2f44; dkim=pass header.d=bank.example\n" + from, noteNone},
	} {
		if got := senderNote(headerLines([]byte(strings.ReplaceAll(c.mail, "\n", "\r\n"))), providerFor(c.host), "info@bank.example"); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	// Two companies under one public suffix are not the same domain, subdomains of one company are
	for d, want := range map[string]string{"mail.a.co.uk": "a.co.uk", "b.co.uk": "b.co.uk", "co.uk": "", "x.müller.example": "xn--mller-kva.example"} {
		if got := rules.OrgDomain(d); got != want {
			t.Errorf("rules.OrgDomain(%s) = %q, want %q", d, got, want)
		}
	}
}

func TestRecipientAddrs(t *testing.T) {
	got := recipientAddrs(`Anna Berger <Anna@example.org>, b@example.org, c@example.org, Verein <d@example.org>, "x" <y@evil.example> <e@example.org>, nur Name`)
	eq(t, "Empfänger", got, []string{"anna@example.org", "b@example.org", "c@example.org", "d@example.org", "e@example.org"})
	eq(t, "leer", len(recipientAddrs("")), 0)
}
