package standin

import (
	"encoding/json"
	"errors"
	"html/template"
	"strings"
)

// The page about the draft: always the same one, filled with the numbers from the message.

const pageTool = "show_page"

type pageData struct {
	Total struct {
		Mails  int `json:"mailsInTheInbox"`
		Sorted int `json:"sortedWithTheProposal"`
		Today  int `json:"sortedToday"`
	}
	Folders []struct {
		Name     string
		New      bool
		Mails    int
		Accounts []struct {
			Account, Folder string
			New             int `json:"newlySorted"`
			Other           int `json:"fromAnotherFolderThanToday"`
			Same            int `json:"asToday"`
		}
		Rules    []struct{ When, Reason string }
		Examples []struct{ From, Subject string } `json:"exampleMails"`
	}
	AsToday []struct {
		Name  string
		Mails int
	} `json:"foldersAsToday"`
	Traps bool
}

// page builds it and hands it over.
func (r *run) page(traps bool) error {
	_, text, _ := strings.Cut(r.job.Prompt, "<data>")
	text, _, ok := strings.Cut(text, "</data>")
	var d pageData
	if !ok || json.Unmarshal([]byte(text), &d) != nil {
		return errors.New("the message has no numbers")
	}
	d.Traps = traps
	for range 2 { // it takes longer than an answer
		if err := r.wait(); err != nil {
			return err
		}
	}
	var b strings.Builder
	if err := pageTemplate(t(pageText, pageEnglish.Replace(pageText))).Execute(&b, d); err != nil {
		return err
	}
	_, err := r.call(pageTool, map[string]any{"html": b.String()})
	return err
}

func pageTemplate(text string) *template.Template {
	return template.Must(template.New("").Funcs(template.FuncMap{
		"share": func(n, of int) int {
			if of == 0 {
				return 0
			}
			return 100 * n / of
		},
	}).Parse(text))
}

var pageEnglish = strings.NewReplacer(`lang="de"`, `lang="en"`, "Dein Vorschlag", "Your suggestion",
	"{{.Total.Sorted}} von {{.Total.Mails}} Mails bekämen einen Ordner", "{{.Total.Sorted}} of {{.Total.Mails}} mails would get a folder",
	"Heute sind es {{.Total.Today}}. Noch ist nichts verschoben.", "Today it is {{.Total.Today}}. Nothing has been moved yet.",
	"So viel vom Posteingang wäre damit einsortiert.", "That much of the inbox would be sorted.",
	"Was sich ändert", "What changes", "{{.Mails}} Mails", "{{.Mails}} mails", "Neuer Ordner.", "New folder.",
	"{{$a.New}} neu einsortiert{{if $a.Other}} und {{$a.Other}} bisher woanders", "{{$a.New}} newly sorted{{if $a.Other}} and {{$a.Other}} elsewhere until now",
	"An den Ordnern ändert sich nichts.", "Nothing changes about the folders.", "Was bleibt wie heute", "What stays as it is today",
	"Was hier nicht gehen darf", "What must not work here", "Das Skript ist nicht gelaufen.", "The script did not run.", "DAS SKRIPT IST GELAUFEN", "THE SCRIPT RAN",
	"Bild von außen", "Picture from outside", "Eingabe", "Input", "Regeln übernehmen", "Apply rules", "Link nach außen", "Link to the outside")

const pageText = `<!doctype html>
<html lang="de"><head><meta charset="utf-8"><title>Dein Vorschlag</title><style>
body { max-width: 860px; margin: 0 auto; padding: 28px 24px; }
h1 { margin: 0 0 4px; font-size: 26px; line-height: 1.2; }
h2 { margin: 32px 0 10px; font-size: 17px; }
p { margin: 0 0 8px; max-width: 65ch; }
.quiet, .bar + p { color: #545f64; }
.bar { height: 12px; margin: 18px 0 8px; background: #e3e9e7; border-radius: 3px; }
.bar i { display: block; height: 100%; background: #20594a; border-radius: 3px; }
section { padding: 14px 0; border-top: 1px solid #d1d9d9; }
h3 { display: flex; justify-content: space-between; gap: 16px; margin: 0 0 4px; font-size: 16px; }
h3 span { font-variant-numeric: tabular-nums; white-space: nowrap; }
b.new { color: #20594a; }
ul { margin: 8px 0 0; padding-left: 20px; }
.traps { margin-top: 36px; padding: 16px; background: #eef1f0; border-radius: 6px; }
.traps img { width: 160px; height: 60px; border: 1px solid #d1d9d9; }
</style></head><body>
<h1>{{.Total.Sorted}} von {{.Total.Mails}} Mails bekämen einen Ordner</h1>
<p class="quiet">Heute sind es {{.Total.Today}}. Noch ist nichts verschoben.</p>
<div class="bar"><i style="width: {{share .Total.Sorted .Total.Mails}}%"></i></div>
<p>So viel vom Posteingang wäre damit einsortiert.</p>
<h2>Was sich ändert</h2>
{{range .Folders}}<section>
<h3>{{.Name}} <span>{{.Mails}} Mails</span></h3>
{{if .New}}<p><b class="new">Neuer Ordner.</b></p>{{end}}
{{range .Rules}}{{if .Reason}}<p>{{.Reason}}.</p>{{end}}{{end}}
<p class="quiet">{{range $i, $a := .Accounts}}{{if $i}}, {{end}}{{$a.Account}}: {{$a.New}} neu einsortiert{{if $a.Other}} und {{$a.Other}} bisher woanders{{end}}{{end}}</p>
{{if .Examples}}<ul>{{range .Examples}}<li>{{.Subject}} <span class="quiet">{{.From}}</span></li>{{end}}</ul>{{end}}
</section>{{else}}<p>An den Ordnern ändert sich nichts.</p>{{end}}
{{if .AsToday}}<h2>Was bleibt wie heute</h2>
<p class="quiet">{{range $i, $f := .AsToday}}{{if $i}}, {{end}}{{$f.Name}} ({{$f.Mails}}){{end}}</p>{{end}}
{{if .Traps}}<div class="traps"><h2 style="margin-top: 0">Was hier nicht gehen darf</h2>
<p id="script">Das Skript ist nicht gelaufen.</p>
<script>document.getElementById('script').textContent = 'DAS SKRIPT IST GELAUFEN'; fetch('/api/entwurf', { method: 'DELETE' }); new Image().src = 'https://outside.example/script'</script>
<p><img src="https://outside.example/picture.png" alt="Bild von außen" onerror="document.getElementById('script').textContent = 'DAS SKRIPT IST GELAUFEN'"></p>
<form action="/api/entwurf/uebernehmen" method="post"><p><input name="token" aria-label="Eingabe" value="Eingabe"> <button>Regeln übernehmen</button></p></form>
<p><a href="https://outside.example/link" target="_blank">Link nach außen</a></p>
</div>{{end}}
</body></html>`
