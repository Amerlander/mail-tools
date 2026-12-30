package main

import (
	"errors"
	"fmt"
	"os"
	"slices"

	"mail-tools/internal/rules"
)

// demoRules: the own rules of --benutzt, each for mails the demo has. „Töpferhof Lindenau“ gets none: the overview shows that sender under
// „Braucht dich“. The senders of the last three would be set aside otherwise; without them the overview has room for all that are, „Bank Lindenau“ too,
// whose check failed.
var demoRules = []rules.OwnRule{
	// Good to know, nothing to do: these only suggest their folder („Zum Durchgehen“), so their mails stay in the inbox until then
	{Folder: "lesen", Suggest: true, Conditions: []rules.Condition{{Field: "from", Value: "turnverein-lindenau.example"}}},
	{Folder: "bestellungen", Suggest: true, Conditions: []rules.Condition{{Field: "from", Value: "stadtbuecherei-lindenau.example"}}},
	{Folder: "bestellungen", Suggest: true, Conditions: []rules.Condition{{Field: "from", Value: "fahrrad-kruse.example"}}},
	{Folder: "server", Suggest: true, Conditions: []rules.Condition{{Field: "subject", Value: "backup successful"}}},

	{Folder: rules.InboxKey, Conditions: []rules.Condition{{Field: "from", Value: "museum-lindenau.example"}}},
	{Folder: rules.InboxKey, Conditions: []rules.Condition{{Field: "subject", Value: "Workshop"}}}, // Keramik Athen, and Anna Berger's request
	{Folder: "lesen", Conditions: []rules.Condition{{Field: "from", Value: "Handwerk heute"}}},
}

// benutzen (--benutzt) brings the demo into the state it has after some use: own rules and two runs. The first
// one learns whom the owner knows, the second one sets the mails of new senders without a confirmation aside.
func benutzen(port int, token string) error {
	api := newDemoAPI(port, token)

	// An earlier demo's folder (--dir) may have the rules already
	var da []rules.OwnRule
	if err := api.frage("GET", "/api/regeln/eigene", nil, &da); err != nil {
		return fmt.Errorf("--benutzt: %w", err)
	}
	for _, r := range demoRules {
		if slices.ContainsFunc(da, func(d rules.OwnRule) bool {
			return d.Folder == r.Folder && d.Account == r.Account && d.Suggest == r.Suggest && slices.Equal(d.Conditions, r.Conditions)
		}) {
			continue
		}
		if err := api.frage("POST", "/api/regeln/eigene", r, nil); err != nil {
			return fmt.Errorf("--benutzt: %w", err)
		}
	}
	for n := 1; n <= 2; n++ {
		if err := ablaufen(api); err != nil {
			return fmt.Errorf("--benutzt, Lauf %d: %w", n, err)
		}
	}
	return nil
}

// ablaufen also waits for the search index, which the program updates after every backup: whom the owner knows stands there, and
// a run that starts earlier stops the update and sets nothing aside.
func ablaufen(api *demoAPI) error {
	before, err := api.index()
	if err != nil {
		return err
	}
	if err := api.frage("POST", "/api/kurz/run", map[string]any{}, nil); err != nil {
		return err
	}
	run, err := api.jobDone("/api/kurz/job", "/api/backup/job", "/api/sorter/job")
	switch {
	case err != nil:
		return err
	case run.Problem:
		return errors.New(run.Message)
	}
	if err := api.indexDone(before); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, run.Message)
	return nil
}
