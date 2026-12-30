**Deutsch** | [English](PROTOKOLL.en.md)

# Protokoll der Filament-Station

JSON-Zeilen, eine Nachricht je Zeile. Über USB mit 115200 Baud, im Netz über TCP-Port 8772 (mDNS-Dienst `_filament-station._tcp`). Zeilen, die kein JSON sind, werden übergangen.

Anfrage `{"id":1,"cmd":"info"}`, Antwort `{"id":1,"ok":true,...}` oder `{"id":1,"ok":false,"error":"no_tag"}`.

## Anmeldung im Netz

Die Station sendet zuerst `{"event":"hello","device":"filament-station","station":"...","nonce":"..."}`. Der PC antwortet innerhalb von 5 Sekunden mit `auth`. Den Schlüssel verrät die Station nur über USB. Die Verbindung selbst ist nicht verschlüsselt.

## Befehle

| cmd | Felder | Antwort |
|---|---|---|
| `auth` | `mac`: HMAC-SHA256 der Nonce mit dem Schlüssel, Hex in Großbuchstaben | |
| `info` | | Zustand, Pins, WLAN, `uid` des Tags, `other`: Name eines aufliegenden Tags falscher Sorte (ISO 14443A), über USB auch `key`. `scale`: Waage liefert Werte, `weigh`: `zero`, `factor` (0 heißt nicht abgeglichen), `tared`, `overload` |
| `ping` | | |
| `read` | | `uid`, `block_size`, `mem` (Hex), `unreadable` (Blöcke, als Nullen geliefert) |
| `write` | `uid`, `blocks`: `[{"i":0,"d":"E1402801"}]` | `failed`: Zahl der Fehler. Der PC liest zur Prüfung neu. |
| `color` | `gain`: 0 bis 3 für 1x, 4x, 16x, 60x, sonst automatisch | Rohwerte `r`, `g`, `b`, `c`, `gain`, `saturated` |
| `scale` | `action`: `tare` (leere Waage nullen), `calibrate` mit `grams` (bekanntes Gewicht), `set` mit `zero` und `factor` (früheren Abgleich zurückspielen) | `zero`, `factor` (Messwerte je Gramm), ab 0.2.2 `change` (Abstand zum Nullpunkt) und `spread` (Schwankung, ab 0.2.3 als Standardabweichung), beides auch bei Fehlern. Fehler: `no_scale`, `scale_overload`, `not_tared`, `too_light`, `noisy`, `unstable` |
| `display` | `title`, `lines` (bis 3), `color` (#RRGGBB), `seconds`, wahlweise `live`: `{"empty":193,"note":"619 g übrig"}` zeigt das laufende Gewicht groß, darunter den Rest nach Abzug von `empty`. `note` steht dort, solange die Waage leer ist oder `empty` fehlt. Geht, wenn `weigh.live` in `info` wahr ist (ab 0.2.1) | |
| `wifi` | `ssid`, `password`, nur USB | |
| `config` | `pins`, nur USB, danach Neustart | |

## Ereignisse

- `{"event":"tag","uid":"E004..."}`, leere `uid`: Tag entfernt
- `{"event":"button"}`: Messknopf gedrückt
- `{"event":"status"}`: Zustand geändert, `info` neu abfragen
- `{"event":"weight","grams":812.5,"stable":true}`: Gesamtgewicht. Kommt nur nach dem Abgleich, gemittelt über etwa zwei Sekunden, bei jeder Änderung ab 1 g und sonst alle 15 Sekunden. Ab Firmware 0.2.0.
- `{"event":"signal","change":724000,"spread":300}`: Rohwerte der genullten, noch nicht abgeglichenen Waage, etwa zweimal je Sekunde. Ab Firmware 0.2.2.
