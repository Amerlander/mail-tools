package server

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"os"
	"path"
	"slices"

	"mail-tools/internal/backup"
	"mail-tools/internal/lang"
	"mail-tools/internal/sorter"
)

// --- API: the comparison before mails move, on the server or in the backup (backup.go): how many mails the folders hold
// now and afterwards. It counts the folders mails come from or go to, one name for all accounts. For the server it also says which mails stay in the inbox of the server while the backup has them in
// a folder, and why.

type vergleich struct {
	Moves   int            `json:"moves"`
	Created int            `json:"created"` // folders that are new, in one account at least
	Folders []ordnerBilanz `json:"folders"` // the ones mails leave first, then by the number of mails that come
	Differs bleibtAnders   `json:"differs"`
}

type ordnerBilanz struct {
	Folder string   `json:"folder"`
	Now    int      `json:"now"`
	After  int      `json:"after"`
	New    bool     `json:"new,omitempty"`   // no account has it yet
	NewIn  []string `json:"newIn,omitempty"` // these accounts do not have it yet, others do
}

// bleibtAnders: mails that stay in the inbox of the server although they lie elsewhere in the backup.
type bleibtAnders struct {
	Star    int `json:"star"`
	ByHand  int `json:"byHand"`
	Old     int `json:"old"` // from before „Mails ab“
	Waiting int `json:"waiting"`
}

// serverStand: what the comparison needs to know of the server beside the plan.
type serverStand struct {
	mails map[string]int // by path of the folder; one that could not be counted is missing
	old   []string       // Message-IDs of the mails in the inbox from before „Mails ab“
}

// leseStand counts on the connection of the dry run. The moves do not depend on it, so what the server refuses is left out.
// mitAlten: also which mails are from before „Mails ab“.
func leseStand(ctx context.Context, c *sorter.IMAP, p *sorter.Plan, mitAlten bool) serverStand {
	st := serverStand{mails: map[string]int{}}
	count := func(folder string) {
		if _, ok := st.mails[folder]; ok || slices.Contains(p.ToCreate, folder) {
			return
		}
		if n, err := c.CountMails(ctx, folder); err == nil {
			st.mails[folder] = n
		}
	}
	for _, src := range p.Sources {
		if len(src.Items) > 0 {
			count(src.Source)
		}
		for _, it := range src.Items {
			count(it.Dest)
		}
		if p.Since != nil && mitAlten && !src.Own {
			ids, _ := c.IDsBefore(ctx, src.Source, *p.Since)
			st.old = append(st.old, ids...)
		}
	}
	return st
}

// bilanz adds up moves by the name of the folder.
type bilanz struct {
	order []string
	by    map[string]*posten
}

type posten struct {
	ordnerBilanz
	in, out  int
	accounts []string // whose folder is counted
}

func (p *posten) kennt(account string) bool { return slices.Contains(p.accounts, account) }

func (b *bilanz) folder(name string) *posten {
	if b.by == nil {
		b.by = map[string]*posten{}
	}
	p := b.by[name]
	if p == nil {
		p = &posten{ordnerBilanz: ordnerBilanz{Folder: name, New: true}}
		b.by[name] = p
		b.order = append(b.order, name)
	}
	return p
}

// add counts a folder of an account once. da: it exists there; the row is new only if it does nowhere.
func (b *bilanz) add(name, account string, n int, da bool) {
	p := b.folder(name)
	p.Now += n
	p.accounts = append(p.accounts, account)
	if da {
		p.New = false
	} else {
		p.NewIn = append(p.NewIn, account)
	}
}

func (b *bilanz) move(from, to string) {
	b.folder(from).out++
	b.folder(to).in++
}

func (b *bilanz) vergleich() vergleich {
	v := vergleich{Folders: []ordnerBilanz{}}
	rows := []*posten{}
	for _, name := range b.order {
		p := b.by[name]
		p.After = p.Now + p.in - p.out
		v.Moves += p.in
		if len(p.NewIn) > 0 && p.in > 0 {
			v.Created++
		}
		if p.New {
			p.NewIn = nil
		}
		rows = append(rows, p)
	}
	slices.SortStableFunc(rows, func(x, y *posten) int { return cmp.Or(cmp.Compare(y.out, x.out), cmp.Compare(y.in, x.in)) })
	for _, p := range rows {
		v.Folders = append(v.Folders, p.ordnerBilanz)
	}
	return v
}

// regelStand: the fingerprint of the rules as they are now, by account. One whose rules cannot be read is missing.
func (s *server) regelStand(names []string) map[string]string {
	out := map[string]string{}
	rs, err := s.resortRules()
	if err != nil {
		return out
	}
	for _, name := range names {
		if fp, err := rs.Fingerprint(name); err == nil {
			out[name] = fp
		}
	}
	return out
}

// sorterGilt: GET /api/sorter/dryrun/{id}/gilt, whether a comparison of folders sorted again can be shown once more instead of a new one: it can
// still be applied, and the rules are the ones it was made with, whoever may have changed them.
func (s *server) sorterGilt(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.aufraeumen()
	d := s.dryRuns[r.PathValue("id")]
	s.mu.Unlock()
	gilt := d != nil && d.agent == "" && d.setup == nil && d.entwurf == nil && len(d.rules) == len(d.names) && maps.Equal(d.rules, s.regelStand(d.names))
	sendJSON(w, 200, map[string]bool{"valid": gilt})
}

// sorterVergleich: GET /api/sorter/dryrun/{id}/vergleich, for a dry run that can still be applied.
func (s *server) sorterVergleich(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	d := s.dryRuns[r.PathValue("id")]
	s.mu.Unlock()
	if d == nil || d.agent != "" || d.setup != nil || d.entwurf != nil {
		sendJSON(w, 404, apiError{Error: lang.T("Die Vorschau gibt es nicht mehr. Den Vergleich neu ansehen.")})
		return
	}
	var b bilanz
	var differs bleibtAnders
	ziele := s.zielNamen()
	for _, account := range d.names {
		p, st := d.plans[account], d.stand[account]
		gezaehlt := map[string]bool{}
		zaehle := func(folder string) string {
			name := ziele.name(folder)
			if !gezaehlt[folder] {
				gezaehlt[folder] = true
				b.add(name, account, st.mails[folder], !slices.Contains(p.ToCreate, folder))
			}
			return name
		}
		for _, src := range p.Sources {
			for _, it := range src.Items {
				if from, to := zaehle(src.Source), zaehle(it.Dest); !it.Offered { // the row of an offer is there for the case that it is ticked
					b.move(from, to)
				}
			}
		}
		if d.neu == nil {
			s.bleibtAnders(account, p, st, &differs)
		}
		d.imBackup[account].bilanz(&b, ziele, account)
	}
	v := b.vergleich()
	v.Differs = differs
	sendJSON(w, 200, v)
}

// bilanz adds what moves in the backup of the account. If anything does, every folder of the account in the comparison also counts the mails that are only there.
func (n *neuImBackup) bilanz(b *bilanz, z zielNamen, account string) {
	if len(n.items()) == 0 {
		return
	}
	je, da := map[string]int{}, map[string]bool{}
	for _, c := range n.counts {
		name := z.name(c.Folder)
		je[name], da[name] = je[name]+c.N, true
	}
	gezaehlt := map[string]bool{}
	for _, name := range b.order { // those its server was asked for
		if b.by[name].kennt(account) {
			gezaehlt[name] = true
			b.by[name].Now += je[name]
		}
	}
	zaehle := func(folder string) string {
		name := z.name(folder)
		if !gezaehlt[name] {
			gezaehlt[name] = true
			b.add(name, account, je[name], da[name] || !n.allein)
		}
		return name
	}
	for _, it := range n.items() {
		if from, to := zaehle(path.Dir(it.Rel)), zaehle(it.ToMailbox); !it.Offered {
			b.move(from, to)
		}
	}
}

// bleibtAnders adds the mails of the account that stay in the inbox while the backup has them elsewhere. A backup that cannot be read says
// nothing about that.
func (s *server) bleibtAnders(account string, p *sorter.Plan, st serverStand, out *bleibtAnders) {
	if s.Backup == nil {
		return
	}
	dataDir, err := s.dataDir()
	if err != nil {
		return
	}
	ids := map[string]*int{}
	merke := func(m sorter.Mail, n *int) {
		if m.MessageID != nil {
			ids[*m.MessageID] = n
		}
	}
	for _, id := range st.old {
		ids[id] = &out.Old
	}
	for _, m := range p.Starred {
		merke(m, &out.Star)
	}
	for _, m := range p.Kept {
		merke(m, &out.ByHand)
	}
	for _, m := range slices.Concat(p.Waiting, p.Suggest) {
		merke(m.Mail, &out.Waiting)
	}
	list := []string{}
	for id := range ids {
		list = append(list, id)
	}
	for _, src := range p.Sources { // elsewhere means: in none of the folders that are sorted
		if src.Own {
			continue
		}
		weg, err := backup.Elsewhere(dataDir, account, src.Source, list)
		if err != nil {
			return
		}
		list = slices.DeleteFunc(list, func(id string) bool { return !weg[id] })
	}
	for _, id := range list {
		*ids[id]++
	}
}

type resortVorschau struct {
	vergleich
	Accounts []vorschauKonto `json:"accounts"`
}

// resortVorschauGet: GET /api/backup/resort/plan/{id}, what „Backup und Postfach vergleichen“ (abgleich.go) would move in the backup.
func (s *server) resortVorschauGet(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	d := s.resortPlans[r.PathValue("id")]
	s.mu.Unlock()
	if d == nil {
		sendJSON(w, 404, apiError{Error: lang.T("Die Vorschau gibt es nicht mehr. Den Vergleich neu ansehen.")})
		return
	}
	dataDir, err := s.dataDir()
	if err != nil {
		statusFehler(w, err)
		return
	}
	var b bilanz
	out := resortVorschau{Accounts: []vorschauKonto{}}
	ziele := s.zielNamen()
	for _, p := range []*backup.ResortPlan{d.abgleich.ResortPlan} {
		counts, err := backup.FolderCounts(dataDir, p.Account, nil)
		if err != nil {
			statusFehler(w, err)
			return
		}
		root, err := backup.AccountRoot(dataDir, p.Account)
		if err != nil {
			statusFehler(w, err)
			return
		}
		gezaehlt := map[string]bool{}
		zaehle := func(folder string) string {
			name := ziele.name(folder)
			if gezaehlt[folder] {
				return name
			}
			gezaehlt[folder] = true
			c, da := backup.CountIn(counts, folder)
			if !da { // no mail there; the folder may be all the same
				abs := backup.SafeJoin(root, folder)
				_, err := os.Stat(abs)
				da = abs != "" && err == nil
			}
			b.add(name, p.Account, c.N, da)
			return name
		}
		k := vorschauKonto{Account: p.Account, Mails: []vorschauMail{}, Stay: []bleibtMail{}}
		for i, it := range p.Items {
			from, to := zaehle(path.Dir(it.Rel)), zaehle(it.ToMailbox)
			b.move(from, to)
			k.Mails = append(k.Mails, vorschauMail{ID: i, Folder: to, From: it.From, Subject: it.Subject, Source: from, Path: it.Rel})
		}
		out.Accounts = append(out.Accounts, k)
	}
	out.vergleich = b.vergleich()
	sendJSON(w, 200, out)
}
