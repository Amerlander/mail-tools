package main

import (
	"context"
	"strings"
	"time"

	"mail-tools/internal/discover"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/search"
)

// newAccount: an account that is not entered yet, to show „Konto hinzufügen“
const newAccount = "neu@beispiel.de"

// demoDiscover finds a test server of its own for the addresses @beispiel.de and asks the internet for all others.
func demoDiscover(t *ohneTest, places *search.PlaceStore) func(context.Context, string) (discover.Server, error) {
	s := imaptest.Start(t, imaptest.Options{User: newAccount})
	s.Create(t, "Archiv")
	s.Add(t, "INBOX", roh(0, newAccount, mail{1, "Lisa <lisa@example.org>", "Schöne neue Adresse", "Kommt meine Mail an?", false}))
	go mehrMails(t, s, places)
	var real discover.Finder
	return func(ctx context.Context, address string) (discover.Server, error) {
		if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(address)), "@beispiel.de") {
			return real.Find(ctx, address)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second): // about as long as a real one takes
		}
		return discover.Server{Host: s.Host, Port: s.Port, Source: discover.Provider}, nil
	}
}
