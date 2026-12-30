package server

import (
	"context"
	"path/filepath"
	"testing"

	"mail-tools/internal/accounts"
	"mail-tools/internal/discover"
	"mail-tools/internal/vault"
)

func TestServerSuchen(t *testing.T) {
	dir := t.TempDir()
	h := New(Config{Port: 4780, Token: token,
		Accounts: &accounts.Store{File: filepath.Join(dir, "accounts.json")},
		Vault:    &vault.Vault{File: filepath.Join(dir, "vault.json")},
		Rules:    testRules(dir),
		Discover: func(_ context.Context, address string) (discover.Server, error) {
			if address != "a@verein.org" {
				return discover.Server{}, discover.ErrNotFound
			}
			return discover.Server{Host: "imap.verein.org", Port: 993, Source: discover.DNS}, nil
		}})
	for body, want := range map[string]string{
		`{"user":"a@verein.org"}`: `{"host":"imap.verein.org","oauth":false,"ok":true,"port":993,"source":"dns"}` + "\n",
		`{"user":"a@x.org"}`:      `{"error":"` + discover.ErrNotFound.Error() + `","ok":false}` + "\n",
	} {
		if w := do(h, "POST", "/api/konten/server", body, true); w.Code != 200 || w.Body.String() != want {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if w := do(h, "POST", "/api/konten/server", `{"user":"a@verein.org"}`, false); w.Code != 401 {
		t.Errorf("without the cookie: %d", w.Code)
	}
}
