[Deutsch](README.md) | **English**

# Filament-Manager

> [!WARNING]
> **This project is still under development and at a very early stage.**
> Features may be missing, change or contain bugs, and much of it has not been tested on real hardware yet. Use at your own risk. Please back up your data regularly.

Manages filament spools, reads and writes OpenPrintTags, and passes material and colour on to PrusaSlicer.
Your data stays on your PC. The program only goes online to look for updates, and you can turn that off. No installation is needed.

**The program's interface is currently in German only.** This manual therefore quotes the German labels exactly as they appear on screen, followed by an English translation in brackets where they first matter. The [glossary](#glossary-of-the-german-interface) lists the most important ones.

## Download

**[⬇ Download Filament-Manager for Windows (ZIP)](https://github.com/SirLonestar/Filament-Manager/releases/latest/download/FilamentManager-Windows.zip)**

The ZIP contains the ready-to-run program, the manuals and the Filament-Station firmware. All versions are listed under [Releases](https://github.com/SirLonestar/Filament-Manager/releases).

## Getting started

1. Extract the ZIP, put `FilamentManager.exe` in a permanent folder and double-click it. The program opens in its own window.
2. The file is not signed, so Windows may show "Windows protected your PC" on first launch. Choose "More info", then "Run anyway".
3. When you close the window, the program exits after a few seconds. To keep it running in the background, turn that on under „Einstellungen“ (Settings), „Allgemein“ (General). In that case, „Programm beenden“ (Exit program) in the same place shuts it down. When a new version starts, it replaces an older one that is still running.

Light or dark appearance: under „Einstellungen“, „Allgemein“. By default it follows Windows.

Your data is stored in `%APPDATA%\FilamentManager`. To back it up, exit the program and copy this folder.

To try it without any hardware: under „Einstellungen“, „Reader und Farbscanner“ (Reader and colour scanner), select the reader „Simulator“.

## Updates

From version 0.6.0 on, the program looks for a new version on GitHub when it starts and once a day, and shows it at the top of the window. „Jetzt aktualisieren“ (Update now) downloads it, checks it, replaces `FilamentManager.exe` and restarts. Your spools and settings are kept. Nothing is downloaded without your click. Under „Einstellungen“, „Allgemein“ you can turn the search off or start it at once.

The program needs write access to its own folder, which it usually lacks in `C:\Program Files`. New firmware for the Filament-Station is installed afterwards as usual under „Einstellungen“, „Filament-Station“.

## Empty spool weights

Under „Rollen“ (Spools), „Leerspulen“ (Empty spools), you can save empty spools with a name and weight. Select one when you create, edit or weigh a spool, and the program subtracts its weight from the measured total. Each spool remembers its own empty weight. Later changes to the list only affect spools you select from then on.

## Tags

OpenPrintTag needs NFC-V tags (ISO 15693). **ICODE SLIX2** with 320 bytes is recommended. Common NTAG or MIFARE tags do not work.

If a tag is too small for all the details, the program asks what to store before it writes. Material, colour, nominal weight and the amount used so far are always stored, provided they are entered for the spool. The actual full weight is only included if the remaining weight could not be calculated without it. Anything you leave out stays saved in the program. When the tag is written after weighing, your last selection still applies. You can change it with „Tag neu schreiben“ (Rewrite tag).

Under „Rollen“, „Tag löschen“ (Erase tag) asks for confirmation and then clears the tag on the reader. The spool itself stays in the program. Write-protected tags cannot be erased.

### USB reader (standard)

The program uses PC/SC. The driver for it is part of Windows, so the reader needs no software of its own: plug it in, place a tag on it, done. It must be able to **read and write ISO 15693**.

| Reader | Assessment |
|---|---|
| ACS ACR1552U | Recommended. Also used by other OpenPrintTag software. |
| Identiv uTrust 3720 F, 3721 F | The manufacturer explicitly lists ICODE SLIX2. Its proprietary commands are built in. |
| ACS ACR1555U, HID OMNIKEY 5022 and 5427 CK, D-Logic PC/SC Zero (not Lite) | ISO 15693 according to the manufacturer or retailer, writing is not documented. |
| ACS ACR122U, ACR1252U | Not suitable, no ISO 15693. |

None of these readers has been tested with Filament-Manager on real hardware yet.

### Proxmark3 (option for tinkerers)

1. Get the Iceman client (RfidResearchGroup/proxmark3); for the Proxmark3 Easy, use the "generic" variant. Client and firmware must come from the same package.
2. Place a tag on the HF antenna, start the client and enter `hf 15 reader`. A UID starting with `E0` must appear.
3. Close the client, select the Proxmark3 under „Einstellungen“, „Reader und Farbscanner“, and enter the path to `proxmark3.exe`.

## Filament-Station (build it yourself)

An RFID reader, colour sensor, scale and display in one ESP32-based device, connected via USB or Wi-Fi. The program itself installs the firmware on the board, under „Einstellungen“, „Filament-Station“. Assembly and setup are described in [`Station/Bauanleitung.en.md`](station/Bauanleitung.en.md) (in the source code: folder `station`). While the station is connected, the program reads and writes tags there, whichever reader is otherwise selected. You can turn this off under „Einstellungen“. If you only use the station, select the connection „Keiner“ (None) there under „Reader und Farbscanner“.

## Colour scanners BIQU AJAX TD1 and TD1S

Just plug it in. When you insert filament, a new spool opens with its colour and TD value, or the values go into the spool you currently have open.
Only one program can use the scanner at a time. To use HueForge, turn off the automatic connection under „Einstellungen“, „Reader und Farbscanner“.

## Printer

Enter the number of toolheads or material slots (1 to 16) under „Einstellungen“, „Drucker“ (Printer). The program is not tied to any printer model.

## PrusaSlicer

| | PrusaSlicer 2.9 | PrusaSlicer 3.0 from beta1 |
|---|---|---|
| Material per toolhead | manually | „Profile abgleichen“ (Match profiles) |
| Usage per toolhead | via the G-code file | directly or via the G-code file |
| Colours per toolhead | via the project file | directly into a new project |

**Material:** In PrusaSlicer 3.0, turn on the MCP server under Preferences, Services. If an API key is shown, enter it in Filament-Manager. Then match the profiles under „Drucker“. You can change the suggestion before transferring it.

**Colours and models:** Under „Drucker“, assign spools to the toolheads, then select an STL file at „Modell mit diesen Farben öffnen“ (Open model with these colours) or drag it in. What happens next depends on PrusaSlicer:

- 3.0 from beta1, open and with the MCP server turned on: the model and colours appear directly in a new project with the most recently selected printer. No template is needed. OBJ, STEP and 3MF work too.
- 3.0 without the MCP server: Explorer shows a finished project with model, printer and colours. Drag this one file into the PrusaSlicer window. Double-clicking is not enough, 3.0 only opens an empty window.
- 2.9: the finished project opens by itself.

Without the MCP server, the program needs a template once, which is any project saved with your own printer. Models in it do no harm when you open an STL file. „Farben in vorhandenes Projekt schreiben“ (Write colours to existing project) creates a copy and leaves the original unchanged.

**Usage:** Under „Drucker“, „Reicht das Filament?“ (Is there enough filament?), the program compares a print's usage per toolhead with the spools. „Mit PrusaSlicer prüfen“ (Check with PrusaSlicer) slices the selected print bed (3.0 from beta1 with the MCP server). „G-Code-Datei prüfen“ (Check G-code file) reads an exported .gcode or .bgcode file, including from 2.9. „Druck vormerken“ (Reserve print) sets the filament aside, so it is counted in the next check. After the print, „Gedruckt, abziehen“ (Printed, deduct) subtracts it from the remaining weight. This never happens automatically, because the program cannot know whether a print succeeded. Spools whose weight has changed since the print was reserved are initially deselected.

Lua plugins in 3.0 beta1 have no access to files or the network and can set neither colours nor filament profiles. That is why there is no conventional plugin.

## Interface for scales and spool holders

From the same PC: `http://127.0.0.1:8770`. From your home network: port `8771`, only after you turn it on under „Einstellungen“, „Allgemein“, and only with the key shown there in the `X-Device-Token` header. Windows Firewall will then ask for permission once.

```
POST /api/device/scale      {"grams": 812.5, "stable": true}
POST /api/device/tools/3    {"uid": "E0040108662F6FBC"}
POST /api/device/tools/3    {"uid": ""}
```

The scale reports the total weight. The spool holder reports the UID of the tag for toolhead 3 (counted from 1); an empty UID means no spool. The byte order of the UID does not matter. A manual assignment applies until the reader reports something again.

## Building from source

Go 1.27, then:

```
go test ./...
set CGO_ENABLED=0
go build -trimpath -ldflags "-s -w -H windowsgui" -o FilamentManager.exe .
```

Releases are created automatically: raise `version` in `main.go` and get the change into `main`. GitHub Actions then runs the tests, builds `FilamentManager-Windows.zip` with `scripts/pack.sh` and publishes it under the matching tag (`v0.6.0` for `0.6.0`). If that version already has a release, nothing happens. The firmware is not rebuilt, the finished files are in `station/firmware`. The program does not offer pre-releases.

The material list and field names come from OpenPrintTag by Prusa Research (MIT, see `opt/OPENPRINTTAG-LICENSE`).

## License

Filament-Manager is available under the [PolyForm Noncommercial License 1.0.0](LICENSE.md). In short: anyone may use, change and share it privately and for other noncommercial purposes. Commercial use is not allowed, and that includes selling and renting. The license text itself is what counts. This is not an open source license, but the source code is available.

The libraries it uses are covered by their own licenses, collected in [`web/licenses.txt`](web/licenses.txt) and in the program at the bottom of the window under „Lizenzen der Bibliotheken“ (Library licenses). The version, the link to GitHub and the license of the program („Lizenz“) are there too.

## Glossary of the German interface

| On screen | Meaning |
|---|---|
| Einstellungen | Settings |
| Allgemein | General |
| Reader und Farbscanner | Reader and colour scanner |
| Rollen | Spools |
| Leerspulen | Empty spools |
| Drucker | Printer |
| Gewicht | Weight |
| Bearbeiten | Edit |
| Speichern | Save |
| Tag neu schreiben | Rewrite tag |
| Tag löschen | Erase tag |
| Programm beenden | Exit program |
