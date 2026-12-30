package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"embed"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"filamentmanager/device"
	"filamentmanager/opt"
	"filamentmanager/slicer"
	"filamentmanager/station"
	"filamentmanager/tag"

	"github.com/google/uuid"
)

//go:embed web
var webFiles embed.FS

//go:embed LICENSE.md
var license []byte

var (
	colorPattern = regexp.MustCompile(`^#[0-9A-F]{6}([0-9A-F]{2})?$`)
	uidPattern   = regexp.MustCompile(`^E0[0-9A-F]{14}$`)
)

const (
	devicePort  = 8771
	maxUpload   = 512 << 20
	templateKey = "template"
)

// ScaleValue is the last weight that a scale reported.
type ScaleValue struct {
	Grams  float64   `json:"grams"`
	Stable bool      `json:"stable"`
	At     time.Time `json:"at"`
}

type App struct {
	store   *Store
	dataDir string
	quit    func()

	tagMu     sync.Mutex // one reader operation at a time
	simulator *tag.Simulator
	station   *station.Station

	mu            sync.Mutex
	settings      Settings
	scanner       device.Status
	lastScan      *device.Scan
	scale         *ScaleValue
	flashing      bool // the port of the station belongs to the firmware update
	stationScale  bool // the value above comes from the station
	listeners     map[chan string]bool
	stopScanner   context.CancelFunc
	stopStation   context.CancelFunc
	deviceServer  *http.Server
	networkError  string
	openInSystem  func(path string) error
	showInFolder  func(path string) error
	watchScanners bool
	windows       windowState
	program       string   // path of this program
	restartArgs   []string // for the start after an update
	release       *Release // nil when this version is the latest known one
	updating      bool
	stationMoved  bool // the address of the station changed since the connection started
}

func NewApp(store *Store, dataDir string) (*App, error) {
	st, err := store.Settings()
	if err != nil {
		return nil, err
	}
	a := &App{store: store, dataDir: dataDir, settings: st, simulator: tag.NewSimulator(), listeners: map[chan string]bool{}, quit: func() {}, openInSystem: openFile, showInFolder: showFile, watchScanners: true}
	a.station = station.New(station.Events{State: a.stationState, Tag: a.stationTag, Button: a.stationButton, Weight: a.stationWeight, Signal: func(change, spread float64) {
		a.emit("signal", map[string]float64{"change": change, "spread": spread})
	}})
	return a, nil
}

func (a *App) currentSettings() Settings {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.settings
}

// applySettings starts or stops what depends on the settings.
func (a *App) applySettings() {
	st := a.currentSettings()
	a.mu.Lock()
	if a.stopScanner != nil {
		a.stopScanner()
		a.stopScanner = nil
	}
	if st.Scanner && a.watchScanners {
		ctx, cancel := context.WithCancel(context.Background())
		a.stopScanner = cancel
		go device.WatchTD1S(ctx, st.ScannerPort, func(s device.Scan) {
			a.mu.Lock()
			a.lastScan = &s
			a.mu.Unlock()
			a.emit("scan", s)
		}, func(s device.Status) {
			a.mu.Lock()
			a.scanner = s
			a.mu.Unlock()
			a.emit("status", nil)
		})
	}
	if a.stopStation != nil {
		a.stopStation()
		a.stopStation = nil
	}
	if st.Station && a.watchScanners && !a.flashing {
		ctx, cancel := context.WithCancel(context.Background())
		a.stopStation = cancel
		go a.runStation(ctx, station.Options{Port: st.StationPort, Hosts: st.StationHosts, Key: st.StationKey})
	}
	a.mu.Unlock()
	a.applyNetwork(st.Network)
}

// applyNetwork opens a second port for devices. It serves the device interface only.
func (a *App) applyNetwork(enabled bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.networkError = ""
	if !enabled {
		if a.deviceServer != nil {
			a.deviceServer.Close()
			a.deviceServer = nil
		}
		return
	}
	if a.deviceServer != nil {
		return
	}
	l, err := net.Listen("tcp", ":"+strconv.Itoa(devicePort))
	if err != nil {
		a.networkError = fmt.Sprintf("Port %d ist belegt", devicePort)
		return
	}
	mux := http.NewServeMux()
	a.deviceRoutes(mux, a.requireToken)
	a.deviceServer = &http.Server{Handler: mux, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second}
	go a.deviceServer.Serve(l)
}

func (a *App) emit(event string, data any) {
	if event == "changed" {
		go a.showOnStation()
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return
	}
	msg := "event: " + event + "\ndata: " + string(raw) + "\n\n"
	a.mu.Lock()
	defer a.mu.Unlock()
	for c := range a.listeners {
		select {
		case c <- msg:
		default: // a page that does not read loads the state again after its reconnect
		}
	}
}

type apiError struct {
	Status  int    `json:"-"`
	Message string `json:"error"`
	Code    string `json:"code,omitempty"`
}

func (e *apiError) Error() string { return e.Message }

func reply(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err != nil {
		e := &apiError{Status: http.StatusBadRequest, Message: err.Error()}
		errors.As(err, &e)
		if errors.Is(err, errNotFound) {
			e.Status = http.StatusNotFound
		}
		w.WriteHeader(e.Status)
		v = e
	}
	if v == nil {
		v = map[string]bool{"ok": true}
	}
	json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, v any) error {
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v); err != nil {
		return errors.New("ungültige Anfrage")
	}
	return nil
}

func pathInt(r *http.Request, name string) int64 {
	n, _ := strconv.ParseInt(r.PathValue(name), 10, 64)
	return n
}

// Handler serves the user interface to this computer only.
func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	files, _ := fs.Sub(webFiles, "web")
	mux.Handle("GET /", http.FileServerFS(files))
	mux.HandleFunc("GET /license.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write(license)
	})
	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.windows.asked = time.Now()
		a.mu.Unlock()
		reply(w, map[string]string{"app": "filamentmanager", "version": version}, nil)
	})
	mux.HandleFunc("GET /api/state", a.getState)
	mux.HandleFunc("GET /api/events", a.events)
	mux.HandleFunc("POST /api/spools", a.saveSpool)
	mux.HandleFunc("DELETE /api/spools/{id}", func(w http.ResponseWriter, r *http.Request) {
		err := a.store.Delete(pathInt(r, "id"))
		a.emit("changed", nil)
		reply(w, nil, err)
	})
	mux.HandleFunc("GET /api/spools/{id}/weights", func(w http.ResponseWriter, r *http.Request) {
		list, err := a.store.Weights(pathInt(r, "id"))
		reply(w, list, err)
	})
	mux.HandleFunc("POST /api/spools/{id}/weight", a.weigh)
	mux.HandleFunc("GET /api/readers", func(w http.ResponseWriter, r *http.Request) {
		reply(w, append([]string{}, tag.PCSCReaders()...), nil)
	})
	mux.HandleFunc("POST /api/tag/read", a.readTag)
	mux.HandleFunc("POST /api/tag/write", a.writeTag)
	mux.HandleFunc("POST /api/tag/erase", a.eraseTag)
	mux.HandleFunc("POST /api/tag/simulate", func(w http.ResponseWriter, r *http.Request) {
		size := 320
		if r.URL.Query().Get("size") == "112" {
			size = 112
		}
		a.simulator.NewTag(fmt.Sprintf("E00401%010X", time.Now().UnixMilli()&0xFFFFFFFFFF), size)
		reply(w, nil, nil)
	})
	mux.HandleFunc("PUT /api/tools/{n}", a.setTool)
	mux.HandleFunc("GET /api/slicer/plan", a.slicerPlan)
	mux.HandleFunc("POST /api/slicer/apply", a.slicerApply)
	mux.HandleFunc("POST /api/slicer/colors", a.slicerColors)
	mux.HandleFunc("POST /api/slicer/template", a.slicerTemplate)
	mux.HandleFunc("POST /api/slicer/open", a.slicerOpen)
	mux.HandleFunc("PUT /api/settings", a.saveSettings)
	mux.HandleFunc("GET /api/export.csv", a.export)
	mux.HandleFunc("POST /api/closing", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.windows.closed = time.Now()
		a.mu.Unlock()
		reply(w, nil, nil)
	})
	mux.HandleFunc("POST /api/quit", func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, nil)
		go func() { time.Sleep(200 * time.Millisecond); a.quit() }()
	})
	a.reelRoutes(mux)
	a.printRoutes(mux)
	a.stationRoutes(mux)
	a.updateRoutes(mux)
	a.deviceRoutes(mux, func(h http.HandlerFunc) http.HandlerFunc { return h })
	return localOnly(a.trackRequests(mux))
}

// localOnly keeps web pages from other sites away from the interface, which can start programs.
func localOnly(next http.Handler) http.Handler {
	isLocal := func(host string) bool {
		name := host
		if h, _, err := net.SplitHostPort(host); err == nil {
			name = h
		}
		return name == "127.0.0.1" || name == "localhost"
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLocal(r.Host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			if u, err := url.Parse(origin); err != nil || u.Host != r.Host {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		} else if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" && r.URL.Path != "/" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (a *App) requireToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		want := a.currentSettings().DeviceToken
		if want == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Device-Token")), []byte(want)) != 1 {
			reply(w, nil, &apiError{Status: http.StatusUnauthorized, Message: "Geräteschlüssel fehlt oder ist falsch"})
			return
		}
		next(w, r)
	}
}

// deviceRoutes is the interface for the scale and the spool holders with their RFID readers.
func (a *App) deviceRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("POST /api/device/scale", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Grams  *float64 `json:"grams"`
			Stable *bool    `json:"stable"`
		}
		if err := readJSON(r, &in); err != nil {
			reply(w, nil, err)
			return
		}
		if in.Grams == nil || math.Abs(*in.Grams) > 100000 {
			reply(w, nil, errors.New("grams fehlt oder ist ungültig"))
			return
		}
		a.setWeight(*in.Grams, in.Stable == nil || *in.Stable)
		reply(w, nil, nil)
	}))
	mux.HandleFunc("POST /api/device/tools/{n}", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			UID string `json:"uid"` // empty when the holder is empty
		}
		n := int(pathInt(r, "n"))
		if err := readJSON(r, &in); err != nil {
			reply(w, nil, err)
			return
		}
		sp, err := a.toolFromReader(n, in.UID)
		reply(w, map[string]any{"ok": err == nil, "spool": sp}, err)
	}))
}

func (a *App) setWeight(grams float64, stable bool) {
	v := ScaleValue{Grams: grams, Stable: stable, At: time.Now()}
	a.mu.Lock()
	a.scale, a.stationScale = &v, false
	a.mu.Unlock()
	a.emit("scale", v)
}

func (a *App) toolFromReader(n int, uid string) (*Spool, error) {
	if n < 1 || n > a.currentSettings().ToolCount {
		return nil, errors.New("diesen Druckkopf gibt es nicht")
	}
	uid = strings.ToUpper(strings.NewReplacer(":", "", " ", "", "-", "").Replace(uid))
	if len(uid) == 16 && strings.HasSuffix(uid, "E0") && !strings.HasPrefix(uid, "E0") {
		// Many readers report the least significant byte first.
		var b strings.Builder
		for i := 14; i >= 0; i -= 2 {
			b.WriteString(uid[i : i+2])
		}
		uid = b.String()
	}
	t := Tool{Index: n, Source: "reader"}
	var sp *Spool
	if uid != "" {
		if !uidPattern.MatchString(uid) {
			return nil, errors.New("ungültige UID, erwartet werden 16 Hex-Zeichen mit E0 am Anfang")
		}
		var err error
		if sp, err = a.store.SpoolByUID(uid); err != nil {
			return nil, err
		}
		if t.UID = uid; sp != nil {
			t.SpoolID = sp.ID
		}
	}
	err := a.store.SetTool(t)
	a.emit("changed", nil)
	return sp, err
}

func (a *App) getState(w http.ResponseWriter, r *http.Request) {
	st := a.currentSettings()
	spools, err := a.store.Spools()
	if err != nil {
		reply(w, nil, err)
		return
	}
	tools, err := a.store.Tools(st.ToolCount)
	if err != nil {
		reply(w, nil, err)
		return
	}
	reels, err := a.store.Reels()
	if err != nil {
		reply(w, nil, err)
		return
	}
	prints, err := a.printState()
	if err != nil {
		reply(w, nil, err)
		return
	}
	stationState := a.station.State()
	a.mu.Lock()
	defer a.mu.Unlock()
	reply(w, map[string]any{
		"station": stationState, "reels": reels, "prints": prints,
		"version": version, "firmware": station.FirmwareVersion, "spools": spools, "tools": tools, "settings": st, "materials": opt.Materials,
		"scanner": a.scanner, "last_scan": a.lastScan, "scale": a.scale,
		"network_error": a.networkError, "addresses": lanAddresses(), "data_dir": a.dataDir, "release": a.release,
	}, nil)
}

func lanAddresses() []string {
	list := []string{}
	addrs, _ := net.InterfaceAddrs()
	for _, x := range addrs {
		if n, ok := x.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() {
			list = append(list, fmt.Sprintf("http://%s:%d", n.IP, devicePort))
		}
	}
	return list
}

func (a *App) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return
	}
	c := make(chan string, 32)
	a.mu.Lock()
	a.listeners[c] = true
	a.windows.seen = true
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.listeners, c)
		a.windows.gone = time.Now()
		a.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	io.WriteString(w, "retry: 2000\n\n")
	flusher.Flush()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-c:
			io.WriteString(w, msg)
		case <-ping.C:
			io.WriteString(w, ": ping\n\n")
		}
		flusher.Flush()
	}
}

func (a *App) saveSpool(w http.ResponseWriter, r *http.Request) {
	sp := &Spool{}
	if err := readJSON(r, sp); err != nil {
		reply(w, nil, err)
		return
	}
	if err := sp.validate(); err != nil {
		reply(w, nil, err)
		return
	}
	sp.UID = strings.ToUpper(sp.UID)
	if sp.UID != "" && !uidPattern.MatchString(sp.UID) {
		reply(w, nil, errors.New("ungültige Tag-UID"))
		return
	}
	if sp.Remaining == nil {
		sp.Remaining = sp.Full()
	}
	if sp.UID != "" && sp.ID != 0 {
		old, err := a.store.Spool(sp.ID)
		if err != nil {
			reply(w, nil, err)
			return
		}
		before, _ := json.Marshal(old.TagData())
		after, _ := json.Marshal(sp.TagData())
		sp.TagOutdated = old.TagOutdated || string(before) != string(after)
	}
	err := a.store.Save(sp, "Hand")
	a.emit("changed", nil)
	reply(w, sp, err)
}

// weigh sets the remaining weight from a net weight or from the weight with the spool.
func (a *App) weigh(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Gross  *float64 `json:"gross"`
		Net    *float64 `json:"net"`
		Empty  *float64 `json:"empty_spool"` // also stored for the spool
		Source string   `json:"source"`
	}
	sp, err := a.store.Spool(pathInt(r, "id"))
	if err == nil {
		err = readJSON(r, &in)
	}
	if err == nil && in.Empty != nil {
		sp.EmptySpool = in.Empty
		err = checkReelWeight(*in.Empty)
	}
	if err != nil {
		reply(w, nil, err)
		return
	}
	var net float64
	switch {
	case in.Net != nil:
		net = *in.Net
	case in.Gross != nil:
		net, err = netWeight(sp, *in.Gross)
	default:
		err = errors.New("Gewicht fehlt")
	}
	if err == nil && (net < 0 || net > 100000) {
		err = errors.New("ungültiges Gewicht")
	}
	if err != nil {
		reply(w, nil, err)
		return
	}
	source := "Hand"
	if in.Source == "scale" {
		source = "Waage"
	}
	err = a.saveNet(sp, net, source)
	go a.showOnStation()
	a.emit("changed", nil)
	reply(w, sp, err)
}

// netWeight takes the empty spool off a weight.
func netWeight(sp *Spool, gross float64) (float64, error) {
	if sp.EmptySpool == nil {
		return 0, &apiError{Status: 400, Code: "no_empty_weight", Message: "Für diese Rolle fehlt das Leergewicht der Spule"}
	}
	net := gross - *sp.EmptySpool
	if net < -20 {
		return 0, errors.New("Das Gewicht liegt unter dem Leergewicht der Spule. Liegt die Rolle auf der Waage?")
	}
	return max(0, net), nil
}

func (a *App) saveNet(sp *Spool, net float64, source string) error {
	net = math.Round(net*10) / 10
	sp.Remaining = &net
	sp.TagOutdated = sp.UID != ""
	return a.store.Save(sp, source)
}

// stationReads tells whether tags are read and written on the station instead of the reader that is set.
func stationReads(st Settings, s station.State) bool {
	return (st.StationTags || st.Reader == "none") && st.Reader != "simulator" && s.Connected && s.Info.NFC
}

func (a *App) reader() tag.Reader {
	st := a.currentSettings()
	if stationReads(st, a.station.State()) {
		return a.station
	}
	switch st.Reader {
	case "none":
		return a.station // it says itself what is missing
	case "proxmark":
		return &tag.Proxmark{Client: st.ProxmarkClient, Port: st.ProxmarkPort}
	case "simulator":
		return a.simulator
	}
	return &tag.PCSC{Reader: st.PCSCReader}
}

type tagResult struct {
	UID         string    `json:"uid"`
	Size        int       `json:"size"`
	OpenPrint   bool      `json:"openprinttag"`
	Empty       bool      `json:"empty"`
	Problem     string    `json:"problem,omitempty"`
	Data        *opt.Data `json:"data,omitempty"`
	Remaining   *float64  `json:"remaining,omitempty"`
	Spool       *Spool    `json:"spool,omitempty"`
	Dropped     []string  `json:"dropped,omitempty"`
	Choose      *opt.Plan `json:"choose,omitempty"` // nothing is written yet, the user has to choose what goes on the tag
	LockedCount int       `json:"locked_blocks,omitempty"`
}

func (a *App) describe(img *tag.Image) (*tagResult, error) {
	res := &tagResult{UID: img.UID, Size: len(img.Mem), LockedCount: len(img.Locked)}
	res.Empty = len(bytes.Trim(img.Mem[:opt.UserSize(img.UID, len(img.Mem))], "\x00")) == 0
	d, err := opt.Decode(img.Mem)
	switch {
	case err == nil:
		res.OpenPrint, res.Data = true, d
		full := d.FullWeight
		if full == nil {
			full = d.NominalWeight
		}
		if full != nil {
			left := *full
			if d.ConsumedWeight != nil {
				left = max(0, math.Round((left-*d.ConsumedWeight)*10)/10)
			}
			res.Remaining = &left
		}
	case !errors.Is(err, opt.ErrNotOpenPrintTag):
		res.Problem = err.Error()
	}
	res.Spool, err = a.store.SpoolByUID(img.UID)
	return res, err
}

func (a *App) readTag(w http.ResponseWriter, r *http.Request) {
	a.tagMu.Lock()
	defer a.tagMu.Unlock()
	img, err := a.reader().Read(r.Context())
	if err != nil {
		reply(w, nil, err)
		return
	}
	res, err := a.describe(img)
	reply(w, res, err)
}

func (a *App) writeTag(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SpoolID int64  `json:"spool_id"`
		UID     string `json:"uid"`     // the tag that the user confirmed to overwrite
		Replace bool   `json:"replace"` // format the tag again and drop all data on it
		writeChoice
	}
	if err := readJSON(r, &in); err != nil {
		reply(w, nil, err)
		return
	}
	a.tagMu.Lock()
	defer a.tagMu.Unlock()
	// Closing the page must not stop a write that has begun.
	res, err := a.write(context.WithoutCancel(r.Context()), in.SpoolID, in.UID, in.Replace, in.writeChoice)
	go a.showOnStation()
	a.emit("changed", nil)
	reply(w, res, err)
}

// writeChoice matters only for a tag that is too small for everything.
type writeChoice struct {
	Fields []string `json:"fields"` // what the user chose, null when they have not been asked
	Keep   bool     `json:"keep"`   // write the entries that are on the tag again without asking
}

func (a *App) write(ctx context.Context, spoolID int64, confirmed string, replace bool, choice writeChoice) (*tagResult, error) {
	sp, err := a.store.Spool(spoolID)
	if err != nil {
		return nil, err
	}
	if sp.MaterialType == "" {
		return nil, errors.New("Bitte zuerst ein Material eintragen")
	}
	reader := a.reader()
	img, err := reader.Read(ctx)
	if err != nil {
		return nil, err
	}
	before, err := a.describe(img)
	if err != nil {
		return nil, err
	}
	if confirmed != img.UID {
		if before.Spool != nil && before.Spool.ID != sp.ID {
			return nil, &apiError{Status: http.StatusConflict, Code: img.UID, Message: fmt.Sprintf("Dieser Tag gehört schon zu Rolle %d (%s).", before.Spool.ID, before.Spool.Label())}
		}
		if before.Spool == nil && (before.OpenPrint || before.Problem != "") {
			return nil, &apiError{Status: http.StatusConflict, Code: img.UID, Message: "Auf diesem Tag stehen schon Daten, er ist hier aber noch keiner Rolle zugeordnet."}
		}
		if sp.UID != "" && sp.UID != img.UID {
			return nil, &apiError{Status: http.StatusConflict, Code: img.UID, Message: "Diese Rolle hat schon einen anderen Tag."}
		}
	}
	data := sp.TagData()
	// A tag that changes to another spool gets a new identity.
	reused := before.Spool != nil && before.Spool.ID != sp.ID
	if before.OpenPrint && !replace && !reused {
		if data.InstanceUUID = before.Data.InstanceUUID; data.InstanceUUID == "" {
			data.InstanceUUID = sp.InstanceUUID
		}
	} else if data.InstanceUUID == "" || sp.UID != img.UID {
		data.InstanceUUID = uuid.NewString()
	}
	base, own := img.Mem, before.OpenPrint && !replace && !reused
	if !own {
		if base, err = opt.Blank(opt.UsableSize(img.UID, len(img.Mem)), img.BlockSize); err != nil {
			return nil, err
		}
	}
	// Only the tag of this spool shows an earlier choice of the user.
	own = own && before.Spool != nil
	plan, err := opt.NewPlan(base, data, own)
	if err != nil {
		return nil, err
	}
	if !plan.Complete() && !(choice.Keep && own) && (choice.Fields == nil || !plan.Select(choice.Fields)) {
		before.Choose = plan
		return before, nil
	}
	target, err := opt.Update(base, data, plan)
	if err != nil {
		return nil, err
	}
	written, err := tag.Write(ctx, reader, img, target)
	if err != nil {
		return nil, err
	}
	sp.UID, sp.TagOutdated, sp.InstanceUUID = img.UID, false, data.InstanceUUID
	if err := a.store.Save(sp, "Hand"); err != nil {
		return nil, err
	}
	res, err := a.describe(written)
	if res != nil {
		res.Dropped = plan.Missing
		if choice.Fields == nil {
			res.Dropped = append(plan.Omitted(), plan.Missing...)
		}
	}
	return res, err
}

// eraseTag clears the tag that the user confirmed. Its spool stays, but without a tag.
func (a *App) eraseTag(w http.ResponseWriter, r *http.Request) {
	var in struct {
		UID string `json:"uid"`
	}
	if err := readJSON(r, &in); err != nil {
		reply(w, nil, err)
		return
	}
	a.tagMu.Lock()
	defer a.tagMu.Unlock()
	res, err := a.erase(context.WithoutCancel(r.Context()), in.UID)
	go a.showOnStation()
	a.emit("changed", nil)
	reply(w, res, err)
}

func (a *App) erase(ctx context.Context, uid string) (*tagResult, error) {
	reader := a.reader()
	img, err := reader.Read(ctx)
	if err != nil {
		return nil, err
	}
	if img.UID != uid {
		return nil, errors.New("Jetzt liegt ein anderer Tag auf dem Reader. Es wurde nichts gelöscht")
	}
	written, err := tag.Write(ctx, reader, img, make([]byte, opt.UserSize(img.UID, len(img.Mem))))
	if err != nil {
		return nil, err
	}
	sp, err := a.store.SpoolByUID(uid)
	if err != nil {
		return nil, err
	}
	if sp != nil {
		sp.UID, sp.TagOutdated = "", false
		if err := a.store.Save(sp, "Hand"); err != nil {
			return nil, err
		}
	}
	return a.describe(written)
}

func (a *App) setTool(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SpoolID int64 `json:"spool_id"`
	}
	n := int(pathInt(r, "n"))
	err := readJSON(r, &in)
	if err == nil && (n < 1 || n > a.currentSettings().ToolCount) {
		err = errors.New("diesen Druckkopf gibt es nicht")
	}
	if err == nil && in.SpoolID != 0 {
		_, err = a.store.Spool(in.SpoolID)
	}
	if err == nil {
		err = a.store.SetTool(Tool{Index: n, SpoolID: in.SpoolID, Source: "manual"})
	}
	a.emit("changed", nil)
	reply(w, nil, err)
}

// loaded returns the spool of every tool, nil for an empty one.
func (a *App) loaded() ([]*Spool, error) {
	tools, err := a.store.Tools(a.currentSettings().ToolCount)
	if err != nil {
		return nil, err
	}
	list := make([]*Spool, len(tools))
	for i, t := range tools {
		if t.SpoolID != 0 {
			if list[i], err = a.store.Spool(t.SpoolID); err != nil && !errors.Is(err, errNotFound) {
				return nil, err
			}
		}
	}
	return list, nil
}

func (a *App) live() *slicer.Live {
	st := a.currentSettings()
	return &slicer.Live{URL: st.SlicerURL, Key: st.SlicerKey}
}

type planSlot struct {
	Slot     int             `json:"slot"`
	SpoolID  int64           `json:"spool_id"`
	Current  string          `json:"current"`
	Proposed string          `json:"proposed"`
	Presets  []slicer.Preset `json:"presets"`
}

func (a *App) slicerPlan(w http.ResponseWriter, r *http.Request) {
	spools, err := a.loaded()
	if err != nil {
		reply(w, nil, err)
		return
	}
	live := a.live()
	state, err := live.State(r.Context())
	if err != nil {
		reply(w, nil, err)
		return
	}
	slots := []planSlot{}
	for i, sp := range spools {
		if sp == nil || i >= len(state.Materials) {
			continue
		}
		presets, err := live.Presets(r.Context(), i)
		if err != nil {
			reply(w, nil, err)
			return
		}
		s := planSlot{Slot: i, SpoolID: sp.ID, Current: state.Materials[i], Presets: presets}
		if p := slicer.Match(presets, sp.SlicerPreset, sp.Brand, sp.MaterialType, sp.MaterialName); p != nil {
			s.Proposed = p.ID
		}
		slots = append(slots, s)
	}
	reply(w, map[string]any{"version": state.Version, "printer": state.Printer, "slot_count": len(state.Materials), "slots": slots}, nil)
}

func (a *App) slicerApply(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Slots []struct {
			Slot    int    `json:"slot"`
			SpoolID int64  `json:"spool_id"`
			ID      string `json:"id"`
			Name    string `json:"name"`
		} `json:"slots"`
	}
	if err := readJSON(r, &in); err != nil {
		reply(w, nil, err)
		return
	}
	type result struct {
		Slot  int    `json:"slot"`
		Error string `json:"error,omitempty"`
	}
	results := []result{}
	live := a.live()
	for _, s := range in.Slots {
		res := result{Slot: s.Slot}
		if err := live.Select(r.Context(), s.Slot, s.ID); err != nil {
			res.Error = err.Error()
		} else if sp, err := a.store.Spool(s.SpoolID); err == nil && sp.SlicerPreset != s.Name {
			sp.SlicerPreset = s.Name
			if err := a.store.Save(sp, "Hand"); err != nil {
				log.Print(err)
			}
		}
		results = append(results, res)
	}
	a.emit("changed", nil)
	reply(w, results, nil)
}

func (a *App) toolColors() ([]string, error) {
	spools, err := a.loaded()
	if err != nil {
		return nil, err
	}
	colors := make([]string, len(spools))
	any := false
	for i, sp := range spools {
		if sp != nil && len(sp.Color) >= 7 {
			colors[i], any = sp.Color[:7], true
		}
	}
	if !any {
		return nil, errors.New("Noch ist keinem Druckkopf eine Rolle mit Farbe zugeordnet")
	}
	return colors, nil
}

// slicerColors returns the uploaded project with the colors of the loaded spools.
func (a *App) slicerColors(w http.ResponseWriter, r *http.Request) {
	colors, err := a.toolColors()
	if err != nil {
		reply(w, nil, err)
		return
	}
	file, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxUpload))
	if err != nil {
		reply(w, nil, errors.New("Die Datei ist zu groß"))
		return
	}
	out, _, err := slicer.SetColors(file, colors)
	if err != nil {
		reply(w, nil, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write(out)
}

func (a *App) slicerTemplate(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(r.URL.Query().Get("name"))
	file, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxUpload))
	if err == nil && !strings.EqualFold(filepath.Ext(name), ".3mf") {
		err = errors.New("Als Vorlage dient ein in PrusaSlicer gespeichertes Projekt (.3mf)")
	}
	if err == nil {
		_, _, err = slicer.SetColors(file, nil)
	}
	if err == nil {
		err = a.store.PutFile(templateKey, file)
	}
	if err == nil {
		err = a.updateSettings(func(st *Settings) { st.TemplateName = name })
	}
	a.emit("changed", nil)
	reply(w, nil, err)
}

// slicerOpen opens a new project with the colors of the tools in PrusaSlicer. The body is a model
// that is loaded into the project, or empty.
func (a *App) slicerOpen(w http.ResponseWriter, r *http.Request) {
	result, err := a.openProject(r, filepath.Base(r.URL.Query().Get("name")))
	reply(w, result, err)
}

// How the project got to PrusaSlicer.
type openResult struct {
	Mode string `json:"mode"` // "loaded" by the MCP server, "opened" with its program, "folder" shown for dragging
	Name string `json:"name"`
}

func (a *App) openProject(r *http.Request, name string) (*openResult, error) {
	colors, err := a.toolColors()
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, maxUpload))
	if err != nil {
		return nil, errors.New("Die Datei ist zu groß")
	}
	ext := filepath.Ext(name)
	title := strings.TrimSuffix(name, ext)
	if len(data) == 0 {
		title = "Projekt"
	} else if !slices.Contains([]string{".stl", ".obj", ".step", ".stp", ".3mf"}, strings.ToLower(ext)) {
		return nil, errors.New("Möglich sind Modelle als STL, OBJ, STEP oder 3MF")
	}
	dir := filepath.Join(a.dataDir, "projekte")
	if err := os.MkdirAll(filepath.Join(dir, "modelle"), 0o755); err != nil {
		return nil, err
	}
	stamp := time.Now().Format("2006-01-02 15-04-05")
	path := filepath.Join(dir, title+" "+stamp+".3mf")

	live := a.live()
	if _, err := live.State(r.Context()); err == nil {
		var models []string
		if len(data) > 0 {
			model := filepath.Join(dir, "modelle", title+" "+stamp+ext)
			if err := os.WriteFile(model, data, 0o644); err != nil {
				return nil, err
			}
			models = []string{model}
		}
		return &openResult{Mode: "loaded", Name: title}, live.NewProject(r.Context(), path, colors, models...)
	} else if !errors.Is(err, slicer.ErrNotReachable) {
		return nil, err
	}

	project, err := a.store.File(templateKey)
	if err != nil {
		return nil, errors.New("PrusaSlicer ist nicht direkt erreichbar. Wähle entweder einmal eine Vorlage aus oder schalte in PrusaSlicer 3.0 (ab beta1) den MCP-Server ein")
	}
	if len(data) > 0 {
		if !strings.EqualFold(ext, ".stl") {
			return nil, errors.New("Ohne MCP-Server geht das nur mit STL-Dateien")
		}
		if project, err = slicer.SetModel(project, data, title); err != nil {
			return nil, err
		}
	}
	project, _, err = slicer.SetColors(project, colors)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, project, 0o644); err != nil {
		return nil, err
	}
	if slicer.IsProject3(project) {
		return &openResult{Mode: "folder", Name: filepath.Base(path)}, a.showInFolder(path)
	}
	return &openResult{Mode: "opened", Name: filepath.Base(path)}, a.openInSystem(path)
}

func (a *App) updateSettings(change func(*Settings)) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.settings
	change(&st)
	if err := a.store.SaveSettings(st); err != nil {
		return err
	}
	a.settings = st
	return nil
}

func (a *App) saveSettings(w http.ResponseWriter, r *http.Request) {
	var in Settings
	if err := readJSON(r, &in); err != nil {
		reply(w, nil, err)
		return
	}
	in.ProxmarkClient = strings.Trim(strings.TrimSpace(in.ProxmarkClient), `"`)
	err := in.check()
	if err == nil {
		err = a.updateSettings(func(st *Settings) {
			in.DeviceToken, in.TemplateName = st.DeviceToken, st.TemplateName
			in.StationHosts, in.StationKey, in.StationColor, in.StationScale = st.StationHosts, st.StationKey, st.StationColor, st.StationScale
			*st = in
		})
	}
	if err == nil {
		a.applySettings()
	}
	a.emit("changed", nil)
	reply(w, nil, err)
}

func (st *Settings) check() error {
	if st.ToolCount < 1 || st.ToolCount > maxTools {
		return fmt.Errorf("Anzahl der Druckköpfe: 1 bis %d", maxTools)
	}
	if st.Theme != "" && st.Theme != "light" && st.Theme != "dark" {
		return errors.New("unbekannte Darstellung")
	}
	if st.Reader != "none" && st.Reader != "proxmark" && st.Reader != "pcsc" && st.Reader != "simulator" {
		return errors.New("unbekannter Reader")
	}
	if st.ProxmarkClient != "" {
		if info, err := os.Stat(st.ProxmarkClient); err != nil || info.IsDir() {
			return errors.New("Unter dem Pfad des Proxmark3-Programms liegt keine Datei. Gebraucht wird der volle Pfad zu proxmark3.exe")
		}
	}
	u, err := url.Parse(st.SlicerURL)
	if err != nil || u.Scheme != "http" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") {
		return errors.New("Die Adresse von PrusaSlicer muss mit http://127.0.0.1 beginnen")
	}
	return nil
}

func (a *App) export(w http.ResponseWriter, r *http.Request) {
	spools, err := a.store.Spools()
	if err != nil {
		reply(w, nil, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="filamente.csv"`)
	io.WriteString(w, "\uFEFF")
	c := csv.NewWriter(w)
	c.Comma = ';'
	c.Write([]string{"Nr", "Hersteller", "Material", "Bezeichnung", "Farbe", "TD", "Rest g", "Voll g", "Leergewicht g", "Lagerort", "Tag-UID", "Archiviert", "Notizen"})
	n := func(v *float64) string {
		if v == nil {
			return ""
		}
		return strings.Replace(strconv.FormatFloat(*v, 'f', -1, 64), ".", ",", 1)
	}
	text := func(s string) string { // keeps a spreadsheet from running a cell as formula
		if s != "" && strings.ContainsRune("=+-@", rune(s[0])) {
			return "'" + s
		}
		return s
	}
	for _, s := range spools {
		archived := ""
		if s.Archived {
			archived = "ja"
		}
		c.Write([]string{strconv.FormatInt(s.ID, 10), text(s.Brand), s.MaterialType, text(s.MaterialName), s.Color, n(s.TD), n(s.Remaining), n(s.Full()), n(s.EmptySpool), text(s.Location), s.UID, archived, text(s.Notes)})
	}
	c.Flush()
}
