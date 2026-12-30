package esp

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"go.bug.st/serial"
)

// rom behaves like the loader in the chip.
type rom struct {
	flash         []byte
	out, in       []byte
	chip          uint32
	dtr, rts      bool
	loading       bool
	baud, max     int // the connection fails above max
	manual        int // resets until the user presses BOOT
	resets        int
	offset        int
	writes        int
	started       bool
	corruptBlocks int
}

func (r *rom) Read(b []byte) (int, error) {
	if len(r.out) == 0 {
		time.Sleep(time.Millisecond)
	}
	n := copy(b, r.out[:min(len(r.out), 7)]) // packets arrive in pieces
	r.out = r.out[n:]
	return n, nil
}
func (r *rom) ResetInputBuffer() error { r.out = nil; return nil }
func (r *rom) SetMode(m *serial.Mode) error {
	r.baud = m.BaudRate
	return nil
}
func (r *rom) SetDTR(v bool) error { r.dtr = v; return nil }
func (r *rom) SetRTS(v bool) error {
	if r.rts && !v { // EN goes up and the chip looks at IO0
		r.resets++
		r.loading = r.dtr && r.resets > r.manual
		r.started = !r.loading
		r.out = append(r.out, "ets Jul 29 2019 \xC0\r\n"...)
	}
	r.rts = v
	return nil
}

func (r *rom) Write(b []byte) (int, error) {
	if !r.loading || r.baud > r.max {
		return len(b), nil
	}
	p := bytes.ReplaceAll(b[1:len(b)-1], []byte{0xDB, 0xDC}, []byte{0xC0})
	p = bytes.ReplaceAll(p, []byte{0xDB, 0xDD}, []byte{0xDB})
	op, data := p[1], p[8:]
	arg := func(i int) int { return int(binary.LittleEndian.Uint32(data[4*i:])) }
	value, body, status, times := uint32(0), []byte(nil), byte(0), 1
	switch op {
	case cmdSync:
		times = 8
	case cmdReadReg:
		value = r.chip
	case cmdBegin:
		r.offset = arg(3)
		for i := range arg(0) {
			r.flash[r.offset+i] = 0xFF
		}
	case cmdData:
		sum := byte(0xEF)
		for _, c := range data[16:] {
			sum ^= c
		}
		if len(data) != 16+blockSize || sum != p[4] {
			status = 1
		}
		copy(r.flash[r.offset+arg(1)*blockSize:], data[16:])
		if r.corruptBlocks > 0 {
			r.corruptBlocks--
			r.flash[r.offset] ^= 1
		}
		r.writes++
	case cmdMD5:
		sum := md5.Sum(r.flash[arg(0) : arg(0)+arg(1)])
		body = []byte(hex.EncodeToString(sum[:]))
	}
	a := []byte{1, op, byte(len(body) + 4), 0}
	a = append(binary.LittleEndian.AppendUint32(a, value), body...)
	a = append(a, status, 5, 0, 0)
	a = bytes.ReplaceAll(a, []byte{0xDB}, []byte{0xDB, 0xDD})
	a = bytes.ReplaceAll(a, []byte{0xC0}, []byte{0xDB, 0xDC})
	for range times {
		r.out = append(append(append(r.out, 0xC0), a...), 0xC0)
	}
	return len(b), nil
}

func device() *rom {
	return &rom{flash: bytes.Repeat([]byte{0xA5}, flashSize), chip: chipESP32, max: fastBaud}
}

func TestFlash(t *testing.T) {
	app := make([]byte, 5000)
	for i := range app {
		app[i] = byte(i * 7)
	}
	regions := []Region{{0x1000, []byte("boot")}, {0x10000, app}}
	d := device()
	last := -1
	quiet := func(Stage, int) {}
	if err := Flash(d, regions, func(s Stage, n int) {
		if n < last {
			t.Error("progress goes back")
		}
		last = n
	}); err != nil {
		t.Fatal(err)
	}
	if last != 100 || !d.started || !bytes.Equal(d.flash[0x10000:0x10000+5000], app) || d.flash[0x9000] != 0xA5 || d.baud != slowBaud {
		t.Fatal(last, d.started)
	}
	d.writes = 0
	if err := Flash(d, regions, quiet); err != nil || d.writes != 0 {
		t.Fatal("the same firmware must not be written again", err, d.writes)
	}

	d = device()
	d.corruptBlocks = 1
	if err := Flash(d, regions, quiet); err != nil || !bytes.Equal(d.flash[0x10000:0x10000+5000], app) {
		t.Fatal("a second try must repair it", err)
	}

	d = device()
	d.max = slowBaud // a cable that is not good enough for the fast speed
	if err := Flash(d, regions, quiet); err != nil || !bytes.Equal(d.flash[0x10000:0x10000+5000], app) {
		t.Fatal("must fall back to the slow speed", err)
	}

	d = device()
	d.chip = 9
	if err := Flash(d, regions, quiet); !errors.Is(err, ErrWrongChip) || d.writes != 0 || !d.started {
		t.Fatal(err)
	}
}

func TestConnect(t *testing.T) {
	old := connectTime
	defer func() { connectTime = old }()
	d := device()
	d.manual = 5
	asked := false
	if err := Flash(d, nil, func(s Stage, _ int) { asked = asked || s == PressBoot }); err != nil || !asked {
		t.Fatal(err, asked)
	}
	connectTime = time.Second
	d = device()
	d.manual = 1000
	if err := Flash(d, nil, func(Stage, int) {}); !errors.Is(err, ErrNoChip) || !d.started {
		t.Fatal(err)
	}
}
