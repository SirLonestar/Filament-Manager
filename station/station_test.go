package station

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"filamentmanager/tag"
)

// fakeDevice answers like the firmware.
type fakeDevice struct {
	mu   sync.Mutex
	usb  bool
	mem  []byte
	uid  string
	conn net.Conn
}

const key = "00112233445566778899AABBCCDDEEFF"

func (d *fakeDevice) send(v map[string]any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	raw, _ := json.Marshal(v)
	d.conn.Write(append(raw, '\n'))
}

func (d *fakeDevice) serve(c net.Conn) {
	d.conn = c
	open := d.usb
	const nonce = "ABCDEF"
	if d.usb {
		io.WriteString(c, "ets Jul 29 2019 12:21:46\r\nrst:0x1\r\n{broken\n")
	} else {
		d.send(map[string]any{"event": "hello", "nonce": nonce})
	}
	in := bufio.NewScanner(c)
	for in.Scan() {
		var m struct {
			ID     int
			Cmd    string
			Mac    string
			UID    string
			Blocks []struct {
				I int
				D string
			}
		}
		json.Unmarshal(in.Bytes(), &m)
		out := map[string]any{"id": m.ID, "ok": true}
		fail := func(code string) { out["ok"], out["error"] = false, code }
		switch {
		case m.Cmd == "auth":
			if open = m.Mac == Mac(key, nonce); !open {
				fail("wrong_key")
			}
		case !open:
			fail("wrong_key")
		case m.Cmd == "info":
			out["device"], out["nfc"], out["uid"], out["host"], out["port"] = deviceName, true, d.uid, "x.local", 8772
			if d.usb {
				out["key"] = key
			}
		case m.Cmd == "read" && d.uid == "":
			fail("no_tag")
		case m.Cmd == "read":
			out["uid"], out["block_size"], out["mem"], out["unreadable"] = d.uid, 4, hex.EncodeToString(d.mem), []int{79}
		case m.Cmd == "write" && m.UID != d.uid:
			fail("other_tag")
		case m.Cmd == "write":
			for _, b := range m.Blocks {
				data, _ := hex.DecodeString(b.D)
				copy(d.mem[b.I*4:], data)
			}
		}
		d.send(out)
	}
}

type recorder struct {
	states  chan State
	tags    chan string
	buttons chan bool
}

func start(t *testing.T, o Options) (*Station, *recorder) {
	r := &recorder{make(chan State, 100), make(chan string, 10), make(chan bool, 10)}
	s := New(Events{State: func(s State) { r.states <- s }, Tag: func(u string) { r.tags <- u }, Button: func() { r.buttons <- true }, Weight: func(float64, bool) {}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx, o); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return s, r
}

func (r *recorder) until(t *testing.T, ok func(State) bool) State {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case s := <-r.states:
			if ok(s) {
				return s
			}
		case <-timeout:
			t.Fatal("state did not arrive")
		}
	}
}

func fast(t *testing.T) {
	a, b, c, l, o, w := searchPause, helloWait, retryPort, listPorts, openPort, settleTime
	settleTime = 0
	searchPause, helloWait, retryPort = 20*time.Millisecond, 400*time.Millisecond, 200*time.Millisecond
	listPorts = func() []PortInfo { return nil }
	t.Cleanup(func() { searchPause, helloWait, retryPort, listPorts, openPort, settleTime = a, b, c, l, o, w })
}

func TestUSB(t *testing.T) {
	fast(t)
	d := &fakeDevice{usb: true, uid: "E004010000000001", mem: make([]byte, 320)}
	silent := true
	listPorts = func() []PortInfo { return []PortInfo{{Name: "COM7", Bridge: true}} }
	openPort = func(string) (io.ReadWriteCloser, error) {
		a, b := net.Pipe()
		if silent {
			silent = false
			go io.Copy(io.Discard, b)
		} else {
			go d.serve(b)
		}
		return a, nil
	}
	s, r := start(t, Options{Port: "COM7"})
	r.until(t, func(s State) bool { return strings.Contains(s.Error, "antwortet keine") })
	st := r.until(t, func(s State) bool { return s.Connected })
	if st.Via != "usb" || st.Info.Key != key {
		t.Fatal(st)
	}
	if u := <-r.tags; u != d.uid {
		t.Fatal(u)
	}
	ctx := context.Background()
	img, err := s.Read(ctx)
	if err != nil || len(img.Mem) != 320 || !img.Locked[79] {
		t.Fatal(img, err)
	}
	target := append([]byte(nil), img.Mem...)
	copy(target, "hello, station")
	if _, err := tag.Write(ctx, s, img, target); err != nil || string(d.mem) != string(target) {
		t.Fatal(err)
	}
	if err := s.WriteBlocks(ctx, "E0", nil); err == nil {
		t.Fatal("wrong tag accepted")
	}
	d.send(map[string]any{"event": "button"})
	<-r.buttons
	d.uid = ""
	d.send(map[string]any{"event": "tag", "uid": ""})
	if u := <-r.tags; u != "" || s.State().Info.UID != "" {
		t.Fatal(u)
	}
	if _, err := s.Read(ctx); !errors.Is(err, ErrNoTag) {
		t.Fatal(err)
	}
	d.conn.Close()
	r.until(t, func(s State) bool { return !s.Connected })
	r.until(t, func(s State) bool { return s.Connected })
}

func TestChoosePorts(t *testing.T) {
	bridge, own, other := PortInfo{Name: "COM5", Bridge: true}, PortInfo{Name: "COM6", Bridge: true, own: true}, PortInfo{Name: "COM7"}
	all := []PortInfo{bridge, own, other}
	for _, c := range []struct {
		ports      []PortInfo
		configured string
		open, ask  string
	}{
		{all, "", "COM6", "COM5"},
		{all, "com5", "COM5", ""},
		{all, "COM9", "", "COM5 COM6"},
		{[]PortInfo{other}, "", "", ""},
	} {
		open, ask := choosePorts(c.ports, c.configured)
		names := []string{}
		for _, p := range ask {
			names = append(names, p.Name)
		}
		if strings.Join(open, " ") != c.open || strings.Join(names, " ") != c.ask {
			t.Errorf("%q: %v %v", c.configured, open, names)
		}
	}
}

func TestCandidatesAndBusyPort(t *testing.T) {
	fast(t)
	old := retryBusy
	retryBusy = 50 * time.Millisecond
	t.Cleanup(func() { retryBusy = old })
	listPorts = func() []PortInfo { return []PortInfo{{Name: "COM5", Bridge: true}} }
	var tries atomic.Int32
	openPort = func(string) (io.ReadWriteCloser, error) {
		if tries.Add(1) < 3 {
			return nil, errors.New("busy")
		}
		a, b := net.Pipe()
		go (&fakeDevice{usb: true}).serve(b)
		return a, nil
	}
	_, r := start(t, Options{})
	r.until(t, func(s State) bool { return len(s.Candidates) == 1 })
	if tries.Load() != 0 {
		t.Fatal("opened a port without asking")
	}
	_, r = start(t, Options{Port: "COM5"})
	r.until(t, func(s State) bool { return strings.Contains(s.Error, "belegt") })
	if st := r.until(t, func(s State) bool { return s.Connected }); st.Candidates != nil {
		t.Fatal(st)
	}
}

func TestNetwork(t *testing.T) {
	fast(t)
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go (&fakeDevice{}).serve(c)
		}
	}()
	hosts := []string{"127.0.0.1:1", l.Addr().String()}
	_, r := start(t, Options{Hosts: hosts, Key: key})
	if st := r.until(t, func(s State) bool { return s.Connected }); st.Via != "wlan" || st.Info.Key != "" {
		t.Fatal(st)
	}
	_, r = start(t, Options{Hosts: hosts, Key: "wrong"})
	r.until(t, func(s State) bool { return strings.Contains(s.Error, "Schlüssel") })
}

// sense simulates the sensor: channels that overlap, light from the housing and a gain.
func sense(color string) Raw {
	v, _ := toLinear(color)
	var r vec
	for i := range r {
		for j := range v {
			r[i] += response[i][j] * v[j] * 9000 * []float64{1.2, 1, 0.7}[j]
		}
		r[i] += 300
	}
	return Raw{R: r[0], G: r[1], B: r[2], Gain: 2}
}

func distance(a, b string) (d float64) {
	x, _ := hex.DecodeString(a[1:])
	y, _ := hex.DecodeString(b[1:])
	for i := range x {
		d = max(d, math.Abs(float64(x[i])-float64(y[i])))
	}
	return d
}

func TestGain(t *testing.T) {
	// A sensor that counts up to 65535, and light in counts at the lowest gain.
	sensor := func(r, g, b float64) func(int) (Raw, error) {
		return func(gain int) (Raw, error) {
			f := gains[gain]
			c := r + g + b
			return Raw{R: min(65535, r*f), G: min(65535, g*f), B: min(65535, b*f), C: min(65535, c*f), Gain: gain, Saturated: c*f > 60000}, nil
		}
	}
	white, _ := measure(3, whiteLimit, sensor(900, 900, 700))
	if white.Gain != 1 || white.Saturated {
		t.Fatal(white)
	}
	c, err := SetWhite(white)
	if err != nil {
		t.Fatal(err)
	}
	look := func(f float64) (string, int) {
		raw, _ := measure(c.Gain, math.Inf(1), sensor(860*f, 650*f, 140*f))
		color, err := c.Color(raw)
		if err != nil {
			t.Fatal(err)
		}
		return color, raw.Gain
	}
	matt, gain := look(1)
	if gain != 1 {
		t.Fatal(gain)
	}
	if shiny, gain := look(3); gain != 1 || distance(shiny, matt) > 45 {
		t.Fatal(matt, shiny, gain)
	}
	// Calibrations from before had no room left. The measurement then uses a lower gain.
	c, _ = SetWhite(Raw{R: 900 * 16, G: 900 * 16, B: 700 * 16, Gain: 2})
	if old, gain := look(3); gain != 1 || distance(old, matt) > 45 {
		t.Fatal(matt, old, gain)
	}
	if old, _ := look(1); distance(old, matt) > 1 {
		t.Fatal(matt, old)
	}
	if raw, _ := measure(3, math.Inf(1), sensor(30000, 30000, 30000)); raw.Gain != 0 || !raw.Saturated {
		t.Fatal(raw)
	}
}

func TestColor(t *testing.T) {
	c, err := SetWhite(sense("#FFFFFF"))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetBlack(sense("#000000")); err != nil {
		t.Fatal(err)
	}
	worst := func() (w float64) {
		for _, want := range []string{"#C82828", "#28A03C", "#2846B4", "#E6B41E", "#7F7F7F"} {
			got, err := c.Color(sense(want))
			if err != nil {
				t.Fatal(err)
			}
			w = max(w, distance(got, want))
		}
		return w
	}
	before := worst()
	for _, s := range []string{"#D01020", "#10A020", "#1030C0", "#F0C010", "#D06010", "#702090"} {
		if err := c.AddSample(sense(s), s); err != nil {
			t.Fatal(err)
		}
	}
	after := worst()
	t.Logf("largest error: %v without, %v with known colors", before, after)
	if after >= before || after > 20 {
		t.Fatal("known colors must improve the result")
	}
	for _, exact := range []string{"#FFFFFF", "#000000"} {
		if got, _ := c.Color(sense(exact)); distance(got, exact) > 6 {
			t.Fatal(exact, got)
		}
	}
	if _, err := c.Color(Raw{Gain: 2, Saturated: true}); err == nil {
		t.Fatal("saturated")
	}
	if _, err := SetWhite(Raw{R: 5, G: 5, B: 5}); err == nil {
		t.Fatal("dark white")
	}
	if c.AddSample(sense("#111111"), "red") == nil {
		t.Fatal("invalid color accepted")
	}
}

func TestFirmwareIsCurrent(t *testing.T) {
	src, err := os.ReadFile("src/main.cpp")
	if err != nil || !strings.Contains(string(src), `kFirmware = "`+FirmwareVersion+`"`) {
		t.Fatal("version differs from the source", err)
	}
	regions, err := firmwareRegions()
	if err != nil {
		t.Fatal(err)
	}
	if regions[0].Data[0] != 0xE9 || regions[1].Data[0] != 0xAA || regions[3].Data[0] != 0xE9 || !bytes.Contains(regions[3].Data, []byte(FirmwareVersion+"\x00")) {
		t.Fatal("the file is not the firmware of this version")
	}
}

// Opening the port can look like a press of BOOT.
func TestButtonAfterConnecting(t *testing.T) {
	fast(t)
	settleTime = 300 * time.Millisecond
	mine, other := net.Pipe()
	r := &recorder{make(chan State, 100), make(chan string, 10), make(chan bool, 10)}
	s := New(Events{State: func(s State) { r.states <- s }, Tag: func(string) {}, Button: func() { r.buttons <- true }, Weight: func(float64, bool) {}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = s.serve(ctx, mine, "usb", "COM1", "", nil); close(done) }()
	defer func() { cancel(); <-done }()
	press := func() { fmt.Fprintln(other, `{"event":"button"}`) }
	go func() {
		lines := bufio.NewScanner(other)
		for lines.Scan() {
			var m map[string]any
			_ = json.Unmarshal(lines.Bytes(), &m)
			fmt.Fprintf(other, `{"id":%v,"ok":true,"device":"filament-station","protocol":1}`+"\n", m["id"])
		}
	}()
	press()
	r.until(t, func(s State) bool { return s.Connected })
	press()
	time.Sleep(400 * time.Millisecond)
	if len(r.buttons) != 0 {
		t.Fatal("a pulse while connecting is not a press")
	}
	press()
	<-r.buttons
}
