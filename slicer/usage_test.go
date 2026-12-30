package slicer

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"os"
	"slices"
	"strings"
	"testing"
)

func bgcode(blocks ...any) []byte {
	b := []byte("GCDE\x01\x00\x00\x00\x01\x00")
	for i := 0; i < len(blocks); i += 2 {
		kind, text := blocks[i].(int), []byte(blocks[i+1].(string))
		packed := kind == 4
		b = binary.LittleEndian.AppendUint16(b, uint16(kind))
		if packed {
			var z bytes.Buffer
			w := zlib.NewWriter(&z)
			w.Write(text)
			w.Close()
			b = binary.LittleEndian.AppendUint16(b, 1)
			b = binary.LittleEndian.AppendUint32(b, uint32(len(text)))
			text = z.Bytes()
		} else {
			b = binary.LittleEndian.AppendUint16(b, 0)
		}
		b = binary.LittleEndian.AppendUint32(b, uint32(len(text)))
		b = append(b, make([]byte, map[bool]int{false: 2, true: 6}[kind == 5])...)
		b = append(b, text...)
		b = append(b, 0, 0, 0, 0)
	}
	return b
}

func TestUsage(t *testing.T) {
	ok := func(name string, data []byte, want ...float64) {
		t.Helper()
		if got, err := Usage(bytes.NewReader(data)); err != nil || !slices.Equal(got, want) {
			t.Fatal(name, got, err)
		}
	}
	bad := func(name, text string) {
		t.Helper()
		if got, err := Usage(strings.NewReader(text)); err == nil {
			t.Fatal(name, got)
		}
	}
	ok("text", []byte("G1 X1\r\n; filament used [mm] = 0.00, 279.05\r\n; filament used [g] = 0.00, 0.83\r\n; total filament used [g] = 9\r\n"), 0, 0.83)
	ok("no line end", []byte(strings.Repeat("G1 X1 Y1\n", 300000)+"; filament used [g] = 5"), 5)
	ok("binary", bgcode(3, "a=b\n", 5, "GCDE picture", 4, "x=1\nfilament used [g]=1.5, 0, 2\n", 1, "G1"), 1.5, 0, 2)
	bad("empty", "")
	bad("no weight", "; filament used [mm] = 500\n; filament used [g] = 0.00\n")
	bad("one without density", "; filament used [mm] = 500, 500\n; filament used [g] = 0.00, 2\n")
	bad("no number", "; filament used [g] = nan\n")
	bad("cut off", string(bgcode(4, "filament used [g]=1"))[:30])
	// Files from a real PrusaSlicer.
	for _, f := range strings.Fields(os.Getenv("REAL_GCODE")) {
		b, _ := os.ReadFile(f)
		ok(f, b, 0, 0.83, 0.60)
	}
}
