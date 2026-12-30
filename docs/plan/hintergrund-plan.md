# Plan: Hintergrund, Tray-Symbol und Zeitplan

Stand: 2026-10-20, umgesetzt.

## Ziel

Mail-Tools laeuft ohne offenes Fenster mit Windows mit, ist ueber ein Tray-Symbol erreichbar (Oberflaeche oeffnen, „Sortieren +
Sichern“ starten) und startet „Sortieren + Sichern“ auf Wunsch regelmaessig („alle N Stunden“).

## Entscheidungen

- **Kein Windows-Dienst, sondern Start mit der Anmeldung.** Ein Dienst laeuft in Sitzung 0 ohne Bildschirm: kein Tray-Symbol, keine
  Windows-Hello-Abfrage, und der DPAPI-Tresor gehoert dem Benutzer, nicht dem Dienstkonto. Daher ein Eintrag unter
  `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`.
- **Ohne Fenster ueber `conhost.exe --headless`.** Die Datei bleibt ein Konsolenprogramm (die Befehle `check`, `sort`, `undo` brauchen die
  Konsole, Doppelklick zeigt wie bisher Adresse und Meldungen). Der Autostart startet sie ueber `conhost --headless` mit `--hintergrund`:
  kein Fenster, kein Browser, nur das Tray-Symbol. Eine GUI-Datei (`-H windowsgui`) haette die Kommandozeile gebrochen (die Shell wartet
  nicht, keine Passwortabfrage).
- **Doppelklick ohne Konsolenfenster** (Nachtrag): ein Manifest mit `consoleAllocationPolicy` „detached“ (ab Windows 11 24H2) laesst
  Windows der Datei beim Start aus dem Explorer keine Konsole geben; aus einer Shell erbt sie deren Konsole wie bisher. Ohne Konsole
  gehen Ausgaben nach NUL, PowerShell (Hello, DPAPI) startet mit `CREATE_NO_WINDOW`, das Master-Passwort fragt ein eigener Kindprozess
  (`mail-tools passwort-fenster`) in einem eigenen Konsolenfenster ab (Schliessen bricht nur die Abfrage ab; `AllocConsole` im
  Hauptprozess beendete ihn beim spaeteren `FreeConsole`), ein Startfehler kommt als Meldungsfenster.
- **Tray-Symbol in reinem Go** (`internal/desktop`, user32/shell32 ueber `golang.org/x/sys/windows`), ohne cgo und ohne weitere
  Abhaengigkeit; das Symbol wird zur Laufzeit gezeichnet. Andere Systeme: kein Symbol, kein Autostart, der Zeitplan laeuft trotzdem.
- **Eine Instanz je Datenordner:** die laufende Instanz steht in `<Datenordner>/state/mail-tools.json` (Adresse mit Token, PID; wie beim
  frueheren Starter). Ein zweiter Start prueft, ob sie antwortet (Weiterleitung mit unserem Token), oeffnet nur ihre Oberflaeche (im
  Hintergrund nicht einmal das) und endet. Nach einem Absturz antwortet niemand: normaler Start. Auf allen Systemen, im Test pruefbar;
  vorher fand ein zweiter Start das unsichtbare Fenster des Symbols (nur Windows).
- **Kurzaktion auf dem Server** (`internal/server/kurz.go`): Probelauf, Verschieben, Sichern nacheinander als die gewohnten Aufgaben.
  Vorher steuerte der Browser die Folge; Tray und Zeitplan brauchen sie ohne Browser. Die Oberflaeche verfolgt die Schritte in ihren
  Reitern und greift auch vom Tray oder Zeitplan gestartete Laeufe auf.
  **Replaced on 2026-12-27:** saving comes first, then the backup is sorted, then the server, and each step can be switched off. Since 2026-12-28 this is the page „Ablauf“; there are no
  tabs („Reiter“) any more.
- **Zeitplan** (`internal/server/zeitplan.go`, `schedule.json` im Datenordner): Abstand 1 bis 24 Stunden, gezaehlt ab dem letzten Lauf
  (gleich wer ihn startete) oder dem Einschalten. Geprueft wird alle 30 Sekunden gegen die Uhrzeit (Standby verschiebt nichts); nach dem
  Programmstart fruehestens nach 2 Minuten, bei belegtem Server 10 Minuten spaeter erneut. Datum „Mails ab“: das zuletzt in der
  Oberflaeche gewaehlte (Reiter „Sortieren“). Gesichert wird nie mit Loeschfrist.
  **Since 2026-12-28** schedule and date are on the page „Ablauf“, not on tabs of their own.
- **Master-Passwort im Hintergrund:** keine Abfrage (sie haette kein Fenster und wuerde ewig warten), der Lauf scheitert mit Hinweis.
  Fuer den Hintergrund Windows Hello oder Windows-Konto.

## Workstreams

- [x] **W1:** Tray-Symbol, Autostart und Zeitplan. Tray-Symbol und Start mit der Anmeldung (`internal/desktop`), Kurzaktion
  „Sortieren + Sichern“ auf dem Server, Reiter „Zeitplan“ mit `schedule.json`
  (since 2026-12-28 step 4 of „Ablauf“).
- [x] **W2:** Eine Instanz je Datenordner. Instanz-Datei `state/mail-tools.json`; ein zweiter Start oeffnet nur die Oberflaeche der
  laufenden Instanz.
- [x] **W3:** Doppelklick ohne Konsolenfenster. Manifest mit `consoleAllocationPolicy`, Abfrage des Master-Passworts in einem eigenen
  Konsolenfenster, Startfehler als Meldungsfenster.
- [x] **W4:** Name und Symbol in Benachrichtigungen. Versionsressource mit dem Namen „Mail-Tools“ und Symbol der Datei
  (`cmd/mail-tools/winres/`, `go generate ./cmd/mail-tools`); vorher stand als Absender der Dateiname (`mail-tools.exe`).
