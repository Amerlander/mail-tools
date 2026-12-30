# Regeln von Mail-Tools

In diesem Ordner liegen die Regeln, nach denen Mail-Tools deine Mails sortiert. Er gehört dir: Kein Update ändert etwas daran. Du kannst die Dateien selbst
bearbeiten oder einen KI-Agenten bitten, es zu tun. Diese Anleitung ist für beide.

Das meiste geht bequemer in Mail-Tools unter „Regeln“: Regeln anlegen, jede Regel ändern, ausschalten und löschen, auch die mitgelieferten, und Ordner anlegen, umbenennen
und löschen. Vor dem Speichern steht dort, was sich für deine Mails ändert. Die Dateien brauchst du für vieles auf einmal, für neue Regeln mit verknüpften Bedingungen, für die Reihenfolge und
für Arten von Mails.

## So kommt eine Änderung an

1. Dateien ändern und speichern. **Sortiert wird weiter nach der letzten Version**, ein Tippfehler richtet also nichts an.
2. Prüfen, im Programmordner (meist eine Ebene über diesem hier):
   `mail-tools.exe rules`
   Der Befehl liest die Dateien, wie sie gerade hier liegen, und sagt, was nicht stimmt. Er ändert nichts. Liegt der Datenordner woanders: `mail-tools.exe rules "<dieser Ordner>"`.
3. In Mail-Tools unter „Regeln“ auf „Prüfen und übernehmen“ klicken. Erst dann gilt die Änderung, ab dem nächsten Lauf.

Jede übernommene Änderung ist eine Version. Unter „Verlauf“ auf derselben Seite holt „Zurückholen“ eine frühere wieder. Bereits sortierte Mails verschiebt das nicht.

Für Agenten: Schritt 3 gehört dem Nutzer. Sag nach der Prüfung, was du geändert hast und welche Mails es betrifft, und bitte darum, es zu übernehmen.

### Ausprobieren, bevor es gilt

Am bequemsten geht es mit einem **Regel-Entwurf**: Unter „Regeln“ macht „Regel-Entwurf beginnen“ (oder „Erst ausprobieren“, wenn du hier schon etwas geändert
hast) eine Kopie dieses Ordners; wo sie liegt, steht auf der Seite. Ändere die Dateien dort. Der Probelauf zeigt für alle Konten, welche Mails mit dem Entwurf woanders
hinkämen als heute. Dann übernimmst du ihn, oder du verwirfst ihn und nichts ist geschehen.

Ohne Entwurf geht es auch mit Befehlen:

`mail-tools.exe check --rules "<dieser Ordner>" --from "Laden <news@laden.example>" --subject "Angebot"` sagt, welche Regel eine Mail trifft. Ohne `--rules` nimmt der
Befehl die Regeln, die gerade gelten. Weitere Angaben: `--to`, `--body`, `--account`, `--origin`, `--reply-to`, `--source`, `--age 20m` (die Mail ist schon 20 Minuten da, sonst gerade angekommen) und
`--dated +3d` (3 Tage nach der Zustellung datiert, `-30d`: 30 Tage davor).

`mail-tools.exe sort --rules "<dieser Ordner>"` macht einen Probelauf mit den echten Mails auf dem Server und zeigt, was wohin käme. Verschoben wird nur mit `--apply`: das nie
ohne ausdrücklichen Auftrag.

## Grenzen

- **Im Zweifel keine Regel.** Eine Mail zu viel im Posteingang ist besser als eine wichtige, die niemand sieht. Mails von Menschen, Behörden und Banken, Mahnungen, Fristen, Codes
  und Sicherheitshinweise bleiben im Posteingang.
- Schlüssel nie umbenennen: `key` von Ordnern, Gruppen und Arten, `id` von Regeln. An ihnen hängen eigene Regeln, Schalter und Protokolle. Namen und Pfade darfst du ändern.
- Keine Passwörter und keine echten Mails in diese Dateien, auch nicht in die Testfälle.
- Markierte Mails (Stern) fasst Mail-Tools nie an, und es löscht keine Mail, es verschiebt nur.

## Was wo steht

| Datei | Inhalt |
|---|---|
| `folders.json` | die Ordner, in die sortiert wird, und die Gruppen zum Ein- und Ausschalten |
| `common/*.json` | Regeln für alle Konten |
| `accounts/<Konto>/*.json` | Regeln für nur ein Konto (den Ordner gibt es erst, wenn du ihn anlegst) |
| `lists.json` | Musterlisten für alle Regeldateien (fehlt sie: keine) |
| `kinds.json` | Arten von Mails, etwa „eine Rechnung“, die Regeln verwenden können |
| `fixtures.json` | Testfälle: Beispielmails und der Ordner, in den sie gehören |
| `eigene-regeln.json` | die Regeln, die in Mail-Tools selbst angelegt wurden. Besser dort ändern |
| `rule-groups.json` | welche Gruppen ein- und ausgeschaltet sind, und mit `neueAbsender`, ob Mails neuer Absender ohne Bestätigung beiseitegelegt werden (ohne Angabe: ja). Besser in Mail-Tools ändern |
| `*.schema.json` | Beschreibung des Formats. Damit prüfen Editoren wie VS Code schon beim Tippen |

`<Konto>` ist das Konto, wie es in `accounts.json` im Datenordner unter `key` steht, etwa `info_laden.example`.

Alle Dateien sind JSON in UTF-8. JSON kennt keine Kommentare: Begründungen stehen in `note` (an einer Regel) und `about` (für die ganze Datei). Um Einrückung und Zeilenumbrüche
musst du dich nicht kümmern, Mail-Tools formatiert beim Übernehmen selbst.

## Regeln

```json
{
  "$schema": "../rules.schema.json",
  "about": "Meldungen von Diensten",
  "lists": {
    "wichtig": { "note": "Muss man sehen", "patterns": ["sicherheit", "/abgelaufen|expired/i"] }
  },
  "rules": [
    {
      "id": "dienst-meldungen",
      "folder": "dev",
      "note": "Alles außer dem, was man sehen muss",
      "when": { "from": "<info@dienst.example>", "not": { "subject": "@wichtig" } }
    }
  ]
}
```

- `id`: eindeutig über alle Dateien, `folder`: ein `key` aus `folders.json`, `when`: die Bedingung. `note` und `sources` sind
  freiwillig. Mit `sources` gilt die Regel in bestimmten Ordnern, siehe „Regeln für einen Ordner“.
- `"off": true`: Die Regel ist ausgeschaltet. Sie gilt dann als nicht vorhanden, eine spätere kann ihre Mails nehmen. Bei einer ausgeschalteten Gruppe (unten) bleiben die Mails dagegen im
  Posteingang.
- `"suggest": true`: Die Regel schlägt nur vor, siehe „Nur vorschlagen“.
- `says` (freiwillig): was an einer Mail auffällt, auf die die Regel passt, in einem kurzen Satz für den, der die Mail liest: `"says": "Im Namen steht die Bank, die Adresse gehört aber nicht zu ihr"`. Er
  steht an der geöffneten Mail in der Zeile „Regeln“. Ohne ihn stehen dort Worte aus der Bedingung, die bei einem Suchmuster wenig sagen. Er lohnt sich vor allem bei Regeln für Spam. In beiden Sprachen der
  Oberfläche: `{ "de": "…", "en": "…" }`. `note` ist dagegen für den, der die Regeln pflegt. Wer die Bedingung ändert, prüft auch den Satz.
- `$schema` ist für Editoren, in Dateien unter `accounts/<Konto>/` eine Ebene tiefer: `"../../rules.schema.json"`.
- **Die erste Regel, die trifft, entscheidet.** Reihenfolge: eigene Regeln, dann `accounts/<Konto>/`, dann `common/`, jeweils nach Dateiname und darin von oben nach unten. Was genauer
  ist, muss also weiter vorn stehen.
- Trifft keine Regel, bleibt die Mail, wo sie ist, also meist im Posteingang.
- **Regeln für Spam-Ordner gelten nicht für Absender, die der Nutzer kennt** (er hat ihnen geschrieben oder Mails von ihnen einsortiert): Dann ist die nächste Regel dran. Sie gelten doch, wenn die
  Prüfung des Absenders fehlschlägt oder die Regel seine Adresse oder Domain nennt. Soll also die Werbung eines Shops in den Spam, von dem auch Bestellungen kommen, muss die Regel nach dessen Domain gehen,
  nicht nur nach dem Namen. Eigene Regeln gelten immer. `check --known` zeigt, was mit einem bekannten Absender geschieht.

### Bedingungen

Mehrere Schlüssel nebeneinander müssen alle zutreffen.

| Schlüssel | Trifft auf |
|---|---|
| `from` | den Absender, Name und Adresse: `Laden <news@laden.example>` |
| `to` | die Empfänger (To, Cc und die Adresse, an die zugestellt wurde) |
| `subject` | den Betreff |
| `listId` | die Kennung einer Mailingliste |
| `header` | eine Kopfzeile: `{ "list-unsubscribe": "/./" }`. Bekannt sind `list-id`, `list-unsubscribe`, `precedence`, `message-id`, `reply-to`, `x-original-to`, `delivered-to`, `x-spamd-result` |
| `since`, `before` | das Datum: `"2026-01-31"` |
| `youngerThan` | Mails, die noch nicht so lange da sind: `"15m"`, `"24h"`, `"7d"` (Minuten, Stunden, Tage), siehe „Regeln auf Zeit“ |
| `read` | `true`: Mails, die der Nutzer gelesen hat, `false`: ungelesene, siehe „Erst lesen, dann einsortieren“ |
| `kind` | eine Art aus `kinds.json`: `"invoice"` oder eine Liste davon |
| `body`, `bodyScore` | den Text, siehe unten |
| `all`, `any`, `not` | alle, eine oder keine der Bedingungen darin |
| `atLeast` | mindestens so viele: `{ "min": 2, "of": [ … ] }` |

### Muster

- `"laden"`: Text, der irgendwo vorkommt, Groß- und Kleinschreibung egal.
- `"/rechnung \\d+/i"`: regulärer Ausdruck wie in JavaScript, mit den Schaltern `i`, `m`, `s`. In JSON jeden Backslash doppelt schreiben.
- `["a", "b"]`: eines davon genügt.
- `"@wichtig"`: die Liste dieses Namens aus derselben Datei, sonst die aus `lists.json`. Was mehrere Dateien brauchen, steht nur dort, in derselben Form unter `lists`, und eine Änderung daran gilt für alle.
  Hat die Datei selbst eine Liste mit dem Namen, gilt in ihr die eigene; die Prüfung in Schritt 2 weist darauf hin. Listen in `lists.json` können einander verwenden, aber keine aus einer Regeldatei, und `kinds.json` hat nur seine eigenen. Ein Text, der selbst mit `@` oder `/` beginnt, steht deshalb so da: `{ "text": "@dienst.example" }`.
- Eine ganze Domain triffst du sicher mit `"/@([^>]*\\.)?dienst\\.example>/i"`. Der Text `"dienst.example"` allein träfe auch `mein-dienst.example`.
  Genau so geschrieben zeigt Mail-Tools sie unter „Bearbeiten“ als „die Domain des Absenders“. Eine Regel mit anderen Ausdrücken lässt sich dort nur als Text bearbeiten.

### Regeln auf Zeit

Ein Anmeldecode ist nur ein paar Minuten etwas wert. So lange soll er im Posteingang stehen, danach dort, wo die übrigen Mails des Absenders liegen:

```json
{ "id": "dienst-code", "folder": "posteingang", "when": { "from": "<info@dienst.example>", "subject": "code", "youngerThan": "15m" } }
```

Die Regel steht vor der, die den Absender sonst einsortiert. Nach 15 Minuten trifft sie nicht mehr, und der nächste Lauf nimmt die spätere. Einen Wecker dafür gibt es nicht: Die Mail bleibt bis zu
diesem Lauf liegen. Es zählt, wann die Mail beim Mailserver ankam, nicht das Datum, das der Absender hineinschreibt.

- `"folder": "posteingang"` geht außerhalb der eigenen Regeln nur mit `youngerThan` oder `"read": false`. Soll eine Mail für immer im Posteingang bleiben, nimm sie bei der Regel aus, die sie wegsortiert.
- Solange die Mail wartet, bekommt keine andere Regel sie, und sie kommt auch nicht nach „Unbestätigt“. Der Probelauf und `check` sagen, bis wann sie wartet und wohin sie dann kommt.
- `common/09-anmelden-fristen.json` macht das für Banken, Zahlungsdienste, Shops, Hoster und Konten wie Google, ChatGPT oder GitHub: Codes 15 Minuten, Links zum Zurücksetzen oder Bestätigen 24 Stunden. Kommt in
  `10`, `30`, `40`, `45`, `50` oder `70` ein Absender dazu, der allein nach seiner Adresse einsortiert wird, gehört er dort in die Liste `absender`.
- Absender, die auch werben (`60-werbung.json`), warten dort nach eigenen Regeln, danach kommen ihre Codes und Links zu den Benachrichtigungen, nie zu den Newslettern. „Dein Code“ allein zählt bei ihnen nicht, das ist meist ein
  Rabatt. Ein neuer Absender in `60` gehört auch in die Liste `werbung-absender` in `lists.json`, sonst bleiben seine Codes für immer im Posteingang.
- Umgekehrt trifft `"not": { "youngerThan": "30d" }` erst, wenn die Mail älter als 30 Tage ist, etwa um einen Ordner auszuräumen (siehe „Regeln für einen Ordner“). Diese Regel hält nichts zurück: Bis dahin sind die anderen Regeln
  dran, und sie bekommt, was dann noch da ist. Unter „Bearbeiten“ steht das als „das Alter, älter als 30 Tage“. Das geht nur mit ganzen Tagen und wenn im `not` sonst nichts steht.
- Ein Testfall nennt das Alter mit `"age": "14m"`. Ohne `age` weiß niemand, wann die Mail ankam, und `youngerThan` trifft nicht.

### Erst lesen, dann einsortieren

Eine Kündigungsbestätigung oder „Ihr Passwort wurde geändert“ soll niemand übersehen, aber gelesen ist sie erledigt. `"read": true` trifft, sobald der Nutzer die Mail gelesen hat:

```json
{ "id": "verein-kuendigung", "folder": "konten", "when": { "from": "<info@verein.example>", "subject": "kündigungsbestätigung", "read": true } }
```

Bis dahin trifft die Regel nicht, die Mail bleibt im Posteingang, und der erste Lauf nach dem Lesen sortiert sie ein. Sortiert schon eine andere Regel alles von diesem Absender ein, geht es umgekehrt: Eine Regel davor mit
`"folder": "posteingang"` und `"read": false` hält die Mail zurück, bis sie gelesen ist, dann ist die andere dran.
In `eigene-regeln.json` braucht es das nicht: Dort hält eine Regel mit `"read": true` ihre ungelesenen Mails selbst zurück, auch vor allen anderen Regeln.

- Der Mailserver sagt nur, ob eine Mail gelesen ist, nicht seit wann. „Eine Stunde nach dem Lesen“ geht also nicht. Mit `{ "not": { "youngerThan": "24h" } }` daneben bleibt eine Mail mindestens einen Tag, auch gelesen.
- Als gelesen zählt, was das Mailprogramm so markiert. Wer eine solche Mail behalten will, markiert sie als ungelesen oder gibt ihr einen Stern.
- Im Backup steht nicht, was gelesen ist. Dort zählt jede Mail als gelesen, auch in den Zahlen zu einer Regel.
- `common/98-gelesen.json` macht das für bestätigte Kündigungen, geänderte Passwörter und Kontodaten, Anmeldungen von neuen Geräten und für Codes und Links von Absendern ohne eigene Regel. Die Datei steht am Ende, jede andere
  Regel geht vor. Was nach dem Lesen noch etwas will (gesperrtes Konto, offene Zahlung, Frist), bleibt. Bei Kündigungen und Links sieht sie dafür auch in den Text: Offener Betrag, Rücksendung, Datensicherung oder ein Link, der mehrere Tage gilt, bleiben.
- Ein Testfall gilt als ungelesen, mit `"read": true` als gelesen. Gut sind beide nebeneinander.

### Nur vorschlagen

Manche Mails will man kurz wahrnehmen, ohne etwas zu tun: „Halle am Donnerstag geschlossen“, „Backup erfolgreich“. Mit `"suggest": true` verschiebt kein Lauf sie von selbst:

```json
{ "id": "verein-meldungen", "folder": "lesen", "suggest": true, "when": { "from": "<info@verein.example>" } }
```

Sie bleiben im Posteingang und stehen auf der Übersicht unter „Zum Durchgehen“. „Wegsortieren“ markiert sie dort als gelesen und verschiebt sie in den Ordner der Regel, einzeln oder eine ganze Gruppe.

- Gegenüber `"read": true`: Dort genügt es, die Mail irgendwo zu lesen, dann räumt der nächste Lauf sie weg. Mit `suggest` entscheidet immer der Nutzer, auch bei gelesenen Mails. Mails, die nach dem Lesen von selbst gehen, stehen bis dahin auch unter „Zum Durchgehen“.
- Die Regel entscheidet trotzdem: Keine spätere nimmt ihre Mails.
- Das Backup hat die Mail so lange auch im Posteingang. Mit dem Ordner `posteingang` geht es nicht, dort bleiben die Mails ohnehin.

### Regeln für einen Ordner

Eine Regel gilt im Standardordner des Kontos. Das ist der Posteingang, solange der Nutzer unter „Postfächer“ keinen anderen wählt. Mit `sources` gilt sie in dem Ordner, der dort steht, und nur da:

```json
{
  "rules": [
    { "id": "verein-alles", "folder": "verein", "when": { "from": "<info@verein.example>" } },
    { "id": "verein-rechnungen", "folder": "rechnungen", "sources": ["Verein/Rundbriefe"], "when": { "subject": "rechnung" } },
    { "id": "zur-buchhaltung", "folder": "rechnungen", "sources": ["Zur Buchhaltung"], "when": {} }
  ]
}
```

Die ersten beiden sind eine **Kette**: Alles, was der Verein schickt, geht in dessen Ordner, hier „Verein/Rundbriefe“ (unten bei „Ordner“), und von dort gehen die Rechnungen weiter. Der Lauf rechnet das vorher durch und legt die Mail gleich ans Ende. Die dritte ist für Mails, die der Nutzer im
Mailprogramm **selbst in einen Ordner zieht**: Der nächste Lauf bringt sie weiter.

- Der Ordner steht da, wie man ihn sieht, die Ebenen mit `/`. `"INBOX"` ist der Posteingang, auch wenn der Standardordner ein anderer ist. Der Ordner muss nicht in `folders.json` stehen; auf Konten, die ihn nicht haben, tut die Regel nichts.
- In einem Ordner gelten nur die Regeln, die ihn nennen, in der üblichen Reihenfolge. Alle anderen lassen seine Mails in Ruhe.
- `"when": {}` nimmt alle Mails des Ordners. Das geht nur mit `sources`.
- Die Regel gilt für Mails, die in den Ordner kommen, nachdem sie dazukam oder geändert wurde, egal wie alt sie sind. Was schon darin lag, bleibt. Im Regeldialog kann der Nutzer es mitnehmen lassen.
- Jeder Lauf sieht diese Ordner wieder durch. `"read": true` oder ein Alter (`"not": { "youngerThan": "30d" }`) wirkt also auch bei Mails, die schon länger darin liegen.
- Keine Regel legt eine Mail in einen Ordner zurück, aus dem eine Regel sie geholt hat. Zieht der Nutzer sie selbst zurück, zählt sie wieder als neu.
- Mails mit Stern und solche, die mit „Falscher Ordner“ dorthin kamen, bleiben liegen.
- `posteingang` und `suggest` gibt es hier nicht. Spam, Papierkorb, Gesendet, Entwürfe und „Unbestätigt“ können nicht in `sources` stehen.

### Regeln für den Text

```json
{ "id": "werbung-text", "folder": "spamWerbung", "when": { "all": [
  { "bodyScore": { "patterns": ["praxistest", "/ergebnis\\s*variiert/i", ["rabatt", "gutschein"]], "min": 3 } },
  { "not": { "body": "/rechnungsnummer/i" } }
] } }
```

`body` sucht im Anfang des Textes, `bodyScore` verlangt mindestens `min` verschiedene Treffer. Regeln mit `body`, `bodyScore`, `senderInText`, `links`, `disguisedLink` oder
`linkSpelling` kommen erst dran, wenn keine andere Regel trifft, egal in welcher Datei sie stehen. Ein einzelnes Wort reicht nie als Beleg für Spam: mehrere verlangen
und Geschäftspost ausnehmen.

### Zeichen für Betrug

Sie sagen allein wenig und zusammen viel. Verknüpfe sie, und denk an die echte Mail, die genauso aussieht: Auch kleine Firmen verschicken Rechnungen ohne Signatur.

| Schlüssel | Werte |
|---|---|
| `origin` | was über die Echtheit des Absenders bekannt ist: `confirmed`, `unsigned`, `foreign` (nur eine fremde Domain hat signiert), `unconfirmed` (eines der beiden), `failed` (Prüfung nicht bestanden), `unchecked` (nicht geprüft, spricht nicht gegen die Mail) |
| `replyTo` | wohin eine Antwort ginge: `none` (nicht angegeben), `same`, `other` (andere Domain), `freemail` |
| `senderInText` | `false`: Der Text nennt die Domain des Absenders nirgends |
| `links` | wohin Links führen: `none` (es gibt keine), `same` (mindestens einer zum Absender), `other` (keiner zum Absender) |
| `disguisedLink` | ein Link zeigt eine Adresse und führt zu einer anderen: `fromSender`, `toSender`, `other`; `none`: Es gibt keinen solchen |
| `linkSpelling`, `senderSpelling` | täuschend ähnliche Buchstaben in einer Domain: `mixed` (gemischte Schriften), `case` (großes I statt kleinem L), `foreign` (andere Schrift) |
| `nameSpelling`, `subjectSpelling` | dasselbe im Namen des Absenders und im Betreff: `mixed`, `case` |
| `datedAhead` | Der Absender hat die Mail später datiert, als sie zugestellt wurde, um mehr als `"24h"` |
| `datedBack` | Er hat sie viel früher datiert, um mehr als `"7d"` |

Das Datum einer Mail schreibt der Absender, die Zustellung trägt der eigene Mailserver ein. `datedAhead` und `datedBack` vergleichen beides. Nimm keine kleineren Werte: Eine falsche Zeitzone macht bis zu 14 Stunden aus, und
Mailserver versuchen es bis zu 5 Tage lang. Mails, die unterwegs hängen blieben oder aus einem alten Postfach übertragen wurden, treffen die beiden nicht. Beides ist selten und fast immer Spam, die meisten Fälschungen haben aber ein passendes Datum.

`origin` und die Bedingungen für den Text immer zuletzt nennen: Für sie muss Mail-Tools mehr von der Mail laden, und das nur, wenn alles davor zutrifft.

## Ordner (`folders.json`)

```json
{ "key": "verein", "path": ["Verein", "Rundbriefe"], "usual": ["Vereinspost"], "icon": "megafon", "color": "gelb" }
```

- `path`: je Ebene ein Name. Fehlt der Ordner im Postfach, legt Mail-Tools ihn beim Sortieren an. Wer den Pfad ändert, verschiebt damit keine alten Mails.
- Mehrere Schlüssel dürfen zum selben Ordner führen, im mitgelieferten Stand tun das `dev`, `server` und `konten`. Mit eigenen Pfaden trennst du sie, ohne eine Regel anzufassen.
- `icon`: `glocke`, `buch`, `paket`, `beleg`, `euro`, `gesperrt`, `ordner`, `archiv`, `megafon`, `projekt`, `code`, `server`, `schluessel`, `gespraech`, `schild`, `blitz`, `herz`,
  `sanduhr`, `brief`, `newsletter`, `konto`, `zeitplan`, `sicherung`, `pille`.
- `color`: `blau`, `braun`, `gelb`, `grau`, `gruen`, `pink`, `rot`, `tuerkis`, `violett`. Unterordner haben die Farbe ihres obersten Ordners.
- `usual` (freiwillig): wie Leute so einen Ordner sonst nennen. Hat ein neues Konto genau einen davon, schlägt Mail-Tools ihn vor.
- `notJunk` (freiwillig): Ersatzpfad, wenn `path` in einem Postfach der Spam-Ordner des Anbieters ist, den der Anbieter selbst leert.
- `spamWerbung` muss es geben: Dorthin sortiert „Als Spam markieren“.
- `"language": "en"` am Anfang der Datei (freiwillig): Diese Installation wurde auf Englisch eingerichtet, Ordner, die Mail-Tools selbst benennt, heißen also englisch („Unconfirmed“ statt „Unbestätigt“).
  Stehen lassen: Ohne die Angabe käme ein zweiter Ordner mit dem deutschen Namen dazu.
- **`groups`**: die Schalter unter „Regeln“. Jeder Ordner gehört in genau eine Gruppe, ein neuer muss also dort dazu. `"on": false` heißt: anfangs aus.

## Arten von Mails (`kinds.json`)

Eine Art ist eine Bedingung mit Namen. Sie sagt, was eine Mail zu sein behauptet, nicht, ob das stimmt.

```json
{ "key": "invitation", "name": "eine Einladung", "when": { "subject": ["einladung", "/\\binvitation\\b/i"] } }
```

`name` steht mit Artikel, denn Mail-Tools schreibt damit „die Mail ist *eine Einladung*“. Eine Art darf die Arten vor ihr verwenden.

## Testfälle (`fixtures.json`)

```json
{ "from": "Dienst <info@dienst.example>", "subject": "Neue Meldung", "expect": "dev" },
{ "note": "Muss man sehen", "from": "Dienst <info@dienst.example>", "subject": "Passwort abgelaufen", "expect": null }
```

- `expect` ist ein `key` aus `folders.json`, `null` heißt: bleibt im Posteingang. Freiwillig: `to`, `account`, `headers`, `origin`, `age`, `dated` (`"+3d"`, `"-30d"`) und `body` (Links als `[Text](Adresse)`).
- Zu jeder neuen Regel gehören mindestens zwei Fälle: die Mail, für die sie da ist, und eine echte, die ihr ähnlich sieht und bleiben soll. Mails erfinden, nicht kopieren.
- Die Fälle prüfen nur die Regeldateien. Eigene Regeln und ausgeschaltete Gruppen zählen dabei nicht. Fälle einer ausgeschalteten Regel (`"off": true`) bleiben stehen und stören nicht: Ein Fall
  stimmt auch, wenn er mit allen Regeln eingeschaltet stimmt.
- Kommt nach einer Änderung ein Fall woanders hin, zeigt Mail-Tools ihn mit der Regel, die ihn jetzt trifft, und passt ihn an, wenn das gewollt ist. Wird eine Regel gelöscht, gehen ihre Fälle mit.

## Git

Der Ordner ist ein gewöhnliches Git-Repository, jede Version ein Commit auf dem Zweig `main`. Du brauchst Git nicht, kannst es aber benutzen:

- Ein eigener Commit auf `main` gilt sofort, wenn er die Prüfung besteht. Sonst gilt die Version davor weiter, und die Seite „Regeln“ nennt den Grund.
- Andere Zweige zählen nicht. Dort kannst du etwas ausarbeiten und es am Ende in `main` zusammenführen.
- Hooks in diesem Ordner führt Mail-Tools nie aus. Von selbst überträgt es auch nichts an einen anderen Ort.
- Für Agenten: Geschichte nicht umschreiben (kein `rebase`, `reset --hard`, `--force` auf `main`) und ohne Auftrag nicht selbst committen, weil der Commit gleich gilt.
