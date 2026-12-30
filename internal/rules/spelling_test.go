package rules

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestWordSpelling(t *testing.T) {
	for text, want := range map[string]string{
		"Mitteilung Ihrer Bank":                  "",
		"B\u0430nk":                              "mixed", // a Cyrillic а
		"Sum\u0420":                              "mixed", // the last letter only, a Cyrillic capital
		"M\u03b1hnung":                           "mixed", // a Greek alpha
		"Deuts\u2ca5he":                          "mixed", // Coptic
		"Bit\u03c1a\u0576da":                     "mixed", // Greek and Armenian
		"B\ufeff\u0430\ufeffn\u200bk":            "mixed", // with invisible characters between the letters
		"N26B\u0430nk":                           "mixed",
		"Иван Иванов":                            "",
		"Привет aus Kasan":                       "",
		"QR\u043a\u043e\u0434 и SMS\u043a\u0438": "", // Russian words with a Latin beginning
		"IP-адрес":                               "",
		"2055x600\u04451000":                     "", // Latin and Cyrillic, but no word
		"5 μm, 5 \u00b5m, 3 kΩ, ΔT, TΔS":         "",
		"TNFα, NFκB, α-Strahler, hν":             "",
		"GOアカウント, Windows用":                      "",
		"𝐟ü𝐫 𝗣𝗿ä𝘇𝗶𝘀𝗶𝗼𝗻":                          "", // fancy, but no other letters
		"Yıldız, Nguyễn, Åse, Łukasz, Zoë":       "",

		"OnIine-Finanzamt":                  "case",
		"MitteiIung":                        "case",
		"Ihre WaIIet":                       "case",
		"PayPaI":                            "case",
		"kIarna":                            "case",
		"Ihre VoIksbank":                    "case",
		"FäIIigkeit":                        "case",
		"service@paypaI.example":            "case", // shown as the name
		"lHK Musterstadt":                   "case",
		"PAYPAl":                            "case",
		"Fiona McIntyre, Ian McIan":         "",
		"Anna DiIorio, Eva DeIuliis":        "",
		"MarcI, YoTiRvIa":                   "",
		"GmbHIT, GmbHlogo, KI, WIR":         "",
		"LinkedIn, SmartIoT, OpenAI":        "",
		"BundID, AppleID, TrackingID":       "",
		"LehrerInnen, kundInnen, SchülerIn": "",
		"parseInt, userId, everyInterval":   "",
		"TeilII, KlasseIIb, Teil I":         "",
		"BGBl. I, ABl, HCl, NaCl":           "",
		"aIb8XqIe, YlXD05Yl":                "", // tokens
		"IKEA, Ikea, lidl, iOS, eBay":       "",
	} {
		var got []string
		for _, v := range wordValues {
			if when(t, `{ "subjectSpelling": "`+v+`" }`).Matches(&Message{Subject: text}) {
				got = append(got, v)
			}
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%s (%+q): %q, want %q", text, text, s, want)
		}
	}
}

func TestShownName(t *testing.T) {
	for from, want := range map[string]string{
		`"OnIine-Finanzamt" <info@shop.example>`:  `"OnIine-Finanzamt"`,
		"info@paypaI.example <info@shop.example>": "info@paypaI.example",
		" <info@paypaI.example>":                  "",
		"info@paypaI.example":                     "", // the domain is what senderSpelling looks at
		"OnIine-Finanzamt":                        "OnIine-Finanzamt",
	} {
		if got := strings.TrimSpace(shownName(from)); got != want {
			t.Errorf("%s: %q, want %q", from, got, want)
		}
	}
}

func TestWordSpellingConditions(t *testing.T) {
	m := &Message{From: "OnIine-Finanzamt <info@shop.example>", Subject: "Ihr K\u043ento"}
	for src, want := range map[string]bool{
		`{ "nameSpelling": "case" }`:                true,
		`{ "nameSpelling": "mixed" }`:               false,
		`{ "nameSpelling": ["mixed", "case"] }`:     true,
		`{ "subjectSpelling": "mixed" }`:            true,
		`{ "subjectSpelling": "case" }`:             false,
		`{ "not": { "subjectSpelling": "mixed" } }`: false,
	} {
		c := when(t, src)
		if got := c.Matches(m); got != want {
			t.Errorf("%s: %v", src, got)
		}
		if c.usesBody() {
			t.Errorf("%s: name and subject are known without the text", src)
		}
		if may, sure := c.Indexed(m); may != want || !sure {
			t.Errorf("%s: the search index knows both, got %v, %v", src, may, sure)
		}
	}
	for src, want := range map[string]string{
		`{ "nameSpelling": "mixed" }`:   "Wenn der Name des Absenders täuschend ähnliche Zeichen enthält",
		`{ "subjectSpelling": "case" }`: "Wenn der Betreff ein großes I statt eines kleinen L enthält (oder umgekehrt)",
	} {
		if got := words((&Rule{When: when(t, src)}).Sentence()); got != want {
			t.Errorf("%s:\n got %s\nwant %s", src, got, want)
		}
	}
	for _, key := range []string{"nameSpelling", "subjectSpelling"} {
		// Other scripts alone are no value here: a name may well be Cyrillic
		_, err := CompileFile(parse(t, fmt.Sprintf(`{ "rules": [{ "id": "r", "folder": "dev", "when": { %q: "foreign" } }] }`, key)), "common/x.json", testFolders)
		if err == nil || !strings.Contains(err.Error(), "when."+key) {
			t.Errorf("%s with an unknown value: %v", key, err)
		}
		if !slices.Contains(matchers, key) {
			t.Errorf("%s is missing in the message about unknown conditions", key)
		}
	}
}
