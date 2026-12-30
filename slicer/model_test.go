package slicer

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var tetra = [][3][3]float32{
	{{10, 10, 5}, {10, 20, 5}, {20, 10, 5}},
	{{10, 10, 5}, {20, 10, 5}, {10, 10, 15}},
	{{10, 10, 5}, {10, 10, 15}, {10, 20, 5}},
	{{20, 10, 5}, {10, 20, 5}, {10, 10, 15}},
}

func textSTL() []byte {
	var b bytes.Buffer
	b.WriteString("solid x\n")
	for _, t := range tetra {
		b.WriteString("facet normal 0 0 0\n outer loop\n")
		for _, p := range t {
			fmt.Fprintf(&b, "  vertex %e %g %g\r\n", p[0], p[1], p[2])
		}
		b.WriteString(" endloop\nendfacet\n")
	}
	b.WriteString("endsolid x\n")
	return b.Bytes()
}

func binarySTL() []byte {
	b := make([]byte, 80, 300)
	copy(b, "solid but binary") // some programs write this
	b = binary.LittleEndian.AppendUint32(b, uint32(len(tetra)))
	for _, t := range tetra {
		b = append(b, make([]byte, 12)...)
		b, _ = binary.Append(b, binary.LittleEndian, t)
		b = append(b, 0, 0)
	}
	return b
}

func TestSetModel(t *testing.T) {
	template := project(t, map[string]string{
		project3:               `{"objects":[{"id":7}],"config_containers":[{"configuration":{"printer_settings":{"bed_shape": [[0.0,0.0],[360.0,0.0],[360.0,300.5],[0.0,300.5]]},"x":1.50}}]}`,
		model:                  `<model><metadata name="Application">PrusaSlicer-3.0.0-alpha15</metadata><metadata name="Title">old</metadata><resources><object id="9"/></resources></model>`,
		"Metadata/facets.json": "old",
	})
	if !IsProject3(template) {
		t.Fatal("not recognized")
	}
	var first string
	for _, stl := range [][]byte{textSTL(), binarySTL()} {
		out, err := SetModel(template, stl, `A & "B"`)
		if err != nil {
			t.Fatal(err)
		}
		m := entry(t, out, model)
		for _, want := range []string{">PrusaSlicer-3.0.0-alpha15<", `name="A &amp; &#34;B&#34;"`, `x="-5" y="-5" z="0"`, `transform="1 0 0 0 1 0 0 0 1 180 150.25 0"`} {
			if !strings.Contains(m, want) {
				t.Fatalf("%s missing in %s", want, m)
			}
		}
		if strings.Count(m, "<vertex ") != 4 || strings.Count(m, "<triangle ") != 4 || strings.Contains(m, "old") {
			t.Fatal(m)
		}
		if first != "" && m != first {
			t.Fatal("text and binary differ")
		}
		first = m
		if got := entry(t, out, project3); strings.Contains(got, "objects") || !strings.Contains(got, `"x":1.50`) {
			t.Fatal(got)
		}
	}
	for _, bad := range []string{"", "solid x\nendsolid", "solid x\nfacet\nvertex 1 2 3\n", strings.Repeat("x", 90)} {
		if _, err := SetModel(template, []byte(bad), "x"); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	// Lets a real PrusaSlicer 2.9 check the result.
	if file := os.Getenv("REAL_3MF"); file != "" {
		b, _ := os.ReadFile(file)
		out, err := SetModel(b, binarySTL(), "tetra")
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(os.Getenv("REAL_OUT"), out, 0o644)
	}
}

func TestNewProject(t *testing.T) {
	var calls []string
	var opened string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m struct {
			Params struct {
				Name      string
				Arguments struct {
					Path  string
					Paths []string
				}
			}
		}
		json.NewDecoder(r.Body).Decode(&m)
		calls = append(calls, m.Params.Name)
		text := "{}"
		switch args := m.Params.Arguments; m.Params.Name {
		case "get_state":
			text = `{"printer_groups":[{"is_selected":true,"printer_model":"XL","material_presets":["a","b"]}]}`
		case "save_project":
			os.WriteFile(args.Path, project(t, map[string]string{project3: `{"extruder_colour":["#AA0000","#BB0000"]}`}), 0o644)
		case "open_project":
			b, _ := os.ReadFile(args.Path)
			opened = entry(t, b, project3)
		case "import_models":
			calls = append(calls, args.Paths...)
		}
		out, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"content": []any{map[string]string{"type": "text", "text": text}}}})
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, string(out))
	}))
	defer srv.Close()
	l := &Live{URL: srv.URL}
	if err := l.NewProject(context.Background(), filepath.Join(t.TempDir(), "x.3mf"), []string{"", "#222222", "#333333"}, "m.stl"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(calls, " "); got != "new_project get_state save_project open_project import_models m.stl" {
		t.Fatal(got)
	}
	if opened != `{"extruder_colour":["#AA0000","#222222"]}` {
		t.Fatal(opened)
	}
}

func TestLiveUsage(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m struct {
			Params struct {
				Name      string
				Arguments struct{ Path string }
			}
		}
		json.NewDecoder(r.Body).Decode(&m)
		calls = append(calls, m.Params.Name)
		text := "{}"
		switch m.Params.Name {
		case "get_state":
			text = `{"selected_project_id":4,"projects":[{"id":3,"name":"a"},{"id":4,"name":"Vase"}],"printer_groups":[{"is_selected":true,"material_presets":["a"]}]}`
		case "export_gcode":
			os.WriteFile(m.Params.Arguments.Path, []byte("; filament used [g] = 0.00, 7.25\n"), 0o644)
		}
		out, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"content": []any{map[string]string{"type": "text", "text": text}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\ndata: %s\n\n", out)
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "x.gcode")
	name, grams, err := (&Live{URL: srv.URL}).Usage(context.Background(), file)
	if err != nil || name != "Vase" || len(grams) != 2 || grams[1] != 7.25 {
		t.Fatal(name, grams, err)
	}
	if got := strings.Join(calls, " "); got != "get_state slice export_gcode" {
		t.Fatal(got)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("file left")
	}
}
