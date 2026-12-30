package slicer

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
)

const (
	project3 = "Metadata/PrusaSlicer3_project.json"
	project2 = "Metadata/Slic3r_PE.config"
	model    = "3D/3dmodel.model"
)

var (
	errSTL   = errors.New("die STL-Datei ist leer oder beschädigt")
	metadata = regexp.MustCompile(`<metadata name="(?:Application|slic3rpe:Version3mf)">[^<]*</metadata>`)
	iniBed   = regexp.MustCompile(`(?m)^(?:; )?bed_shape = ([^\r\n]*)`)
	jsonBed  = regexp.MustCompile(`"bed_shape"\s*:\s*`)
	number   = regexp.MustCompile(`-?\d+(?:\.\d+)?`)
)

type mesh struct {
	points    [][3]float32
	triangles [][3]int
	index     map[[3]float32]int
}

func (m *mesh) add(t [3][3]float32) error {
	var tri [3]int
	for i, p := range t {
		for _, v := range p {
			if f := float64(v); math.IsNaN(f) || math.IsInf(f, 0) {
				return errSTL
			}
		}
		n, ok := m.index[p]
		if !ok {
			n = len(m.points)
			m.index[p] = n
			m.points = append(m.points, p)
		}
		tri[i] = n
	}
	// A 3MF must not contain triangles without an area.
	if tri[0] != tri[1] && tri[1] != tri[2] && tri[0] != tri[2] {
		m.triangles = append(m.triangles, tri)
	}
	return nil
}

func readSTL(data []byte) (*mesh, error) {
	m := &mesh{index: map[[3]float32]int{}}
	// Binary files may start with "solid" too, only their size is reliable.
	if len(data) >= 84 && uint64(len(data)) >= 84+50*uint64(binary.LittleEndian.Uint32(data[80:])) && !isText(data) {
		for i := range int(binary.LittleEndian.Uint32(data[80:])) {
			var t [3][3]float32
			for j := range 9 {
				t[j/3][j%3] = math.Float32frombits(binary.LittleEndian.Uint32(data[84+50*i+12+4*j:]))
			}
			if err := m.add(t); err != nil {
				return nil, err
			}
		}
	} else {
		var t [3][3]float32
		n := 0
		s := bufio.NewScanner(bytes.NewReader(data))
		for s.Scan() {
			f := strings.Fields(s.Text())
			if len(f) != 4 || !strings.EqualFold(f[0], "vertex") {
				continue
			}
			for i := range 3 {
				v, err := strconv.ParseFloat(f[i+1], 32)
				if err != nil {
					return nil, errSTL
				}
				t[n][i] = float32(v)
			}
			if n++; n == 3 {
				n = 0
				if err := m.add(t); err != nil {
					return nil, err
				}
			}
		}
		if s.Err() != nil || n != 0 {
			return nil, errSTL
		}
	}
	if len(m.triangles) == 0 {
		return nil, errSTL
	}
	return m, nil
}

func isText(data []byte) bool {
	head := data[:min(len(data), 1024)]
	return bytes.HasPrefix(bytes.TrimSpace(head), []byte("solid")) && bytes.Contains(head, []byte("facet")) && !bytes.Contains(head, []byte{0})
}

// bounds returns the middle of the model and its lowest point.
func (m *mesh) bounds() (x, y, bottom float64) {
	lo, hi := m.points[0], m.points[0]
	for _, p := range m.points {
		for i, v := range p {
			lo[i], hi[i] = min(lo[i], v), max(hi[i], v)
		}
	}
	return (float64(lo[0]) + float64(hi[0])) / 2, (float64(lo[1]) + float64(hi[1])) / 2, float64(lo[2])
}

// bedCenter reads the middle of the print bed from the settings of a project.
func bedCenter(config []byte) (x, y float64) {
	var text []byte
	if m := iniBed.FindSubmatch(config); m != nil {
		text = m[1]
	} else if at := jsonBed.FindIndex(config); at != nil {
		var v json.RawMessage
		if json.NewDecoder(bytes.NewReader(config[at[1]:])).Decode(&v) == nil {
			text = v
		}
	}
	list := number.FindAll(text, -1)
	if len(list) < 6 || len(list)%2 != 0 {
		return 125, 105
	}
	lo, hi := [2]float64{math.Inf(1), math.Inf(1)}, [2]float64{math.Inf(-1), math.Inf(-1)}
	for i, s := range list {
		v, _ := strconv.ParseFloat(string(s), 64)
		lo[i%2], hi[i%2] = min(lo[i%2], v), max(hi[i%2], v)
	}
	return (lo[0] + hi[0]) / 2, (lo[1] + hi[1]) / 2
}

// IsProject3 tells whether PrusaSlicer 3 saved the project. That version does not open a project
// that it gets from another program or from a double click.
func IsProject3(project []byte) bool {
	z, err := zip.NewReader(bytes.NewReader(project), int64(len(project)))
	if err != nil {
		return false
	}
	_, err = z.Open(project3)
	return err == nil
}

// SetModel returns a project with the settings of the given one and the STL as its only object.
func SetModel(project, stl []byte, name string) ([]byte, error) {
	m, err := readSTL(stl)
	if err != nil {
		return nil, err
	}
	in, err := zip.NewReader(bytes.NewReader(project), int64(len(project)))
	if err != nil {
		return nil, err
	}
	config := map[string][]byte{}
	var info [][]byte
	for _, f := range in.File {
		if f.Name != project3 && f.Name != project2 && f.Name != model {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(r, maxEntry))
		r.Close()
		if err != nil {
			return nil, err
		}
		if f.Name == model {
			info = metadata.FindAll(data, -1)
		} else {
			config[f.Name] = data
		}
	}
	cx, cy := 0.0, 0.0
	if data, ok := config[project3]; ok {
		cx, cy = bedCenter(data)
		// The settings of the old objects refer to the old models.
		var parts map[string]json.RawMessage
		if err := json.Unmarshal(data, &parts); err != nil {
			return nil, err
		}
		delete(parts, "objects")
		if config[project3], err = json.Marshal(parts); err != nil {
			return nil, err
		}
	} else if data, ok := config[project2]; ok {
		cx, cy = bedCenter(data)
	} else {
		return nil, ErrNoColors
	}

	var buf bytes.Buffer
	out := zip.NewWriter(&buf)
	write := func(name string, fn func(w *bufio.Writer)) {
		if err != nil {
			return
		}
		var f io.Writer
		if f, err = out.Create(name); err != nil {
			return
		}
		w := bufio.NewWriter(f)
		fn(w)
		err = w.Flush()
	}
	write("[Content_Types].xml", func(w *bufio.Writer) {
		w.WriteString(xml.Header + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="model" ContentType="application/vnd.ms-package.3dmanufacturing-3dmodel+xml"/></Types>`)
	})
	write("_rels/.rels", func(w *bufio.Writer) {
		w.WriteString(xml.Header + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Target="/` + model + `" Id="rel-1" Type="http://schemas.microsoft.com/3dmanufacturing/2013/01/3dmodel"/></Relationships>`)
	})
	write(model, func(w *bufio.Writer) {
		w.WriteString(xml.Header + `<model unit="millimeter" xml:lang="en-US" xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02" xmlns:slic3rpe="http://schemas.slic3r.org/3mf/2017/06">` + "\n")
		for _, line := range info {
			w.Write(line)
			w.WriteByte('\n')
		}
		w.WriteString(`<resources><object id="1" type="model" name="`)
		_ = xml.EscapeText(w, []byte(name))
		w.WriteString("\"><mesh><vertices>\n")
		// The numbers stay small when the model is around the origin.
		x, y, bottom := m.bounds()
		for _, p := range m.points {
			fmt.Fprintf(w, "<vertex x=\"%.7g\" y=\"%.7g\" z=\"%.7g\"/>\n", float64(p[0])-x, float64(p[1])-y, float64(p[2])-bottom)
		}
		w.WriteString("</vertices><triangles>\n")
		for _, t := range m.triangles {
			fmt.Fprintf(w, "<triangle v1=\"%d\" v2=\"%d\" v3=\"%d\"/>\n", t[0], t[1], t[2])
		}
		fmt.Fprintf(w, "</triangles></mesh></object></resources>\n<build><item objectid=\"1\" transform=\"1 0 0 0 1 0 0 0 1 %g %g 0\" printable=\"1\"/></build>\n</model>\n", cx, cy)
	})
	for _, n := range []string{project3, project2} {
		if data, ok := config[n]; ok {
			write(n, func(w *bufio.Writer) { w.Write(data) })
		}
	}
	if err == nil {
		err = out.Close()
	}
	return buf.Bytes(), err
}
