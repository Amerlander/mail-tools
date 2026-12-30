package sorter

import (
	"strings"

	"mail-tools/internal/lang"
)

// Sorting folders again that are sorted already (sort --source): the rules see each mail as if it had just arrived in
// the account's source folder. A mail the rules send to the folder it is in stays. A mail without a rule stays too,
// unless the log says that a run moved it there: then it goes back to where it first came from. The same goes for a mail that
// an own rule wants in the inbox (rules.InboxKey): what the owner filed in the mail program stays. A mail the owner put there
// stays, whatever the rules say. Mails without a Message-ID stay, undo could not find them again.
//
// Rules for folders (folderrules.go) count, too: a mail goes the whole way again, and what came to rest at the end of a chain stays there. It begins
// where the rules met the mail first: in the default folder, or in the folder with rules of its own into which somebody else had put it.

// BackRule is the rule ID in plan and log for mails that go back because no rule matches any more.
const BackRule = "zurueck-ohne-regel"

// NoFolderError: the account has no such folder.
type NoFolderError struct{ Folder string }

func (e *NoFolderError) Error() string {
	return lang.T("Ordner %q gibt es auf dem Server nicht", e.Folder)
}

// FindFolder finds the real path of a folder: exactly, else compared like ResolveFolders (levels separated by "/").
func FindFolder(list []FolderInfo, name string) (string, error) {
	for _, f := range list {
		if f.Path == name && !f.NoMails {
			return f.Path, nil
		}
	}
	levels := func(path, delim string) string {
		if delim == "" {
			delim = "/"
		}
		parts := strings.Split(path, delim)
		for i := range parts {
			parts[i] = norm(parts[i])
		}
		if len(parts) > 1 && parts[0] == "inbox" {
			parts = parts[1:]
		}
		return strings.Join(parts, "\x00")
	}
	var found []string
	for _, f := range list {
		if !f.NoMails && levels(f.Path, f.Delimiter) == levels(name, "/") {
			found = append(found, f.Path)
		}
	}
	switch len(found) {
	case 0:
		return "", &NoFolderError{name}
	case 1:
		return found[0], nil
	}
	return "", lang.Errorf("Ordner %q ist mehrdeutig: %s", name, strings.Join(found, ", "))
}

// Origin of a mail according to the log: the folder its first move started from and the one its last move ended in.
// ByHand: that last move was the owner's (ManualRule, or NoSpamRule, which the owner confirmed), the mail stays there. Aside: it set the mail aside (unconfirmed.go).
//
// Start and Left are for the rules of folders (folderrules.go): where the last unbroken row of moves by rules began, after somebody else had put the
// mail there, and every folder a rule has taken it out of since.
type Origin struct {
	First, Last   string
	ByHand, Aside bool
	Start         string
	Left          []string
}

// see: the next move of the mail in the log.
func (o *Origin) see(l *logLine, runID string) {
	if !sameFolder(l.Source, o.Last) && l.RunID != runID || o.Start == "" { // moved by somebody else meanwhile; in one run it is a copy of the mail
		o.Start, o.Left = l.Source, nil
	}
	o.Left = append(o.Left, l.Source)
	for _, h := range l.Via {
		o.Left = append(o.Left, h.Folder)
	}
	if l.Rule == ManualRule || l.Rule == NoSpamRule || l.Rule == BackRule {
		o.Start, o.Left = "", nil
	}
	o.Last, o.ByHand, o.Aside = l.Dest, l.Rule == ManualRule || l.Rule == NoSpamRule, IsAsideRule(l.Rule)
}

// SortedInto: the log says that the last move of the mail ended in this folder, whether by a rule or by the owner in Mail-Tools. Any
// other mail there was filed by somebody else: by the owner in the mail program, or by a filter of the provider.
func SortedInto(origins map[string]Origin, m Mail, folder string) bool {
	if m.MessageID == nil {
		return false
	}
	o, ok := origins[*m.MessageID]
	return ok && sameFolder(o.Last, folder)
}

// SortedFolders: the folders of the account a run has moved mails into, among those the owner can sort into (Choosable).
func SortedFolders(list []FolderInfo, origins map[string]Origin) []string {
	used := map[string]bool{}
	for _, o := range origins {
		used[o.Last] = true
	}
	out := []string{}
	for _, f := range Choosable(list) {
		if used[f.Path] {
			out = append(out, f.Path)
		}
	}
	return out
}

// ReadOrigins reads the origins of an account's mails by Message-ID; runs that were undone do not count. A suggestion the owner declined
// (KeepSuggested) is a mail put by hand where it lies, without any move.
func ReadOrigins(stateDir, account string) (map[string]Origin, error) {
	out := map[string]Origin{}
	kept, err := keptSuggestions(stateDir, account)
	if err != nil {
		return nil, err
	}
	for id, folder := range kept {
		out[id] = Origin{First: folder, Last: folder, ByHand: true}
	}
	run := map[string]string{} // of the last move of each mail
	err = readMoves(stateDir, account, func(l *logLine) {
		if l.MessageID == "" {
			return
		}
		o, ok := out[l.MessageID]
		if !ok {
			o.First = l.Source
		}
		o.see(l, run[l.MessageID])
		out[l.MessageID], run[l.MessageID] = o, l.RunID
	})
	return out, err
}
