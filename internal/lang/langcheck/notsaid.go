package langcheck

// notSaid looks German but is not said in the interface.
var notSaid = []string{
	// Only in the terminal
	"  NICHT wie erwartet, Ordner „%s“: %s\n",
	"  Noch keine verschobene Mail gesehen. Manche Programme verschieben mit etwas Verzögerung.",
	"  Zur Kenntnis: Eine Mail vom %s ist aus „%s“ weg und liegt noch in „%s“, dort ohne neue Nummer (%d). So etwas sieht erst der volle Abgleich.\n",
	"  Zur Kenntnis: Eine Mail vom %s zeigt jetzt auch „%s“ (Nummer %d). Das ist kein Umzug.\n",
	"  ok: Eine Mail vom %s hatte in „%s“ die Nummer %d und hat in „%s“ jetzt die neue Nummer %d.\n",
	"  ok: Nach der neuen Anmeldung haben alle Mails dieselben Nummern.",
	"%d Mails in %d Ordnern. Melde neu an und vergleiche …\n",
	"%d Mal NICHT wie erwartet",
	"Befehle: check, sort, undo, rules, numbers, match (je mit --help). Ohne Befehl startet die Oberflaeche (--help zeigt die Angaben).",
	"\n=== %s ===\nLese alle Ordner auf dem Server, das kann bei einem großen Postfach ein paar Minuten dauern …\n",
	"\nAuf einmal fehlen %d von %d Mails: Der Abgleich würde nichts verschieben und auf der Übersicht fragen.\n",
	"  und %d mehr (alle mit --all)\n",
	"alle Mails nennen, nicht nur ein paar Beispiele je Ordner",
	"davon hatten nur die Regeln im Backup einsortiert",
	"kein Konto gefunden, dessen Backup dem Postfach folgt",
	"liegen auf dem Server in mehreren Ordnern (bei Gmail: mehrere Labels) und bleiben",
	"liegen dort nur in einem Ordner „Wiederhergestellt …“ und bleiben",
	"liegen dort nur in „Alle Nachrichten“ oder einer anderen Sammelansicht und bleiben",
	"liegen nur in der zweiten Kopie und bleiben",
	"mail-tools match: zeigt, was der vollständige Abgleich im Backup verschieben würde.\nLiest nur, weder im Backup noch auf dem Server ändert sich etwas.",
	"nur dieses Konto (sonst nacheinander alle, deren Backup dem Postfach folgt)",
	"sind Entwürfe oder dort in einer anderen Fassung und bleiben",
	"sind auf dem Server, aber noch nicht im Backup: Die nächste Sicherung holt sie",
	"sind nicht mehr auf dem Server",
	"wurden gerade sortiert, das Backup folgt von selbst",
	"würde der Abgleich im Backup verschieben",
	"Bei Gmail bitte außerdem eine andere Mail archivieren und einer dritten einen Stern geben.",
	"Danach hier Enter drücken (oder „w“ und Enter für: weiter ohne das). ",
	"Der Server hat den Ordner neu nummeriert (vorher %d, jetzt %d).",
	"Der Server nennt %d als nächste Nummer, es gibt aber schon die %d.",
	"Die nächste Nummer ist kleiner geworden (vorher %d, jetzt %d).",
	"Eine neue Mail hat die Nummer %d bekommen, erwartet war mindestens %d.",
	"Lese die Nummern aller Mails, das kann bei einem großen Postfach ein paar Minuten dauern …",
	"Unter der Nummer %d liegt jetzt eine andere Mail.",
	"\nVerschiebe jetzt in deinem Mailprogramm eine alte Mail von einem Ordner in einen anderen.",
	"kein Konto gefunden",
	"keine verschobene Mail gesehen",
	"mail-tools numbers: prüft bei deinen Anbietern, ob die Nummern der Mails taugen, um Neues und Verschobenes zu finden.\nLiest nur, auf dem Server ändert sich nichts.",
	"nicht geprüft (Fehler)",
	"nur dieses Konto (sonst nacheinander alle, die nicht pausiert sind)",
	"verschobene Mail hat eine neue Nummer",
	"im Hintergrund: Browser nicht oeffnen, Master-Passwort nicht abfragen (Autostart)",
	"Datenordner (statt MAIL_TOOLS_HOME bzw. Ordner der Datei)",
	"Mitteilung nicht angezeigt",
	"Tray-Symbol: Infobereich der Taskleiste nicht erreichbar, neuer Versuch alle paar Sekunden.",
	"Tray-Symbol: Benachrichtigung nicht angezeigt:",
	"keine Regel",
	"Assistent: %d Runden, %d neue, %d zwischengespeicherte und %d geschriebene Tokens\n",
	"Seite: %d Runden, %d neue, %d zwischengespeicherte und %d geschriebene Tokens\n",
	"Testfälle des Assistenten:",
	// Names of folders and states, which stay what they are in files and on the server
	"Startmenü", "unerwünscht", "läuft", "nur", "Mail-Tools: Schlüssel des Tresors",
	// Files of the rule folder
	"# Regeln von Mail-Tools\n\nIn diesem Ordner liegen die Regeln, nach denen Mail-Tools die Mails des Nutzers sortiert. Vor jeder Änderung `",
	"` lesen: Aufbau, Format, Prüfung und Grenzen.\n",
	"// Logische Ordner-Schluessel -> Pfad (Namen pro Ebene, wie in Mailbird sichtbar).\n" +
		"// Regeln verweisen NUR auf die Schluessel. Pfade koennen pro Konto in accounts.json\n" +
		"// unter \"folderPaths\": { \"<key>\": \"<exakter IMAP-Pfad>\" } ueberschrieben werden\n" +
		"// (siehe `npm run folders` fuer die echten IMAP-Pfade).\n" +
		"export const FOLDERS = {\n",
	// For the model
	"%d to „%s“", "\n    %s: „%s“ → „%s“", "- %s „%s“ %s\n", ": „", "%s · %s: „%s“ → %s",
	// Umlauts for messages that have none (server.fehlertext)
	"äöüß", "Für", "für", "über", "höchstens", "Schlüssel", "rückgängig", "Prüfen", "prüfen", "löschen", "unvollständig", "stimmen nicht überein",
	"Ungültiger", "gültiges",
}
