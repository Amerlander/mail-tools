package search

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"mail-tools/internal/nodegold"
)

// Vergleich mit den Funktionen der Node-Suche (festgehaltene Ergebnisse in testdata/node-functions.json). Bis zum
// Umschalten liefen hier auch Vergleiche der Trefferlisten ueber einen von Node und einen von Go gebauten Index.

const searchMjs = "internal/search/testdata/search.mjs"

var vergleichsTexte = []string{"", "München", "MÜNCHEN", "Straße", "STRASSE", "ẞ", "Öl Ärger", "Café Ñandú", "ﬁnanz", "x́y", "😀 Ä", "İstanbul", "ΣΑΣ ΟΔΟΣ", "ǅemal",
	"Ⅻ ① ²³", "ｆｕｌｌｗｉｄｔｈ", "日本語のメール", "مرحبا", "Ελληνικά", "äöü", "Ä́", "ﬀ ﬃ ﬆ", "Ǆ", "Ω", "K", "Å", " Spam ", " Junk ",
	"INBOX.Spam", "INBOX.Archiv.2023", "Gelöschte Elemente", "Unerwünscht", "Junk-E-Mail", "Sent Items", "INBOX/Projekte/Alpha", "Spam/Phishing & Betrug",
	"Entwürfe", "Archiv/2024", "", "  ", "___", "Mueller-Lüdenscheidt", "e-mail foo.bar", "Grüße, Jürgen", "Zürich Ärztekammer Übersee", "naïve façade", "ℌ𝔢𝔩𝔩𝔬 𝐌𝐮𝐞𝐧𝐜𝐡𝐞𝐧"}

var vergleichsAnfragen = []string{"", "münchen", "muenchen", "munchen", "MÜNCHEN", "Muench", "München", "Münch", "Haupt", "rech", "2024-08", `"Gleis 12"`, `"Gleis 1`,
	"zebra", "rechnung", "gesperrt", "gleis", "projktplan", "Hauptbanhof", "fuetterung", "Rechnumg", "jurgen mul", "Semron", "Semon", "Semrn", "Smeron",
	"Semronn", "semron", "Kalender", "Müller", "Mueller", "Muller", "Muler", "Mülller", "Mueler", "Jürgen", "Juergen", "Jurgen", "Juergn", "Jürgn", "Jurgne",
	"Dörtte", "Semron Unterlagen", "Semon Unterlagn", "Semron Unter", "Semron Kalender", "Projekt -Suedwind", "projekt", "Projet", "rechnung -spam",
	"e-mail", "a", "ab", "OR", "zebra fütterung", "Wochenrückblick", "hamburg", "workshop", "Angebot", "emron", "Sensationelle", "Lieferung", "Paletten",
	"example", "shop.example", "Konto", "Gewinn", "Treffen Gleis", `-"Gleis 12" Treffen`, "ä ö -ü \"ß x\" (a)", "Grüße", "İstanbul", "Ölkännchen"}

func vergleichsAnfragenAlle() []string {
	return append(append([]string{}, vergleichsAnfragen...), boeseEingaben...)
}

func TestCompareFunctions(t *testing.T) {
	nodegold.InBerlin(t)
	res := nodegold.Call(t, "testdata/node-functions.json", searchMjs,
		nodegold.F("texts", vergleichsTexte),
		nodegold.F("queries", vergleichsAnfragenAlle(), "In München am Gleis 12, Grüße von Jürgen Müller aus Muenchen. "+strings.Repeat("Füllwort ", 60)+"Semron und Kalender, e-mail an foo.bar, İstanbul ΣΑΣ"),
		nodegold.F("distances", [][2]string{{"semon", "semron"}, {"smeron", "semron"}, {"kallendar", "kalender"}, {"kalendoxyer", "kalender"}, {"", "ab"}, {"ab", ""},
			{"mueller", "muller"}, {"😀a", "a😀"}, {"abcdefghij", "badcfehgji"}, {strings.Repeat("a", 50), strings.Repeat("a", 49)}}),
		nodegold.F("folgen", [][2]any{{[]int{0, 1, 2, 3, 4, 5, 9, 10}, 8}, {[]int{0, 3, 7, 12, 20, 25}, 6}, {[]int{0, 1, 2}, 3}, {[]int{0, 2, 4}, 3}, {[]int{}, 0}, {[]int{5, 6, 7, 8, 9}, 5}}),
		nodegold.F("params", []map[string]any{
			{"accounts": "../x,konto_a.de", "folders": []string{"nix", "../a:b", "konto_a.de:INBOX"}, "limit": "9999", "offset": "-5", "dateFrom": "2024-13-99"},
			{"q": strings.Repeat("x", 600), "accounts": []string{"a.de", " b.de ", "", "c d"}, "folders": "*:Sent Items,konto_b.de:Inbox/Projekte", "dateFrom": "2024-02-30", "dateTo": "2024-03-01",
				"limit": "12abc", "offset": "3.7", "excludeSpam": "0", "excludeTrash": "ja", "fuzzy": "true", "hasAttachment": "nein"},
			{"limit": "0", "offset": "20000", "excludeSpam": "", "dateFrom": "x", "dateTo": "2024-1-1"},
		}),
		nodegold.F("merge", []Group{{kontoA, "INBOX", 120}, {kontoB, "Inbox", 14}, {kontoB, "Kunden", 2}, {kontoA, "kunden", 1}, {"z.de", "Sent Items", 3}, {kontoA, "Gesendet", 4},
			{kontoA, "INBOX/Ärger", 2}, {kontoB, "Inbox/Aerger", 3}, {"b-x.de", "Archiv/2023", 1}, {"b_x.de", "Archive/2023", 1}, {"B.de", "Projekte", 1}, {"a.de", "projekte", 2}}),
		nodegold.F("candidates", []string{"Kalender fuer das Team", "Kalenderblatt Oktober", "Neuer Wandkalender", "Kalendar bestellt", "Der Kallendar ist da", "Kalendoxyer Lieferung",
			"Semron Berg", "Lemron-Eistee", "Sensationelle Emissionen", "Müller Mueller Muller", "Informationen jetzt online", "Sonnenjahr Team"},
			[]string{"kalender", "semron", "semon", "muller", "mueller", "sem", "emron", "ron", "ka", "informationen", "snnjhr", "sonnenjahr"}),
	)
	for i, r := range res {
		if r.Error != "" {
			t.Fatalf("Node-Aufruf %d: %s", i, r.Error)
		}
	}

	type textOut struct {
		Fold     string         `json:"fold"`
		Collapse string         `json:"collapse"`
		Alt      string         `json:"alt"`
		Map      map[string]any `json:"map"`
		Spam     bool           `json:"spam"`
		Trash    bool           `json:"trash"`
		Key      string         `json:"key"`
		Canon    map[string]any `json:"canon"`
	}
	var nodeTexts []json.RawMessage
	json.Unmarshal(res[0].Value, &nodeTexts)
	for i, s := range vergleichsTexte {
		text, start := FoldWithMap(s)
		c := CanonSegment(s)
		var label any
		if c.Label != "" {
			label = c.Label
		}
		nodegold.Equal(t, fmt.Sprintf("Text %q", s), nodeTexts[i], textOut{Fold(s), Collapse(Fold(s)), AltForms(s), map[string]any{"text": text, "start": start},
			IsSpamFolder(s), IsTrashFolder(s), FolderKey(s), map[string]any{"key": c.Key, "label": label}})
	}

	var nodeQ []json.RawMessage
	json.Unmarshal(res[1].Value, &nodeQ)
	text := "In München am Gleis 12, Grüße von Jürgen Müller aus Muenchen. " + strings.Repeat("Füllwort ", 60) + "Semron und Kalender, e-mail an foo.bar, İstanbul ΣΑΣ"
	for i, q := range vergleichsAnfragenAlle() {
		p := ParseQuery(q)
		m := MakeMatcher(p)
		var match any
		if bm := BuildMatch(p); bm != "" {
			match = bm
		}
		nodegold.Equal(t, fmt.Sprintf("Anfrage %.40q", q), nodeQ[i], map[string]any{"parsed": p, "match": match, "segments": Segments(text, m), "snippet": Snippet(text, m)})
	}

	var d [][3]int
	for _, pr := range [][2]string{{"semon", "semron"}, {"smeron", "semron"}, {"kallendar", "kalender"}, {"kalendoxyer", "kalender"}, {"", "ab"}, {"ab", ""},
		{"mueller", "muller"}, {"😀a", "a😀"}, {"abcdefghij", "badcfehgji"}, {strings.Repeat("a", 50), strings.Repeat("a", 49)}} {
		d = append(d, [3]int{EditDistance(pr[0], pr[1], 1), EditDistance(pr[0], pr[1], 2), EditDistance(pr[0], pr[1], 3)})
	}
	nodegold.Equal(t, "EditDistance", res[2].Value, d)
	nodegold.Equal(t, "StrengeFolge", res[3].Value, []bool{StrengeFolge([]int{0, 1, 2, 3, 4, 5, 9, 10}, 8), StrengeFolge([]int{0, 3, 7, 12, 20, 25}, 6),
		StrengeFolge([]int{0, 1, 2}, 3), StrengeFolge([]int{0, 2, 4}, 3), StrengeFolge([]int{}, 0), StrengeFolge([]int{5, 6, 7, 8, 9}, 5)})

	// NormParams: die Komma-Liste zerlegt in Go die HTTP-Seite (liste in server/suche.go); hier einzeln verglichen
	var nodeNorm []json.RawMessage
	json.Unmarshal(res[4].Value, &nodeNorm)
	nodegold.Equal(t, "NormParams 1", nodeNorm[0], NormParams(Params{Accounts: []string{"../x", "konto_a.de"}, Folders: []string{"nix", "../a:b", "konto_a.de:INBOX"}, Limit: "9999", Offset: "-5", DateFrom: "2024-13-99"}))
	nodegold.Equal(t, "NormParams 2", nodeNorm[1], NormParams(Params{Q: strings.Repeat("x", 600), Accounts: []string{"a.de", " b.de ", "", "c d"}, Folders: []string{"*:Sent Items", "konto_b.de:Inbox/Projekte"},
		DateFrom: "2024-02-30", DateTo: "2024-03-01", Limit: "12abc", Offset: "3.7", ExcludeSpam: "0", ExcludeTrash: "ja", Fuzzy: "true", HasAttachment: "nein"}))
	nodegold.Equal(t, "NormParams 3", nodeNorm[2], NormParams(Params{Limit: "0", Offset: "20000", DateFrom: "x", DateTo: "2024-1-1"}))

	nodegold.Equal(t, "MergeFolders", res[5].Value, MergeFolders([]Group{{kontoA, "INBOX", 120}, {kontoB, "Inbox", 14}, {kontoB, "Kunden", 2}, {kontoA, "kunden", 1}, {"z.de", "Sent Items", 3}, {kontoA, "Gesendet", 4},
		{kontoA, "INBOX/Ärger", 2}, {kontoB, "Inbox/Aerger", 3}, {"b-x.de", "Archiv/2023", 1}, {"b_x.de", "Archive/2023", 1}, {"B.de", "Projekte", 1}, {"a.de", "projekte", 2}}))

	subjects := []string{"Kalender fuer das Team", "Kalenderblatt Oktober", "Neuer Wandkalender", "Kalendar bestellt", "Der Kallendar ist da", "Kalendoxyer Lieferung",
		"Semron Berg", "Lemron-Eistee", "Sensationelle Emissionen", "Müller Mueller Muller", "Informationen jetzt online", "Sonnenjahr Team"}
	var rows []*DocRow
	for i, s := range subjects {
		var ts int64
		rows = append(rows, &DocRow{ID: int64(i + 1), Account: "a", Folder: "INBOX", Subject: s, DateTs: &ts})
	}
	T := BuildTargets(rows)
	var cands [][][2]any
	for _, w := range []string{"kalender", "semron", "semon", "muller", "mueller", "sem", "emron", "ron", "ka", "informationen", "snnjhr", "sonnenjahr"} {
		l := [][2]any{}
		for _, k := range T.kandidaten(w, true) {
			l = append(l, [2]any{T.words[k.id], k.stufe})
		}
		cands = append(cands, l)
	}
	nodegold.Equal(t, "Kandidaten", res[6].Value, cands)
}

// vergleichsFaelle: Suchparameter fuer den Vergleich der Trefferlisten (Node-Form und Go-Form)
