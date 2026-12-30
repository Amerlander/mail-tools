package backup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"

	"mail-tools/internal/lang"
)

// Why is a mail no longer on the server, or in the backup? Three files in the backup folder say so, all only appended to.
//
// <account>_deleted.jsonl: mails that Mail-Tools deleted there. The line is on the drive before the deletion starts, so a crash between the two leaves
// no mail that the full match (match.go) would take for one the owner deleted.
//
//	{"key": "…", "at": "…", "folder": "INBOX"}  folder: on the server
//
// <account>_vanished.jsonl: mails that somebody else deleted there, as the full match found out. It looks for each of them only once.
//
//	{"key": "…", "at": "…", "folder": "INBOX", "to": "Auf dem Server gelöscht"}  folder: in the backup until then; to: where it went, without it the mail stayed
//	{"key": "…", "at": "…", "folder": "INBOX", "before": true}                   it was gone before the first full match, nobody knows since when
//
// <account>_expired.jsonl: mails that Mail-Tools deleted for good in the backup, because the owner confirmed it (expire.go). The line is on the drive before the
// mail goes. The full match does not look for these, and a deletion that broke off knows by them where to go on.
//
//	{"key": "…", "at": "…", "folder": "INBOX", "path": "INBOX/2014-03-02_…"}  folder and path: in the backup
//
// All take a line back with {"key": "…", "at": "…", "back": true} once the mail was seen on the server again: the server refused the deletion, somebody
// put the mail back, or it was restored. For a deletion that matters, or a later one by the owner would count as that of Mail-Tools.

// DeletedFileFor: <dataDir>/<account>_deleted.jsonl
func DeletedFileFor(dataDir, name string) string {
	return filepath.Join(dataDir, name+"_deleted.jsonl")
}

// VanishedFileFor: <dataDir>/<account>_vanished.jsonl
func VanishedFileFor(dataDir, name string) string {
	return filepath.Join(dataDir, name+"_vanished.jsonl")
}

// ExpiredFileFor: <dataDir>/<account>_expired.jsonl
func ExpiredFileFor(dataDir, name string) string {
	return filepath.Join(dataDir, name+"_expired.jsonl")
}

// VanishRule is the rule ID in sortlog and sortmap for a mail that was moved because it is nowhere on the server any more.
const VanishRule = "vom-server-verschwunden"

// byServer: the mail was moved because of what the server says, not by a rule of the user.
func byServer(rule string) bool { return rule == LookRule || rule == VanishRule }

type goneLine struct {
	Key    string `json:"key"`
	At     string `json:"at"`
	Folder string `json:"folder,omitempty"`
	To     string `json:"to,omitempty"`
	Path   string `json:"path,omitempty"`
	Before bool   `json:"before,omitempty"`
	Back   bool   `json:"back,omitempty"`
}

// goneLines: the last line of every mail, by its key. After one with back it still says where the mail was, for the way there.
type goneLines map[string]goneLine

// gone: is this mail noted, and was not seen since?
func (g goneLines) gone(key string) bool {
	z, ok := g[key]
	return ok && !z.Back
}

// readGone reads one of the two files. One that cannot be read is an error: without it a mail would be taken for one the owner deleted.
func readGone(file string) (goneLines, error) {
	out := goneLines{}
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for line := range bytes.Lines(b) {
		var z goneLine
		if json.Unmarshal(line, &z) != nil || z.Key == "" {
			continue // cut off by a crash
		}
		if z.Back {
			was, ok := out[z.Key]
			if !ok {
				continue
			}
			was.Back = true
			z = was
		}
		out[z.Key] = z
	}
	return out, nil
}

// writeGone appends lines and returns only once they are on the drive.
func writeGone(file string, lines []goneLine) error {
	if len(lines) == 0 {
		return nil
	}
	var b bytes.Buffer
	now := isoNow()
	for _, z := range lines {
		z.At = now
		line, err := json.Marshal(z)
		if err != nil {
			return err
		}
		b.Write(append(line, '\n'))
	}
	a, err := oeffneAnhaenger(file)
	if err != nil {
		return err
	}
	_, err = a.f.WriteString(a.prefix + b.String())
	if err == nil {
		err = a.f.Sync()
	}
	return errors.Join(err, a.close())
}

// returned takes the lines of the mails back that were seen on the server.
func (l *look) returned() error {
	if len(l.seen) == 0 {
		return nil
	}
	for _, file := range []string{DeletedFileFor(l.dataDir, l.account), VanishedFileFor(l.dataDir, l.account), ExpiredFileFor(l.dataDir, l.account)} {
		g, err := readGone(file)
		if err != nil {
			return err
		}
		var back []goneLine
		for key := range g {
			if g.gone(key) && len(l.seen[key]) > 0 {
				back = append(back, goneLine{Key: key, Back: true})
			}
		}
		slices.SortFunc(back, func(a, b goneLine) int { return bytes.Compare([]byte(a.Key), []byte(b.Key)) })
		if err := writeGone(file, back); err != nil {
			return err
		}
	}
	return nil
}

// VanishFolder is what the folder of the backup for vanished mails is called. In English it does not begin with “Deleted”: that would make it a trash
// folder (search.IsTrashFolder), which the search leaves out.
func VanishFolder() string { return lang.T("Auf dem Server gelöscht") }

// vanishFolder: the folder vanished mails go to. There is one of the same name for good, also once the interface speaks another language, unless the
// server has a folder of that name by now: what lies in that one is on the server, and the two must not mix. ours: all that were used, by pfadSchluessel.
func (l *look) vanishFolder(root string, noted goneLines, sm *Sortmap) (folder string, ours map[string]bool) {
	server := map[string]bool{}
	layout := layoutOf(l.folders)
	for _, f := range l.folders {
		server[pfadSchluessel(FolderPath(layout, f.Mailbox))] = true
	}
	ours = map[string]bool{}
	last := goneLine{}
	add := func(to, at string) {
		ours[pfadSchluessel(to)] = true
		if at > last.At || at == last.At && to > last.To {
			last = goneLine{To: to, At: at}
		}
	}
	for _, z := range noted {
		if z.To != "" {
			add(z.To, z.At)
		}
	}
	for _, z := range sm.Entries() { // a crash came between the move and its line
		if z.Str("rule") == VanishRule {
			add(path.Dir(z.Str("current")), z.Str("at"))
		}
	}
	if last.To != "" && !server[pfadSchluessel(last.To)] {
		return last.To, ours
	}
	for n := 1; ; n++ {
		name := VanishFolder()
		if n > 1 {
			name = fmt.Sprintf("%s %d", name, n)
		}
		k := pfadSchluessel(name)
		if !server[k] && (ours[k] || !exists(filepath.Join(root, name))) {
			return name, ours
		}
	}
}

// Former: the folder of the backup in which a vanished mail lay before it went to the folder for these, by the path of the mail. "" for any other mail.
func (m *Sortmap) Former(mail string) string {
	if z, ok := m.Current(mail); ok && z.Str("rule") == VanishRule {
		return path.Dir(z.Str("prev"))
	}
	return ""
}
