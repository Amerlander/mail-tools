package main

import (
	"fmt"
	"os"

	"mail-tools/internal/accounts"
)

// agentAnlegen (--agent) does what someone would do on the page before Claude Code can come in: back up, so that there is
// something to search, switch the access on and add an agent. The passkey is left to a person at the browser.
func agentAnlegen(port int, token string) error {
	api := newDemoAPI(port, token)

	// An earlier demo's folder (--dir) may have the agent already: its token cannot be shown again
	var stand struct{ Agents []struct{ Name string } }
	if err := api.frage("GET", "/api/agenten", nil, &stand); err != nil {
		return err
	}
	if err := api.frage("POST", "/api/backup/run", map[string]any{"accounts": "all", "mode": "inkrementell"}, nil); err != nil {
		return err
	}
	if _, err := api.jobDone("/api/backup/job"); err != nil {
		return fmt.Errorf("--agent: das Backup: %w", err)
	}
	if err := api.frage("PUT", "/api/agenten", map[string]any{"enabled": true}, nil); err != nil {
		return err
	}
	if len(stand.Agents) > 0 {
		fmt.Fprintln(os.Stderr, "Der Agent", stand.Agents[0].Name, "ist noch von der früheren Demo da, sein Befehl lässt sich nicht noch einmal zeigen.")
		return nil
	}
	konten := []string{}
	for _, k := range demoKonten {
		konten = append(konten, accounts.DeriveName(k.user))
	}
	var neu struct{ Befehl string }
	if err := api.frage("POST", "/api/agenten", map[string]any{"name": "Claude Code", "accounts": konten}, &neu); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Agent für Claude Code (danach den Passkey unter Einstellungen › Programm einrichten):")
	fmt.Fprintln(os.Stderr, neu.Befehl)
	return nil
}
