package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"mail-tools/internal/accounts"
	"mail-tools/internal/assistant/standin"
	"mail-tools/internal/imapx/imaptest"
)

// setUpWithAI (--ki-regeln) goes through the setup of --leer by the way with the AI, as someone would on the page: connects two accounts, chooses „Postfach sortieren“ for both, lets the
// stand-in suggest folders and rules, applies its draft and moves the mails.
func setUpWithAI(port int, token string) error {
	s := aiSetup{newDemoAPI(port, token)}
	var draft aiDraft
	for _, step := range []struct {
		name string
		do   func() error
	}{
		{"Datenordner prüfen", s.checkNew},
		{fullAccount + " verbinden", func() error { return s.connect(fullAccount, false) }},
		{secondAccount + " verbinden", func() error { return s.connect(secondAccount, true) }},
		{"Methode wählen", func() error {
			return s.api.frage("PUT", "/api/einrichtung", map[string]any{"method": accounts.SortServer, "all": true}, nil)
		}},
		{"Vorschlag des Assistenten", s.suggest},
		{"Probelauf des Entwurfs", func() (err error) { draft, err = s.tried(); return err }},
		{"Entwurf übernehmen", func() error {
			return s.api.frage("POST", "/api/entwurf/uebernehmen", map[string]any{"token": draft.Token}, nil)
		}},
		{"Mails verschieben", func() error { return s.move(draft.Plan.DryRunID) }},
		{"Einrichtung abschließen", s.finish},
	} {
		if err := step.do(); err != nil {
			return fmt.Errorf("--ki-regeln, %s: %w", step.name, err)
		}
	}
	return nil
}

// demoOption is one that was given, or not.
type demoOption struct {
	name string
	on   bool
}

// goesNotWith: the first of these options that was given cannot be combined with option, and why.
func goesNotWith(option, why string, others ...demoOption) error {
	for _, o := range others {
		if o.on {
			return fmt.Errorf("%s geht nicht zusammen mit %s: %s", option, o.name, why)
		}
	}
	return nil
}

type aiSetup struct{ api *demoAPI }

type aiState struct {
	Open    bool
	Account *struct{ Name string }
}

type aiDraft struct {
	Open     bool
	Token    string
	Problems []string
	Plan     *struct {
		DryRunID      string
		Stale, Partly bool
	}
}

// checkNew: the folder of an earlier demo (--dir) has its accounts and rules already.
func (s aiSetup) checkNew() error {
	var st aiState
	if err := s.api.frage("GET", "/api/einrichtung", nil, &st); err != nil {
		return err
	}
	if !st.Open || st.Account != nil {
		return errors.New("hier gibt es schon Konten. Nimm einen neuen Ordner, oder öffne diesen mit --leer statt --ki-regeln")
	}
	return nil
}

func (s aiSetup) connect(address string, another bool) error {
	var found struct {
		OK    bool
		Error string
		Host  string
		Port  int
	}
	if err := s.api.frage("POST", "/api/einrichtung/server", map[string]any{"user": address}, &found); err != nil {
		return err
	}
	if !found.OK {
		return errors.New(found.Error)
	}
	var protection struct{ Mode string } // the one the page would choose, see --hello
	if err := s.api.frage("GET", "/api/einrichtung/schutz", nil, &protection); err != nil {
		return err
	}
	return s.api.frage("POST", "/api/einrichtung/verbinden", map[string]any{"user": address, "host": found.Host, "port": found.Port, "password": imaptest.Password,
		"mode": protection.Mode, "another": another}, nil)
}

// suggest lets the assistant work until it is done. Whatever it asks gets the answer that its mails go into a folder of their own.
func (s aiSetup) suggest() error {
	if err := s.api.frage("POST", "/api/assistent", map[string]any{"action": "setup", "first": true}, nil); err != nil {
		return err
	}
	for {
		talk, err := s.talkRests()
		switch {
		case err != nil:
			return err
		case talk == nil:
			return errors.New("das Gespräch mit dem Assistenten ist weg")
		case talk.State == "done":
			return nil
		case talk.State != "asks":
			if talk.Problem != nil {
				return errors.New(talk.Problem.Text)
			}
			return fmt.Errorf("der Assistent hat aufgehört (%s)", talk.State)
		}
		answers := make([][]string, len(talk.Open))
		for i := range answers {
			answers[i] = []string{standin.OwnFolder}
		}
		if err := s.api.frage("POST", "/api/assistent/nachricht", map[string]any{"answers": answers}, nil); err != nil {
			return err
		}
	}
}

type aiTalk struct {
	State    string
	Problem  *struct{ Text string }
	Open     []struct{ Text string }
	Messages []struct {
		Text  string
		Steps []string
	}
}

// talkRests waits until the assistant is done, asks or has stopped; nil: there is no talk any more. A dry run it makes is a job of the sorter, which
// shows more of its progress than the talk does.
func (s aiSetup) talkRests() (talk *aiTalk, err error) {
	const path = "/api/assistent"
	err = stockt(geduld, func() (stand []seenJob, done bool, err error) {
		var st struct{ Talk json.RawMessage }
		if err := s.api.frage("GET", path, nil, &st); err != nil {
			return nil, false, err
		}
		if talk = nil; st.Talk != nil {
			if err := json.Unmarshal(st.Talk, &talk); err != nil {
				return nil, false, err
			}
		}
		if talk == nil || talk.State != "running" {
			return nil, true, nil
		}
		seen := seenJob{path: path, raw: st.Talk, Status: talk.State}
		for _, m := range talk.Messages {
			if seen.Log = append(seen.Log, m.Steps...); m.Text != "" {
				seen.Log = append(seen.Log, m.Text)
			}
		}
		job, err := s.api.job("/api/sorter/job")
		return []seenJob{seen, job}, false, err
	})
	return talk, err
}

// tried: the draft with a dry run that can move its mails. The assistant has made one; only if that does not fit any more there is another.
func (s aiSetup) tried() (d aiDraft, err error) {
	for n := 0; ; n++ {
		d = aiDraft{}
		if err := s.api.frage("GET", "/api/entwurf", nil, &d); err != nil {
			return d, err
		}
		switch {
		case !d.Open:
			return d, errors.New("es gibt keinen Entwurf")
		case len(d.Problems) > 0:
			return d, errors.New(d.Problems[0])
		case d.Plan != nil && !d.Plan.Stale && !d.Plan.Partly:
			return d, nil
		case n > 0:
			return d, errors.New("der Probelauf passt nicht zum Entwurf")
		}
		if err := s.job("/api/entwurf/probelauf", nil); err != nil {
			return d, err
		}
	}
}

func (s aiSetup) move(dryRunID string) error {
	return s.job("/api/entwurf/verschieben", map[string]any{"dryRunId": dryRunID})
}

// job starts one with a POST and waits until it is done.
func (s aiSetup) job(path string, body any) error {
	var started struct{ ID string }
	if err := s.api.frage("POST", path, body, &started); err != nil {
		return err
	}
	job, err := s.api.jobDone("/api/sorter/job")
	switch {
	case err != nil:
		return err
	case job.ID != started.ID:
		return errors.New("inzwischen läuft eine andere Aufgabe")
	}
	var moved struct {
		Results []struct {
			Account        string
			Moved, Planned int
		}
	}
	if err := json.Unmarshal(job.raw, &moved); err != nil {
		return err
	}
	for _, r := range moved.Results {
		if r.Moved > 0 {
			fmt.Fprintf(os.Stderr, "%s: %d von %d Mails sortiert\n", r.Account, r.Moved, r.Planned)
		}
	}
	return nil
}

// finish: moving has dealt with both accounts already, unless it left a mail behind.
func (s aiSetup) finish() error {
	var st aiState
	if err := s.api.frage("PUT", "/api/einrichtung", map[string]any{"done": true, "all": true}, &st); err != nil {
		return err
	}
	if st.Open {
		return errors.New("die Einrichtung ist noch offen")
	}
	return nil
}
