// RFID reader: M5Stack Unit NFC (U216, ST25R3916) for ISO 15693 tags.
// It also notices tags of the kind ISO 14443A, such as NTAG, to say that they do not fit.
#pragma once
#include <Arduino.h>
#include <M5UnitUnified.h>
#include <M5UnitUnifiedNFC.h>
#include <Wire.h>
#include <vector>

class TagReader {
public:
    using PICC = m5::nfc::v::PICC;

    void begin(TwoWire* wire)
    {
        _wire    = wire;
        auto cfg = _unit.config();
        cfg.mode = m5::nfc::NFC::V;
        _unit.config(cfg);
        check();
    }

    bool ready() const { return _ready; }

    // Starts the unit when it answers, so that it may be connected later too.
    void check()
    {
        if (!_wire) return;
        _wire->beginTransmission(0x50);
        const bool answers = _wire->endTransmission() == 0;
        if (!answers) {
            _ready = false;
            _tag   = PICC{};
            _other = "";
            return;
        }
        if (_ready) return;
        if (!_added && !(_added = _units.add(_unit, *_wire))) return;
        _ready = _unit.begin();
    }

    // Looks which tag is present. Returns true when that changed.
    bool poll()
    {
        if (!_ready) return forget();
        if (_tag.validUID()) {
            // A known tag was told to be quiet, so it answers only when it is addressed.
            if (_nfc.reactivate(_tag)) {
                _misses = 0;
                return false;
            }
            if (++_misses < 3) return false;
            restart();  // the tag may still be there, but quiet
            return forget();
        }
        std::vector<PICC> found;
        const bool any = _nfc.detect(found, 60);
        _several       = found.size() > 1;
        if (!any || _several || !complete(found[0])) {
            const bool changed = forget();
            // A tag that was told to be quiet stays silent until it loses power, for example when
            // it answered only half while it came closer. So the field is switched off regularly.
            if (any || changed) restart();
            else if (++_empty % 6 == 0) return lookForOtherKind();
            return changed;
        }
        _tag    = found[0];
        _other  = "";
        _misses = 0;
        if (_shown == uid()) return false;
        _shown = uid();
        return true;
    }

    bool several() const { return _several; }

    // The name of a tag that this device cannot use, or nothing.
    const String& other() const { return _other; }

    String uid() const
    {
        if (!_tag.validUID()) return "";
        char s[17];
        for (int i = 0; i < 8; ++i) snprintf(s + 2 * i, 3, "%02X", _tag.uid[i]);
        return s;
    }

    // Returns nullptr or the code of an error. A block that the tag refuses to show is filled with
    // zeros and listed in unreadable.
    const char* read(std::vector<uint8_t>& mem, int& blockSize, std::vector<int>& unreadable)
    {
        if (auto e = select()) return e;
        blockSize = _tag.block_size;
        mem.clear();
        for (int i = 0; i < _tag.blocks; ++i) {
            uint8_t b[32]{};
            bool ok = false;
            for (int k = 0; k < 4 && !ok; ++k) {
                if (k > 1) _nfc.reactivate(_tag);
                ok = _nfc.readBlock(b, i);
            }
            if (!ok) {
                if (!_nfc.reactivate(_tag)) return "read_failed";
                memset(b, 0, sizeof(b));
                unreadable.push_back(i);
            }
            mem.insert(mem.end(), b, b + blockSize);
        }
        return nullptr;
    }

    const char* prepareWrite(const char* expected)
    {
        if (auto e = select()) return e;
        return uid() == expected ? nullptr : "other_tag";
    }

    // The PC reads the tag again afterwards, so a failed block is only counted.
    bool writeBlock(int index, const uint8_t* data, size_t n)
    {
        if (index < 0 || index >= _tag.blocks || n != _tag.block_size) return false;
        for (int k = 0; k < 3; ++k) {
            if (k) _nfc.reactivate(_tag);
            if (_nfc.writeBlock(index, data, n)) return true;
        }
        return false;
    }

private:
    TwoWire* _wire = nullptr;
    m5::unit::UnitUnified _units;
    m5::unit::UnitNFC _unit;
    m5::nfc::NFCLayerV _nfc{_unit};
    m5::nfc::NFCLayerA _nfcA{_unit};
    PICC _tag{};
    String _shown;
    String _other;
    unsigned _empty = 0;
    int _misses   = 0;
    bool _ready   = false;
    bool _added   = false;
    bool _several = false;

    bool forget()
    {
        _tag               = PICC{};
        const bool changed = _shown.length() > 0;
        _shown             = "";
        return changed;
    }

    // Without an answer about the memory the library guesses 128 blocks, which no NXP tag has.
    static bool complete(const PICC& t) { return !(t.uid[1] == 0x04 && t.blocks == 128); }

    // Switches the field off and on and sets up the chip for ISO 15693.
    bool restart()
    {
        _ready = _unit.begin();
        return _ready;
    }

    bool lookForOtherKind()
    {
        const String before = _other;
        String now;
        uint8_t v = 0;
        // The library refuses to change the kind while the field is on. Bits: receiver, transmitter.
        if (_unit.readOperationControl(v) && _unit.writeOperationControl(v & ~0x48)) {
            delay(5);
            if (_unit.configureNFCMode(m5::nfc::NFC::A)) {
                uint16_t atqa = 0;
                delay(5);
                if (_unit.nfcaRequest(atqa) || _unit.nfcaRequest(atqa)) {
                    now = "NFC-A";
                    m5::nfc::a::PICC t;
                    if (_nfcA.detect(t, 40) && _nfcA.identify(t) && t.type != m5::nfc::a::Type::Unknown) {
                        now = t.typeAsString().c_str();
                    } else if (before.length()) {
                        now = before;
                    }
                }
            }
        }
        restart();
        _other = now;
        return _other != before;
    }

    const char* select()
    {
        if (!_ready) return "no_reader";
        for (int i = 0; i < 4; ++i) {
            if (_tag.validUID() && _nfc.reactivate(_tag)) return nullptr;
            _tag = PICC{};
            if (!restart()) return "no_reader";
            std::vector<PICC> found;
            if (_nfc.detect(found, 100) && !found.empty()) {
                if (found.size() > 1) return "several_tags";
                if (complete(found[0])) _tag = found[0];
            }
        }
        return _other.length() ? "wrong_tag" : "no_tag";
    }
};
