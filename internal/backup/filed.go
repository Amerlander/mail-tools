package backup

import (
	"encoding/json"
	"path"
	"path/filepath"

	"mail-tools/internal/mailparse"
	"mail-tools/internal/sorter"
)

// --- What „Backup sortieren“ (filing.go) has filed, from the log: for the overview and the chart, which count these mails like those moved on the server.

// Filed is a new mail the rules filed in the backup when it was saved.
type Filed struct {
	Key  string
	To   string // its folder below that of the account
	Rule string
	At   string

	rel string
}

// Folder the rules put it in.
func (f Filed) Folder() string { return path.Dir(f.To) }

// FiledSince: what was filed in this account after that moment, in the order of the log. Only its end is read.
func FiledSince(dataDir, account, after string) ([]Filed, error) {
	if _, err := AccountRoot(dataDir, account); err != nil {
		return nil, err
	}
	type logged struct {
		Filed             bool
		Key, To, Rule, At string
	}
	parse := func(line []byte) (z logged) {
		json.Unmarshal(line, &z)
		return z
	}
	lines, err := sorter.TailLines(SortlogFileFor(dataDir, account), func(first []byte) bool {
		at := parse(first).At
		return at != "" && at <= after
	})
	if err != nil {
		return nil, err
	}
	var out []Filed
	for _, line := range lines {
		if z := parse(line); z.Filed && z.Rule != "" && z.At > after {
			out = append(out, Filed{Key: z.Key, To: z.To, Rule: z.Rule, At: z.At})
		}
	}
	return out, nil
}

// FiledHead: what a list says of a filed mail. All empty if its file cannot be read here, because only the second copy has it.
type FiledHead struct{ From, Subject, MessageID string }

// FiledHeads reads the header lines of these mails of the account, wherever they lie by now.
func FiledHeads(dataDir, account string, mails []Filed) ([]FiledHead, error) {
	root, err := AccountRoot(dataDir, account)
	if err != nil {
		return nil, err
	}
	var index *Index
	loaded := false
	file := func(m Filed) string {
		for _, abs := range []func() string{
			func() string { return SafeJoin(root, m.To) },
			func() string { // moved on since: the index knows where to
				if !loaded {
					index, loaded = oeffneIndex(dataDir, account, root), true
				}
				if index == nil {
					return ""
				}
				e, ok := index.Get(m.Key)
				if !ok {
					return ""
				}
				return index.Abs(e)
			},
		} {
			if dir := abs(); dir != "" {
				if eml, _, _ := mailDateien(dir); eml != "" {
					return filepath.Join(dir, eml)
				}
			}
		}
		return ""
	}
	out := make([]FiledHead, len(mails))
	for i, m := range mails {
		out[i] = headOf(file(m))
	}
	return out, nil
}

func headOf(file string) (h FiledHead) {
	defer func() {
		if recover() != nil { // as filer.head: one broken mail does not spoil the list
			h = FiledHead{}
		}
	}()
	if file == "" {
		return h
	}
	head, _, err := mailparse.ReadMailHead(file)
	if err != nil {
		return h
	}
	msg, id, err := mailparse.HeadMessage(head)
	if err != nil {
		return h
	}
	h.From, h.Subject = msg.From, msg.Subject
	if id != nil {
		h.MessageID = *id
	}
	return h
}
