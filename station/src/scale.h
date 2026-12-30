// Scale with an HX711. Zero and factor stay on the device, so the display works without a PC.
#pragma once
#include <Arduino.h>
#include <Preferences.h>
#include <algorithm>

class Scale {
public:
    void begin(int dt, int sck, Preferences* prefs)
    {
        if (dt < 0 || sck < 0) return;
        _dt = dt;
        _sck   = sck;
        _prefs = prefs;
        // Without a module the pin stays high, and that means "no value yet".
        pinMode(_dt, INPUT_PULLUP);
        pinMode(_sck, OUTPUT);
        digitalWrite(_sck, LOW);  // high for longer than 60 us switches the HX711 off
        _tared  = prefs->isKey("sc_zero");
        _zero   = _saved = prefs->getFloat("sc_zero", 0);
        _factor = prefs->getFloat("sc_factor", 0);
    }

    bool connected() const { return _dt >= 0; }
    bool ready() const { return _present; }
    bool tared() const { return _tared; }
    bool calibrated() const { return _tared && _factor != 0; }
    float zero() const { return _saved; }
    float factor() const { return _factor; }  // counts per gram, negative with exchanged signal wires
    // At the end of its range the converter has no signal: a wire is loose or the cell is overloaded.
    bool overload() const { return _present && _count >= 3 && fabsf(mean()) > kLimit; }
    bool usable() const { return _present && _count >= 3 && calibrated() && !overload(); }
    float grams() const { return calibrated() ? (mean() - _zero) / _factor : 0; }
    // Raw signal against the zero point, to find faults before the calibration.
    float change() const { return _present && _tared ? mean() - _zero : 0; }
    float noise() const { return deviation(_values, _count); }
    // Trembling is fine as long as the average stays.
    bool stable() const
    {
        if (!usable() || _count < kSize) return false;
        const float moved = fabsf(middle(_values, kSize / 2) - middle(_values + kSize / 2, kSize / 2));
        const float noise = this->noise(), gram = fabsf(_factor);
        return noise <= 15 * gram && moved <= max(3 * gram, 2 * noise);
    }

    // Takes a value when the HX711 has one, 10 or 80 times per second.
    void poll()
    {
        if (_dt < 0) return;
        const uint32_t now = millis();
        // Only time in which somebody looked counts, other modules can take seconds.
        _silent += min<uint32_t>(now - _lastPoll, 50);
        _lastPoll = now;
        int32_t raw;
        if (digitalRead(_dt) == HIGH || !read(raw)) {
            if (_silent > 1000) {
                _present = false;
                _count   = 0;
                _skip    = 5;
            }
            return;
        }
        _silent = 0;
        if (_skip > 0) {  // the first values after the start are not settled
            --_skip;
            return;
        }
        _present = true;
        _last    = raw;
        take(raw);
        ++_total;
        follow(now);
    }

    const char* tare()
    {
        float value, noise;
        if (const char* e = settle(value, noise)) return e;
        store(value, _factor);
        return nullptr;
    }

    const char* calibrate(float grams)
    {
        if (!(grams >= 20 && grams <= 100000)) return "bad_request";
        if (!_tared) return "not_tared";
        float value, noise;
        if (const char* e = settle(value, noise)) return e;
        const float diff = value - _zero;
        // A 20 kg cell still gives 100 counts per gram, so this is far more than normal noise.
        // With 40 values the average is then better than one percent.
        if (fabsf(diff) < 20 * noise && noise > 2000) return "noisy";
        if (fabsf(diff) < 500 || fabsf(diff) < 20 * noise) return "too_light";
        store(_zero, diff / grams);
        return nullptr;
    }

    // Brings back values from an earlier calibration.
    const char* set(float zero, float factor)
    {
        if (!isfinite(zero) || !isfinite(factor) || factor == 0 || fabsf(zero) > 8388608.f) return "bad_request";
        store(zero, factor);
        return nullptr;
    }

private:
    static constexpr int kSize    = 20;  // two seconds
    static constexpr int kAverage = 40;
    static constexpr float kLimit = 8300000;
    int _dt = -1, _sck = -1;
    Preferences* _prefs = nullptr;
    float _zero = 0, _saved = 0, _factor = 0;
    bool _present = false, _tared = false, _started = false;
    int32_t _values[kSize]{};
    int _count = 0, _skip = 5, _side = 0;
    int32_t _last = 0, _odd = 0;
    uint32_t _total = 0, _silent = 0, _lastPoll = 0, _restless = 0;
    portMUX_TYPE _mux = portMUX_INITIALIZER_UNLOCKED;

    bool read(int32_t& out)
    {
        uint32_t v = 0;
        portENTER_CRITICAL(&_mux);
        for (int i = 0; i < 25; ++i) {  // 24 bits, the last pulse selects channel A with gain 128
            digitalWrite(_sck, HIGH);
            delayMicroseconds(1);
            if (i < 24) v = v << 1 | (digitalRead(_dt) == HIGH);
            digitalWrite(_sck, LOW);
            delayMicroseconds(1);
        }
        const bool released = digitalRead(_dt) == HIGH;  // otherwise something holds the wire at GND
        portEXIT_CRITICAL(&_mux);
        out = (int32_t)(v << 8) >> 8;
        return released;
    }

    // Mean of the middle half, so that single wrong values do not count.
    static float middle(const int32_t* values, int n)
    {
        if (n == 0) return 0;
        int32_t v[kAverage];
        std::copy(values, values + n, v);
        std::sort(v, v + n);
        const int cut = n / 4;
        double sum    = 0;
        for (int i = cut; i < n - cut; ++i) sum += v[i];
        return sum / (n - 2 * cut);
    }

    // Standard deviation of a single value.
    static float deviation(const int32_t* values, int n)
    {
        if (n < 2) return 0;
        double sum = 0, squares = 0;
        for (int i = 0; i < n; ++i) sum += values[i];
        const double m = sum / n;
        for (int i = 0; i < n; ++i) squares += (values[i] - m) * (values[i] - m);
        return sqrt(squares / (n - 1));
    }

    float mean() const { return middle(_values, _count); }

    void add(int32_t raw)
    {
        if (_count == kSize) std::copy(_values + 1, _values + kSize, _values);
        else ++_count;
        _values[_count - 1] = raw;
    }

    // Averages the value. A new load shows at once: two values far away on the same side start again.
    void take(int32_t raw)
    {
        const float off = raw - mean();
        if (calibrated() && _count >= 5 && fabsf(off) > max(15 * fabsf(_factor), 4 * deviation(_values, _count))) {
            const int side = off > 0 ? 1 : -1;
            if (side != _side) {
                _side = side;
                _odd  = raw;
                return;
            }
            _count = 0;
            add(_odd);
        }
        _side = 0;
        add(raw);
    }

    // Averages fresh values only, about four seconds. The scale may tremble but must not move.
    const char* settle(float& value, float& noise)
    {
        if (!_present) return "no_scale";
        int32_t v[kAverage];
        int n                = -2;  // the first ones can be from before
        uint32_t seen        = _total;
        const uint32_t start = millis();
        while (n < kAverage) {
            if (millis() - start > 9000) return "no_scale";
            poll();
            if (_total != seen) {
                seen = _total;
                if (n >= 0) v[n] = _last;
                ++n;
            }
            delay(1);
        }
        value = middle(v, kAverage);
        noise = deviation(v, kAverage);
        if (fabsf(value) > kLimit) return "scale_overload";
        const float moved = fabsf(middle(v, kAverage / 2) - middle(v + kAverage / 2, kAverage / 2));
        if (_factor != 0 && moved > max(10 * fabsf(_factor), noise)) return "unstable";
        // About 18 g with a cell for 1 kg and 90 g with one for 5 kg.
        if (noise > 40000) return "noisy";
        return nullptr;
    }

    void store(float zero, float factor)
    {
        _zero = _saved = zero;
        _factor        = factor;
        _tared         = true;
        _prefs->putFloat("sc_zero", zero);
        _prefs->putFloat("sc_factor", factor);
        _started = true;
    }

    // The zero point of a load cell drifts with the temperature. An empty scale follows slowly, and
    // after the start at once, as long as the difference is far too small for a spool.
    void follow(uint32_t now)
    {
        if (!stable() || fabsf(grams()) > (_started ? 1.5f : 20.f)) {
            _started  = _started || stable();
            _restless = now;
            return;
        }
        if (now - _restless < 3000) return;
        _restless = now;
        _zero += (mean() - _zero) * (_started ? 0.3f : 1.f);
        _started = true;
    }
};
