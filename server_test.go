package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filamentmanager/esp"
	"filamentmanager/station"
)

type client struct {
	t   *testing.T
	app *App
	srv *httptest.Server
}

func start(t *testing.T) *client {
	dir := t.TempDir()
	store, err := OpenStore(filepath.Join(dir, "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(store, dir)
	if err != nil {
		t.Fatal(err)
	}
	app.watchScanners = false
	app.settings.Reader, app.settings.ToolCount = "simulator", 8
	srv := httptest.NewServer(app.Handler())
	t.Cleanup(func() { srv.Close(); store.Close() })
	return &client{t, app, srv}
}

func (c *client) call(status int, method, path, body string) map[string]any {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.srv.URL+path, strings.NewReader(body))
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer r.Body.Close()
	raw, _ := io.ReadAll(r.Body)
	if r.StatusCode != status {
		c.t.Fatalf("%s %s: %d %s", method, path, r.StatusCode, raw)
	}
	var v map[string]any
	json.Unmarshal(raw, &v)
	return v
}

const petg = `{"material_type":"PETG","brand":"Prusament","color":"#12ab34","nominal_weight":1000,"empty_spool":200%s}`

func TestLifeOfASpool(t *testing.T) {
	c := start(t)
	sp := c.call(200, "POST", "/api/spools", fmt.Sprintf(petg, ""))
	if sp["remaining"] != 1000.0 || sp["color"] != "#12AB34" {
		t.Fatal(sp)
	}
	w := c.call(200, "POST", "/api/tag/write", `{"spool_id":1}`)
	if w["openprinttag"] != true || w["uid"] != "E004010000000001" {
		t.Fatal(w)
	}
	sp = c.call(200, "POST", "/api/spools/1/weight", `{"gross":950.5,"source":"scale"}`)
	if sp["remaining"] != 750.5 || sp["tag_outdated"] != true {
		t.Fatal(sp)
	}
	c.call(200, "POST", "/api/tag/write", `{"spool_id":1}`)
	r := c.call(200, "POST", "/api/tag/read", "")
	if r["remaining"] != 750.5 || r["spool"].(map[string]any)["tag_outdated"] != false {
		t.Fatal(r)
	}
	id := r["data"].(map[string]any)["instance_uuid"]

	// Another spool may take the tag only after a confirmation, and it gets a new identity.
	c.call(200, "POST", "/api/spools", `{"material_type":"PLA","nominal_weight":750}`)
	if e := c.call(409, "POST", "/api/tag/write", `{"spool_id":2}`); e["code"] != "E004010000000001" {
		t.Fatal(e)
	}
	c.call(200, "POST", "/api/tag/write", `{"spool_id":2,"uid":"E004010000000001"}`)
	r = c.call(200, "POST", "/api/tag/read", "")
	d := r["data"].(map[string]any)
	if d["material_type"] != "PLA" || d["brand"] != nil || d["instance_uuid"] == id || r["spool"].(map[string]any)["id"] != 2.0 {
		t.Fatal(r)
	}
	if old, _ := c.app.store.Spool(1); old.UID != "" {
		t.Fatal("the first spool must lose the tag")
	}
	if list, _ := c.app.store.Weights(1); len(list) != 2 || list[0].Source != "Waage" {
		t.Fatal(list)
	}
	c.call(200, "DELETE", "/api/spools/1", "")
	c.call(404, "POST", "/api/spools/1/weight", `{"net":5}`)
}

func TestInvalidInput(t *testing.T) {
	c := start(t)
	for _, body := range []string{`{}`, `{"material_type":"WOOD"}`, `{"material_type":"PLA","color":"red"}`, `{"material_type":"PLA","remaining":-1}`, `{"material_type":"PLA","uid":"04AABB"}`, `[`} {
		c.call(400, "POST", "/api/spools", body)
	}
	c.call(200, "POST", "/api/spools", `{"material_type":"PLA"}`)
	c.call(400, "POST", "/api/spools/1/weight", `{"gross":500}`)
	c.call(400, "PUT", "/api/tools/9", `{"spool_id":1}`)
	c.call(404, "PUT", "/api/tools/1", `{"spool_id":77}`)
	c.call(400, "PUT", "/api/settings", `{"tool_count":5,"reader":"simulator","slicer_url":"http://example.com/mcp"}`)
	c.call(400, "PUT", "/api/settings", `{"tool_count":5,"reader":"proxmark","proxmark_client":"/nope","slicer_url":"http://127.0.0.1:1/mcp"}`)
}

func TestDeviceInterface(t *testing.T) {
	c := start(t)
	c.call(200, "POST", "/api/spools", fmt.Sprintf(petg, `,"uid":"E0040108662F6FBC"`))
	// Readers report the UID in either byte order and with separators.
	for _, uid := range []string{"E0040108662F6FBC", "bc:6f:2f:66:08:01:04:e0"} {
		if r := c.call(200, "POST", "/api/device/tools/3", `{"uid":"`+uid+`"}`); r["spool"] == nil {
			t.Fatal(uid, r)
		}
	}
	c.call(200, "PUT", "/api/tools/5", `{"spool_id":1}`)
	tools, _ := c.app.store.Tools(8)
	if tools[2].SpoolID != 0 || tools[4].SpoolID != 1 || tools[4].Source != "manual" {
		t.Fatal(tools)
	}
	c.call(200, "POST", "/api/device/tools/5", `{"uid":""}`)
	if tools, _ = c.app.store.Tools(8); tools[4].SpoolID != 0 {
		t.Fatal(tools)
	}
	c.call(200, "POST", "/api/device/scale", `{"grams":812.5}`)
	if c.app.scale.Grams != 812.5 || !c.app.scale.Stable {
		t.Fatal(c.app.scale)
	}
	c.call(400, "POST", "/api/device/scale", `{}`)

	guarded := httptest.NewServer(func() http.Handler {
		m := http.NewServeMux()
		c.app.deviceRoutes(m, c.app.requireToken)
		return m
	}())
	defer guarded.Close()
	for token, want := range map[string]int{"": 401, "wrong": 401, c.app.settings.DeviceToken: 200} {
		req, _ := http.NewRequest("POST", guarded.URL+"/api/device/scale", strings.NewReader(`{"grams":1}`))
		req.Header.Set("X-Device-Token", token)
		if r, err := http.DefaultClient.Do(req); err != nil || r.StatusCode != want {
			t.Fatal(token, r.StatusCode, err)
		}
	}
	if r, _ := http.Get(guarded.URL + "/api/state"); r.StatusCode != 404 {
		t.Fatal("the network port must serve devices only")
	}
}

func TestStationReads(t *testing.T) {
	st := start(t).app.currentSettings()
	st.Reader = "proxmark"
	ready := station.State{Connected: true, Info: &station.Info{NFC: true}}
	if !stationReads(st, ready) || stationReads(st, station.State{}) || stationReads(st, station.State{Connected: true, Info: &station.Info{}}) {
		t.Fatal("a connected station with a reader must be used")
	}
	st.StationTags = false
	if stationReads(st, ready) {
		t.Fatal("the user chose the other reader")
	}
	st.Reader = "none"
	if !stationReads(st, ready) {
		t.Fatal("without another reader only the station is left")
	}
	c := start(t)
	c.call(200, "PUT", "/api/settings", `{"tool_count":1,"reader":"none","slicer_url":"http://127.0.0.1:1/mcp"}`)
	if e := c.call(400, "POST", "/api/tag/read", ""); !strings.Contains(fmt.Sprint(e["error"]), "Filament-Station ist nicht verbunden") {
		t.Fatal(e)
	}
}

func TestOnlyThisComputer(t *testing.T) {
	c := start(t)
	for _, set := range []func(*http.Request){
		func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
		func(r *http.Request) { r.Host = "evil.example" },
		func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
	} {
		req, _ := http.NewRequest("GET", c.srv.URL+"/api/state", nil)
		set(req)
		if r, _ := http.DefaultClient.Do(req); r.StatusCode != 403 {
			t.Fatal(r.StatusCode)
		}
	}
}

func TestProjectColors(t *testing.T) {
	c := start(t)
	ini := "extruder_colour = #AA0000;#BB0000\n"
	c.call(400, "POST", "/api/slicer/colors", ini) // no spool at a tool yet
	c.call(200, "POST", "/api/spools", fmt.Sprintf(petg, ""))
	c.call(200, "PUT", "/api/tools/2", `{"spool_id":1}`)
	r, _ := http.Post(c.srv.URL+"/api/slicer/colors", "application/octet-stream", strings.NewReader(ini))
	if b, _ := io.ReadAll(r.Body); string(b) != "extruder_colour = #AA0000;#12AB34\n" {
		t.Fatal(string(b))
	}
	var z bytes.Buffer
	w := zip.NewWriter(&z)
	f, _ := w.Create("Metadata/PrusaSlicer3_project.json")
	io.WriteString(f, `{"extruder_colour":["#AA0000","#BB0000"]}`)
	w.Close()
	stl := "solid x\nfacet\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendfacet\n"
	c.app.updateSettings(func(st *Settings) { st.SlicerURL = "http://127.0.0.1:1/mcp" })
	var shown string
	c.app.showInFolder = func(p string) error { shown = p; return nil }
	c.call(400, "POST", "/api/slicer/open?name=a.stl", stl) // no template yet
	c.call(200, "POST", "/api/slicer/template?name=x.3mf", z.String())
	c.call(400, "POST", "/api/slicer/open?name=a.obj", stl)
	c.call(400, "POST", "/api/slicer/open?name=a.exe", stl)
	c.call(200, "POST", "/api/slicer/open?name=..%2FTeil+1.stl", stl)
	if out, _ := os.ReadFile(shown); !strings.HasPrefix(filepath.Base(shown), "Teil 1 ") || !bytes.Contains(out, []byte("3D/3dmodel.model")) {
		t.Fatal(shown)
	}
	project := os.Getenv("REAL_3MF")
	if project == "" {
		return
	}
	b, _ := os.ReadFile(project)
	c.call(200, "POST", "/api/slicer/template?name=x.3mf", string(b))
	var opened string
	c.app.openInSystem = func(p string) error { opened = p; return nil }
	c.call(200, "POST", "/api/slicer/open", "")
	if out, _ := os.ReadFile(opened); len(out) == 0 || bytes.Equal(out, b) {
		t.Fatal("no project")
	} else {
		os.WriteFile(project+".out.3mf", out, 0o644)
	}
}

func TestSmallTagAsksWhatToWrite(t *testing.T) {
	c := start(t)
	const body = `{"material_type":"PETG","brand":"Prusament","material_name":"Galaxy Black","color":"#12ab34","nominal_weight":1000,"empty_spool":200,"nozzle_min":230,"nozzle_max":250,"bed_min":70,"bed_max":90,"density":1.27}`
	c.call(200, "POST", "/api/spools", body)
	c.call(200, "POST", "/api/tag/simulate?size=112", "")
	r := c.call(200, "POST", "/api/tag/write", `{"spool_id":1}`)
	if r["choose"] == nil || r["openprinttag"] != false {
		t.Fatal(r)
	}
	if r = c.call(200, "POST", "/api/tag/read", ""); r["openprinttag"] != false || r["spool"] != nil {
		t.Fatal("nothing may be written before the choice", r)
	}
	if r = c.call(200, "POST", "/api/tag/write", `{"spool_id":1,"fields":["0","10","11","nozzle","bed"]}`); r["choose"] == nil {
		t.Fatal("too much was accepted", r)
	}
	r = c.call(200, "POST", "/api/tag/write", `{"spool_id":1,"fields":["nozzle","18"]}`)
	d, _ := r["data"].(map[string]any)
	if r["choose"] != nil || d["material_type"] != "PETG" || d["color"] != "#12AB34" || d["nominal_weight"] != 1000.0 || d["nozzle_max"] != 250.0 || d["brand"] != nil {
		t.Fatal(r)
	}
	// A new weight keeps the choice.
	c.call(200, "POST", "/api/spools/1/weight", `{"net":640,"source":"scale"}`)
	r = c.call(200, "POST", "/api/tag/write", `{"spool_id":1,"keep":true}`)
	d, _ = r["data"].(map[string]any)
	if r["choose"] != nil || r["remaining"] != 640.0 || d["empty_spool"] != 200.0 || d["nozzle_max"] != 250.0 {
		t.Fatal(r)
	}
	// On a tag that the spool has not used before, keep still asks.
	c.call(200, "POST", "/api/tag/simulate?size=112", "")
	if r = c.call(409, "POST", "/api/tag/write", `{"spool_id":1,"keep":true}`); r["code"] == nil {
		t.Fatal(r)
	}
	if r = c.call(200, "POST", "/api/tag/write", fmt.Sprintf(`{"spool_id":1,"keep":true,"uid":%q}`, r["code"])); r["choose"] == nil {
		t.Fatal(r)
	}
}

func TestEraseTag(t *testing.T) {
	c := start(t)
	c.call(200, "POST", "/api/spools", fmt.Sprintf(petg, ""))
	c.call(200, "POST", "/api/tag/write", `{"spool_id":1}`)
	if r := c.call(200, "POST", "/api/tag/read", ""); r["empty"] != false {
		t.Fatal(r)
	}
	c.call(400, "POST", "/api/tag/erase", `{"uid":"E004010000000002"}`)
	if r := c.call(200, "POST", "/api/tag/read", ""); r["openprinttag"] != true {
		t.Fatal("another tag must stay as it is", r)
	}
	r := c.call(200, "POST", "/api/tag/erase", `{"uid":"E004010000000001"}`)
	if r["empty"] != true || r["openprinttag"] != false || r["spool"] != nil {
		t.Fatal(r)
	}
	if sp, _ := c.app.store.Spool(1); sp == nil || sp.UID != "" || sp.TagOutdated || *sp.Remaining != 1000 {
		t.Fatal(sp)
	}
	c.call(200, "POST", "/api/tag/write", `{"spool_id":1}`) // no question, the tag is as good as new
}

func TestStationScale(t *testing.T) {
	c := start(t)
	c.call(200, "POST", "/api/spools", fmt.Sprintf(petg, ""))
	c.app.stationWeight(812.4, true)
	if g, stable, ok := c.app.onScale(); !ok || !stable || g != 812.4 {
		t.Fatal(g, stable, ok)
	}
	info := &station.Info{Station: "A", Scale: true, Weigh: &station.Weigh{Zero: 5, Factor: -430, Tared: true}}
	c.app.stationState(station.State{Connected: true, Info: info})
	if s := c.app.currentSettings().StationScale; s == nil || s.Factor != -430 || s.Station != "A" {
		t.Fatal(s)
	}
	// The page sends the settings back without knowing the calibration.
	c.call(200, "PUT", "/api/settings", `{"reader":"simulator","tool_count":1,"slicer_url":"http://127.0.0.1:16193/mcp"}`)
	if s := c.app.currentSettings().StationScale; s == nil {
		t.Fatal("calibration lost")
	}
	c.app.stationState(station.State{})
	if _, _, ok := c.app.onScale(); ok || c.app.scale != nil {
		t.Fatal("the weight of a missing scale must disappear")
	}
	// A scale in the network stays when the station goes away.
	c.app.setWeight(500, true)
	c.app.stationState(station.State{})
	if _, _, ok := c.app.onScale(); ok || c.app.scale == nil {
		t.Fatal("wrong scale")
	}
	c.call(400, "POST", "/api/station/scale", `{"grams":3}`)
}

func TestFlash(t *testing.T) {
	c := start(t)
	old := writeFirmware
	defer func() { writeFirmware = old }()
	writeFirmware = func(port string, progress func(esp.Stage, int)) error {
		progress(esp.Writing, 50)
		if e := c.call(400, "POST", "/api/station/flash", `{"port":"COM7"}`); !strings.Contains(e["error"].(string), "gerade") {
			t.Error(e)
		}
		if port == "COM9" {
			return esp.ErrNoChip
		}
		return nil
	}
	c.call(400, "POST", "/api/station/flash", `{"port":""}`)
	c.call(400, "POST", "/api/station/flash", `{"port":"COM9"}`)
	if c.app.currentSettings().StationPort != "" {
		t.Fatal("a failed update must not change the port")
	}
	c.call(200, "POST", "/api/station/flash", `{"port":"COM7"}`)
	if st := c.app.currentSettings(); st.StationPort != "COM7" || !st.Station {
		t.Fatal(st)
	}
}

func TestLicenses(t *testing.T) {
	c := start(t)
	for path, want := range map[string]string{"/license.txt": "PolyForm Noncommercial License 1.0.0", "/licenses.txt": "modernc.org/sqlite"} {
		r, err := http.Get(c.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.Header.Get("Content-Type") != "text/plain; charset=utf-8" || !strings.Contains(string(raw), want) {
			t.Error(path, r.StatusCode, r.Header)
		}
	}
}
