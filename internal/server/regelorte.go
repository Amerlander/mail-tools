package server

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// --- API: where rules apply (internal/rules/place.go, internal/sorter/folderrules.go): the folders a rule can be made for, how many mails lie in one,
// and the default folder of an account, in which the rules without a folder of their own sort (sorter.sources in accounts.json). Only accounts that are
// sorted on their server take part.
//
// A rule for a folder is meant for the mails that come in after it was saved. So saving asks the server how far the folder has got and writes that
// down (sorter.MarkRule). If the server cannot be asked, the rule is saved all the same, and the next run writes it down.

const ortFrist = 20 * time.Second // so long saving a rule waits for the servers

type regelOrt struct {
	Name     string   `json:"name"`  // as a rule says it
	Label    string   `json:"label"` // as the interface calls it
	Accounts []string `json:"accounts"`
}

type standardOrt struct {
	Account string `json:"account"`
	Label   string `json:"label"`           // of its default folder
	Known   bool   `json:"known"`           // its folders are known; else only a look at its server tells
	Inbox   bool   `json:"inbox,omitempty"` // the default folder is the inbox
}

type regelOrte struct {
	Accounts []standardOrt `json:"accounts"`
	Folders  []regelOrt    `json:"folders"`
}

// ordnerVon: the folders of an account as its server last listed them. known is false if nobody has asked it yet.
func (s *server) ordnerVon(name string) (list []sorter.FolderInfo, known bool) {
	s.gemerkt.mu.Lock()
	defer s.gemerkt.mu.Unlock()
	if list = s.ordnerListenLaden()[name].liste(); len(list) > 0 {
		return list, true
	}
	return []sorter.FolderInfo{{Path: "INBOX", Delimiter: "/"}}, false
}

// standardOrdner: the default folder, of sorter.sources.
func standardOrdner(sources []string) string {
	if len(sources) == 0 {
		return "INBOX"
	}
	return sources[0]
}

func istPosteingang(path string) bool { return strings.EqualFold(path, "INBOX") }

// regelOrteGet: GET /api/regeln/orte, asks no server.
func (s *server) regelOrteGet(w http.ResponseWriter, r *http.Request) {
	out, err := s.regelOrte()
	if err != nil {
		regelFehler(w, err)
		return
	}
	sendJSON(w, 200, out)
}

// regelOrte: the folders rules can be made for. A target folder of a rule can be named before its first mail creates it.
func (s *server) regelOrte() (*regelOrte, error) {
	konten, err := sorter.SortAccounts(s.Accounts)
	if err != nil {
		return nil, err
	}
	src := s.Rules()
	folders, err := src.Folders()
	if err != nil {
		return nil, err
	}
	ziele := zielNamen(folders)
	out := &regelOrte{Accounts: []standardOrt{}, Folders: []regelOrt{}}
	by := map[string]int{}
	add := func(account, name, label string) {
		i, ok := by[rules.PlaceKey(name)]
		if !ok {
			i = len(out.Folders)
			by[rules.PlaceKey(name)] = i
			out.Folders = append(out.Folders, regelOrt{Name: name, Label: label})
		}
		if !slices.Contains(out.Folders[i].Accounts, account) {
			out.Folders[i].Accounts = append(out.Folders[i].Accounts, account)
		}
	}
	for _, k := range konten {
		rs, err := src.Load(k.Name)
		if err != nil {
			return nil, err
		}
		list, known := s.ordnerVon(k.Name)
		conf := sorter.ConfOf(k)
		standard := standardOrdner(conf.Sources)
		out.Accounts = append(out.Accounts, standardOrt{k.Name, ziele.name(standard), known, istPosteingang(standard)})
		orte := sorter.RuleFolders(list, conf, folders.Unconfirmed())
		zielAn := map[string]rules.Folder{} // path on the server -> the target of the rules that goes there: its name holds for every account
		var fehlend []rules.Folder
		for _, f := range folders {
			res, err := sorter.ResolveFolders(list, rules.Folders{f}, conf)
			if err != nil {
				continue // several folders have the name of the target: the owner has to choose first
			}
			if path := res.Resolved[f.Key]; path != "" {
				if _, da := zielAn[path]; !da {
					zielAn[path] = f
				}
			} else if res.Missing[f.Key] != "" && slices.ContainsFunc(rs, func(r *rules.Rule) bool { return r.Folder == f.Key && !r.Disabled }) {
				fehlend = append(fehlend, f)
			}
		}
		for _, o := range orte {
			if f, ok := zielAn[o.Path]; ok {
				add(k.Name, strings.Join(f.Path, "/"), ziele.name(o.Path))
			} else if istPosteingang(o.Path) {
				add(k.Name, rules.Inbox, "INBOX")
			} else {
				add(k.Name, o.Name, ziele.name(o.Path))
			}
		}
		for _, f := range fehlend {
			if o := (rules.OwnRule{Folder: f.Key, In: strings.Join(f.Path, "/")}); o.In != "" && s.ortErlaubt(o.In, folders) {
				add(k.Name, o.In, f.Name())
			}
		}
	}
	slices.SortFunc(out.Folders, func(a, b regelOrt) int {
		return cmp.Or(-cmp.Compare(b2i(a.Name == rules.Inbox), b2i(b.Name == rules.Inbox)), strings.Compare(rules.FoldText(a.Label), rules.FoldText(b.Label)))
	})
	return out, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ortErlaubt: a target folder rules may take mails out of: none for spam, trash or new senders.
func (s *server) ortErlaubt(name string, folders rules.Folders) bool {
	key := rules.PlaceKey(name)
	return !strings.HasPrefix(key, "spam") && key != rules.PlaceKey("Papierkorb") && key != rules.PlaceKey(strings.Join(folders.Unconfirmed().Path, "/"))
}

// ortKonten: the sorted accounts a rule applies to.
func (s *server) ortKonten(account string) ([]accounts.Account, error) {
	konten, err := sorter.SortAccounts(s.Accounts)
	return slices.DeleteFunc(konten, func(k accounts.Account) bool { return account != "" && k.Name != account }), err
}

// ortPruefen: whether the folder of a rule makes sense on its accounts, by their folders as they are known.
func (s *server) ortPruefen(r *rules.Rule) error { return s.ortPruefenIn(r, s.Rules()) }

// ortPruefenIn is ortPruefen among these rules, which may have a target folder more than those that apply.
func (s *server) ortPruefenIn(r *rules.Rule, src rules.Source) error {
	if r == nil || r.In() == "" || r.Disabled {
		return nil
	}
	konten, err := s.ortKonten(regelNur(r))
	if err != nil {
		return err
	}
	folders, err := src.Folders()
	if err != nil {
		return err
	}
	return s.ortPruefenAuf(r, konten, folders)
}

// ortPruefenAuf is ortPruefen for these accounts and target folders, those of a draft, say.
func (s *server) ortPruefenAuf(r *rules.Rule, konten []accounts.Account, folders rules.Folders) error {
	ziel, _ := folders.Get(r.Folder)
	gleich := 0
	for _, k := range konten {
		list, known := s.ordnerVon(k.Name)
		conf := sorter.ConfOf(k)
		path, err := sorter.PlaceOn(list, r, conf)
		if err != nil {
			return &rules.InputError{Field: "in", Msg: err.Error()}
		}
		if path == "" {
			continue
		}
		if r.AllMails() && strings.EqualFold(path, standardOrdner(conf.Sources)) {
			return &rules.InputError{Field: "conditions", Msg: lang.T("„%s“ ist der Standardordner von %s. Dort braucht eine Regel mindestens eine Bedingung.", rules.PlaceName(r.In()), k.Display)}
		}
		there := func(f sorter.RuleFolder) bool { return f.Path == path }
		if known && slices.ContainsFunc(list, func(f sorter.FolderInfo) bool { return f.Path == path }) && !slices.ContainsFunc(sorter.DefaultFolders(list, conf, folders.Unconfirmed()), there) {
			return &rules.InputError{Field: "in", Msg: lang.T("Für diesen Ordner gibt es keine eigenen Regeln.")}
		}
		if r.Folder != rules.InboxKey {
			if res, err := sorter.ResolveFolders(list, rules.Folders{ziel}, conf); err == nil && cmp.Or(res.Resolved[ziel.Key], res.Missing[ziel.Key]) == path {
				gleich++
			}
		}
	}
	if gleich > 0 && gleich == len(konten) {
		return &rules.InputError{Field: "folder", Msg: lang.T("Dort liegen die Mails schon.")}
	}
	return nil
}

// ortStand: what the server says about the folder of a rule on one account. path is empty if the account has no such folder.
type ortStand struct {
	path string
	sorter.State
	err error
}

// ortStaende asks the server of an account about the folders of these rules, all in one go.
func (s *server) ortStaende(ctx context.Context, account string, rs []*rules.Rule) []ortStand {
	out := make([]ortStand, len(rs))
	keiner := func(err error) []ortStand {
		for i := range out {
			out[i].err = err
		}
		return out
	}
	c, conf, err := s.postfach(ctx, account)
	if err != nil {
		return keiner(err)
	}
	defer c.Logout()
	list, err := c.ListFolders(ctx)
	if err != nil {
		return keiner(err)
	}
	s.ordnerMerken(account, list)
	for i, r := range rs {
		x := &out[i]
		if x.path, x.err = sorter.PlaceOn(list, r, conf); x.err != nil || x.path == "" {
			continue
		}
		if slices.ContainsFunc(list, func(f sorter.FolderInfo) bool { return f.Path == x.path && !f.NoMails }) {
			x.State, x.err = c.State(ctx, x.path)
		}
	}
	return out
}

// ortNeu: once this rule is saved, it has to be written down for which mails of its folder it is meant. vorher is the rule as it was; one that says the
// same keeps what was written down, unless the mails that are there are wanted as well (alle).
func ortNeu(vorher, r *rules.Rule, alle bool) bool {
	return r != nil && r.In() != "" && (alle || vorher == nil || vorher.Disabled || vorher.Terms() != r.Terms())
}

// ortMerken writes down for which mails of its folder a rule is meant once it is saved: those that come in from now on, or with alle those that are there
// as well.
func (s *server) ortMerken(ctx context.Context, vorher, r *rules.Rule, alle bool) error {
	if !ortNeu(vorher, r, alle) {
		return nil
	}
	return s.orteMerken(ctx, []*rules.Rule{r}, alle)
}

// orteMerken is ortMerken for several rules.
func (s *server) orteMerken(ctx context.Context, neu []*rules.Rule, alle bool) error {
	konten, err := s.ortKonten("")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, ortFrist)
	defer cancel()
	errs := make([]error, len(konten))
	var wg sync.WaitGroup
	for i, k := range konten {
		rs := slices.DeleteFunc(slices.Clone(neu), func(r *rules.Rule) bool { nur := regelNur(r); return nur != "" && nur != k.Name })
		if len(rs) == 0 {
			continue
		}
		wg.Go(func() {
			for n, x := range s.ortStaende(ctx, k.Name, rs) {
				if x.err != nil {
					if !alle {
						continue // the next run writes it down
					}
					list, _ := s.ordnerVon(k.Name)
					path, err := sorter.PlaceOn(list, rs[n], sorter.ConfOf(k))
					if err != nil {
						continue
					}
					x = ortStand{path: path}
				}
				if x.path != "" && !strings.EqualFold(x.path, standardOrdner(k.Sorter.Sources)) {
					errs[i] = errors.Join(errs[i], sorter.MarkRule(s.StateDir, k.Name, x.path, rs[n], x.State, alle))
					s.betweenMark(k.Name, x.path, x.State, alle)
				}
			}
		})
	}
	wg.Wait()
	return cmp.Or(errs...)
}

// orteNachEntwurf: a draft was taken over, and some of its rules may be for a folder. vorher are all rules of before. If the vault would have to be opened
// for it, or a server does not answer, the next run writes it down.
func (s *server) orteNachEntwurf(ctx context.Context, vorher []*rules.Rule) error {
	if s.Vault.WillAsk() != "" && !envPassword() {
		return nil
	}
	nachher, err := s.Rules().Every()
	if err != nil {
		return err
	}
	var neu []*rules.Rule
	for _, r := range nachher {
		var war *rules.Rule
		if i := slices.IndexFunc(vorher, func(v *rules.Rule) bool { return v.ID == r.ID && regelNur(v) == regelNur(r) }); i >= 0 {
			war = vorher[i]
		}
		if !r.Disabled && ortNeu(war, r, false) {
			neu = append(neu, r)
		}
	}
	if len(neu) == 0 {
		return nil
	}
	return s.orteMerken(ctx, neu, false)
}

// ortMails: how many mails lie in the folder of a rule now, on its accounts. open: those whose servers did not answer.
func (s *server) ortMails(ctx context.Context, r *rules.Rule, konten []accounts.Account) (n int, open []string) {
	ctx, cancel := context.WithTimeout(ctx, ortFrist)
	defer cancel()
	open = []string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, k := range konten {
		wg.Go(func() {
			x := s.ortStaende(ctx, k.Name, []*rules.Rule{r})[0]
			mu.Lock()
			defer mu.Unlock()
			if x.err != nil {
				open = append(open, k.Name)
			}
			n += x.Mails
		})
	}
	wg.Wait()
	slices.Sort(open)
	return n, open
}

// regelOrtGet: GET /api/regeln/ort?in=<folder>&account=<account, or none for all>: how many mails lie in the folder now. Asks the servers.
func (s *server) regelOrtGet(w http.ResponseWriter, r *http.Request) {
	in, account := r.URL.Query().Get("in"), r.URL.Query().Get("account")
	if err := s.regelKonto(account); err != nil {
		regelFehler(w, err)
		return
	}
	rule, err := s.regelProbeweise("", rules.OwnRule{Folder: rules.SpamKey, In: in, Account: account})
	if err != nil {
		regelFehler(w, err)
		return
	}
	konten, err := s.ortKonten(account)
	if err != nil {
		regelFehler(w, err)
		return
	}
	n, open := s.ortMails(r.Context(), rule, konten)
	sendJSON(w, 200, struct {
		Mails int      `json:"mails"`
		Open  []string `json:"open"` // accounts whose servers did not answer
	}{n, open})
}

// --- What a rule for a folder would catch: the mails of the backup in that folder, compared with the rules there

// gleicherOrt: a name by which the folders of rules can be compared; empty for the default folder and the inbox.
func gleicherOrt(in string) string {
	if key := rules.PlaceKey(in); in != "" && key != rules.PlaceKey(rules.Inbox) {
		return key
	}
	return ""
}

// imOrt: whether a folder of the backup is the one the rule is for.
func (s *server) imOrt(r *rules.Rule) func(account, folder string) bool {
	paths := map[string]string{}
	konten, _ := s.Accounts.List()
	for _, k := range konten {
		list, _ := s.ordnerVon(k.Name)
		path, err := sorter.PlaceOn(list, r, sorter.ConfOf(k))
		if err != nil || path == "" {
			path = r.In()
		}
		paths[k.Name] = path
	}
	return func(account, folder string) bool { return search.SameMailbox(cmp.Or(paths[account], r.In()), folder) }
}

// sucheFuer: how to find the mails in the backup a rule may catch. One for a folder sees only the mails in it.
func (s *server) sucheFuer(r *rules.Rule) mailsWie {
	if gleicherOrt(r.In()) == "" {
		return s.Search.MailsMatching
	}
	in := s.imOrt(r)
	return func(ctx context.Context, account string, match func(*rules.Message) bool, files int) ([]search.RuleMail, error) {
		return s.Search.MailsMatchingIn(ctx, account, in, match, files)
	}
}

// amOrt: the rules of a folder, as if that were the inbox.
func amOrt(rs []*rules.Rule, ort string) (out []*rules.Rule) {
	for _, r := range rs {
		if slices.ContainsFunc(r.Sources, func(s string) bool { return gleicherOrt(s) == ort }) {
			out = append(out, ohneOrt(r))
		}
	}
	return out
}

// regelnDort: the rules for this folder of the backup (amOrt); nil if it has none of its own.
func (s *server) regelnDort(rs []*rules.Rule, account, folder string) []*rules.Rule {
	seen := map[string]bool{}
	for _, r := range rs {
		ort := gleicherOrt(r.In())
		if folder == "" || ort == "" || seen[ort] {
			continue
		}
		seen[ort] = true
		if s.imOrt(r)(account, folder) {
			return amOrt(rs, ort)
		}
	}
	return nil
}

func ohneOrt(r *rules.Rule) *rules.Rule {
	x := *r
	x.Sources = nil
	return &x
}

// --- The default folder of an account

type standardWahl struct {
	Now     string         `json:"now"`            // path
	Gone    bool           `json:"gone,omitempty"` // it is not on the server any more
	Folders []standardPlan `json:"folders"`
}

type standardPlan struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Mails int    `json:"mails"`
	Taken string `json:"taken,omitempty"` // why it cannot be the default folder
}

// alleMailsRegel: a rule for all mails of this folder, which would empty it. An account cannot have both.
func alleMailsRegel(list []sorter.FolderInfo, rs []*rules.Rule, conf sorter.Conf, path string) *rules.Rule {
	i := slices.IndexFunc(rs, func(r *rules.Rule) bool {
		if r.In() == "" || !r.AllMails() || r.Disabled {
			return false
		}
		at, err := sorter.PlaceOn(list, r, conf)
		return err == nil && strings.EqualFold(at, path)
	})
	if i < 0 {
		return nil
	}
	return rs[i]
}

// amPostfach calls fn with the mailbox of the account in the path, as one of the things Mail-Tools does one after the other.
func (s *server) amPostfach(w http.ResponseWriter, r *http.Request, fn func(ctx context.Context, k accounts.Account, c *sorter.IMAP, conf sorter.Conf, list []sorter.FolderInfo)) {
	k, err := s.Accounts.Get(r.PathValue("name"))
	if err != nil {
		kontoFehler(w, err)
		return
	}
	if !envPassword() {
		if missing, err := s.Vault.Missing([]string{k.Name}); err != nil || len(missing) > 0 {
			sendJSON(w, 400, apiError{Error: lang.T("Für %s ist kein Passwort gespeichert. Zuerst das Passwort setzen.", k.Display)})
			return
		}
	}
	s.exklusiv(w, func() {
		c, conf, err := s.postfach(r.Context(), k.Name)
		if err != nil {
			sendJSON(w, 502, apiError{Error: fehlertext(err)})
			return
		}
		defer c.Logout()
		list, err := c.ListFolders(r.Context())
		if err != nil {
			sendJSON(w, 502, apiError{Error: fehlertext(err)})
			return
		}
		s.ordnerMerken(k.Name, list)
		fn(r.Context(), k, c, conf, list)
	})
}

// standardOrdnerGet: GET /api/konten/{name}/standardordner. Asks the server which folders there are and how many mails lie in them.
func (s *server) standardOrdnerGet(w http.ResponseWriter, r *http.Request) {
	s.amPostfach(w, r, func(ctx context.Context, k accounts.Account, c *sorter.IMAP, conf sorter.Conf, list []sorter.FolderInfo) {
		folders, err := s.Rules().Folders()
		if err != nil {
			regelFehler(w, err)
			return
		}
		rs, err := s.Rules().Load(k.Name)
		if err != nil {
			regelFehler(w, err)
			return
		}
		out := standardWahl{Now: standardOrdner(conf.Sources), Folders: []standardPlan{}}
		out.Gone = true
		for _, f := range sorter.DefaultFolders(list, conf, folders.Unconfirmed()) {
			p := standardPlan{Path: f.Path, Name: zielNamen(folders).name(f.Path)}
			if strings.EqualFold(f.Path, out.Now) {
				out.Now, out.Gone = f.Path, false
			} else if alleMailsRegel(list, rs, conf, f.Path) != nil {
				p.Taken = lang.T("Für diesen Ordner gibt es eine Regel für alle Mails. Sie würde ihn leeren.")
			}
			st, err := c.State(ctx, f.Path)
			if err != nil {
				if ctx.Err() != nil || c.Err() != nil {
					sendJSON(w, 502, apiError{Error: fehlertext(err)})
					return
				}
				continue // it cannot be opened
			}
			p.Mails = st.Mails
			out.Folders = append(out.Folders, p)
		}
		slices.SortStableFunc(out.Folders, func(a, b standardPlan) int {
			return cmp.Or(-cmp.Compare(b2i(istPosteingang(a.Path)), b2i(istPosteingang(b.Path))), strings.Compare(rules.FoldText(a.Name), rules.FoldText(b.Name)))
		})
		sendJSON(w, 200, out)
	})
}

// standardOrdnerPut: PUT /api/konten/{name}/standardordner { "path", "all" }: from now on the rules without a folder of their own sort here. all: also the
// mails that lie there already.
func (s *server) standardOrdnerPut(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Path string `json:"path"`
		All  bool   `json:"all"`
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	s.amPostfach(w, r, func(ctx context.Context, k accounts.Account, c *sorter.IMAP, conf sorter.Conf, list []sorter.FolderInfo) {
		folders, err := s.Rules().Folders()
		if err != nil {
			regelFehler(w, err)
			return
		}
		rs, err := s.Rules().Load(k.Name)
		if err != nil {
			regelFehler(w, err)
			return
		}
		if !slices.ContainsFunc(sorter.DefaultFolders(list, conf, folders.Unconfirmed()), func(f sorter.RuleFolder) bool { return f.Path == b.Path }) {
			sendJSON(w, 400, apiError{Error: lang.T("In diesem Ordner können keine Regeln sortieren."), Field: "path"})
			return
		}
		if alleMailsRegel(list, rs, conf, b.Path) != nil {
			sendJSON(w, 400, apiError{Error: lang.T("Für diesen Ordner gibt es eine Regel für alle Mails. Sie würde ihn leeren."), Field: "path"})
			return
		}
		if b.Path != standardOrdner(conf.Sources) || len(conf.Sources) > 1 {
			st, err := c.State(ctx, b.Path)
			if err != nil {
				sendJSON(w, 502, apiError{Error: fehlertext(err)})
				return
			}
			// first what the mails there are, then the folder: a run between the two would sort them all
			if err := sorter.MarkDefault(s.StateDir, k.Name, b.Path, st, b.All); err != nil {
				sendJSON(w, 500, apiError{Error: fehlertext(err)})
				return
			}
			if k, err = s.Accounts.Update(k.Name, accounts.Patch{Sorter: &accounts.SorterPatch{Sources: []string{b.Path}}}); err != nil {
				kontoFehler(w, err)
				return
			}
			s.betweenMark(k.Name, b.Path, st, b.All)
			s.vorschauenNachOrdner(k, folders)
		}
		sendJSON(w, 200, map[string]string{"path": b.Path, "name": zielNamen(folders).name(b.Path)})
	})
}
