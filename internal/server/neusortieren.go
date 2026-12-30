package server

import (
	"context"
	"slices"

	"mail-tools/internal/accounts"
	"mail-tools/internal/lang"
	"mail-tools/internal/sorter"
)

// --- „Neu sortieren …“ (on the page „Postfächer“, any choice but the inbox alone): a dry run like the one of the inbox, in which the rules
// see mails that lie in a folder already as if they had just arrived (internal/sorter/resort.go). Those no run put there are an offer the
// owner has to pick, and out of spam and trash only what is genuine for certain is ticked (internal/sorter/rescue.go).
//
// It is there for both methods that sort: with „Postfach sortieren“ it moves the mails on the server and those that are only in the backup, with „Backup
// sortieren“ all of them in the backup (imbackup.go). One preview, one row in the list of runs, and undo takes all of it back.

// neuSortieren: which folders to sort again. The inbox may be among them, it is sorted as ever.
type neuSortieren struct {
	Folders map[string][]string `json:"folders"`       // account -> paths on its server, or in the backup if only that is sorted
	All     bool                `json:"all,omitempty"` // every folder but spam and trash, also those that are only in the backup; Folders is not asked
}

// nochmalKonten: the accounts whose mails can be sorted again.
func (s *server) nochmalKonten() ([]accounts.Account, error) {
	list, err := s.Accounts.List()
	return slices.DeleteFunc(list, func(k accounts.Account) bool { return !s.nochmal(k) }), err
}

func (s *server) nochmal(k accounts.Account) bool {
	return k.Sorter.Enabled || k.FilesBackup() && s.Backup != nil
}

// pruefeNochmal: these accounts are there and sort, and where the mailbox is read there is a password.
func (s *server) pruefeNochmal(names []string) error {
	var server []string
	for _, n := range names {
		if k, err := s.Accounts.Get(n); err != nil || k.Sorter.Enabled || !s.nochmal(k) { // the check says what is wrong
			server = append(server, n)
		}
	}
	if len(server) == 0 {
		return nil
	}
	return s.pruefeKonten(server)
}

// konten: those of names there is something to sort in, in their order.
func (n *neuSortieren) konten(names []string) ([]string, error) {
	out := slices.DeleteFunc(slices.Clone(names), func(name string) bool { return !n.All && len(n.Folders[name]) == 0 })
	if len(out) == 0 {
		return nil, lang.Error("Bitte mindestens einen Ordner auswählen.")
	}
	return out, nil
}

// plan sets what the dry run of the account looks at. gone: folders that are not there any more, the choice was made from a list remembered.
func (n *neuSortieren) plan(ctx context.Context, o *sorter.PlanOptions) (gone []string, err error) {
	list, err := o.Client.ListFolders(ctx)
	if err != nil {
		return nil, err
	}
	o.Offer, o.Folders = true, []string{}
	if n.All {
		for _, f := range sorter.Sortable(list) {
			if !sorter.IsSpam(list, f.Path) && !sorter.IsTrash(list, f.Path) {
				o.Folders = append(o.Folders, f.Path)
			}
		}
		return nil, nil
	}
	for _, path := range n.Folders[o.Account] {
		if slices.ContainsFunc(sorter.Sortable(list), func(f sorter.FolderInfo) bool { return f.Path == path }) {
			o.Folders = append(o.Folders, path)
		} else {
			gone = append(gone, path)
		}
	}
	return gone, nil
}
