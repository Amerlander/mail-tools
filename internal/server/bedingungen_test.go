package server

import (
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/rules"
)

// The dialog for a rule, the tools of the agents and the instructions of the assistant offer the same conditions. A new one in rules.Fields
// has to be told in all three.
func TestBedingungenUeberall(t *testing.T) {
	src := rules.Source{FS: os.DirFS("../../rules")}
	folders, err := src.Folders()
	if err != nil {
		t.Fatal(err)
	}
	kinds, err := src.Kinds()
	if err != nil {
		t.Fatal(err)
	}
	examples := map[string][]rules.Condition{
		"from":            {{Value: "<kurse@hof.example>"}},
		rules.FieldDomain: {{Value: "hof.example"}},
		"to":              {{Value: "verein@"}},
		"subject":         {{Value: "kursplan"}},
		rules.FieldKind:   {{Value: "invoice"}, {Value: "invoice", Not: true}},
		rules.FieldOrigin: {{Value: rules.OriginConfirmed}, {Value: rules.OriginUnconfirmed}},
		rules.FieldDated:  {{Value: rules.DatedAhead}, {Value: rules.DatedBack}},
		rules.FieldOlder:  {{Value: "30"}},
		rules.FieldRead:   {{Value: rules.Read}, {Value: rules.Unread}},
	}

	// The assistant writes files, so its instructions show each condition exactly as the dialog writes it
	dense := func(s string) string { return strings.Join(strings.Fields(s), "") }
	auftrag := dense(auftragSystem)
	for _, field := range rules.Fields {
		if len(examples[field]) == 0 {
			t.Errorf("%s: no example here", field)
		}
		for _, c := range examples[field] {
			c.Field = field
			r, err := rules.OwnRule{Folder: rules.InboxKey, Conditions: []rules.Condition{c}}.Compile("", folders, kinds...)
			if err != nil {
				t.Errorf("%+v: %v", c, err)
				continue
			}
			when := rules.View([]*rules.Rule{r})[0].When
			if got := r.Simple(); len(got) != 1 || got[0] != c {
				t.Errorf("%s comes back as %+v", when, got)
			}
			if !strings.Contains(auftrag, dense(strings.TrimSuffix(strings.TrimPrefix(when, "{"), "}"))) {
				t.Errorf("the assistant is not told of %s", when)
			}
			if in := bedingungAus(c); in.Field != feldName(field) || in.Contains+in.Is+in.IsNot != c.Value {
				t.Errorf("agents see %+v as %+v", c, in)
			}
		}
	}
	for _, x := range []string{`"youngerThan": "15m"`, "listId", `header {"list-unsubscribe"`, `"posteingang"`} { // in files only
		if !strings.Contains(auftragSystem, x) {
			t.Errorf("the assistant is not told of %s", x)
		}
	}

	feld, _ := reflect.TypeFor[conditionIn]().FieldByName("Field")
	for _, field := range rules.Fields {
		if !regexp.MustCompile(`\b` + feldName(field) + `\b`).MatchString(feld.Tag.Get("jsonschema")) {
			t.Errorf("agents are not told of %s", feldName(field))
		}
	}

	js, err := os.ReadFile("../../packages/ui/public/regeleditor.js")
	if err != nil {
		t.Fatal(err)
	}
	var dialog []string
	for _, name := range []string{"GETIPPT", "FELDER"} {
		m := regexp.MustCompile(`(?m)^const ` + name + ` = \{(.*?)\}`).FindSubmatch(js)
		if m == nil {
			t.Fatalf("no %s in the dialog", name)
		}
		for _, k := range regexp.MustCompile(`(\w+): '`).FindAllSubmatch(m[1], -1) {
			dialog = append(dialog, string(k[1]))
		}
	}
	if !slices.Equal(dialog, rules.Fields) {
		t.Errorf("the dialog has %v, the rules %v", dialog, rules.Fields)
	}
}
