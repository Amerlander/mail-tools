package lang

import "strings"

// What a model reads is written in English. It names buttons and pages of the interface, though, and says in which language to answer.
var prompt = strings.NewReplacer(
	"Einstellungen > Agenten", "Settings > Agents",
	"„Postfächer“", "“Mailboxes”",
	"Regeln > Neue Regel", "Rules > New rule",
	"„Posteingang ansehen“", "“Look at the inbox”",
	"„Ordner vorschlagen“", "“Suggest folders”",
	"„Regeln optimieren“", "“Tidy up rules”",
	"„Seite bauen lassen“", "“Have the page built”",
	"„Regel-Entwurf“", "“Rule draft”",
	"„Postfach sortieren“", "“Sort the mailbox”",
	"„Unbestätigt“", "“Unconfirmed”",
	"„%s“", "“%s”",
	"German, „du“, for somebody", "British English, addressed to them as “you”, for somebody",
	"one short German sentence", "one short English sentence",
	`"note": "why, German"`, `"note": "why, English"`,
	"no English words for things of this program", "no technical words for things of this program",
	"short plain sentences, no English words,", "short plain sentences, no technical words,",
	`lang="de"`, `lang="en"`,
	"lists with „- “", "lists with “- ”",
)

// Prompt fits a text for a model to the chosen language: the names of buttons and pages, and the language it answers in. Only for texts that
// stand in the source, never for mails.
func Prompt(text string) string {
	if english.Load() {
		return prompt.Replace(text)
	}
	return text
}
