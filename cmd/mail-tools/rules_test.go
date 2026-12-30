package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	mailtools "mail-tools"
	"mail-tools/internal/rules"
)

// The command looks at the files as they lie there, and changes neither them nor what applies.
func TestRulesCommand(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MAIL_TOOLS_HOME", dir)
	run := func(args ...string) (string, error) {
		var out strings.Builder
		err := rulesCmd(args, &out)
		return out.String(), err
	}
	if _, err := run(); err == nil || !strings.Contains(err.Error(), "kein Regelordner") {
		t.Errorf("without a folder: %v", err)
	}
	if _, err := rules.Create(dir, mailtools.Rules, mailtools.UI); err != nil {
		t.Fatal(err)
	}
	if out, err := run(); err != nil || !strings.Contains(out, "Regeln in Ordnung") {
		t.Errorf("new: %v %s", err, out)
	}

	// a rule of its own with a case, before all others: what the supplied ones say may change at any time
	const rule = `{ "rules": [{ "id": "probe", "folder": "dev", "when": { "from": "probe.example" } }] }`
	file := filepath.Join(dir, "rules", "common", "01-probe.json")
	cases := filepath.Join(dir, "rules", rules.CasesFile)
	put := func(file, text string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	replace := func(text, old, new string) string {
		t.Helper()
		if !strings.Contains(text, old) {
			t.Fatalf("nothing to replace, %s is not in the text", old)
		}
		return strings.Replace(text, old, new, 1)
	}
	b, err := os.ReadFile(cases)
	if err != nil {
		t.Fatal(err)
	}
	put(file, rule)
	put(cases, replace(string(b), "[", `[{ "from": "x@probe.example", "subject": "Hello", "expect": "dev" },`))
	if r, err := rules.Locate(dir, mailtools.Rules, mailtools.UI).TakeOver(""); err != nil || r.Title == "" {
		t.Fatalf("the rule of the test: %v %+v", err, r)
	}

	// a list that hides a shared one is named, and no mistake
	if out, err := run(); err != nil || strings.Contains(out, "Hinweis:") {
		t.Errorf("no such list: %v %s", err, out)
	}
	put(file, replace(rule, `{ "rules"`, `{ "lists": { "passwort": { "patterns": ["x"] } }, "rules"`))
	if out, err := run(); err != nil || !strings.Contains(out, "Regeln in Ordnung") || !strings.Contains(out, "Hinweis: common/01-probe.json hat eine eigene Liste „passwort“, die von der in lists.json abweicht") {
		t.Errorf("a list that hides a shared one: %v %s", err, out)
	}

	put(file, replace(rule, `"rules": [`, `"rules": [,`))
	if _, err := run(); err == nil || !strings.Contains(err.Error(), "01-probe.json, Zeile") {
		t.Errorf("typo: %v", err)
	}
	put(file, replace(rule, `"folder": "dev"`, `"folder": "lesen"`))
	if out, err := run(filepath.Join(dir, "rules")); err == nil || !strings.Contains(out, "Testfall Nr. 1:") || !strings.Contains(out, "probe -> lesen") {
		t.Errorf("case: %v %s", err, out)
	}
	if out, _ := run("--format"); !strings.Contains(out, "formatiert: common/01-probe.json") {
		t.Errorf("format: %s", out)
	}

	// what applies is still the version taken over, and with --rules the edited files
	from := []string{"--from", "x@probe.example", "--subject", "Hello"}
	var out strings.Builder
	if err := check(from, &out); err != nil || !strings.HasPrefix(out.String(), "probe -> dev") {
		t.Errorf("applies: %v %s", err, out.String())
	}
	out.Reset()
	if err := check(append(from, "--rules", filepath.Join(dir, "rules")), &out); err != nil || !strings.HasPrefix(out.String(), "probe -> lesen") {
		t.Errorf("tried: %v %s", err, out.String())
	}
}
