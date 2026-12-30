package slicer

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func project(t *testing.T, files map[string]string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, text := range files {
		w, _ := z.Create(name)
		io.WriteString(w, text)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func entry(t *testing.T, data []byte, name string) string {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := z.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	return string(b)
}

func TestSetColors(t *testing.T) {
	colors := []string{"#111111", "", "#333333"}
	in := project(t, map[string]string{
		"Metadata/Slic3r_PE.config":          "; a = 1\r\n; extruder_colour = #AA0000;#BB0000;#CC0000;#DD0000\r\n; filament_colour = #FFFFFF\n",
		"Metadata/PrusaSlicer3_project.json": `{"x":1.50,"project":{"extruder_colour": ["#AA0000", "#BB0000"]}}`,
		"3D/3dmodel.model":                   "extruder_colour = nothing",
	})
	out, n, err := SetColors(in, colors)
	if err != nil || n != 4 {
		t.Fatal(n, err)
	}
	if got := entry(t, out, "Metadata/Slic3r_PE.config"); got != "; a = 1\r\n; extruder_colour = #111111;#BB0000;#333333;#DD0000\r\n; filament_colour = #FFFFFF\n" {
		t.Fatalf("%q", got)
	}
	if got := entry(t, out, "Metadata/PrusaSlicer3_project.json"); got != `{"x":1.50,"project":{"extruder_colour": ["#111111","#BB0000"]}}` {
		t.Fatal(got)
	}
	if entry(t, out, "3D/3dmodel.model") != "extruder_colour = nothing" {
		t.Fatal("model changed")
	}
	ini, _, err := SetColors([]byte("extruder_colour = #1;#2\n"), colors)
	if err != nil || string(ini) != "extruder_colour = #111111;#2\n" {
		t.Fatal(string(ini), err)
	}
	if _, _, err := SetColors([]byte("solid cube"), colors); err != ErrNoColors {
		t.Fatal(err)
	}
}

func TestMatch(t *testing.T) {
	list := []Preset{{Name: "Generic PLA @XL"}, {Name: "Prusament PLA @XL"}, {Name: "Prusament PLA Blend @XL"}, {Name: "Prusament PETG @XL"}, {Name: "Generic PETG @XL"}, {Name: "My PETG"}}
	for _, c := range [][5]string{
		{"", "Prusament", "PLA", "Galaxy Black", "Prusament PLA @XL"},
		{"", "Eryone", "PETG", "", "Generic PETG @XL"},
		{"My PETG", "Prusament", "PETG", "", "My PETG"},
	} {
		if p := Match(list, c[0], c[1], c[2], c[3]); p == nil || p.Name != c[4] {
			t.Fatalf("%v: %+v", c, p)
		}
	}
	if Match(list, "", "Prusament", "PC", "") != nil {
		t.Fatal("no preset must fit")
	}
}

func TestLive(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(401)
			return
		}
		var m struct {
			Params struct {
				Name      string
				Arguments json.RawMessage
			}
		}
		json.NewDecoder(r.Body).Decode(&m)
		calls = append(calls, m.Params.Name+string(m.Params.Arguments))
		text, isErr := "{}", false
		switch {
		case m.Params.Name == "get_state":
			text = `{"application":{"version":"3.0.0-beta1"},"printer_groups":[{"is_selected":false},{"is_selected":true,"printer_model":"XL","material_presets":["A","B"]}]}`
		case m.Params.Name == "list_presets":
			text = `{"presets":[{"id":"7","name":"Generic PLA","is_selected":true}]}`
		case strings.Contains(string(m.Params.Arguments), `"bad"`):
			text, isErr = "There is no such preset", true
		}
		answer, _ := json.Marshal(map[string]any{"id": 1, "jsonrpc": "2.0", "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": isErr}})
		if m.Params.Name == "list_presets" {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Write([]byte("data: {\"method\":\"notifications/progress\"}\n\ndata: " + string(answer) + "\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(answer)
	}))
	defer srv.Close()
	ctx := context.Background()
	l := &Live{URL: srv.URL + "/mcp", Key: "k"}
	if s, err := l.State(ctx); err != nil || s.Printer != "XL" || len(s.Materials) != 2 {
		t.Fatal(s, err)
	}
	if p, err := l.Presets(ctx, 1); err != nil || p[0].ID != "7" || !p[0].Selected {
		t.Fatal(p, err)
	}
	if err := l.Select(ctx, 1, "7"); err != nil {
		t.Fatal(err)
	}
	if calls[len(calls)-1] != `select_preset{"changed_values":"refuse","id":"7","index":1,"kind":"material"}` {
		t.Fatal(calls)
	}
	if l.Select(ctx, 0, "bad") == nil {
		t.Fatal("error lost")
	}
	if _, err := (&Live{URL: srv.URL}).State(ctx); err == nil || !strings.Contains(err.Error(), "Schlüssel") {
		t.Fatal(err)
	}
	if _, err := (&Live{URL: "http://127.0.0.1:1/mcp"}).State(ctx); err != ErrNotReachable {
		t.Fatal(err)
	}
}
