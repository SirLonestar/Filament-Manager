// Color display ST7789 with 170x320 pixels, used in landscape. Everything works without one as well.
#pragma once
#include <Adafruit_ST7789.h>
#include <Arduino.h>
#include <SPI.h>
#include <U8g2_for_Adafruit_GFX.h>

#include "config.h"

struct Screen {
    String title, lines[3];
    int32_t color = -1;  // 0xRRGGBB, drawn as a large patch
    String big;          // drawn large in place of the second line

    bool operator==(const Screen& o) const
    {
        return title == o.title && color == o.color && big == o.big && lines[0] == o.lines[0] && lines[1] == o.lines[1] && lines[2] == o.lines[2];
    }
};

class Display {
public:
    void begin()
    {
        if (setting("display") == 0) return;
        const int light = setting("display_light");
        SPI.begin(setting("display_sck"), -1, setting("display_mosi"), -1);
        _tft = new Adafruit_ST7789(&SPI, setting("display_cs"), setting("display_dc"), setting("display_rst"));
        _tft->init(170, 320);
        _tft->setRotation(setting("display_turn"));
        _tft->invertDisplay(setting("display_invert"));
        _tft->fillScreen(kBack);
        _text.begin(*_tft);
        _text.setFontMode(1);
        if (light >= 0) {
            pinMode(light, OUTPUT);
            digitalWrite(light, HIGH);
        }
    }

    bool ready() const { return _tft != nullptr; }

    void show(const Screen& s)
    {
        if (!_tft || (_drawn && s == _last)) return;
        const int w = _tft->width(), h = _tft->height();
        const int patch = s.color >= 0 ? 84 : 0;
        // A new weight changes one or two rows. Drawing only those keeps the picture calm.
        const bool all = !_drawn || s.title != _last.title || s.color != _last.color || s.big.isEmpty() != _last.big.isEmpty();
        if (all) {
            _tft->fillRect(0, 0, w, h, kBack);
            _tft->fillRect(0, 39, w, 2, kLine);
            text(u8g2_font_helvB18_tf, 10, 28, s.title, w - 20);
            if (patch) {
                _tft->fillRoundRect(w - patch, 54, 72, 102, 8, _tft->color565(s.color >> 16, s.color >> 8, s.color));
                _tft->drawRoundRect(w - patch, 54, 72, 102, 8, 0xFFFF);
            }
        }
        // Upper edges of the rows and base lines of the texts, without and with the large text
        static const int tops[2][4]  = {{43, 85, 127, 170}, {43, 79, 129, 170}};
        static const int bases[2][3] = {{72, 110, 148}, {69, 118, 155}};
        const int m = s.big.length() > 0;
        for (int i = 0; i < 3; ++i) {
            const bool big     = i == 1 && s.big.length();
            const String& now  = big ? s.big : s.lines[i];
            const String& last = big ? _last.big : _last.lines[i];
            if (!all && now == last) continue;
            if (!all) _tft->fillRect(0, tops[m][i], w - patch, tops[m][i + 1] - tops[m][i], kBack);
            text(big ? u8g2_font_logisoso34_tr : u8g2_font_helvR18_tf, 10, bases[m][i], now, w - 20 - patch);
        }
        _last  = s;
        _drawn = true;
    }

private:
    static constexpr uint16_t kLine = 0xFFFF, kBack = 0x0000;
    Adafruit_ST7789* _tft = nullptr;
    U8G2_FOR_ADAFRUIT_GFX _text;
    Screen _last;
    bool _drawn = false;

    // Shortens a text that is too wide.
    void text(const uint8_t* font, int x, int y, String s, int width)
    {
        _text.setFont(font);
        _text.setForegroundColor(0xFFFF);
        if (_text.getUTF8Width(s.c_str()) > width) {
            while (s.length() && _text.getUTF8Width((s + "...").c_str()) > width) {
                do {
                    const char last = s[s.length() - 1];
                    s.remove(s.length() - 1);
                    if ((last & 0xC0) != 0x80) break;  // removed a whole character
                } while (s.length());
            }
            s += "...";
        }
        _text.drawUTF8(x, y, s.c_str());
    }
};
