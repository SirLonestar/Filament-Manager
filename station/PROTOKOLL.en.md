[Deutsch](PROTOKOLL.md) | **English**

# Filament-Station protocol

JSON lines, one message per line. Over USB at 115200 baud, on the network via TCP port 8772 (mDNS service `_filament-station._tcp`). Lines that are not JSON are skipped.

Request `{"id":1,"cmd":"info"}`, response `{"id":1,"ok":true,...}` or `{"id":1,"ok":false,"error":"no_tag"}`.

## Authentication on the network

The station first sends `{"event":"hello","device":"filament-station","station":"...","nonce":"..."}`. The PC responds with `auth` within 5 seconds. The station reveals the key only over USB. The connection itself is not encrypted.

## Commands

| cmd | Fields | Response |
|---|---|---|
| `auth` | `mac`: HMAC-SHA256 of the nonce with the key, uppercase hex | |
| `info` | | State, pins, Wi-Fi, `uid` of the tag, `other`: name of a tag of the wrong type on the reader (ISO 14443A), over USB also `key`. `scale`: scale is delivering readings, `weigh`: `zero`, `factor` (0 means not calibrated), `tared`, `overload` |
| `ping` | | |
| `read` | | `uid`, `block_size`, `mem` (hex), `unreadable` (blocks, returned as zeros) |
| `write` | `uid`, `blocks`: `[{"i":0,"d":"E1402801"}]` | `failed`: number of errors. The PC reads the tag again to verify. |
| `color` | `gain`: 0 to 3 for 1x, 4x, 16x, 60x, otherwise automatic | Raw values `r`, `g`, `b`, `c`, `gain`, `saturated` |
| `scale` | `action`: `tare` (zero the empty scale), `calibrate` with `grams` (known weight), `set` with `zero` and `factor` (restore an earlier calibration) | `zero`, `factor` (counts per gram), from 0.2.2 `change` (distance from zero) and `spread` (fluctuation, from 0.2.3 as standard deviation), both also on errors. Errors: `no_scale`, `scale_overload`, `not_tared`, `too_light`, `noisy`, `unstable` |
| `display` | `title`, `lines` (up to 3), `color` (#RRGGBB), `seconds`, optionally `live`: `{"empty":193,"note":"619 g übrig"}` shows the current weight in large digits, with the remaining weight after subtracting `empty` below it. `note` appears there while the scale is empty or `empty` is missing. Available if `weigh.live` in `info` is true (from 0.2.1) | |
| `wifi` | `ssid`, `password`, USB only | |
| `config` | `pins`, USB only, followed by a restart | |

## Events

- `{"event":"tag","uid":"E004..."}`, empty `uid`: tag removed
- `{"event":"button"}`: measuring button pressed
- `{"event":"status"}`: state changed, request `info` again
- `{"event":"weight","grams":812.5,"stable":true}`: total weight. Only sent after calibration, averaged over about two seconds, on every change of 1 g or more and otherwise every 15 seconds. From firmware 0.2.0.
- `{"event":"signal","change":724000,"spread":300}`: raw values of the zeroed but not yet calibrated scale, about twice per second. From firmware 0.2.2.
