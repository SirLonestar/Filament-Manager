**Deutsch** | [English](Bauanleitung.en.md)

# Filament-Station bauen

> [!WARNING]
> **Dieses Projekt ist noch in Entwicklung und in einer sehr frühen Phase.**
> Funktionen können fehlen, sich ändern oder fehlerhaft sein, und vieles ist noch nicht an echter Hardware geprüft. Benutzung auf eigenes Risiko. Bitte sichere deine Daten regelmäßig.

RFID-Reader, Farbsensor, Waage und Display in einem Gerät für den Filament-Manager. Die Waage ist wahlweise und braucht Firmware 0.2.1 und Filament-Manager 0.4.1 oder neuer.

**Stand:** Das Board erkennt RFID-Reader und Farbsensor. Farbabgleich und Farbmessung funktionieren am echten Gerät, Lesen und Schreiben der Tags sind dort noch nicht bestätigt, die Waage ebenso wenig. Bitte zuerst ohne Gehäuse testen.

## Teile

- Board HW-656A (ESP32 mit 1,9-Zoll-Display, 170x320)
- M5Stack Unit NFC (U216) mit Grove-Kabel
- Farbsensor CJMCU-34725 (TCS34725)
- Tags vom Typ ICODE SLIX2
- wahlweise ein Taster
- wahlweise eine Waage: Modul mit HX711 und eine Wägezelle mit **vier Adern**, 5 kg genügen für übliche Rollen

## Verkabelung

Vor dem Verkabeln das USB-Kabel abziehen.

| Teil | Anschluss | Pin am Board |
|---|---|---|
| Unit NFC | GND (schwarz) | GND |
| | 5V (rot) | VIN |
| | SDA (gelb) | D21 |
| | SCL (weiß) | D22 |
| Farbsensor | GND | GND |
| | VIN | **3V3**, nicht 5 V |
| | SDA | D21 |
| | SCL | D22 |
| | LED | D25 |
| | 3V3 und INT | frei lassen |
| Taster (wahlweise) | zwischen | D27 und GND |
| HX711 | GND | GND |
| | VCC | **3V3**, nicht 5 V |
| | DT (DOUT) | D33 |
| | SCK | D26 |
| Wägezelle am HX711 | rot | E+ |
| | schwarz | E- |
| | weiß | A- |
| | grün | A+ |
| | B+ und B- | frei lassen |

- **D21 und D22 liegen nicht nebeneinander**, dazwischen sitzen RX0 und TX0. Reihenfolge auf der Seite mit 3V3, von der USB-Buchse aus gezählt: 1 3V3, 2 GND, 3 D15, 4 D2, 5 D4, 6 RX2, 7 TX2, 8 D5, 9 D18, 10 D19, **11 D21**, 12 RX0, 13 TX0, **14 D22**, 15 D23. In RX0 und TX0 darf nichts stecken, sie gehören zur USB-Verbindung.
- Reader und Farbsensor teilen sich D21 und D22. Dort treffen sich also jeweils zwei Kabel, am einfachsten auf einem Steckbrett.
- Der Farbsensor gehört an 3V3, weil seine Datenleitungen sonst auf 5 V liegen können. Das verträgt der ESP32 nicht. Das Unit NFC zieht seine Datenleitungen laut Schaltplan auf 3,3 V und darf deshalb an VIN.
- Auch der HX711 gehört an 3V3. An 5 V läge seine Leitung DT auf 5 V. Das Board hat nur einen Pin 3V3, Farbsensor und HX711 teilen ihn sich auf dem Steckbrett.
- D33 und D26 liegen auf der anderen Seite des Boards. Reihenfolge ab der USB-Buchse: 1 VIN, 2 GND, 3 D13, 4 D12, 5 D14, 6 D27, **7 D26**, 8 D25, **9 D33**, 10 D32, 11 D35, 12 D34.
- Die Farben der Wägezelle können abweichen, dann gilt ihr Datenblatt. Vertauschte Adern an A+ und A- schaden nicht, der Abgleich gleicht das aus. Wägezellen mit drei Adern aus Personenwaagen lassen sich so nicht anschließen, davon braucht es mehrere in einer Brückenschaltung.
- Die Drähte der Wägezelle am HX711 anlöten oder fest klemmen. Wackelkontakte sind die häufigste Ursache für springende Werte.
- D2, D4, D15, D18, D23 und D32 gehören zum Display und bleiben frei.
- Ohne eigenen Taster dient BOOT als Messknopf.

## Firmware aufspielen

1. Das Board per USB-Datenkabel anschließen und den Filament-Manager starten.
2. Unter „Einstellungen“, „Filament-Station“ auf „Firmware aufspielen“ klicken. Bei einer verbundenen Station heißt der Knopf „Neue Firmware aufspielen“, sobald es eine gibt.
3. Den Anschluss des Boards wählen, meist „USB-SERIAL CH340“, und starten. Nicht den Anschluss eines Druckers wählen, er kann dabei neu starten.
4. Startet das Board nicht von selbst, bittet das Programm darum, BOOT gedrückt zu halten.

Danach zeigt das Display „Filament-Station“ und das Programm verbindet sich. WLAN, Pins und Abgleich bleiben erhalten. Bricht das Aufspielen ab, einfach wiederholen, das Board nimmt dabei keinen Schaden.

**Ohne den Filament-Manager:** <https://espressif.github.io/esptool-js/> in Edge oder Chrome öffnen, „Connect“ klicken, als Adresse **0x0** eintragen, `firmware-esp32.bin` wählen und „Program“ klicken. Der Filament-Manager muss dabei beendet sein. Auf diesem Weg gehen WLAN und Pins auf der Station verloren. Boards mit ESP32-S3 gehen nur so, mit `firmware-esp32s3.bin`.

Fehlt ein Modul, zeigt das Display den Grund. Die LED des Farbsensors bleibt an, solange er nicht erkannt ist. So siehst du, ob er Strom hat.

## Mit dem Filament-Manager verbinden

1. Das Programm fragt oben auf der Seite „Ist das Gerät an COM… deine Filament-Station?“. Mit „Ja, verbinden“ bestätigen, aber nicht beim Anschluss des Druckers, das Öffnen kann ihn neu starten. Von Hand geht es unter „Einstellungen“, „Filament-Station“.
2. Oben auf der Seite stehen dann Reader und Farbsensor mit „bereit“.
3. **WLAN:** unter „WLAN einrichten“ Name und Passwort eintragen. Nur 2,4 GHz. Danach genügt ein USB-Netzteil. Das Programm findet die Station von selbst, solange der PC im selben Netz ist. USB hat Vorrang.
4. **Farbsensor abgleichen:** zuerst Weiß, dann Schwarz, dann möglichst fünf kräftige Farben, die du mit dem TD1S gemessen hast. Der Abgleich gilt nur für den fertigen Aufbau. Nach jeder Änderung an Abstand oder Gehäuse neu abgleichen.
5. **Waage abgleichen:** unter „Waage abgleichen“ zuerst die leere Waage nullen, die Halterung bleibt dabei drauf. Dann etwas mit bekanntem Gewicht auflegen, am besten 500 g oder mehr, das Gewicht eintragen und abgleichen. Geeignet ist auch eine Rolle, die auf einer Küchenwaage gewogen wurde.

Der TD1S funktioniert weiter wie bisher. Nur er misst den TD-Wert.

## Bedienung

- **Neue Rolle:** Rolle mit leerem Tag auflegen, Knopf drücken. Am PC öffnet sich eine neue Rolle mit der gemessenen Farbe. Material und Leerspule wählen, das Restgewicht kommt dann von der Waage. Zum Schluss „Speichern und Tag schreiben“.
- **Bekannte Rolle:** auflegen. Das Programm öffnet sie, das Display zeigt Nummer, Material, Rest und Farbe.
- **Display:** Nach dem Abgleich zeigt es das aktuelle Gewicht laufend und groß an, auch ohne PC und ohne Tag.
- **Gewicht mit Waage:** bekannte Rolle auflegen, das Display zeigt unter dem Gesamtgewicht den Rest. Knopf an der Station drücken: Das Programm speichert das Restgewicht und schreibt den Tag. Am PC geht es mit „Gewicht übernehmen“. Bei der Rolle muss das Leergewicht der Spule eingetragen sein.
- **Gewicht ohne Waage:** „Gewicht“, Wert eintragen, speichern. Der Tag auf der Station wird gleich mitgeschrieben.
- Liegt eine bekannte Rolle auf der Waage, wiegt der Knopf also, statt die Farbe zu messen. Die Farbe lässt sich dann am PC unter „Bearbeiten“ neu messen.
- Zeigt die leere Waage nicht 0 g, am PC „Waage nullen“ klicken. Kleine Abweichungen gleicht die Station selbst aus.

## Einbau

- Reichweite des Readers: laut Hersteller bis 4 cm. Metall direkt an der Antenne stört, also Abstand zur Wägezelle und zu Schrauben halten.
- **Wägezelle:** Der Pfeil zeigt in Richtung der Last, also nach unten. Ein Ende fest am Gehäuse verschrauben, das andere trägt nur die Halterung für die Rolle. Dazwischen braucht die Zelle auf beiden Seiten einige Millimeter Luft, und nichts Festes darf die Halterung berühren.
- Den Reader so setzen, dass der Tag beim Wiegen darüber liegt. Er sollte auf dem festen Teil sitzen, damit seine Kabel die Waage nicht verfälschen.
- **Farbsensor, Abstand 4 mm:** Am ersten Aufbau mit dem CJMCU-34725 hat sich ein Abstand von **4 mm zwischen Filament und Sensor** gut bewährt (Praxistest vom 27.12.2026). Er gilt für alle Farben. Bei einer anderen Platine den Abstand neu bestimmen: im Programm unter „Einstellungen“, „Filament-Station“, „Farbsensor abgleichen“ auf „Besten Abstand finden“ klicken und den Schritten folgen. Gesucht ist die Stelle, an der weißes Papier am hellsten erscheint. Dort ändert ein Millimeter mehr oder weniger am wenigsten.
- Die 4 mm mechanisch vorgeben, am besten mit einer kurzen, innen mattschwarzen Hülse um LED und Sensor, die auf dem Filament aufliegt. Sie hält Fremdlicht fern und passt auch bei halb leeren Rollen, deren Wicklung weiter innen liegt. Zwischen LED und Sensor darf keine Wand sein.
- Den Sensor um etwa 10 bis 15 Grad neigen, damit glänzendes Filament das LED-Licht nicht direkt zurückspiegelt. Durchsichtiges Filament bleibt ungenau.
- Erst mit fertigem Gehäuse Weiß, Schwarz und die bekannten Farben abgleichen.

## Fehlersuche

| Anzeige | Ursache |
|---|---|
| „Falscher Tag“ | Der Tag ist ein NTAG oder MIFARE (NFC-A). OpenPrintTag braucht ICODE SLIX2 (NFC-V) |
| Tag wird nicht erkannt | Tag flach und mittig auf den Reader legen, nichts aus Metall dazwischen oder direkt darunter. Reader mit VIN (5 V) versorgen |
| „Kein PC verbunden“, obwohl das Programm läuft | Im Programm ist der COM-Port noch nicht gewählt, siehe „Mit dem Filament-Manager verbinden“ |
| Display bleibt dunkel | Firmware noch nicht oder nicht vollständig aufgespielt, bitte wiederholen |
| Display zeigt falsche Farben | im Programm unter „Pins für andere Boards“ `display_invert` auf 0 setzen |
| Bild steht auf dem Kopf | `display_turn` auf 3 setzen |
| „D21 ohne Kontakt“ (oder D22) | Das Kabel steckt nicht in diesem Pin. Pins abzählen, siehe oben |
| „Kabel steckt in D..“ | An diesem Pin liegt das Signal eines Moduls, es gehört an D21 oder D22 |
| „Kein Modul am Bus“ | beide Leitungen ohne Kontakt oder Module ohne Strom |
| „auf GND gezogen“ | Kurzschluss, oder ein Modul hat keinen Strom und blockiert die Leitung. Module einzeln anschließen |
| „Kein Modul antwortet“ | Leitungen in Ordnung, aber keine Antwort. GND der Module prüfen |
| „SDA/SCL vertauscht“ | Die Station gleicht das selbst aus |
| „Ein Modul fehlt“ | Unter „Gefunden“ steht 0x29 für den Farbsensor und 0x50 für den Reader, das andere prüfen |
| Waage „nicht gefunden“ | VCC, GND, DT und SCK am HX711 prüfen. DT und SCK nicht vertauschen |
| „Waage überlastet“ | Eine Ader der Wägezelle ist lose, falsch angeschlossen, oder es liegt zu viel darauf |
| „Die Waage spürt das Gewicht kaum“ | War die Waage beim Nullen leer? Kann sich die Zelle frei biegen, oder liegt sie auf? Sonst E+ und E- auf Kontakt prüfen |
| „Die Messwerte der Waage springen zu stark“ | Lose Ader der Wägezelle (oft A+ oder A-) oder wackeliges Kabel zum HX711. Anlöten statt nur stecken |
| Waage prüfen ohne Abgleich | Leere Waage nullen, dann mit dem Finger drücken. Die Zahl hinter „Waage:“ auf dem Display und das „Messsignal“ im Programm müssen sich deutlich ändern. Üblich sind je nach Zelle 100 bis 2000 Messwerte je Gramm |
| Gewicht schwankt um ein paar Gramm | Das ist normal. Die Station mittelt, Abgleich und Wiegen gehen trotzdem |
| Gewicht springt stark | Lötstellen und Klemmen prüfen, Kabel der Zelle kurz halten und nicht am Reader entlang führen |
| Tag wird nicht erkannt | anderer Tag-Typ (NTAG geht nicht) oder zu weit weg |

## Firmware selbst bauen

Mit PlatformIO im Ordner `station`: `pio run`. Verwendete Bibliotheken: M5Unit-NFC, M5UnitUnified, M5Utility, M5HAL und ArduinoJson (MIT), Adafruit GFX, BusIO und ST7735/ST7789 (BSD und MIT), U8g2 for Adafruit GFX (BSD), Arduino-ESP32 (LGPL 2.1).

Die Datei für das Aufspielen aus dem Programm liegt in `station/firmware/esp32.bin.gz`. Sie entsteht mit `gzip -9nc .pio/build/esp32/firmware.factory.bin`. Dazu die Version in `station/firmware.go` anpassen.
