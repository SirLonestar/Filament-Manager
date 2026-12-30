package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"filamentmanager/device"
	"filamentmanager/esp"
	"filamentmanager/station"
	"filamentmanager/tag"
)

// stationRuns keeps a new connection from starting before the old one has let go of the port.
var stationRuns sync.Mutex

func (a *App) runStation(ctx context.Context, o station.Options) {
	stationRuns.Lock()
	defer stationRuns.Unlock()
	a.station.Run(ctx, o)
}

func (a *App) stationState(s station.State) {
	// Over USB the station tells how to reach it in the network later.
	if s.Via == "usb" && s.Info != nil && s.Info.Key != "" {
		hosts := []string{station.Address(s.Info.Host, s.Info.Port)}
		if s.Info.Wifi.IP != "" {
			hosts = append(hosts, station.Address(s.Info.Wifi.IP, s.Info.Port))
		}
		if st := a.currentSettings(); st.StationKey != s.Info.Key || !slices.Equal(st.StationHosts, hosts) {
			err := a.updateSettings(func(st *Settings) { st.StationKey, st.StationHosts = s.Info.Key, hosts })
			if err != nil {
				log.Print(err)
			}
			// The running connection knows the old address, so the next one has to start anew.
			a.mu.Lock()
			a.stationMoved = true
			a.mu.Unlock()
		}
	}
	a.keepScale(s)
	a.mu.Lock()
	if a.stationScale && (!s.Connected || !s.Info.Scale) {
		a.scale, a.stationScale = nil, false
	}
	restart := !s.Connected && a.stationMoved
	if restart {
		a.stationMoved = false
	}
	a.mu.Unlock()
	if restart {
		go a.applySettings()
	}
	a.emit("status", nil)
}

// keepScale copies the calibration of the scale and gives it back after new firmware.
func (a *App) keepScale(s station.State) {
	if !s.Connected || s.Info.Weigh == nil {
		return
	}
	w, old := s.Info.Weigh, a.currentSettings().StationScale
	now := StationScale{Station: s.Info.Station, Zero: w.Zero, Factor: w.Factor}
	switch {
	case w.Tared && w.Factor != 0:
		if old == nil || *old != now {
			if err := a.updateSettings(func(st *Settings) { st.StationScale = &now }); err != nil {
				log.Print(err)
			}
		}
	case !w.Tared && old != nil && old.Station == s.Info.Station:
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := a.station.RestoreScale(ctx, old.Zero, old.Factor); err != nil {
				log.Print("Waage: ", err)
			}
		}()
	}
}

func (a *App) stationWeight(grams float64, stable bool) {
	a.setWeight(grams, stable)
	a.mu.Lock()
	a.stationScale = true
	a.mu.Unlock()
}

// onScale returns the weight that lies on the scale of the station.
func (a *App) onScale() (grams float64, stable, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.stationScale || a.scale == nil || time.Since(a.scale.At) > time.Minute {
		return 0, false, false
	}
	return a.scale.Grams, a.scale.Stable, true
}

func (a *App) stationTag(uid string) {
	a.emit("tag", map[string]string{"uid": uid})
	go a.showOnStation()
}

// showOnStation puts the spool that lies on the station on its display.
func (a *App) showOnStation() {
	s := a.station.State()
	if !s.Connected || !s.Info.Display || s.Info.UID == "" {
		return
	}
	sp, err := a.store.SpoolByUID(s.Info.UID)
	if err != nil {
		return
	}
	title, lines, color := "Neuer Tag", []string{"Bitte am PC", "eine Rolle anlegen"}, ""
	live := station.Live{}
	if sp != nil {
		title = fmt.Sprintf("Nr. %d  %s", sp.ID, sp.MaterialType)
		lines = []string{sp.Brand, sp.MaterialName}
		live = station.Live{Empty: sp.EmptySpool, Note: "Leergewicht fehlt"}
		if sp.Remaining != nil {
			rest := fmt.Sprintf("%.0f g übrig", math.Round(*sp.Remaining))
			lines = append(lines, rest)
			if sp.EmptySpool != nil {
				live.Note = rest
			}
		}
		lines = slices.DeleteFunc(lines, func(l string) bool { return l == "" })
		if len(sp.Color) >= 7 {
			color = sp.Color[:7]
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if w := s.Info.Weigh; w != nil && w.Live {
		if sp == nil {
			lines, live.Note = []string{"Rolle am PC anlegen"}, ""
		} else if sp.MaterialName != "" {
			lines = append([]string{sp.MaterialName}, slices.DeleteFunc(lines, func(l string) bool { return l == sp.MaterialName })...)
		}
		_ = a.station.ShowLive(ctx, title, lines, color, 3600, live)
		return
	}
	_ = a.station.Show(ctx, title, lines, color, 3600)
}

func (a *App) stationButton() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if sp := a.spoolOnScale(); sp != nil {
			a.weighOnStation(ctx, sp)
			return
		}
		if _, err := a.measureColor(ctx); err != nil {
			a.emit("problem", err.Error())
			_ = a.station.Show(ctx, "Keine Farbe", []string{"Hinweis steht am PC"}, "", 4)
		}
	}()
}

const minOnScale = 20 // g, less is an empty scale

// spoolOnScale returns the known spool that lies on the station, if the station can weigh it.
func (a *App) spoolOnScale() *Spool {
	s := a.station.State()
	grams, _, ok := a.onScale()
	if !ok || grams < minOnScale || !s.Connected || s.Info.UID == "" {
		return nil
	}
	sp, err := a.store.SpoolByUID(s.Info.UID)
	if err != nil {
		return nil
	}
	return sp
}

// weighOnStation stores the weight of the spool and writes it to the tag, all without the PC.
func (a *App) weighOnStation(ctx context.Context, sp *Spool) {
	fail := func(title string, err error) {
		a.emit("problem", err.Error())
		_ = a.station.Show(ctx, title, []string{"Hinweis steht am PC"}, "", 4)
	}
	grams, stable, ok := a.onScale()
	for start := time.Now(); ok && !stable && time.Since(start) < 7*time.Second; {
		time.Sleep(200 * time.Millisecond)
		grams, stable, ok = a.onScale()
	}
	if !ok || !stable {
		fail("Nicht gewogen", errors.New("Die Waage ist noch unruhig. Bitte kurz warten und noch einmal drücken"))
		return
	}
	net, err := netWeight(sp, grams)
	if err == nil {
		err = a.saveNet(sp, net, "Waage")
	}
	if err != nil {
		fail("Nicht gewogen", err)
		return
	}
	defer a.emit("changed", nil)
	lines := []string{fmt.Sprintf("%.0f g übrig", net), "Tag nicht geändert"}
	if a.reader() == tag.Reader(a.station) {
		a.tagMu.Lock()
		res, err := a.write(ctx, sp.ID, "", false, writeChoice{Keep: true})
		a.tagMu.Unlock()
		switch {
		case err != nil:
			a.emit("problem", "Gewicht gespeichert, aber der Tag wurde nicht geschrieben: "+err.Error())
		case res.Choose != nil:
			a.emit("problem", "Gewicht gespeichert. Der Tag ist zu klein für alle Angaben, bitte hier einmal „Tag neu schreiben“ wählen.")
		default:
			lines[1] = "Tag geschrieben"
		}
	}
	_ = a.station.Show(ctx, "Gewicht gespeichert", lines, "", 4)
	time.AfterFunc(4*time.Second, a.showOnStation)
}

// measureColor measures with the station and reports the color like a scan of the TD1S.
func (a *App) measureColor(ctx context.Context) (*device.Scan, error) {
	cal := a.currentSettings().StationColor
	if cal == nil {
		return nil, station.ErrNotCalibrated
	}
	raw, err := a.station.Measure(ctx, cal.Gain)
	if err != nil {
		return nil, err
	}
	color, err := cal.Color(raw)
	if err != nil {
		return nil, err
	}
	scan := device.Scan{Color: color, At: time.Now()}
	a.mu.Lock()
	a.lastScan = &scan
	a.mu.Unlock()
	a.emit("scan", scan)
	_ = a.station.Show(ctx, "Farbe gemessen", []string{color}, color, 5)
	time.AfterFunc(5*time.Second, a.showOnStation)
	return &scan, nil
}

func (a *App) calibrate(ctx context.Context, target string) error {
	var cal *station.Calibration
	if old := a.currentSettings().StationColor; old != nil {
		c := *old
		c.Samples = slices.Clone(old.Samples)
		cal = &c
	}
	if cal == nil && target != "white" {
		return station.ErrNotCalibrated
	}
	var raw station.Raw
	var err error
	if target == "white" {
		raw, err = a.station.MeasureWhite(ctx)
	} else {
		raw, err = a.station.Measure(ctx, cal.Gain)
	}
	if err != nil {
		return err
	}
	switch target {
	case "white":
		cal, err = station.SetWhite(raw)
	case "black":
		err = cal.SetBlack(raw)
	default:
		err = cal.AddSample(raw, strings.ToUpper(target))
	}
	if err != nil {
		return err
	}
	return a.updateSettings(func(st *Settings) { st.StationColor = cal })
}

// Replaced in tests.
var writeFirmware = station.WriteFirmware

// flash writes the firmware that comes with the program to the board at a port.
func (a *App) flash(port string) error {
	if port == "" {
		return errors.New("Bitte den Anschluss des Boards wählen")
	}
	a.mu.Lock()
	if a.flashing {
		a.mu.Unlock()
		return errors.New("Die Firmware wird gerade schon aufgespielt")
	}
	a.flashing = true
	a.mu.Unlock()
	a.applySettings() // lets go of the port
	stationRuns.Lock()
	stage, percent := esp.Stage(""), -1
	err := writeFirmware(port, func(s esp.Stage, n int) {
		if s != stage || n != percent {
			stage, percent = s, n
			a.emit("flash", map[string]any{"stage": s, "percent": n})
		}
	})
	stationRuns.Unlock()
	if err == nil {
		// So the program finds the station at once.
		err = a.updateSettings(func(st *Settings) { st.Station, st.StationPort = true, port })
	}
	a.mu.Lock()
	a.flashing = false
	a.mu.Unlock()
	a.applySettings()
	return err
}

func (a *App) stationRoutes(mux *http.ServeMux) {
	post := func(path string, fn func(r *http.Request) (any, error)) {
		mux.HandleFunc("POST /api/station/"+path, func(w http.ResponseWriter, r *http.Request) {
			v, err := fn(r)
			a.emit("status", nil)
			reply(w, v, err)
		})
	}
	mux.HandleFunc("GET /api/station/ports", func(w http.ResponseWriter, r *http.Request) {
		reply(w, station.Ports(), nil)
	})
	post("port", func(r *http.Request) (any, error) {
		var in struct {
			Port string `json:"port"`
		}
		if err := readJSON(r, &in); err != nil {
			return nil, err
		}
		err := a.updateSettings(func(st *Settings) { st.Station, st.StationPort = true, in.Port })
		if err == nil {
			a.applySettings()
		}
		return nil, err
	})
	post("flash", func(r *http.Request) (any, error) {
		var in struct {
			Port string `json:"port"`
		}
		if err := readJSON(r, &in); err != nil {
			return nil, err
		}
		return nil, a.flash(in.Port)
	})
	post("wifi", func(r *http.Request) (any, error) {
		var in struct {
			SSID     string `json:"ssid"`
			Password string `json:"password"`
		}
		if err := readJSON(r, &in); err != nil {
			return nil, err
		}
		if len(in.SSID) > 32 || len(in.Password) > 64 {
			return nil, errors.New("Der WLAN-Name oder das Passwort ist zu lang")
		}
		return nil, a.station.SetWifi(r.Context(), in.SSID, in.Password)
	})
	post("pins", func(r *http.Request) (any, error) {
		var in map[string]int
		if err := readJSON(r, &in); err != nil {
			return nil, err
		}
		return nil, a.station.SetPins(r.Context(), in)
	})
	post("color", func(r *http.Request) (any, error) { return a.measureColor(r.Context()) })
	// The page calls this again and again while the user looks for the best distance.
	mux.HandleFunc("POST /api/station/light", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Gain int `json:"gain"`
		}
		err := readJSON(r, &in)
		var raw station.Raw
		if err == nil {
			raw, err = a.station.Measure(r.Context(), min(3, max(0, in.Gain)))
		}
		reply(w, map[string]any{"light": raw.Light(), "gain": raw.Gain, "saturated": raw.Saturated}, err)
	})
	post("tare", func(r *http.Request) (any, error) { return nil, a.station.Tare(r.Context()) })
	post("scale", func(r *http.Request) (any, error) {
		var in struct {
			Grams float64 `json:"grams"` // the known weight that lies on the scale
		}
		if err := readJSON(r, &in); err != nil {
			return nil, err
		}
		if !(in.Grams >= 20 && in.Grams <= 100000) {
			return nil, errors.New("Bitte das bekannte Gewicht in Gramm eingeben, mindestens 20 g. Genauer wird es mit 500 g oder mehr")
		}
		return nil, a.station.CalibrateScale(r.Context(), in.Grams)
	})
	post("calibrate", func(r *http.Request) (any, error) {
		var in struct {
			Target string `json:"target"` // white, black or the known color as #RRGGBB
		}
		if err := readJSON(r, &in); err != nil {
			return nil, err
		}
		return nil, a.calibrate(r.Context(), in.Target)
	})
}
