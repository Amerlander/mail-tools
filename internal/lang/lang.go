// Package lang says the texts of Mail-Tools in the chosen language. They stand in the source in German, as they always have; en.json beside
// this file (Go) and packages/ui/en.json (the pages) hold the English ones, found by the German one. What is missing in a catalog is said
// in German. `go run ./cmd/texts` lists what is missing and what nobody uses any more, and `go test .` fails with it.
//
// In Go a text goes through T, Errorf or Error. The pages need nothing of the sort: their texts are exchanged when a file is read (FS).
package lang

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

// Language of the interface, as in <html lang>
type Language string

const (
	German  Language = "de"
	English Language = "en"
)

// Valid: is it one of those there are?
func Valid(l Language) bool { return l == German || l == English }

var english atomic.Bool

// Set changes the language of everything said from now on. Without it, it is German.
func Set(l Language) { english.Store(l == English) }

// Current is the chosen language.
func Current() Language {
	if english.Load() {
		return English
	}
	return German
}

//go:embed en.json
var goCatalog []byte

var goTexts = func() map[string]string {
	var m map[string]string
	if err := json.Unmarshal(goCatalog, &m); err != nil {
		panic("internal/lang/en.json: " + err.Error())
	}
	return m
}()

// Word says a German text that is not written at the place where it is said, but known in the catalog: from a table, a constant or the general rules.
func Word(german string) string {
	if english.Load() {
		if en := goTexts[german]; en != "" {
			return en
		}
	}
	return german
}

// In says a German text in this language, whatever the chosen one is: for what is kept, such as the names of folders.
func In(l Language, german string) string {
	if en := goTexts[german]; l == English && en != "" {
		return en
	}
	return german
}

// Text is a German text in a table, said in the chosen language when it goes to the page.
type Text string

func (t Text) String() string { return Word(string(t)) }

func (t Text) MarshalJSON() ([]byte, error) { return json.Marshal(Word(string(t))) }

// T says a text, with args as in fmt.Sprintf.
func T(german string, args ...any) string {
	if false { // go vet then checks the args as it does for Sprintf
		_ = fmt.Sprintf(german, args...)
	}
	return fmt.Sprintf(Word(german), args...)
}

// Errorf is fmt.Errorf in the chosen language, also with %w.
func Errorf(german string, args ...any) error {
	if false {
		_ = fmt.Errorf(german, args...)
	}
	return fmt.Errorf(Word(german), args...)
}

type lateError struct{ german string }

func (e *lateError) Error() string { return Word(e.german) }

// Error is errors.New for a text that is said in the language chosen when somebody reads it, so also for variables of a package.
func Error(german string) error { return &lateError{german} }

// German is what an error says in German, whatever the language: for code that has to recognise it.
func GermanOf(err error) string {
	var late *lateError
	if errors.As(err, &late) {
		return late.german
	}
	return err.Error()
}

// Number with its thousands set apart: 2.243, in English 2,243
func Number[N int | int64](n N) string {
	s := fmt.Sprint(n)
	minus := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	sep := "."
	if english.Load() {
		sep = ","
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + sep + s[i:]
	}
	if minus {
		return "-" + s
	}
	return s
}

// Day of a time: 21.10.2026, in English 21/10/2026
func Day(t time.Time) string {
	if english.Load() {
		return t.Format("02/01/2006")
	}
	return t.Format("02.01.2006")
}
