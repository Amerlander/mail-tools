package server

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/rules"
	"mail-tools/internal/sorter"
)

// --- The folders of an account with „Backup sortieren“ (kontoordner.go). Its rules file in the backup alone, so what counts is the folders there: those of the
// mailbox, whose mails are saved under the same name, and those that only the backup has because the rules made them. The choice is written down as for any other
// account, as a path on its server (sorter.folderPaths), so that it still holds when the mailbox is sorted later. A folder the server does not have is one of
// sorter.newFolders, or it would count as gone then.

// nurBackup: the folders of this account are those of the backup.
func (s *server) nurBackup(k accounts.Account) bool { return k.FilesBackup() && s.Backup != nil }

// wahlListe: what there is to choose from. list: the folders on the server; those that only the backup has come after them, as the server would write them.
func (s *server) wahlListe(ctx context.Context, k accounts.Account, list []sorter.FolderInfo) ([]sorter.FolderInfo, error) {
	if !s.nurBackup(k) {
		return list, nil
	}
	folders, _, _, err := s.backupOrdner(ctx, k)
	if err != nil {
		return nil, err
	}
	out, layout := slices.Clone(list), sorter.LayoutOf(list)
	delimiter, _ := sorter.Namespace(list)
	for _, f := range folders {
		if i := ordnerImBackup(out, layout, f.Path); i >= 0 {
			out[i].NoMails = false // on the server perhaps only a level above others
		} else if path := backup.MailboxOf(layout, f.Path); path != "" {
			out = append(out, sorter.FolderInfo{Path: path, Delimiter: delimiter})
		}
	}
	return out, nil
}

// ordnerImBackup: which folder of the list is this one of the backup; -1 for none.
func ordnerImBackup(list []sorter.FolderInfo, l sorter.Layout, folder string) int {
	return slices.IndexFunc(list, func(f sorter.FolderInfo) bool { return strings.EqualFold(backup.FolderPath(l, f.Path), folder) })
}

// platzImBackup: where the backup files the mails of a target, as backup.Rules.Chosen has it. Unlike a run on the server it goes by the exact name, and a folder
// that is not there yet, or not any more, is made with the first mail.
func platzImBackup(list []sorter.FolderInfo, target rules.Folder, conf sorter.Conf) (path string, there bool) {
	layout, chosen := sorter.LayoutOf(list), conf.FolderPaths.Str(target.Key)
	folder := backup.TargetMailbox(target.Path)
	if chosen != "" {
		folder = backup.FolderPath(layout, chosen)
	}
	if i := ordnerImBackup(list, layout, folder); i >= 0 {
		return list[i].Path, !list[i].NoMails
	}
	usual, _ := sorter.Default(list, target)
	return cmp.Or(chosen, backup.MailboxOf(layout, folder), usual), false
}

// mitOrdnerImBackup is mitOrdner for such an account. list: the folders on its server.
func mitOrdnerImBackup(z accounts.Sorter, list []sorter.FolderInfo, folders rules.Folders, p rules.Place, path string) accounts.Sorter {
	neu := !slices.ContainsFunc(list, func(f sorter.FolderInfo) bool { return !f.NoMails && f.Path == path })
	if !strings.EqualFold(backup.FolderPath(sorter.LayoutOf(list), path), backup.TargetMailbox(p.Path)) {
		return ordnerEintragen(z, p, path, neu) // the server may find it by the name in the rules, spelled a little differently, but the backup does not
	}
	return mitOrdner(z, list, folders, p, path, neu)
}
