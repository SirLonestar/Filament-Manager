// Pins and other settings that differ between boards. They can be changed at run time with the
// command "config", so one firmware file fits every board with the same chip.
#pragma once
#include <Arduino.h>
#include <Preferences.h>

struct Setting {
    const char* name;
    int value;
};

// -1 means: not connected.
inline Setting settings[] = {
#if CONFIG_IDF_TARGET_ESP32S3
    {"nfc_sda", 8},      {"nfc_scl", 9},       // Unit NFC
    {"color_sda", 8},    {"color_scl", 9},     // TCS34725
    {"color_led", 4},                          // LED pin of the color sensor
    {"button", 0},       {"button2", -1},      // buttons to GND
    {"scale_dt", 5},     {"scale_sck", 6},     // HX711
    {"display", 0},                            // 0 none, 1 ST7789 with 170x320 pixels
    {"display_sck", 12}, {"display_mosi", 11}, {"display_cs", 10}, {"display_dc", 13},
    {"display_rst", 14}, {"display_light", 15},
#else
    // Board HW-656A
    {"nfc_sda", 21},     {"nfc_scl", 22},
    {"color_sda", 21},   {"color_scl", 22},
    {"color_led", 25},
    {"button", 0},       {"button2", 27},
    {"scale_dt", 33},    {"scale_sck", 26},
    {"display", 1},
    {"display_sck", 18}, {"display_mosi", 23}, {"display_cs", 15}, {"display_dc", 2},
    {"display_rst", 4},  {"display_light", 32},
#endif
    {"display_turn", 1},                       // 1 or 3: landscape, USB on one side or the other
    {"display_invert", 1},
};

inline Setting* findSetting(const char* name)
{
    for (auto& s : settings) {
        if (!strcmp(s.name, name)) return &s;
    }
    return nullptr;
}

inline int setting(const char* name)
{
    auto s = findSetting(name);
    return s ? s->value : -1;
}

inline void loadSettings(Preferences& prefs)
{
    for (auto& s : settings) s.value = prefs.getInt(s.name, s.value);
}

inline bool validSetting(const char* name, int v)
{
    if (!findSetting(name)) return false;
    if (!strcmp(name, "display") || !strcmp(name, "display_invert")) return v == 0 || v == 1;
    if (!strcmp(name, "display_turn")) return v >= 0 && v <= 3;
    if (v == -1) return true;
    // Inputs only cannot drive I2C, and the flash pins would stop the chip.
    const bool input = !strncmp(name, "button", 6) || !strcmp(name, "scale_dt");
#if CONFIG_IDF_TARGET_ESP32S3
    if ((v >= 26 && v <= 32) || v == 19 || v == 20) return false;
#else
    if (v >= 6 && v <= 11) return false;
#endif
    return input ? GPIO_IS_VALID_GPIO(v) : GPIO_IS_VALID_OUTPUT_GPIO(v);
}
