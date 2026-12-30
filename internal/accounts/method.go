package accounts

import (
	"errors"
	"os"
	"path/filepath"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// Method is what a run does with a mailbox (docs/plan/mailbox-methods-plan.md). Every account has exactly one, and with "paused" none of them happens.
//
// In the file it stands as "method" and "paused" beside the switches of earlier versions, which are written to match, so that an earlier version on the
// same folder sorts no mailbox it must not: "sorter.enabled" is on only with SortServer, "backup.enabled" is off only while paused. An earlier version
// drops the two new fields of an account it changes. Therefore the methods also stand in a file of their own (methodsFile), and settle lets the more careful
// of what is there count.
type Method string

const (
	BackupOnly Method = "backup"      // „Nur sichern“
	SortBackup Method = "sort-backup" // „Backup sortieren“: the mailbox stays as it is, and new mails are filed in the backup (backup/filing.go)
	SortServer Method = "sort-server" // „Postfach sortieren“: the only one that moves on the server
)

// ServerMonths: the periods there are for Backup.ServerMonths.
var ServerMonths = []int{12, 24, 36, 60}

// Valid: one of the three.
func (m Method) Valid() bool { return m == BackupOnly || m == SortBackup || m == SortServer }

// Text is its name on the page.
func (m Method) Text() string {
	switch m {
	case SortServer:
		return lang.T("Postfach sortieren")
	case SortBackup:
		return lang.T("Backup sortieren")
	}
	return lang.T("Nur sichern")
}

// MethodText is what the page calls the method of the account.
func (a Account) MethodText() string {
	if a.Paused {
		return lang.T("Pausiert")
	}
	return a.Method.Text()
}

// FilesBackup: the rules file the new mails of this account in the backup. Not before it has a method of its own (ChangeOver).
func (a Account) FilesBackup() bool {
	return a.Method == SortBackup && !a.Paused && a.before == nil
}

// Sorts: the rules decide on the folders of its mails, on the server or in the backup alone.
func (a Account) Sorts() bool { return a.Sorter.Enabled || a.FilesBackup() }

// setMethod sets the method and the switches that follow from it. The deletion period was chosen for the method there was: with another one it is off, and
// stays off when the owner comes back.
func (a *Account) setMethod(m Method, paused bool) {
	if m != a.Method {
		a.Backup.ServerMonths = 0
	}
	a.Method, a.Paused, a.before = m, paused, nil
	a.Sorter.Enabled = m == SortServer && !paused
	a.Backup.Enabled = !paused
}

// settle reads the method out of the fields of an entry: method and paused as they stand there (remembered: from methodsFile if the entry has none) and the
// old switches. If they contradict each other, an earlier version or a hand changed the file, and the more careful one counts.
func (a *Account) settle(method, remembered Method, paused, sorts, saves bool) {
	m := method
	if !m.Valid() {
		m = remembered
	}
	switch {
	case !m.Valid():
		// Not changed over yet (ChangeOver), or that failed: neither the server nor the order of the backup changes
		a.setMethod(SortBackup, paused || !saves && !sorts)
		a.before = &oldSwitches{sorts, saves}
		return
	case m == SortServer && !sorts && !paused:
		m = BackupOnly
		paused = !saves
	case !saves && !(m == SortServer && sorts): // sorted without a backup no longer exists: that account is backed up as well
		paused = true
	}
	a.setMethod(m, paused)
}

// methodsFile: the method last written for each account, beside accounts.json.
func (s *Store) methodsFile() string {
	return filepath.Join(filepath.Dir(s.File), "account-methods.json")
}

// readMethods: strict says whether a file that cannot be read is an error; for reading an account it counts as none, which is the careful way (settle).
func (s *Store) readMethods(strict bool) (map[string]Method, error) {
	out := map[string]Method{}
	b, err := os.ReadFile(s.methodsFile())
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	var v any
	if err == nil {
		v, err = jsonx.Parse(b)
	}
	if err != nil {
		if strict {
			return nil, lang.Errorf("%s ist nicht lesbar: %v", s.methodsFile(), err)
		}
		return out, nil
	}
	o, _ := v.(*jsonx.Object)
	for _, name := range o.Keys() {
		out[name] = Method(o.Str(name))
	}
	return out, nil
}

// account reads one entry of the file. Call under s.mu.
func (s *Store) account(data *jsonx.Object, name string) Account {
	v, _ := data.Get(name)
	var remembered Method
	if e, _ := v.(*jsonx.Object); !Method(str(get(e, "method"))).Valid() {
		m, _ := s.readMethods(false)
		remembered = m[name]
	}
	return normalize(name, v, remembered)
}

// write saves the accounts, and before that the methods in them.
func (s *Store) write(data *jsonx.Object) error {
	old, _ := s.readMethods(false)
	methods, same := jsonx.NewObject(), true
	count := 0
	for _, name := range data.Keys() {
		m := Method(data.Obj(name).Str("method"))
		if !m.Valid() {
			m = old[name] // an earlier version took it out of the entry, and this call does not change that one
		}
		if m.Valid() {
			methods.Set(name, string(m))
			count++
			same = same && old[name] == m
		}
	}
	if !same || count != len(old) {
		if err := writeRaw(methods, s.methodsFile()); err != nil {
			return err
		}
	}
	return writeRaw(data, s.File)
}

// ChangeOver gives every account a method that has none yet, because it comes from an earlier version. choose hears of the account as the old switches
// say it (Sorter.Enabled, Backup.Enabled). since, if there is one, is the date the schedule of earlier versions had for all accounts: each gets it as its own.
// It returns the accounts that got their method just now. An account whose method an earlier version dropped keeps it (settle).
func (s *Store) ChangeOver(since string, choose func(Account) (m Method, paused bool)) ([]Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	known, err := s.readMethods(true)
	if err != nil {
		return nil, err
	}
	var neu []Account
	changed := false
	for _, name := range data.Keys() {
		e := data.Obj(name)
		a := s.account(data, name)
		if !Method(e.Str("method")).Valid() {
			if !known[name].Valid() {
				old := a
				old.Sorter.Enabled, old.Backup.Enabled = switches(e)
				a.setMethod(choose(old.named(data)))
				neu = append(neu, a.named(data))
			}
		} else if since == "" || a.Sorter.Since == since {
			continue
		}
		if since != "" {
			a.Sorter.Since = since
		}
		data.Set(name, a.entry())
		changed = true
	}
	if !changed {
		return nil, nil
	}
	return neu, s.write(data)
}

// oldSwitches: the two of earlier versions, for an account without a method. Other changes to it leave them as they are.
type oldSwitches struct{ sorts, saves bool }

// switches: the two of earlier versions as they stand in an entry.
func switches(e *jsonx.Object) (sorts, saves bool) {
	return jsonx.Truthy(get(e.Obj("sorter"), "enabled")), jsonx.Truthy(get(e.Obj("backup"), "enabled"))
}
