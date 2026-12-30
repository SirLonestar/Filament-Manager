// Filament-Station: RFID reader, color sensor, scale and display for the Filament-Manager.
// It speaks JSON lines over USB and over TCP. PROTOKOLL.md describes the commands.
#include <Arduino.h>
#include <ArduinoJson.h>
#include <ESPmDNS.h>
#include <Preferences.h>
#include <WiFi.h>
#include <Wire.h>
#include <mbedtls/md.h>
#include <vector>

#include "color.h"
#include "config.h"
#include "diagnosis.h"
#include "display.h"
#include "reader.h"
#include "scale.h"

static const char* kFirmware = "0.2.3";
static const int kPort       = 8772;
static const size_t kMaxLine = 24 * 1024;
static const int kClients    = 3;

static Preferences prefs;
static ColorSensor colorSensor;
static TagReader tagReader;
static Scale scale;
static Display display;
static WiFiServer server(kPort);
static String deviceId, deviceKey, hostName;
static bool serverRunning = false;

// --- lines and connections -------------------------------------------------------------------

struct Link {
    Stream* stream = nullptr;
    WiFiClient client;
    bool usb        = false;
    bool open       = false;  // may send commands and receives events
    uint32_t since  = 0;
    String nonce, line;
    bool overflow = false;
};

static Link usbLinks[2];
static Link netLinks[kClients];

static void sendTo(Link& l, const JsonDocument& doc)
{
    if (!l.stream) return;
    String s;
    serializeJson(doc, s);
    s += '\n';
    l.stream->write((const uint8_t*)s.c_str(), s.length());
}

static void broadcast(const JsonDocument& doc)
{
    for (auto& l : usbLinks) {
        if (l.open) sendTo(l, doc);
    }
    for (auto& l : netLinks) {
        if (l.open) sendTo(l, doc);
    }
}

static bool anyOpen()
{
    for (auto& l : usbLinks) {
        if (l.open) return true;
    }
    for (auto& l : netLinks) {
        if (l.open) return true;
    }
    return false;
}

// --- helpers ---------------------------------------------------------------------------------

static String toHex(const uint8_t* p, size_t n)
{
    static const char* digits = "0123456789ABCDEF";
    String s;
    s.reserve(n * 2);
    while (n--) {
        s += digits[*p >> 4];
        s += digits[*p++ & 15];
    }
    return s;
}

static bool fromHex(const char* s, std::vector<uint8_t>& out)
{
    out.clear();
    if (!s || strlen(s) % 2) return false;
    for (; *s; s += 2) {
        if (!isxdigit(s[0]) || !isxdigit(s[1])) return false;
        const char pair[3] = {s[0], s[1], 0};
        out.push_back(strtoul(pair, nullptr, 16));
    }
    return true;
}

static String randomHex(size_t n)
{
    std::vector<uint8_t> b(n);
    esp_fill_random(b.data(), n);
    return toHex(b.data(), n);
}

static String hmac(const String& key, const String& text)
{
    uint8_t mac[32];
    mbedtls_md_hmac(mbedtls_md_info_from_type(MBEDTLS_MD_SHA256), (const uint8_t*)key.c_str(), key.length(),
                    (const uint8_t*)text.c_str(), text.length(), mac);
    return toHex(mac, sizeof(mac));
}

static bool sameText(const String& a, const String& b)
{
    if (a.length() != b.length()) return false;
    uint8_t diff = 0;
    for (size_t i = 0; i < a.length(); ++i) diff |= a[i] ^ b[i];
    return diff == 0;
}

static const uint32_t kI2cClock = 100000;
static Bus buses[2]             = {{-1, -1, &Wire}, {-1, -1, &Wire1}};
static Diagnosis diagnoses[2];
static bool diagnosed = false;  // the results above belong to a missing module

// --- display ---------------------------------------------------------------------------------

static uint32_t messageUntil = 0;

// A spool from the PC, shown with the present weight.
struct Live {
    bool on     = false;
    float empty = NAN;  // weight of the empty spool
    Screen screen;      // as it looks without a scale
    String note;        // below the weight while the scale is empty or "empty" is unknown
};
static Live live;

static void message(const Screen& s, uint32_t ms = 4000)
{
    live.on = false;
    display.show(s);
    messageUntil = millis() + ms;
}

// Whole grams that do not jump between two values.
static String weightText()
{
    static long shown = 0;
    const float g     = scale.grams();
    static uint32_t since = 0;  // small differences only count when they last
    const float off = fabsf(g - shown);
    if (off <= 0.7f) since = millis();
    if (off > 2 || millis() - since > 3000) {
        shown = lroundf(g);
        since = millis();
    }
    return String(shown) + " g";
}

// Before the calibration there are no grams, but the number must react to a finger on the scale.
static String signalText()
{
    const long k = lroundf(scale.change() / 1000);
    return (k > 0 ? "+" : "") + String(k) + "k";
}

static void showLive()
{
    Screen s = live.screen;
    if (scale.usable()) {
        const float g   = scale.grams();
        const long gross = weightText().toInt();
        s.lines[1]      = "";
        s.big           = weightText();
        s.lines[2]      = live.note;
        if (g >= 20 && !isnan(live.empty)) {
            const float net = gross - live.empty;
            s.lines[2]      = net < -20 ? String("Gewicht zu klein") : "Rest: " + String(max(0L, lroundf(net))) + " g";
        }
    }
    display.show(s);
}

static void showIdle()
{
    if ((int32_t)(messageUntil - millis()) > 0) {
        if (live.on) showLive();
        return;
    }
    live.on = false;
    String net = "WLAN nicht eingerichtet";
    if (WiFi.status() == WL_CONNECTED) net = WiFi.localIP().toString();
    else if (prefs.isKey("ssid")) net = "WLAN wird gesucht";
    const String uid = tagReader.uid();
    Screen s;
    s.title    = "Filament-Station";
    s.lines[0] = !tagReader.ready() ? "RFID-Reader fehlt" : tagReader.several() ? "Mehrere Tags" : uid.length() ? "Tag erkannt" : "Rolle auflegen";
    s.lines[1] = colorSensor.ready() ? "Farbsensor bereit" : "Farbsensor fehlt";
    if (scale.usable()) {
        s.lines[1] = "";
        s.big      = weightText();
    } else if (scale.overload()) s.lines[1] = "Waage überlastet";
    else if (scale.ready() && !scale.calibrated()) s.lines[1] = scale.tared() ? "Waage: " + signalText() : String("Waage abgleichen");
    s.lines[2] = anyOpen() ? "PC verbunden" : net;
    if (tagReader.ready() && tagReader.other().length()) s = {"Falscher Tag", {tagReader.other(), "Nötig ist ICODE", "SLIX2 (NFC-V)"}, -1, ""};
    if (diagnosed && diagnoses[0].sda >= 0) {
        s.title    = !tagReader.ready() && !colorSensor.ready() ? "Reader und Sensor fehlen" : s.lines[!tagReader.ready() ? 0 : 1];
        s.lines[0] = diagnoses[0].hint();
        s.lines[1] = diagnoses[0].addresses();
        s.big      = "";
        if (scale.usable()) s.lines[2] = "Waage: " + weightText();
    }
    display.show(s);
}

// --- I2C -------------------------------------------------------------------------------------

// The chip has two I2C controllers. Devices on the same pins share one.
static TwoWire* busFor(int sda, int scl)
{
    if (sda < 0 || scl < 0 || sda == scl) return nullptr;
    for (auto& b : buses) {
        if (b.sda == sda && b.scl == scl) return b.wire;
        if (b.sda < 0) {
            if (!b.wire->begin(sda, scl, kI2cClock)) return nullptr;
            b.wire->setTimeOut(50);
            b.sda = sda;
            b.scl = scl;
            return b.wire;
        }
    }
    return nullptr;
}

static bool modulesMissing()
{
    return !tagReader.ready() || !colorSensor.ready();
}

// Returns true when the result differs from the last one.
static bool updateDiagnosis()
{
    if (!modulesMissing()) {
        const bool changed = diagnosed;
        diagnosed          = false;
        return changed;
    }
    bool changed = !diagnosed;
    diagnosed    = true;
    for (int i = 0; i < 2; ++i) {
        Bus& b = buses[i];
        if (b.sda < 0) continue;
        const Diagnosis d = diagnose(b);
        changed           = changed || !(d == diagnoses[i]);
        diagnoses[i]      = d;
        // Exchanged wires do no harm, so the bus just uses them the other way round.
        const bool turn = d.found.empty() && !d.swapped.empty();
        if (turn) std::swap(b.sda, b.scl);
        b.wire->begin(b.sda, b.scl, kI2cClock);
        b.wire->setTimeOut(50);
    }
    return changed;
}

// --- network ---------------------------------------------------------------------------------

static void beginWifi()
{
#ifndef STATION_NO_RADIO
    WiFi.disconnect();
    if (!prefs.isKey("ssid")) return;
    WiFi.setHostname(hostName.c_str());
    WiFi.setSleep(false);
    WiFi.setAutoReconnect(true);
    WiFi.begin(prefs.getString("ssid").c_str(), prefs.getString("password").c_str());
#endif
}

static void describe(JsonDocument& out, bool withKey)
{
    out["device"]   = "filament-station";
    out["protocol"] = 1;
    out["firmware"] = kFirmware;
    out["chip"]     = ESP.getChipModel();
    out["station"]  = deviceId;
    out["host"]     = hostName + ".local";
    out["port"]     = kPort;
    if (withKey) out["key"] = deviceKey;
    out["nfc"]     = tagReader.ready();
    out["color"]   = colorSensor.ready();
    out["display"] = display.ready();
    out["scale"]   = scale.ready();
    if (scale.connected()) {
        auto w        = out["weigh"].to<JsonObject>();
        w["zero"]     = scale.zero();
        w["factor"]   = scale.factor();
        w["tared"]    = scale.tared();
        w["overload"] = scale.overload();
        w["live"]     = true;  // "display" knows "live"
    }
    out["uid"]     = tagReader.uid();
    out["other"]   = tagReader.other();
    if (diagnosed) {
        auto list = out["diagnosis"].to<JsonArray>();
        for (int i = 0; i < 2; ++i) {
            const Diagnosis& d = diagnoses[i];
            if (d.sda < 0) continue;
            auto o         = list.add<JsonObject>();
            o["sda"]       = d.sda;
            o["scl"]       = d.scl;
            o["sda_level"] = d.sdaLevel;
            o["scl_level"] = d.sclLevel;
            o["hint"]      = d.hint();
            auto f         = o["found"].to<JsonArray>();
            for (int a : d.found) f.add(a);
            auto s = o["swapped"].to<JsonArray>();
            for (int a : d.swapped) s.add(a);
            auto e = o["elsewhere"].to<JsonArray>();
            for (int p : d.elsewhere) e.add(p);
        }
        out["color_id"] = colorSensor.id();
    }
    auto w         = out["wifi"].to<JsonObject>();
    w["ssid"]      = prefs.getString("ssid", "");
    w["connected"] = WiFi.status() == WL_CONNECTED;
    w["ip"]        = WiFi.status() == WL_CONNECTED ? WiFi.localIP().toString() : String();
    auto p         = out["pins"].to<JsonObject>();
    for (auto& s : settings) p[s.name] = s.value;
}

static void announceStatus()
{
    JsonDocument e;
    e["event"] = "status";
    broadcast(e);
}

// --- scale -----------------------------------------------------------------------------------

static bool weightDue = false;  // send the next value even if it did not change

static void reportWeight()
{
    static float last          = 0;
    static bool lastStable     = false;
    static uint32_t when       = 0;
    static bool ready = false, overload = false;
    if (ready != scale.ready() || overload != scale.overload()) {
        ready    = scale.ready();
        overload = scale.overload();
        announceStatus();
    }
    static uint32_t signalWhen = 0;
    if (scale.ready() && scale.tared() && !scale.calibrated() && !scale.overload() && millis() - signalWhen > 400) {
        signalWhen = millis();
        JsonDocument e;
        e["event"]  = "signal";
        e["change"] = lroundf(scale.change());
        e["spread"] = lroundf(scale.noise());
        broadcast(e);
    }
    if (!scale.usable()) return;
    const float grams = scale.grams();
    const bool stable = scale.stable();
    // The PC takes a value that is older than a minute for a missing scale.
    if (!weightDue && stable == lastStable && fabsf(grams - last) < 1 && millis() - when < 15000) return;
    weightDue  = false;
    last       = grams;
    lastStable = stable;
    when       = millis();
    JsonDocument e;
    e["event"]  = "weight";
    e["grams"]  = roundf(grams * 10) / 10;
    e["stable"] = stable;
    broadcast(e);
}

// --- commands --------------------------------------------------------------------------------

static void handle(Link& l, const String& line)
{
    JsonDocument in, out;
    if (deserializeJson(in, line) || !in["cmd"].is<const char*>()) return;  // terminal noise
    const String cmd  = in["cmd"].as<const char*>();
    const char* error = nullptr;
    bool restart      = false;
    out["id"]         = in["id"];

    if (l.usb) l.open = true;
    if (cmd == "auth" && !l.usb) {
        l.open = l.nonce.length() && sameText(hmac(deviceKey, l.nonce), in["mac"] | "");
        l.nonce = "";
        if (!l.open) error = "wrong_key";
    } else if (!l.open) {
        error = "wrong_key";
    } else if (cmd == "info") {
        describe(out, l.usb);
        weightDue = true;
    } else if (cmd == "ping") {
    } else if (cmd == "read") {
        std::vector<uint8_t> mem;
        std::vector<int> unreadable;
        int size = 0;
        if (!(error = tagReader.read(mem, size, unreadable))) {
            out["uid"]        = tagReader.uid();
            out["block_size"] = size;
            out["mem"]        = toHex(mem.data(), mem.size());
            auto list         = out["unreadable"].to<JsonArray>();
            for (int i : unreadable) list.add(i);
        }
    } else if (cmd == "write") {
        // All blocks are checked before the first one is written.
        std::vector<std::pair<int, std::vector<uint8_t>>> blocks;
        for (JsonObject b : in["blocks"].as<JsonArray>()) {
            std::vector<uint8_t> data;
            if (!b["i"].is<int>() || !fromHex(b["d"] | "", data) || data.empty()) error = "bad_request";
            blocks.push_back({b["i"] | -1, data});
        }
        if (!error) error = tagReader.prepareWrite(in["uid"] | "");
        if (!error) {
            message({"Schreibe Tag", {"Rolle liegen lassen"}});
            int failed = 0;
            for (auto& b : blocks) failed += !tagReader.writeBlock(b.first, b.second.data(), b.second.size());
            out["failed"] = failed;
            messageUntil  = millis() + 1000;
        }
    } else if (cmd == "color") {
        ColorResult c{};
        const int gain = in["gain"] | -1;
        message({"Messe Farbe", {"Nicht bewegen"}});
        if (gain > 3) error = "bad_request";
        else if (!colorSensor.ready() || !colorSensor.measure(gain, c)) error = "no_sensor";
        else {
            out["r"]         = c.r;
            out["g"]         = c.g;
            out["b"]         = c.b;
            out["c"]         = c.c;
            out["gain"]      = c.gain;
            out["saturated"] = c.saturated;
        }
        messageUntil = millis() + 500;
    } else if (cmd == "scale") {
        const String action = in["action"] | "";
        if (action == "tare") error = scale.tare();
        else if (action == "calibrate") error = scale.calibrate(in["grams"] | 0.f);
        else if (action == "set") error = scale.set(in["zero"] | 0.f, in["factor"] | 0.f);
        else error = "bad_request";
        out["zero"]   = scale.zero();
        out["factor"] = scale.factor();
        out["change"] = lroundf(scale.change());
        out["spread"] = lroundf(scale.noise());
        weightDue     = true;
    } else if (cmd == "display") {
        Screen s;
        s.title = in["title"] | "";
        for (int i = 0; i < 3; ++i) s.lines[i] = in["lines"][i] | "";
        const String color = in["color"] | "";
        if (color.length() == 7 && color[0] == '#') s.color = strtol(color.c_str() + 1, nullptr, 16);
        const uint32_t ms = 1000 * constrain(in["seconds"] | 5, 1, 3600);
        if (!in["live"].is<JsonObject>()) message(s, ms);
        else {
            messageUntil = millis() + ms;
            live.on     = true;
            live.screen = s;
            live.empty  = in["live"]["empty"] | NAN;
            live.note   = in["live"]["note"] | "";
            showLive();
        }
    } else if (cmd == "wifi") {
        const String ssid = in["ssid"] | "", password = in["password"] | "";
        if (!l.usb) error = "usb_only";
        else if (ssid.length() > 32 || password.length() > 64) error = "bad_request";
        else {
            if (ssid.length()) {
                prefs.putString("ssid", ssid);
                prefs.putString("password", password);
            } else {
                prefs.remove("ssid");
                prefs.remove("password");
            }
            beginWifi();
        }
    } else if (cmd == "config") {
        auto pins = in["pins"].as<JsonObject>();
        if (!l.usb) error = "usb_only";
        for (JsonPair p : pins) {
            if (!p.value().is<int>() || !validSetting(p.key().c_str(), p.value().as<int>())) error = "bad_pin";
        }
        if (!error) {
            for (JsonPair p : pins) prefs.putInt(p.key().c_str(), p.value().as<int>());
            restart = true;
        }
    } else {
        error = "unknown_command";
    }
    out["ok"] = error == nullptr;
    if (error) out["error"] = error;
    sendTo(l, out);
    if (restart) {
        l.stream->flush();
        delay(200);
        ESP.restart();
    }
}

static void receive(Link& l)
{
    for (int n = l.stream->available(); n > 0; --n) {
        const int c = l.stream->read();
        if (c < 0) return;
        if (c != '\n') {
            // A stranger in the network must not fill the memory.
            if (l.line.length() >= (l.open || l.usb ? kMaxLine : 256)) l.overflow = true;
            else l.line += (char)c;
            continue;
        }
        const String line = l.line;
        const bool ok     = !l.overflow;
        l.line            = "";
        l.overflow        = false;
        if (ok) handle(l, line);
        if (!l.stream) return;
    }
}

static void serveNetwork()
{
    static bool wasConnected = false;
    const bool connected     = WiFi.status() == WL_CONNECTED;
    if (connected != wasConnected) {
        wasConnected = connected;
        if (connected && !serverRunning) {
            server.begin();
            server.setNoDelay(true);
            serverRunning = true;
        }
        if (connected) {
            MDNS.end();
            if (MDNS.begin(hostName.c_str())) MDNS.addService("filament-station", "tcp", kPort);
        }
        announceStatus();
    }
    if (!serverRunning) return;
    for (auto& l : netLinks) {
        if (l.stream && (!l.client.connected() || (!l.open && millis() - l.since > 5000))) {
            l.client.stop();
            l = Link{};
        }
    }
    if (!server.hasClient()) return;
    WiFiClient c = server.accept();
    for (auto& l : netLinks) {
        if (l.stream) continue;
        l        = Link{};
        l.client = c;
        l.client.setNoDelay(true);
        l.stream = &l.client;
        l.since  = millis();
        l.nonce  = randomHex(16);
        JsonDocument hello;
        hello["event"]   = "hello";
        hello["device"]  = "filament-station";
        hello["station"] = deviceId;
        hello["nonce"]   = l.nonce;
        sendTo(l, hello);
        return;
    }
    c.stop();
}

// --- program ---------------------------------------------------------------------------------

// The tag reader can take 0.2 s, so a short press is remembered.
static volatile bool pressed = false;
static void IRAM_ATTR onPress() { pressed = true; }

static void pollButton()
{
    static const int pins[] = {setting("button"), setting("button2")};
    static bool last        = false;
    static uint32_t when    = 0;
    bool down               = pressed;
    pressed                 = false;
    for (int pin : pins) down = down || (pin >= 0 && digitalRead(pin) == LOW);
    if (down == last || millis() - when < 40) return;
    last = down;
    when = millis();
    if (!down) return;
    if (!anyOpen()) {
        message({"Kein PC verbunden", {"Im Filament-Manager", "unter Einstellungen", "den COM-Port wählen"}});
        return;
    }
    JsonDocument e;
    e["event"] = "button";
    broadcast(e);
}

void setup()
{
    Serial.setRxBufferSize(4096);
    Serial.begin(115200);
    usbLinks[0].stream = &Serial;
    usbLinks[0].usb    = true;
#if ARDUINO_USB_CDC_ON_BOOT
    // Boards with a separate USB converter are connected to the UART.
    Serial.setTxTimeoutMs(100);
    Serial0.setRxBufferSize(4096);
    Serial0.begin(115200);
    usbLinks[1].stream = &Serial0;
    usbLinks[1].usb    = true;
#endif
    prefs.begin("station");
    loadSettings(prefs);
#ifndef STATION_NO_RADIO  // for tests in an emulator
    WiFi.mode(WIFI_STA);  // the radio also feeds the random number generator
#endif

    char id[13];
    snprintf(id, sizeof(id), "%012llX", (unsigned long long)__builtin_bswap64(ESP.getEfuseMac()) >> 16);
    deviceId = id;
    hostName = "filament-station-" + deviceId.substring(8);
    hostName.toLowerCase();
    deviceKey = prefs.getString("key", "");
    if (deviceKey.length() != 32) {
        deviceKey = randomHex(16);
        prefs.putString("key", deviceKey);
    }

    for (const char* name : {"button", "button2"}) {
        if (setting(name) < 0) continue;
        pinMode(setting(name), INPUT_PULLUP);
        attachInterrupt(setting(name), onPress, FALLING);
    }
    TwoWire* nfcBus   = busFor(setting("nfc_sda"), setting("nfc_scl"));
    TwoWire* colorBus = busFor(setting("color_sda"), setting("color_scl"));
    display.begin();
    message({"Filament-Station", {"Version " + String(kFirmware)}}, 1500);
    colorSensor.begin(colorBus, setting("color_led"));
    tagReader.begin(nfcBus);
    scale.begin(setting("scale_dt"), setting("scale_sck"), &prefs);
    updateDiagnosis();
    beginWifi();
}

void loop()
{
    for (auto& l : usbLinks) {
        if (l.stream) receive(l);
    }
    serveNetwork();
    for (auto& l : netLinks) {
        if (l.stream) receive(l);
    }
    pollButton();
    scale.poll();

    static uint32_t lastTag = 0, lastCheck = 0;
    if (millis() - lastTag > 250) {
        lastTag = millis();
        const String uid = tagReader.uid(), other = tagReader.other();
        if (tagReader.poll()) {
            if (uid != tagReader.uid()) {
                JsonDocument e;
                e["event"] = "tag";
                e["uid"]   = tagReader.uid();
                broadcast(e);
            }
            if (other != tagReader.other()) announceStatus();
            messageUntil = millis();
        }
        reportWeight();
        showIdle();
    }
    if (millis() - lastCheck > 5000) {
        lastCheck            = millis();
        const bool nfc       = tagReader.ready();
        const bool color     = colorSensor.ready();
        tagReader.check();
        colorSensor.check();
        const bool news = updateDiagnosis();
        if (news || nfc != tagReader.ready() || color != colorSensor.ready()) announceStatus();
    }
    delay(2);
}
