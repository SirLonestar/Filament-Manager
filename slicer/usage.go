package slicer

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

var ErrNoUsage = errors.New("in der Datei steht kein Filamentverbrauch in Gramm. Gebraucht wird ein G-Code aus PrusaSlicer (.gcode oder .bgcode), und im Filamentprofil muss die Dichte stehen")

// Usage reads how many grams each tool needs from a G-code file of PrusaSlicer, text or binary.
func Usage(file io.Reader) ([]float64, error) {
	r := bufio.NewReaderSize(file, 1<<20)
	var grams, length []float64
	line := func(s []byte) error {
		s = bytes.TrimSpace(bytes.TrimPrefix(s, []byte(";")))
		if !bytes.HasPrefix(s, []byte("filament used [")) {
			return nil
		}
		key, value, _ := strings.Cut(string(s), "=")
		dst := &grams
		switch strings.TrimSpace(key) {
		case "filament used [g]":
		case "filament used [mm]":
			dst = &length
		default:
			return nil
		}
		list := []float64{}
		for _, x := range strings.Split(value, ",") {
			v, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
			if err != nil || !(v >= 0 && v < 1e9) {
				return ErrNoUsage
			}
			list = append(list, v)
		}
		*dst = list
		return nil
	}

	var err error
	if magic, _ := r.Peek(4); string(magic) == "GCDE" {
		err = binaryMetadata(r, func(text []byte) error {
			for s := range bytes.SplitSeq(text, []byte("\n")) {
				if err := line(s); err != nil {
					return err
				}
			}
			return nil
		})
	} else {
		for err == nil {
			var s []byte
			// The lines with the values are short, the rest of a longer line does not matter.
			s, err = r.ReadSlice('\n')
			if err == bufio.ErrBufferFull {
				err = nil
			}
			if len(s) > 0 && s[0] == ';' {
				if e := line(s); e != nil {
					err = e
				}
			}
		}
		if err == io.EOF {
			err = nil
		}
	}
	if err != nil {
		return nil, err
	}
	total := 0.0
	for _, g := range grams {
		total += g
	}
	if total == 0 {
		return nil, ErrNoUsage
	}
	for i, mm := range length {
		if mm > 100 && (i >= len(grams) || grams[i] == 0) {
			return nil, fmt.Errorf("für Druckkopf %d fehlt das Gewicht, weil in seinem Filamentprofil keine Dichte steht", i+1)
		}
	}
	return grams, nil
}

// binaryMetadata calls fn with the text of each metadata block of a binary G-code file.
func binaryMetadata(r *bufio.Reader, fn func([]byte) error) error {
	const gcode, thumbnail = 1, 5
	broken := errors.New("die G-Code-Datei ist beschädigt")
	var head struct {
		Magic, Version uint32
		Checksum       uint16
	}
	if binary.Read(r, binary.LittleEndian, &head) != nil {
		return broken
	}
	for {
		var block struct {
			Type, Compression uint16
			Size              uint32
		}
		if err := binary.Read(r, binary.LittleEndian, &block); err == io.EOF {
			return nil
		} else if err != nil {
			return broken
		}
		stored := block.Size
		if block.Compression != 0 && binary.Read(r, binary.LittleEndian, &stored) != nil {
			return broken
		}
		if block.Type == gcode {
			return nil // all metadata comes before
		}
		params, sum := 2, 0
		if block.Type == thumbnail {
			params = 6
		}
		if head.Checksum == 1 {
			sum = 4
		}
		if stored > 64<<20 || block.Size > 64<<20 {
			return broken
		}
		data := make([]byte, params+int(stored)+sum)
		if _, err := io.ReadFull(r, data); err != nil {
			return broken
		}
		if block.Type == thumbnail || block.Compression > 1 {
			continue
		}
		data = data[params : params+int(stored)]
		if block.Compression == 1 {
			z, err := zlib.NewReader(bytes.NewReader(data))
			if err == nil {
				data, err = io.ReadAll(io.LimitReader(z, int64(block.Size)))
			}
			if err != nil {
				return broken
			}
		}
		if err := fn(data); err != nil {
			return err
		}
	}
}

// Usage slices the selected bed when it is not sliced yet, and returns the name of the project and
// the grams for each tool. The tools of the server only know the sum, so it exports the G-code to
// the file, which is removed again.
func (l *Live) Usage(ctx context.Context, file string) (string, []float64, error) {
	st, err := l.State(ctx)
	if err != nil {
		return "", nil, err
	}
	if err := l.call(ctx, 30*time.Minute, "slice", nil, nil); err != nil {
		return "", nil, err
	}
	defer os.Remove(file)
	if err := l.call(ctx, slow, "export_gcode", map[string]any{"path": file, "overwrite": true}, nil); err != nil {
		return "", nil, err
	}
	f, err := os.Open(file)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	grams, err := Usage(f)
	return st.Project, grams, err
}
