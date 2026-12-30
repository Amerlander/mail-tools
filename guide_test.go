package mailtools

import (
	"encoding/json"
	"html"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/guide"
	"mail-tools/internal/lang"
)

// The guides in docs/guide name buttons, pages and lists of the program. Each has to be there under that name, which the catalogs know: TestTexts sees
// to it that they hold what the program says and nothing else. What is quoted or set in bold in a guide counts as such a name, except this:
var notInProgram = map[string][]string{
	german: {
		"Mail-Tools", "MAIL", "Bei Gmail", "Anthropic", "OpenAI", "Willst du die gesicherten Mails behalten?",
		"Bestätigung in zwei Schritten", // Google
	},
	english: {
		"Mail-Tools", "MAIL", "Gmail", "Anthropic", "OpenAI", "Do you want to keep the backed-up mails?",
		"2-Step Verification",
	},
}

// What Windows and macOS say, or what only they have, in the guide for them
var ofSystem = map[string]map[guide.System][]string{
	german: {
		guide.Windows: {"mail-tools.exe", "mail-tools", "^", "Alle extrahieren …", "Weitere Informationen", "Trotzdem ausführen", "intelligenten App-Steuerung",
			"Dateispeicherort öffnen"},
		guide.Mac: {"Downloads", "Mail-Tools-Mac", "Fertig", "In den Papierkorb legen", "Systemeinstellungen", "Datenschutz & Sicherheit", "Sicherheit", "Dennoch öffnen", "Programme",
			"Gehe zu", "Gehe zu Ordner", "Immer erlauben", "Schlüsselbundverwaltung", "Mail-Tools: Schlüssel des Tresors"},
	},
	english: {
		guide.Windows: {"mail-tools.exe", "mail-tools", "^", "Extract All…", "More info", "Run anyway", "Smart App Control", "Open file location"},
		guide.Mac: {"Mail-Tools-Mac", "Done", "Move to Trash", "System Settings", "Privacy & Security", "Security", "Open Anyway", "Applications",
			"Go", "Go to Folder", "Always Allow", "Keychain Access", "Mail-Tools: Schlüssel des Tresors"},
	},
}

const german, english = "docs/guide/anleitung.html", "docs/guide/guide.html"

func eachSystem(t *testing.T, test func(t *testing.T, s guide.System)) {
	for _, s := range guide.Systems {
		t.Run(string(s), func(t *testing.T) { test(t, s) })
	}
}

func TestGuidesNameButtons(t *testing.T) { eachSystem(t, nameButtons) }

func nameButtons(t *testing.T, s guide.System) {
	inEnglish, inProgram := names(t)
	de, en := guideNames(t, german, s, `„([^“]+)“`), guideNames(t, english, s, `“([^”]+)”`)
	if len(de) < 30 || len(en) < 30 {
		t.Fatalf("only %d and %d names found, the guides are written differently now", len(de), len(en))
	}
	for _, n := range de {
		translations := inEnglish[n]
		if translations == nil {
			t.Errorf("anleitung.html names „%s“, which the program does not say any more", n)
		} else if !slices.ContainsFunc(translations, func(e string) bool { return slices.Contains(en, e) }) {
			t.Errorf("anleitung.html names „%s“, but guide.html none of %q", n, translations)
		}
	}
	for _, n := range en {
		if !inProgram[n] {
			t.Errorf("guide.html names “%s”, which the program does not say in English", n)
		}
	}
}

// The guide for the Mac shows the question of the program (internal/macapp) redrawn, so its words are not in a picture that is taken anew.
func TestGuidesQuoteQuestion(t *testing.T) {
	inEnglish, _ := names(t)
	de, en := body(t, german, guide.Mac), body(t, english, guide.Mac)
	for _, says := range []string{"Mail-Tools in den Ordner „Programme“ bewegen?",
		"Von dort aktualisiert es sich selbst und kann bei der Anmeldung starten. Den Download brauchst du danach nicht mehr."} {
		if len(inEnglish[says]) == 0 || !strings.Contains(de, says) || !strings.Contains(en, inEnglish[says][0]) {
			t.Errorf("the program or a guide does not say %q any more", says)
		}
	}
}

// Neither guide speaks of the other system.
func TestGuidesForOneSystem(t *testing.T) {
	foreign := map[guide.System]*regexp.Regexp{
		guide.Windows: regexp.MustCompile(`\bMacs?\b|macOS|Finder|Touch ID|-mac(-en)?\.png|~/Library`),
		guide.Mac:     regexp.MustCompile(`Windows|\bPC\b|\.exe|Taskleiste|taskbar|Startmenü|start menu|[A-Z]:\\|LOCALAPPDATA`),
	}
	eachSystem(t, func(t *testing.T, s guide.System) {
		for _, file := range []string{german, english} {
			if found := foreign[s].FindAllString(body(t, file, s), -1); found != nil {
				t.Errorf("%s says %q", file, found)
			}
			if strings.Contains(body(t, file, s), "<!--") {
				t.Errorf("%s: a mark of the two systems is left over", file)
			}
		}
	})
}

// Both guides have the same steps, paragraphs and pictures in the same order.
func TestGuidesAlike(t *testing.T) { eachSystem(t, alike) }

func alike(t *testing.T, s guide.System) {
	shape := func(file string) (out []string) {
		body := body(t, file, s)
		for _, m := range regexp.MustCompile(`<(h[1-6]|p|ul|ol|li|div|code|img src="[^"]+"|a href="[^"]+")([^>]*)>`).FindAllStringSubmatch(body, -1) {
			id := regexp.MustCompile(` (?:id|class)="[^"]*"`).FindAllString(m[2], -1)
			out = append(out, strings.Replace(m[1], "-en.png", ".png", 1)+strings.Join(id, ""))
		}
		return out
	}
	de, en := shape(german), shape(english)
	for i := range max(len(de), len(en)) {
		if i >= len(de) || i >= len(en) || de[i] != en[i] {
			t.Fatalf("part %d of the guides differs: German %q, English %q", i+1, part(de, i), part(en, i))
		}
	}
	for _, m := range regexp.MustCompile(`img src="([^"]+)"`).FindAllStringSubmatch(body(t, english, s), -1) {
		if !strings.HasSuffix(m[1], "-en.png") {
			t.Errorf("guide.html shows %s, a German picture", m[1])
		}
	}
}

func part(of []string, i int) []string { return of[min(i, len(of)):min(i+3, len(of))] }

func read(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var (
	reTags  = regexp.MustCompile(`<[^>]*>`)
	reWhite = regexp.MustCompile(`\s+`)
	reCount = regexp.MustCompile(`^\d+ (Absender|senders) `) // „6 Absender warten auf dich“ is an example
)

// body of the guide for this system.
func body(t *testing.T, file string, s guide.System) string {
	t.Helper()
	_, body, _ := strings.Cut(guide.For(read(t, file), s), "<body>")
	return body
}

// guideNames: what a guide quotes or sets in bold, each once, without what the program does not say.
func guideNames(t *testing.T, file string, s guide.System, quotes string) (out []string) {
	t.Helper()
	body := html.UnescapeString(reWhite.ReplaceAllString(body(t, file, s), " "))
	found := regexp.MustCompile(quotes).FindAllStringSubmatch(body, -1)
	found = append(found, regexp.MustCompile(`<strong>([^<]+)</strong>`).FindAllStringSubmatch(body, -1)...)
	used, others := map[string]bool{}, slices.Concat(notInProgram[file], ofSystem[file][s])
	for _, m := range found {
		for n := range strings.SplitSeq(m[1], " › ") { // „Einstellungen › Programm“
			n = reCount.ReplaceAllString(strings.Trim(n, "„“”:"), "… $1 ")
			if slices.Contains(others, n) {
				used[n] = true
			} else if n != "" && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	for _, n := range others {
		if !used[n] && n != "MAIL" {
			t.Errorf("%s does not name %q any more", file, n)
		}
	}
	return out
}

// names: what the program says, as a guide would write it: „… Mails verschieben“ for `${mails(n)} verschieben`. The German names with their English ones,
// and the English ones. A text with tags in it counts piece by piece, as a button has only one of them.
func names(t *testing.T) (inEnglish map[string][]string, english map[string]bool) {
	t.Helper()
	inEnglish, english = map[string][]string{}, map[string]bool{}
	add := func(key, en string) {
		for _, whole := range []bool{true, false} {
			de, e := pieces(key, "Mails", whole), pieces(en, "mails", whole)
			for i, d := range de {
				if len(de) == len(e) {
					inEnglish[d] = append(inEnglish[d], e[i])
				}
			}
			for _, x := range e {
				english[x] = true
			}
		}
	}
	for key, en := range pages.Texts {
		add(key, en)
	}
	for _, texts := range pages.In {
		for key, en := range texts {
			add(key, en)
		}
	}
	var source map[string]string
	if err := json.Unmarshal([]byte(read(t, "internal/lang/en.json")), &source); err != nil {
		t.Fatal(err)
	}
	for key, en := range source {
		add(key, en)
	}
	return inEnglish, english
}

func pieces(text, mails string, whole bool) (out []string) {
	var holes []string
	if strings.Contains(text, "${") { // a text of Go has none, but maybe a backtick
		holes = lang.Holes(text)
	}
	for _, h := range holes {
		say := "…"
		if strings.HasPrefix(h, "${mails(") {
			say = "… " + mails
		}
		text = strings.Replace(text, h, say, 1)
	}
	if whole {
		return []string{strings.TrimSpace(reTags.ReplaceAllString(text, ""))}
	}
	for _, p := range reTags.Split(text, -1) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
