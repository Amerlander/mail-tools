package main

import (
	"testing"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/lang"
	"mail-tools/internal/vault"
)

// A demo starts again in the folder of an earlier one (--dir), whatever the language: the vault that is there is used.
func TestStartAgain(t *testing.T) {
	t.Cleanup(func() { lang.Set(lang.German) })
	for _, l := range []lang.Language{lang.German, lang.English} {
		t.Run(string(l), func(t *testing.T) {
			lang.Set(l)
			dir := t.TempDir()
			for start := 1; start <= 2; start++ {
				servers := &ohneTest{}
				t.Cleanup(servers.aufraeumen)
				store, v := accounts.Open(dir), vault.Open(dir)
				v.Prompt = func(string) (string, error) { return master, nil }
				if err := kontenAnlegen(servers, store, v, "http://sender.example", false, false); err != nil {
					t.Fatalf("start %d: %v", start, err)
				}
				for _, k := range demoKonten {
					if pw, ok, err := v.Get(accounts.DeriveName(k.user)); err != nil || !ok || pw != imaptest.Password {
						t.Errorf("start %d, password of %s: %q %v %v", start, k.user, pw, ok, err)
					}
				}
			}
		})
	}
}
