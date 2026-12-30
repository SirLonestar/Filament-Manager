[Deutsch](Bauanleitung.md) | **English**

# Building the Filament-Station

> [!WARNING]
> **This project is still under development and at a very early stage.**
> Features may be missing, change or contain bugs, and much of it has not been tested on real hardware yet. Use at your own risk. Please back up your data regularly.

An RFID reader, colour sensor, scale and display in one device for Filament-Manager. The scale is optional and needs firmware 0.2.1 and Filament-Manager 0.4.1 or later.

**Status:** The board detects the RFID reader and colour sensor. Colour calibration and colour measurement work on the real device. Reading and writing tags has not been confirmed there yet, and neither has the scale. Please test without an enclosure first.

The program and the station's display are in German only. This guide quotes the German text exactly as shown, with an English translation in brackets.

## Parts

- HW-656A board (ESP32 with 1.9-inch display, 170x320)
- M5Stack Unit NFC (U216) with Grove cable
- CJMCU-34725 colour sensor (TCS34725)
- ICODE SLIX2 tags
- optional: a push button
- optional: a scale, made of an HX711 module and a load cell with **four wires**; 5 kg is enough for common spools

## Wiring

Unplug the USB cable before wiring.

| Part | Connection | Pin on the board |
|---|---|---|
| Unit NFC | GND (black) | GND |
| | 5V (red) | VIN |
| | SDA (yellow) | D21 |
| | SCL (white) | D22 |
| Colour sensor | GND | GND |
| | VIN | **3V3**, not 5 V |
| | SDA | D21 |
| | SCL | D22 |
| | LED | D25 |
| | 3V3 and INT | leave unconnected |
| Push button (optional) | between | D27 and GND |
| HX711 | GND | GND |
| | VCC | **3V3**, not 5 V |
| | DT (DOUT) | D33 |
| | SCK | D26 |
| Load cell to HX711 | red | E+ |
| | black | E- |
| | white | A- |
| | green | A+ |
| | B+ and B- | leave unconnected |

- **D21 and D22 are not next to each other**; RX0 and TX0 sit between them. Order on the side with 3V3, counted from the USB socket: 1 3V3, 2 GND, 3 D15, 4 D2, 5 D4, 6 RX2, 7 TX2, 8 D5, 9 D18, 10 D19, **11 D21**, 12 RX0, 13 TX0, **14 D22**, 15 D23. Nothing may be plugged into RX0 and TX0, they belong to the USB connection.
- The reader and colour sensor share D21 and D22. Two wires meet at each of these pins, which is easiest on a breadboard.
- The colour sensor must be connected to 3V3, because otherwise its data lines may carry 5 V. The ESP32 cannot tolerate that. According to its schematic, the Unit NFC pulls its data lines to 3.3 V, so it may be connected to VIN.
- The HX711 must also be connected to 3V3. At 5 V, its DT line would carry 5 V. The board has only one 3V3 pin, which the colour sensor and HX711 share on the breadboard.
- D33 and D26 are on the other side of the board. Order from the USB socket: 1 VIN, 2 GND, 3 D13, 4 D12, 5 D14, 6 D27, **7 D26**, 8 D25, **9 D33**, 10 D32, 11 D35, 12 D34.
- The wire colours of the load cell may differ, in which case its datasheet applies. Swapping the wires on A+ and A- does no harm, calibration compensates for it. Load cells with three wires from bathroom scales cannot be connected this way, because several of them are needed in a bridge circuit.
- Solder the load cell wires to the HX711 or clamp them firmly. Loose contacts are the most common cause of jumping readings.
- D2, D4, D15, D18, D23 and D32 belong to the display and stay unconnected.
- Without a separate push button, BOOT serves as the measuring button.

## Installing the firmware

1. Connect the board with a USB data cable and start Filament-Manager.
2. Under „Einstellungen“ (Settings), „Filament-Station“, click „Firmware aufspielen“ (Install firmware). For a connected station, the button is called „Neue Firmware aufspielen“ (Install new firmware) when an update is available.
3. Select the board's port, usually „USB-SERIAL CH340“, and start. Do not select a printer's port, as this can restart the printer.
4. If the board does not start by itself, the program asks you to hold down BOOT.

The display then shows „Filament-Station“ and the program connects. Wi-Fi, pins and calibration are kept. If the installation is interrupted, simply repeat it. This does not damage the board.

**Without Filament-Manager:** open <https://espressif.github.io/esptool-js/> in Edge or Chrome, click "Connect", enter **0x0** as the address, select `firmware-esp32.bin` and click "Program". Filament-Manager must be closed while you do this. This method erases the Wi-Fi and pin settings on the station. It is the only method for boards with an ESP32-S3, using `firmware-esp32s3.bin`.

If a module is missing, the display shows the reason. The colour sensor's LED stays on until the sensor is detected, so you can see whether it has power.

## Connecting to Filament-Manager

1. At the top of the page, the program asks „Ist das Gerät an COM… deine Filament-Station?“ (Is the device on COM… your Filament-Station?). Confirm with „Ja, verbinden“ (Yes, connect), but not for the printer's port, because opening it can restart the printer. You can also connect manually under „Einstellungen“, „Filament-Station“.
2. The top of the page then shows the reader and colour sensor as „bereit“ (ready).
3. **Wi-Fi:** enter the name and password under „WLAN einrichten“ (Set up Wi-Fi). 2.4 GHz only. After that, a USB power supply is enough. The program finds the station by itself as long as the PC is on the same network. USB takes priority.
4. **Calibrate the colour sensor:** first white, then black, then ideally five strong colours that you have measured with the TD1S. The calibration is only valid for the finished assembly. Recalibrate after every change to the distance or enclosure.
5. **Calibrate the scale:** under „Waage abgleichen“ (Calibrate scale), first zero the empty scale, leaving the holder on it. Then place something of known weight on it, ideally 500 g or more, enter the weight and calibrate. A spool weighed on a kitchen scale also works.

The TD1S continues to work as before. Only the TD1S measures the TD value.

## Use

- **New spool:** place a spool with an empty tag on the station and press the button. A new spool with the measured colour opens on the PC. Select the material and empty spool; the remaining weight then comes from the scale. Finally, click „Speichern und Tag schreiben“ (Save and write tag).
- **Known spool:** place it on the station. The program opens it, and the display shows its number, material, remaining weight and colour.
- **Display:** after calibration, it continuously shows the current weight in large digits, even without a PC or tag.
- **Weight with a scale:** place a known spool on the station; the display shows the remaining weight below the total. Press the button on the station: the program saves the remaining weight and writes the tag. On the PC, use „Gewicht übernehmen“ (Apply weight). The spool must have its empty weight entered.
- **Weight without a scale:** click „Gewicht“ (Weight), enter the value and save. The tag on the station is written at the same time.
- So when a known spool is on the scale, the button weighs it instead of measuring the colour. You can then measure the colour again on the PC under „Bearbeiten“ (Edit).
- If the empty scale does not show 0 g, click „Waage nullen“ (Zero scale) on the PC. The station compensates for small deviations by itself.

## Installation in an enclosure

- Reader range: up to 4 cm according to the manufacturer. Metal directly at the antenna interferes, so keep a distance from the load cell and screws.
- **Load cell:** the arrow points in the direction of the load, so downwards. Screw one end firmly to the enclosure; the other end carries only the spool holder. Between them, the cell needs a few millimetres of clearance on both sides, and nothing fixed may touch the holder.
- Position the reader so that the tag is above it during weighing. It should sit on the fixed part so that its cables do not distort the weight.
- **Colour sensor, 4 mm distance:** on the first build with the CJMCU-34725, a distance of **4 mm between filament and sensor** proved to work well (practical test on 27 December 2026). It applies to all colours. For a different sensor board, determine the distance again: in the program, under „Einstellungen“, „Filament-Station“, „Farbsensor abgleichen“ (Calibrate colour sensor), click „Besten Abstand finden“ (Find best distance) and follow the steps. You are looking for the point where white paper appears brightest. There, a millimetre more or less makes the smallest difference.
- Fix the 4 mm mechanically, ideally with a short sleeve around the LED and sensor that is matt black inside and rests on the filament. It keeps out ambient light and also works with half-empty spools, whose winding lies further in. There must be no wall between the LED and the sensor.
- Tilt the sensor by about 10 to 15 degrees so that glossy filament does not reflect the LED light straight back. Transparent filament remains inaccurate.
- Only calibrate white, black and the known colours once the enclosure is finished.

## Troubleshooting

| Display or symptom | Cause |
|---|---|
| „Falscher Tag“ (Wrong tag) | The tag is an NTAG or MIFARE (NFC-A). OpenPrintTag needs ICODE SLIX2 (NFC-V) |
| Tag is not detected | Place the tag flat and centred on the reader, with no metal in between or directly underneath. Power the reader from VIN (5 V) |
| „Kein PC verbunden“ (No PC connected) although the program is running | The COM port has not been selected in the program yet, see "Connecting to Filament-Manager" |
| Display stays dark | Firmware not installed yet, or not completely; please repeat |
| Display shows wrong colours | In the program, under „Pins für andere Boards“ (Pins for other boards), set `display_invert` to 0 |
| Picture is upside down | Set `display_turn` to 3 |
| „D21 ohne Kontakt“ (D21 has no contact), or D22 | The wire is not plugged into this pin. Count the pins, see above |
| „Kabel steckt in D..“ (Wire is plugged into D..) | A module's signal is on this pin; it belongs on D21 or D22 |
| „Kein Modul am Bus“ (No module on the bus) | Neither line has contact, or the modules have no power |
| „auf GND gezogen“ (pulled to GND) | Short circuit, or a module has no power and is blocking the line. Connect the modules one at a time |
| „Kein Modul antwortet“ (No module responds) | The lines are fine, but there is no response. Check the modules' GND |
| „SDA/SCL vertauscht“ (SDA/SCL swapped) | The station compensates for this by itself |
| „Ein Modul fehlt“ (A module is missing) | Under „Gefunden“ (Found), 0x29 stands for the colour sensor and 0x50 for the reader; check the other one |
| Scale „nicht gefunden“ (not found) | Check VCC, GND, DT and SCK on the HX711. Do not swap DT and SCK |
| „Waage überlastet“ (Scale overloaded) | A load cell wire is loose or wrongly connected, or there is too much weight on it |
| „Die Waage spürt das Gewicht kaum“ (The scale barely senses the weight) | Was the scale empty when zeroed? Can the cell bend freely, or is it resting on something? Otherwise check E+ and E- for contact |
| „Die Messwerte der Waage springen zu stark“ (The scale readings jump too much) | Loose load cell wire (often A+ or A-) or a loose cable to the HX711. Solder instead of just plugging in |
| Checking the scale without calibration | Zero the empty scale, then press it with a finger. The number after „Waage:“ (Scale:) on the display and the „Messsignal“ (measuring signal) in the program must change clearly. Depending on the cell, 100 to 2000 counts per gram are normal |
| Weight fluctuates by a few grams | This is normal. The station averages the readings; calibration and weighing still work |
| Weight jumps strongly | Check solder joints and clamps, keep the cell's cables short and do not route them along the reader |
| Tag is not detected | Different tag type (NTAG does not work) or too far away |

## Building the firmware yourself

With PlatformIO in the `station` folder: `pio run`. Libraries used: M5Unit-NFC, M5UnitUnified, M5Utility, M5HAL and ArduinoJson (MIT), Adafruit GFX, BusIO and ST7735/ST7789 (BSD and MIT), U8g2 for Adafruit GFX (BSD), Arduino-ESP32 (LGPL 2.1).

The file that the program installs is `station/firmware/esp32.bin.gz`. It is created with `gzip -9nc .pio/build/esp32/firmware.factory.bin`. Also update the version in `station/firmware.go`.
