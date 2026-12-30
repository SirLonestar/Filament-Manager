**Deutsch** | [English](README.en.md)

# Filament-Manager

> [!WARNING]
> **Dieses Projekt ist noch in Entwicklung und in einer sehr frühen Phase.**
> Funktionen können fehlen, sich ändern oder fehlerhaft sein, und vieles ist noch nicht an echter Hardware geprüft. Benutzung auf eigenes Risiko. Bitte sichere deine Daten regelmäßig.

Verwaltet Filamentrollen, liest und schreibt OpenPrintTags und gibt Material und Farbe an PrusaSlicer weiter.
Deine Daten bleiben auf dem PC. Ins Internet geht das Programm nur für die Suche nach Updates, und die lässt sich abschalten. Eine Installation ist nicht nötig.

## Download

**[⬇ Filament-Manager für Windows herunterladen (ZIP)](https://github.com/SirLonestar/Filament-Manager/releases/latest/download/FilamentManager-Windows.zip)**

Die ZIP enthält das fertige Programm, die Anleitungen und die Firmware der Filament-Station. Alle Versionen stehen unter [Releases](https://github.com/SirLonestar/Filament-Manager/releases).

## Starten

1. Die ZIP entpacken, `FilamentManager.exe` in einen festen Ordner legen und doppelklicken. Das Programm öffnet sich in einem eigenen Fenster.
2. Die Datei ist nicht signiert. Windows zeigt deshalb beim ersten Start eventuell „Der Computer wurde durch Windows geschützt“. Dann „Weitere Informationen“ und „Trotzdem ausführen“ wählen.
3. Wird das Fenster geschlossen, beendet sich das Programm nach wenigen Sekunden. Soll es im Hintergrund weiterlaufen, lässt sich das unter „Einstellungen“, „Allgemein“ einschalten. Dann beendet es „Programm beenden“ an derselben Stelle. Eine neue Version löst eine noch laufende ältere beim Start selbst ab.

Helle oder dunkle Darstellung: unter „Einstellungen“, „Allgemein“. Ab Werk richtet sie sich nach Windows.

Die Daten liegen in `%APPDATA%\FilamentManager`. Für eine Sicherung das Programm beenden und diesen Ordner kopieren.

Ohne Geräte ausprobieren: unter „Einstellungen“, „Reader und Farbscanner“ den Reader „Simulator“ wählen.

## Updates

Ab Version 0.6.0 sucht das Programm beim Start und einmal am Tag auf GitHub nach einer neuen Version und zeigt sie oben im Fenster an. „Jetzt aktualisieren“ lädt sie herunter, prüft sie, tauscht `FilamentManager.exe` aus und startet neu. Rollen und Einstellungen bleiben erhalten. Von selbst wird nichts heruntergeladen. Unter „Einstellungen“, „Allgemein“ lässt sich die Suche abschalten oder sofort starten.

Das Programm braucht dafür Schreibrechte in seinem Ordner. In `C:\Programme` fehlen sie meistens. Eine neue Firmware für die Filament-Station spielst du danach wie gewohnt unter „Einstellungen“, „Filament-Station“ auf.

## Leergewichte

Unter „Rollen“, „Leerspulen“ lassen sich Leerspulen mit Name und Gewicht speichern. Beim Anlegen, Bearbeiten und Wiegen einer Rolle wählst du sie aus, das Programm zieht ihr Gewicht vom gewogenen Gesamtgewicht ab. Jede Rolle merkt sich ihr eigenes Leergewicht. Spätere Änderungen an der Liste wirken nur auf neu ausgewählte Rollen.

## Tags

OpenPrintTag braucht NFC-V-Tags (ISO 15693). Empfohlen ist **ICODE SLIX2** mit 320 Byte. Übliche NTAG- oder MIFARE-Tags funktionieren nicht.

Ist ein Tag zu klein für alle Angaben, fragt das Programm vor dem Schreiben, was darauf soll. Immer gespeichert werden Material, Farbe, Nenngewicht und der bisherige Verbrauch, soweit sie bei der Rolle eingetragen sind. Das tatsächliche Vollgewicht gehört nur dazu, wenn sich das Restgewicht sonst nicht berechnen lässt. Was du weglässt, bleibt im Programm gespeichert. Wird nach dem Wiegen auf den Tag geschrieben, gilt die letzte Auswahl weiter. Mit „Tag neu schreiben“ lässt sie sich ändern.

Unter „Rollen“ macht „Tag löschen“ den aufgelegten Tag nach einer Rückfrage wieder leer. Die Rolle dazu bleibt im Programm erhalten. Schreibgeschützte Tags lassen sich nicht löschen.

### USB-Reader (Standard)

Das Programm nutzt PC/SC. Der Treiber dafür gehört zu Windows, der Reader braucht also keine eigene Software: einstecken, Tag auflegen, fertig. Er muss **ISO 15693 lesen und schreiben** können.

| Reader | Einschätzung |
|---|---|
| ACS ACR1552U | Empfohlen. Wird auch von anderer OpenPrintTag-Software benutzt. |
| Identiv uTrust 3720 F, 3721 F | Hersteller nennt ICODE SLIX2 ausdrücklich. Eigene Befehle sind eingebaut. |
| ACS ACR1555U, HID OMNIKEY 5022 und 5427 CK, D-Logic PC/SC Zero (nicht Lite) | ISO 15693 laut Hersteller oder Händler, das Schreiben ist nicht belegt. |
| ACS ACR122U, ACR1252U | Nicht geeignet, kein ISO 15693. |

Bisher ist noch keiner dieser Reader mit dem Filament-Manager an echter Hardware geprüft.

### Proxmark3 (Option für Bastler)

1. Den Iceman-Client (RfidResearchGroup/proxmark3) besorgen, für den Proxmark3 Easy die Variante „generic“. Client und Firmware müssen aus demselben Paket stammen.
2. Tag auf die HF-Antenne legen, den Client starten und `hf 15 reader` eingeben. Es muss eine UID erscheinen, die mit `E0` beginnt.
3. Den Client schließen, unter „Einstellungen“, „Reader und Farbscanner“ den Proxmark3 wählen und den Pfad zu `proxmark3.exe` eintragen.

## Filament-Station (Selbstbau)

RFID-Reader, Farbsensor, Waage und Display in einem Gerät mit ESP32, verbunden per USB oder WLAN. Die Firmware spielt das Programm selbst auf das Board, unter „Einstellungen“, „Filament-Station“. Aufbau und Einrichtung stehen in [`Station/Bauanleitung.md`](station/Bauanleitung.md) (im Quellcode: Ordner `station`). Solange die Station verbunden ist, liest und schreibt das Programm die Tags dort, egal welcher Reader sonst eingestellt ist. Unter „Einstellungen“ lässt sich das abschalten. Wer nur die Station benutzt, wählt dort unter „Reader und Farbscanner“ den Anschluss „Keiner“.

## Farbscanner BIQU AJAX TD1 und TD1S

Einstecken genügt. Wird Filament eingeschoben, öffnet sich eine neue Rolle mit Farbe und TD-Wert, oder die Werte landen in der gerade geöffneten Rolle.
Nur ein Programm kann den Scanner benutzen. Für HueForge unter „Einstellungen“, „Reader und Farbscanner“ die automatische Verbindung ausschalten.

## Drucker

Unter „Einstellungen“, „Drucker“ die Zahl der Druckköpfe oder Materialplätze eintragen (1 bis 16). Das Programm ist an kein Druckermodell gebunden.

## PrusaSlicer

| | PrusaSlicer 2.9 | PrusaSlicer 3.0 ab beta1 |
|---|---|---|
| Material je Druckkopf | von Hand | „Profile abgleichen“ |
| Verbrauch je Druckkopf | über die G-Code-Datei | direkt oder über die G-Code-Datei |
| Farben je Druckkopf | über die Projektdatei | direkt in ein neues Projekt |

**Material:** In PrusaSlicer 3.0 unter Preferences, Services den MCP-Server einschalten. Einen angezeigten API-Schlüssel im Filament-Manager eintragen. Danach unter „Drucker“ die Profile abgleichen. Der Vorschlag lässt sich vor dem Übertragen ändern.

**Farben und Modelle:** Unter „Drucker“ den Druckköpfen Rollen zuordnen und bei „Modell mit diesen Farben öffnen“ eine STL-Datei auswählen oder hineinziehen. Was dann geschieht, hängt von PrusaSlicer ab:

- 3.0 ab beta1, geöffnet und mit eingeschaltetem MCP-Server: Modell und Farben erscheinen direkt in einem neuen Projekt mit dem zuletzt gewählten Drucker. Eine Vorlage ist nicht nötig. Es gehen auch OBJ, STEP und 3MF.
- 3.0 ohne MCP-Server: Der Explorer zeigt ein fertiges Projekt mit Modell, Drucker und Farben. Diese eine Datei in das Fenster von PrusaSlicer ziehen. Ein Doppelklick genügt nicht, 3.0 öffnet dabei nur ein leeres Fenster.
- 2.9: Das fertige Projekt öffnet sich von selbst.

Ohne MCP-Server braucht das Programm einmal eine Vorlage, also irgendein Projekt, das mit dem eigenen Drucker gespeichert wurde. Modelle darin stören nicht, wenn eine STL-Datei geöffnet wird. Bei „Farben in vorhandenes Projekt schreiben“ entsteht eine Kopie, das Original bleibt unverändert.

**Verbrauch:** Unter „Drucker“, „Reicht das Filament?“ vergleicht das Programm den Verbrauch eines Drucks je Druckkopf mit den Rollen. „Mit PrusaSlicer prüfen“ slict das ausgewählte Druckbett (3.0 ab beta1 mit MCP-Server), „G-Code-Datei prüfen“ liest eine exportierte .gcode- oder .bgcode-Datei, auch aus 2.9. Mit „Druck vormerken“ ist das Filament verplant und zählt bei der nächsten Prüfung mit. Nach dem Druck zieht „Gedruckt, abziehen“ es vom Restgewicht ab. Das geschieht nie von selbst, weil das Programm nicht erfährt, ob ein Druck gelungen ist. Rollen, deren Gewicht seit dem Vormerken geändert wurde, sind dabei zunächst abgewählt.

Lua-Plugins in 3.0 beta1 haben keinen Zugriff auf Dateien oder Netzwerk und können weder Farben noch Filamentprofile setzen. Deshalb gibt es kein klassisches Plugin.

## Schnittstelle für Waage und Spulenhalter

Vom selben PC: `http://127.0.0.1:8770`. Aus dem Heimnetz: Port `8771`, erst nach dem Einschalten unter „Einstellungen“, „Allgemein“ und nur mit dem dort gezeigten Schlüssel im Header `X-Device-Token`. Die Windows-Firewall fragt dann einmal nach.

```
POST /api/device/scale      {"grams": 812.5, "stable": true}
POST /api/device/tools/3    {"uid": "E0040108662F6FBC"}
POST /api/device/tools/3    {"uid": ""}
```

Die Waage meldet das Gesamtgewicht. Der Spulenhalter meldet die UID des Tags für Druckkopf 3 (gezählt ab 1), eine leere UID bedeutet: keine Rolle. Die Byte-Reihenfolge der UID ist egal. Eine Zuordnung von Hand gilt, bis der Reader wieder etwas meldet.

## Selbst bauen

Go 1.27, dann:

```
go test ./...
set CGO_ENABLED=0
go build -trimpath -ldflags "-s -w -H windowsgui" -o FilamentManager.exe .
```

Ein Release entsteht von selbst: `version` in `main.go` erhöhen und die Änderung nach `main` bringen. GitHub Actions testet dann, baut mit `scripts/pack.sh` die `FilamentManager-Windows.zip` und veröffentlicht sie unter dem passenden Tag (`v0.6.0` zu `0.6.0`). Gibt es zu der Version schon ein Release, geschieht nichts. Die Firmware wird nicht neu gebaut, sie liegt fertig in `station/firmware`. Vorabversionen (Pre-release) bietet das Programm nicht an.

Materialliste und Feldnamen stammen aus OpenPrintTag von Prusa Research (MIT, siehe `opt/OPENPRINTTAG-LICENSE`).

## Lizenz

Der Filament-Manager steht unter der [PolyForm Noncommercial License 1.0.0](LICENSE.md). Kurz gesagt: Privat und für andere nicht kommerzielle Zwecke darf ihn jeder benutzen, ändern und weitergeben. Kommerzielle Nutzung ist nicht erlaubt, dazu gehören auch Verkauf und Vermietung. Maßgeblich ist der englische Lizenztext. Die Lizenz ist keine Open-Source-Lizenz, der Quellcode ist aber einsehbar.

Für die verwendeten Bibliotheken gelten deren eigene Lizenzen, gesammelt in [`web/licenses.txt`](web/licenses.txt) und im Programm unten im Fenster unter „Lizenzen der Bibliotheken“. Dort stehen auch die Version, der Link zu GitHub und die Lizenz des Programms.
