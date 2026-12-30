// Finds out why a module on the I2C bus is missing: contact, supply, swapped wires or no answer.
#pragma once
#include <Arduino.h>
#include <Wire.h>
#include <vector>

#include "config.h"

struct Bus {
    int sda, scl;
    TwoWire* wire;
};

struct Diagnosis {
    int sda = -1, scl = -1;
    // low: held at GND. open: no pull-up from a module, so no contact or no supply. ok: pulled up.
    const char *sdaLevel = "ok", *sclLevel = "ok";
    std::vector<int> found, swapped;  // addresses, with the wires as set and exchanged
    std::vector<int> elsewhere;       // unused pins that a module pulls up, so a wire is in the wrong place

    bool operator==(const Diagnosis& o) const
    {
        return sda == o.sda && scl == o.scl && !strcmp(sdaLevel, o.sdaLevel) && !strcmp(sclLevel, o.sclLevel) &&
               found == o.found && swapped == o.swapped &&
               elsewhere == o.elsewhere;
    }

    String hint() const
    {
        const bool aLow = !strcmp(sdaLevel, "low"), bLow = !strcmp(sclLevel, "low");
        const bool aOpen = !strcmp(sdaLevel, "open"), bOpen = !strcmp(sclLevel, "open");
        const String a = "D" + String(sda), b = "D" + String(scl);
        if (aLow || bLow) return (aLow && bLow ? a + " und " + b : aLow ? a : b) + " auf GND gezogen";
        if (aOpen && bOpen) return "Kein Modul am Bus";
        if (aOpen || bOpen) return (aOpen ? a : b) + " ohne Kontakt";
        if (!swapped.empty()) return "SDA/SCL vertauscht";
        return found.empty() ? "Kein Modul antwortet" : "Ein Modul fehlt";
    }

    String addresses() const
    {
        if (!elsewhere.empty()) {
            String s = "Kabel steckt in";
            for (int p : elsewhere) s += " D" + String(p);
            return s;
        }
        if (found.empty()) return "Gefunden: nichts";
        String s = "Gefunden:";
        for (int a : found) s += " 0x" + String(a, HEX);
        return s;
    }
};

inline const char* lineLevel(int pin)
{
    // The pull-up of a powered module is much stronger than the resistors in the chip.
    pinMode(pin, INPUT_PULLUP);
    delay(2);
    if (digitalRead(pin) == LOW) return "low";
    pinMode(pin, INPUT_PULLDOWN);
    delay(2);
    const bool pulled = digitalRead(pin) == HIGH;
    pinMode(pin, INPUT);
    return pulled ? "ok" : "open";
}

inline std::vector<int> scanBus(TwoWire& w, int sda, int scl)
{
    std::vector<int> list;
    if (!w.begin(sda, scl, 100000)) return list;
    w.setTimeOut(10);
    for (int a = 0x08; a < 0x78; ++a) {
        w.beginTransmission(a);
        if (w.endTransmission() == 0) list.push_back(a);
    }
    w.end();
    return list;
}

// Pins that the settings do not use. The serial port and the flash are left out.
inline std::vector<int> pulledElsewhere()
{
#if CONFIG_IDF_TARGET_ESP32S3
    static const int pins[] = {1, 2, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 21};
#else
    static const int pins[] = {5, 13, 14, 16, 17, 19, 21, 22, 26, 27, 33};
#endif
    std::vector<int> list;
    for (int p : pins) {
        bool used = false;
        for (auto& s : settings) {
            const bool isPin = strcmp(s.name, "display") && strcmp(s.name, "display_turn") && strcmp(s.name, "display_invert");
            used             = used || (isPin && s.value == p);
        }
        if (!used && !strcmp(lineLevel(p), "ok")) list.push_back(p);
    }
    return list;
}

// Takes the bus apart for a moment and starts it again afterwards.
inline Diagnosis diagnose(const Bus& bus)
{
    Diagnosis d;
    d.sda = bus.sda;
    d.scl = bus.scl;
    bus.wire->end();
    d.sdaLevel = lineLevel(bus.sda);
    d.sclLevel = lineLevel(bus.scl);
    if (!strcmp(d.sdaLevel, "open") || !strcmp(d.sclLevel, "open")) d.elsewhere = pulledElsewhere();
    if (strcmp(d.sdaLevel, "low") && strcmp(d.sclLevel, "low")) {
        d.found = scanBus(*bus.wire, bus.sda, bus.scl);
        if (d.found.size() < 2) d.swapped = scanBus(*bus.wire, bus.scl, bus.sda);
    }
    return d;
}
