package slicer

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
)

var (
	iniColors  = regexp.MustCompile(`(?m)^((?:; )?extruder_colour = )([^\r\n]*)`)
	jsonColors = regexp.MustCompile(`("extruder_colour"\s*:\s*)(\[[^\]]*\])`)
)

var ErrNoColors = errors.New("in der Datei stehen keine Druckkopf-Farben. Gebraucht wird ein in PrusaSlicer gespeichertes Projekt (.3mf) oder eine exportierte Konfiguration (.ini)")

const maxEntry = 512 << 20

// SetColors writes the colors of the tools into a project (.3mf) or an exported configuration
// (.ini). An empty color keeps the value of the file. It returns the number of tools in the file.
func SetColors(file []byte, colors []string) ([]byte, int, error) {
	if !bytes.HasPrefix(file, []byte("PK")) {
		out, n := setText(file, colors)
		if n == 0 {
			return nil, 0, ErrNoColors
		}
		return out, n, nil
	}
	in, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		return nil, 0, err
	}
	var buf bytes.Buffer
	out := zip.NewWriter(&buf)
	tools := 0
	for _, f := range in.File {
		// Models and pictures are copied as they are.
		if !strings.HasPrefix(f.Name, "Metadata/") || !(strings.HasSuffix(f.Name, ".config") || strings.HasSuffix(f.Name, ".json")) {
			if err := out.Copy(f); err != nil {
				return nil, 0, err
			}
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, 0, err
		}
		data, err := io.ReadAll(io.LimitReader(r, maxEntry))
		r.Close()
		if err != nil {
			return nil, 0, err
		}
		data, n := setText(data, colors)
		tools = max(tools, n)
		w, err := out.CreateHeader(&zip.FileHeader{Name: f.Name, Method: zip.Deflate, Modified: f.Modified})
		if err != nil {
			return nil, 0, err
		}
		if _, err := w.Write(data); err != nil {
			return nil, 0, err
		}
	}
	if err := out.Close(); err != nil {
		return nil, 0, err
	}
	if tools == 0 {
		return nil, 0, ErrNoColors
	}
	return buf.Bytes(), tools, nil
}

func setText(data []byte, colors []string) ([]byte, int) {
	tools := 0
	replace := func(old []string) []string {
		tools = max(tools, len(old))
		for i := range old {
			if i < len(colors) && colors[i] != "" {
				old[i] = colors[i]
			}
		}
		return old
	}
	data = iniColors.ReplaceAllFunc(data, func(m []byte) []byte {
		s := iniColors.FindSubmatch(m)
		return append(bytes.Clone(s[1]), strings.Join(replace(strings.Split(string(s[2]), ";")), ";")...)
	})
	data = jsonColors.ReplaceAllFunc(data, func(m []byte) []byte {
		s := jsonColors.FindSubmatch(m)
		var old []string
		if json.Unmarshal(s[2], &old) != nil {
			return m
		}
		if len(old) == 0 {
			old = make([]string, len(colors))
		}
		list, _ := json.Marshal(replace(old))
		return append(bytes.Clone(s[1]), list...)
	})
	return data, tools
}
