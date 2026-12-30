// Color sensor TCS34725. It reports raw counts, the PC turns them into a color.
#pragma once
#include <Arduino.h>
#include <Wire.h>

struct ColorResult {
    float r, g, b, c;  // counts of the reflected light without the ambient light
    int gain;          // 0..3 for 1x, 4x, 16x, 60x
    bool saturated;
};

class ColorSensor {
public:
    void begin(TwoWire* wire, int led)
    {
        _wire = wire;
        _led  = led;
        if (_led >= 0) {
            pinMode(_led, OUTPUT);
            digitalWrite(_led, LOW);
        }
        check();
    }

    bool ready() const { return _ready; }
    int id() const { return _id; }  // 0 when nothing answered

    // Looks for the sensor, so that it may be connected later too.
    void check()
    {
        _id    = 0;
        _ready = _wire && read(0x12, &_id, 1) && (_id == 0x44 || _id == 0x4D || _id == 0x10);
        // A missing sensor keeps its light on. That shows whether it has power.
        light(!_ready);
    }

    // gain < 0 picks the highest gain that does not saturate.
    bool measure(int gain, ColorResult& out)
    {
        light(true);
        delay(20);
        float lit[4]{}, dark[4]{};
        bool ok = false;
        if (gain >= 0) {
            ok = sample(gain, lit, out.saturated);
        } else {
            for (gain = 3; gain >= 0; --gain) {
                ok = sample(gain, lit, out.saturated);
                if (!ok || !out.saturated) break;
            }
            gain = max(gain, 0);
        }
        light(false);
        if (ok && _led >= 0) {
            bool s = false;
            delay(20);
            ok = sample(gain, dark, s);
        }
        out.gain = gain;
        out.r    = max(0.f, lit[0] - dark[0]);
        out.g    = max(0.f, lit[1] - dark[1]);
        out.b    = max(0.f, lit[2] - dark[2]);
        out.c    = max(0.f, lit[3] - dark[3]);
        return ok;
    }

private:
    static constexpr uint8_t kCommand = 0xA0;  // command bit and automatic increment
    static constexpr uint8_t kTime    = 0xC0;  // 64 cycles of 2.4 ms, counts up to 65535
    static constexpr int kSamples     = 2;
    TwoWire* _wire                    = nullptr;
    int _led                          = -1;
    bool _ready                       = false;
    uint8_t _id                       = 0;

    void light(bool on)
    {
        if (_led >= 0) digitalWrite(_led, on);
    }

    bool write(uint8_t reg, uint8_t v)
    {
        _wire->beginTransmission(0x29);
        _wire->write(kCommand | reg);
        _wire->write(v);
        return _wire->endTransmission() == 0;
    }

    bool read(uint8_t reg, uint8_t* buf, size_t n)
    {
        _wire->beginTransmission(0x29);
        _wire->write(kCommand | reg);
        if (_wire->endTransmission(false) != 0) return false;
        if (_wire->requestFrom((uint8_t)0x29, n) != n) return false;
        for (size_t i = 0; i < n; ++i) buf[i] = _wire->read();
        return true;
    }

    bool sample(int gain, float (&mean)[4], bool& saturated)
    {
        saturated = false;
        for (auto& m : mean) m = 0;
        for (int i = 0; i < kSamples; ++i) {
            // Switching the converter off and on starts a new cycle with the current light and gain.
            if (!write(0x00, 0x01) || !write(0x01, kTime) || !write(0x0F, gain) || !write(0x00, 0x03)) return false;
            const uint32_t start = millis();
            uint8_t status       = 0;
            delay(150);
            while (!(status & 1)) {
                if (millis() - start > 500 || !read(0x13, &status, 1)) return false;
                delay(2);
            }
            uint8_t raw[8];
            if (!read(0x14, raw, 8)) return false;
            static const int order[4] = {1, 2, 3, 0};  // registers: clear, red, green, blue
            for (int k = 0; k < 4; ++k) {
                const uint16_t v = raw[order[k] * 2] | raw[order[k] * 2 + 1] << 8;
                mean[k] += v / (float)kSamples;
                if (v > 60000) saturated = true;
            }
        }
        write(0x00, 0x00);
        return true;
    }
};
