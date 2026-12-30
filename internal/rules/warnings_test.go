package rules

import (
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/jsonx"
)

// Rules for senders one has an account with leave warnings about it in the inbox (list "warnung"), and what they leave there is no newsletter either:
// 95-newsletter-header.json has the senders of these rules in 10, 45 and 50 (those of 30 and 40: TestAccountServicesEverywhere). Every other rule in
// these files is named here with the reason, so a new one is not forgotten. The senders in 60, 70 and 95 also advertise: from them a warning counts
// only without the words of the list "warnung-werbung".
func TestWarningsEverywhere(t *testing.T) {
	files := must(readFolder(repoRules))
	read := func(name string) *jsonx.Object {
		return mustParse(string(files["common/"+name+".json"])).(*jsonx.Object)
	}
	without := map[string]string{
		"server-proxmox":                 "nothing to sign in to",
		"server-smart":                   "nothing to sign in to",
		"server-zertifikate-dmarc":       "nothing to sign in to",
		"dev-github-notifications":       "people write the subjects",
		"dev-repo-thread":                "people write the subjects",
		"konten-kleinanzeigen":           "only two subjects",
		"geld-paypal-zahlungen":          "only subjects about payments",
		"rechnungen-shops":               "only invoices",
		"rechnungen-prusa":               "only invoices",
		"bestellungen-dhl-express":       "the text decides",
		"bestellungen-dhl-status":        "the text decides",
		"bestellungen-bahn":              "only confirmed bookings",
		"bestellungen-shops":             "only orders",
		"bestellungen-gls":               "only parcels",
		"bestellungen-deutsche-post":     "only orders and parcels",
		"bestellungen-dhl-frankierung":   "only orders",
		"bestellungen-rewe-kassenzettel": "only receipts",
		"werbung-projekt-neuigkeiten":    "people write the subjects",
		"werbung-ohne-abmeldekopf":       "addresses for advertising only",
		"lesen-blackmagic":               "addresses for advertising only",
		"lesen-codingame":                "only contests and followers",
	}
	// The senders of a condition, but not those it leaves out
	var senders []any
	var collect func(v any)
	collect = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, x := range v {
				collect(x)
			}
		case *jsonx.Object:
			for _, k := range []string{"all", "any"} {
				if x := get(v, k); x != nil {
					collect(x)
				}
			}
			switch from := get(v, "from").(type) {
			case string:
				senders = append(senders, from)
			case []any:
				senders = append(senders, from...)
			}
		}
	}
	for _, name := range []string{"10-server", "30-dev", "40-konten-dienste", "45-geld", "50-bestellungen", "60-werbung", "70-lesen", "95-newsletter-header"} {
		advertises := name == "60-werbung" || name == "70-lesen" || name == "95-newsletter-header"
		for _, r := range get(read(name), "rules").([]any) {
			r := r.(*jsonx.Object)
			id := get(r, "id").(string)
			text := string(must(jsonx.Stringify(r)))
			has := strings.Contains(text, `"@warnung"`)
			if has == (without[id] != "") {
				t.Errorf("%s: warnings about one's own account stay in the inbox: %v, but the reason to do without is %q", id, has, without[id])
			}
			if has && advertises != strings.Contains(text, `"@warnung-werbung"`) {
				t.Errorf("%s: the list \"warnung-werbung\" belongs to the senders that also advertise, and only to them", id)
			}
			if has && !advertises && name != "30-dev" && name != "40-konten-dienste" {
				collect(get(r, "when"))
			}
		}
	}
	here := get(get(get(read("95-newsletter-header"), "lists").(*jsonx.Object), "bank-host-shop").(*jsonx.Object), "patterns").([]any)
	if len(senders) == 0 || !slices.Equal(senders, here) {
		t.Errorf("the senders of 10, 45 and 50 are not the list \"bank-host-shop\" in 95:\n%v\n%v", senders, here)
	}
}

// Rules for hosts, developer tools and account services leave in the inbox what says that a domain, a server or a project of one's own was or will be
// deleted (list "eigenes"), but not maintenance (list "wartung"). Every rule with "warnung" that does without is named here with the reason. The
// senders of these rules in 10 are the list "hoster" in 95, which keeps such a mail from becoming a newsletter. The senders in 60, 70 and 95 also
// advertise: from them it counts only without the words of the list "eigenes-werbung".
func TestOwnThingsEverywhere(t *testing.T) {
	files := must(readFolder(repoRules))
	read := func(name string) *jsonx.Object {
		return mustParse(string(files["common/"+name+".json"])).(*jsonx.Object)
	}
	without := map[string]string{
		"server-uptime":    "reports all day that a website is not available",
		"konten-linkedin":  "people write the subjects",
		"konten-chess":     "people write the subjects",
		"konten-splitwise": "people write the subjects",
		"werbung-shops":    "one has no website and no project with a shop, and \"your app\" is its own",
	}
	var senders []any
	for _, name := range []string{"10-server", "30-dev", "40-konten-dienste", "60-werbung", "70-lesen", "95-newsletter-header"} {
		advertises := name == "60-werbung" || name == "70-lesen" || name == "95-newsletter-header"
		for _, r := range get(read(name), "rules").([]any) {
			when := get(r.(*jsonx.Object), "when").(*jsonx.Object)
			id, text := get(r.(*jsonx.Object), "id").(string), string(must(jsonx.Stringify(when)))
			has := strings.Contains(text, `"@eigenes"`)
			if strings.Contains(text, `"@warnung"`) && has == (without[id] != "") {
				t.Errorf("%s: what one has there and was deleted stays in the inbox: %v, but the reason to do without is %q", id, has, without[id])
			}
			if has != strings.Contains(text, `"@wartung"`) {
				t.Errorf("%s: the lists \"eigenes\" and \"wartung\" belong together", id)
			}
			if (has && advertises) != strings.Contains(text, `"@eigenes-werbung"`) {
				t.Errorf("%s: the list \"eigenes-werbung\" belongs to the senders that also advertise, and only to them", id)
			}
			if !has || name != "10-server" {
				continue
			}
			switch from := get(get(when, "all").([]any)[0].(*jsonx.Object), "from").(type) {
			case string:
				senders = append(senders, from)
			case []any:
				senders = append(senders, from...)
			}
		}
	}
	here := get(get(get(read("95-newsletter-header"), "lists").(*jsonx.Object), "hoster").(*jsonx.Object), "patterns").([]any)
	if len(senders) == 0 || !slices.Equal(senders, here) {
		t.Errorf("the senders of 10 with \"eigenes\" are not the list \"hoster\" in 95:\n%v\n%v", senders, here)
	}
}
