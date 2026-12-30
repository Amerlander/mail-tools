package server

import (
	"cmp"
	"context"
	"slices"
	"time"

	"mail-tools/internal/rules"
	"mail-tools/internal/sorter"
)

// --- What the draft does to the rules that apply today: which of them it changes, takes out or puts right, with what is known of each (regelbefund.go),
// and the numbers before and after. For a draft that only adds rules there is nothing to say here.

// entwurfAlte: the rules of today and the draft.
type entwurfAlte struct {
	Since string             `json:"since,omitempty"` // the log of sorted mails begins here
	Was   int                `json:"was"`             // rules that apply today
	Now   int                `json:"now"`             // with the draft
	Hand  *entwurfHand       `json:"hand,omitempty"`  // nil: the owner moved no mail that is in the backup
	Rules []entwurfAlteRegel `json:"rules"`           // those taken out first, then by corrections
}

// entwurfHand: of N mails the owner moved by hand, how many the rules would put where they are now, today and with the draft.
type entwurfHand struct {
	N   int `json:"n"`
	Was int `json:"was"`
	Now int `json:"now"`
}

type entwurfAlteRegel struct {
	At          string       `json:"at"`
	ID          string       `json:"id"`
	Account     string       `json:"account,omitempty"`
	Text        string       `json:"text"` // the rule in words (rules.Rule.Label)
	Sentence    []rules.Part `json:"sentence"`
	Folder      string       `json:"folder"`
	What        string       `json:"what"`                  // „gelöscht“, „ausgeschaltet“, „geändert“; empty: as today, but its corrected mails go right now
	SentenceNow []rules.Part `json:"sentenceNow,omitempty"` // if that has changed
	FolderNow   string       `json:"folderNow,omitempty"`
	Note        string       `json:"note,omitempty"` // of a rule that has changed

	Spam      bool             `json:"spam,omitempty"`
	Logged    bool             `json:"logged"`        // the log knows what it sorts
	New       bool             `json:"new,omitempty"` // younger than two months, so no hits say nothing
	Sorted    int              `json:"sorted"`
	Last      string           `json:"last,omitempty"`
	Corrected int              `json:"corrected"`
	MovedTo   []entwurfZahl    `json:"movedTo,omitempty"`
	Hand      *entwurfHand     `json:"hand,omitempty"`
	Same      *entwurfZwilling `json:"same,omitempty"`  // an earlier rule that says the same
	Taken     []entwurfNimmt   `json:"taken,omitempty"` // earlier rules that took its mails in the backup, if they took all
	Fits      *int             `json:"fits,omitempty"`  // mails in the backup that fit; nil: not asked
	More      bool             `json:"more,omitempty"`  // at least
}

type entwurfZahl struct {
	Name string `json:"name"` // of a folder
	N    int    `json:"n"`
}

type entwurfNimmt struct {
	ID   string `json:"id"`
	Text string `json:"text"` // the rule in words
	N    int    `json:"n"`
}

type entwurfZwilling struct {
	Name     string       `json:"name"`
	Sentence []rules.Part `json:"sentence"`
	Folder   string       `json:"folder"`
}

// alteRegeln fills entwurfPlan.alte.
func (s *server) alteRegeln(ctx context.Context, x *entwurfPlan, src rules.Source, roh []entwurfRoh) error {
	if !slices.ContainsFunc(x.konten, func(k entwurfKonto) bool { return !k.First }) { // nothing has sorted there yet
		return nil
	}
	heute := s.Rules()
	vorher, err := heute.Every()
	if err != nil {
		return err
	}
	nachher, err := src.Every()
	if err != nil {
		return err
	}
	folders, err := heute.Folders()
	if err != nil {
		return err
	}
	foldersNeu, err := src.Folders()
	if err != nil {
		return err
	}
	fresh, other, gone := rules.Changed(vorher, nachher)
	grund, err := heute.Reasons()
	if err != nil {
		return err
	}
	jetzt := map[regelStelle]*rules.Rule{} // rule of today -> what became of it, nil if it is gone
	for _, r := range other {
		if grund(r) != "" || !slices.ContainsFunc(vorher, func(o *rules.Rule) bool { return stelle(o) == stelle(r) && o.Sorts(r) }) {
			jetzt[stelle(r)] = r
		}
	}
	for _, r := range gone {
		jetzt[stelle(r)] = nil
		for _, f := range fresh { // moved to another file
			if f.ID == r.ID && f.FileAccount() == r.FileAccount() && f.Account == r.Account {
				jetzt[stelle(r)] = f
			}
		}
	}

	var konten []handKonto
	var names []string
	for _, r := range roh {
		k := handKonto{name: r.name, neu: r.regeln}
		if k.heute, err = heute.Load(r.name); err != nil {
			return err
		}
		if k.bekannte, err = s.bekannte(r.name); err != nil {
			return err
		}
		ziel := func(folders rules.Folders, conf sorter.Conf) func(string) string {
			return func(key string) string {
				f, _ := folders.Get(key)
				path, _ := zielOrt(x.ordner[r.name], f, conf)
				return path
			}
		}
		k.zielHeute, k.zielNeu = ziel(folders, r.confHeute), ziel(foldersNeu, r.conf)
		konten, names = append(konten, k), append(names, r.name)
	}
	hand, err := s.handProbe(ctx, konten)
	if err != nil {
		return err
	}
	besser := func(id string) bool { z := hand.jeRegel[id]; return z != nil && z[2] > z[1] }
	b, err := s.regelBefunde(ctx, names, func(r *rules.Rule) bool {
		_, dran := jetzt[stelle(r)]
		return dran || besser(r.ID)
	})
	if err != nil {
		return err
	}

	out := &entwurfAlte{Was: len(rules.Enabled(vorher)), Now: len(rules.Enabled(nachher)), Rules: []entwurfAlteRegel{}}
	if !b.since.IsZero() {
		out.Since = b.since.UTC().Format(time.RFC3339)
	}
	if hand.n > 0 {
		out.Hand = &entwurfHand{hand.n, hand.heute, hand.neu}
	}
	ziele := zielNamen(folders)
	worte := func(id string) string {
		if i := slices.IndexFunc(vorher, func(r *rules.Rule) bool { return r.ID == id }); i >= 0 {
			return vorher[i].Label()
		}
		return ""
	}
	for _, f := range b.regeln {
		r := f.rule
		z := entwurfAlteRegel{At: r.At, ID: r.ID, Account: cmp.Or(r.FileAccount(), r.Account), Text: r.Label(), Sentence: r.Sentence(), Folder: r.FolderName(), Spam: f.spam, Logged: f.log, New: f.neu,
			Sorted: f.n, Corrected: f.hand, More: f.mehr}
		if n, dran := jetzt[stelle(r)]; dran && n == nil {
			z.What = "gelöscht"
		} else if dran && n.Disabled {
			z.What = "ausgeschaltet"
		} else if dran {
			z.What, z.Note = "geändert", grund(n)
			if n.Condition() != r.Condition() {
				z.SentenceNow = n.Sentence()
			}
			if n.FolderName() != r.FolderName() {
				z.FolderNow = n.FolderName()
			}
		}
		if !f.last.IsZero() {
			z.Last = f.last.UTC().Format(time.RFC3339)
		}
		for _, dest := range nachZahl(f.handNach) {
			z.MovedTo = append(z.MovedTo, entwurfZahl{ziele.wort(dest), f.handNach.Get(dest)})
		}
		if h := hand.jeRegel[r.ID]; h != nil {
			z.Hand = &entwurfHand{h[0], h[1], h[2]}
		}
		if g := f.gleich; g != nil {
			z.Same = &entwurfZwilling{g.ID, g.Sentence(), g.FolderName()}
		} else if f.geprueft {
			z.Fits = &f.passt
			if f.verdeckt() {
				for _, id := range nachZahl(f.genommen) {
					z.Taken = append(z.Taken, entwurfNimmt{id, worte(id), f.genommen.Get(id)})
				}
			}
		}
		out.Rules = append(out.Rules, z)
	}
	slices.SortStableFunc(out.Rules, func(a, b entwurfAlteRegel) int {
		weg := func(r entwurfAlteRegel) int {
			if r.What == "gelöscht" || r.What == "ausgeschaltet" {
				return 0
			}
			return 1
		}
		return cmp.Or(weg(a)-weg(b), b.Corrected-a.Corrected)
	})
	if len(out.Rules) > 0 {
		x.alte = out
	}
	return nil
}
