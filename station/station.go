// Package station talks to the Filament-Station, a device with RFID reader, color sensor and
// scale. PROTOKOLL.md describes the messages, src holds the firmware.
package station

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"filamentmanager/tag"

	"go.bug.st/serial"
	"go.bug.st/serial/enumerator"
)

const (
	deviceName   = "filament-station"
	espressifVID = "303A"
	maxLine      = 64 << 10
)

// Variables, so that tests do not have to wait.
var (
	searchPause = 3 * time.Second
	pingPause   = 10 * time.Second
	callTimeout = 15 * time.Second
	helloWait   = 8 * time.Second
	retryPort   = 30 * time.Second
	settleTime  = 2 * time.Second // opening the port can move the line of the BOOT button for a moment
	retryBusy   = 4 * time.Second // another program, such as the page that writes the firmware, holds the port
	retryOther  = 5 * time.Minute // a found port that is probably another device
)

var (
	ErrNotConnected = errors.New("Die Filament-Station ist nicht verbunden")
	ErrNoTag        = errors.New("Auf der Filament-Station wird kein Tag erkannt. Bitte den Tag flach auf den Reader legen")
)

type Wifi struct {
	SSID      string `json:"ssid"`
	Connected bool   `json:"connected"`
	IP        string `json:"ip"`
}

// Bus is what the device found out about the wires to its modules.
type Bus struct {
	SDA      int    `json:"sda"`
	SCL      int    `json:"scl"`
	SDALevel string `json:"sda_level"` // ok, open or low
	SCLLevel string `json:"scl_level"`
	Hint     string `json:"hint"`
	Found    []int  `json:"found"`
	Swapped  []int  `json:"swapped"`

	Elsewhere []int `json:"elsewhere"` // unused pins with the signal of a module
}

// Calibration of the scale. The device keeps it, but writing the firmware clears the device.
type Weigh struct {
	Zero     float64 `json:"zero"`
	Factor   float64 `json:"factor"` // counts per gram, 0 when not calibrated
	Tared    bool    `json:"tared"`
	Overload bool    `json:"overload"`
	Live     bool    `json:"live"` // the display can show the present weight
}

// Info is the answer of the device to "info".
type Info struct {
	Device   string         `json:"device"`
	Protocol int            `json:"protocol"`
	Firmware string         `json:"firmware"`
	Chip     string         `json:"chip"`
	Station  string         `json:"station"` // unique id
	Host     string         `json:"host"`
	Port     int            `json:"port"`
	Key      string         `json:"key,omitempty"` // over USB only
	NFC      bool           `json:"nfc"`
	Color    bool           `json:"color"`
	Display  bool           `json:"display"`
	Scale    bool           `json:"scale"`           // the HX711 delivers values
	Weigh    *Weigh         `json:"weigh,omitempty"` // nil when the firmware is too old or has no pins for it
	UID      string         `json:"uid"`             // the tag that lies on the reader
	Other    string         `json:"other"`           // a tag that OpenPrintTag cannot use
	Wifi     Wifi           `json:"wifi"`
	Bus      []Bus          `json:"diagnosis,omitempty"` // only while a module is missing
	ColorID  int            `json:"color_id"`
	Pins     map[string]int `json:"pins"`
}

type State struct {
	Connected bool   `json:"connected"`
	Via       string `json:"via,omitempty"` // usb or wlan
	Port      string `json:"port,omitempty"`
	Error     string `json:"error,omitempty"`
	Info      *Info  `json:"info,omitempty"`

	Candidates []PortInfo `json:"candidates,omitempty"` // boards that the user could pick
}

// Options say where the device is found. USB goes first.
type Options struct {
	Port  string   // serial port, empty means every board with an USB connection of its own
	Hosts []string // host names or addresses with port
	Key   string
}

type Events struct {
	State  func(State)
	Tag    func(uid string) // empty when the tag was taken away
	Button func()
	Weight func(grams float64, stable bool)
	Signal func(change, spread float64) // raw values of a scale before the calibration
}

type Station struct {
	events Events

	callMu sync.Mutex // the device handles one command at a time
	mu     sync.Mutex
	link   *link
	state  State
}

func New(e Events) *Station { return &Station{events: e} }

func (s *Station) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.state
	if st.Info != nil {
		c := *st.Info
		st.Info = &c
	}
	return st
}

func (s *Station) setState(change func(*State)) {
	s.mu.Lock()
	before, _ := json.Marshal(s.state)
	change(&s.state)
	after, _ := json.Marshal(s.state)
	s.mu.Unlock()
	if string(before) != string(after) {
		s.events.State(s.State())
	}
}

// --- finding the device ----------------------------------------------------------------------

type PortInfo struct {
	Name    string `json:"name"`
	Product string `json:"product"`
	Bridge  bool   `json:"bridge"` // a serial converter that ESP32 boards commonly use
	own     bool   // the chip has an USB connection of its own
}

// Ports lists the USB serial ports. Printers use the same converters, so the user picks the port.
func Ports() []PortInfo {
	list := []PortInfo{}
	ports, _ := enumerator.GetDetailedPortsList()
	for _, p := range ports {
		if !p.IsUSB {
			continue
		}
		vid := strings.ToUpper(p.VID)
		list = append(list, PortInfo{Name: p.Name, Product: p.Product, Bridge: vid == "1A86" || vid == "10C4" || vid == "0403" || vid == espressifVID, own: vid == espressifVID})
	}
	return list
}

// choosePorts returns the ports to open. If there is none, it returns the boards to ask the user about.
func choosePorts(ports []PortInfo, configured string) (open []string, ask []PortInfo) {
	for _, p := range ports {
		switch {
		case configured == "" && p.own || configured != "" && strings.EqualFold(p.Name, configured):
			open = append(open, p.Name)
		case p.Bridge:
			ask = append(ask, p)
		}
	}
	if configured != "" && len(open) > 0 {
		ask = nil
	}
	return open, ask
}

// serialPort turns the empty reads after a timeout into waiting.
type serialPort struct{ serial.Port }

func (p serialPort) Read(b []byte) (int, error) {
	for {
		if n, err := p.Port.Read(b); n > 0 || err != nil {
			return n, err
		}
	}
}

func openSerial(name string) (io.ReadWriteCloser, error) {
	mode := &serial.Mode{BaudRate: 115200}
	for _, p := range listPorts() {
		if p.Name == name && p.Bridge && !p.own {
			// DTR and RTS of a converter lead to BOOT and reset. Both stay off, so nothing happens there.
			mode.InitialStatusBits = &serial.ModemOutputBits{}
		}
	}
	p, err := serial.Open(name, mode)
	if err != nil {
		return nil, err
	}
	_ = p.SetReadTimeout(300 * time.Millisecond)
	return serialPort{p}, nil
}

// Replaced in tests.
var (
	listPorts = Ports
	openPort  = openSerial
)

// Run keeps a connection to the device until the context ends.
func (s *Station) Run(ctx context.Context, o Options) {
	retry := map[string]time.Time{} // ports that failed, and when to try them again
	pause := retryPort
	if o.Port == "" {
		pause = retryOther
	}
	busy := retryBusy
	if o.Key != "" {
		busy = pause // every attempt interrupts the connection over the network
	}
	var candidates []PortInfo
	port := func() string {
		var present []string
		present, candidates = choosePorts(listPorts(), o.Port)
		for name := range retry {
			if !slices.Contains(present, name) {
				delete(retry, name)
			}
		}
		for _, name := range present {
			if time.Now().After(retry[name]) {
				return name
			}
		}
		return ""
	}
	defer s.setState(func(st *State) { *st = State{} })
	for ctx.Err() == nil {
		message := ""
		if name := port(); name != "" {
			if rw, err := openPort(name); err != nil {
				retry[name] = time.Now().Add(busy)
				message = "Anschluss " + name + " ist belegt. Bitte andere Programme schließen, die ihn nutzen, auch eine Browserseite zum Aufspielen der Firmware."
			} else if err := s.serve(ctx, rw, "usb", name, "", nil); errors.Is(err, errNoAnswer) {
				retry[name] = time.Now().Add(pause)
				message = "An " + name + " antwortet keine Filament-Station. Ist die Firmware aufgespielt?"
			}
		} else if o.Key != "" {
			for _, host := range o.Hosts {
				c, err := (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 10 * time.Second}).DialContext(ctx, "tcp", host)
				if err != nil {
					continue
				}
				// USB takes over as soon as it is plugged in, because only USB can change the settings.
				err = s.serve(ctx, c, "wlan", host, o.Key, func() bool { return port() != "" })
				if errors.Is(err, errWrongKey) {
					message = "Die Station nimmt den Schlüssel nicht an. Bitte einmal per USB verbinden."
				}
				break
			}
		}
		s.setState(func(st *State) {
			if message == "" && len(retry) > 0 && !st.Connected {
				return // keep the message about the port
			}
			if message == "" && o.Port != "" && len(candidates) > 0 {
				message = "An " + o.Port + " ist nichts angeschlossen."
			}
			*st = State{Error: message, Candidates: candidates}
		})
		select {
		case <-ctx.Done():
		case <-time.After(searchPause):
		}
	}
}

// --- one connection --------------------------------------------------------------------------

var (
	errNoAnswer = errors.New("keine Antwort")
	errWrongKey = errors.New("falscher Schlüssel")
)

type message struct {
	ID     int64           `json:"id"`
	OK     bool            `json:"ok"`
	Error  string          `json:"error"`
	Event  string          `json:"event"`
	Nonce  string          `json:"nonce"`
	Device string          `json:"device"`
	UID    string          `json:"uid"`
	Grams  *float64        `json:"grams"`
	Stable bool            `json:"stable"`
	Change *float64        `json:"change"`
	Spread float64         `json:"spread"`
	raw    json.RawMessage `json:"-"`
}

type link struct {
	rw      io.ReadWriteCloser
	mu      sync.Mutex
	next    int64
	waiting map[int64]chan message
	hello   chan string
	events  chan message
	done    chan struct{} // closed when the connection is lost
}

func newLink(rw io.ReadWriteCloser) *link {
	l := &link{rw: rw, waiting: map[int64]chan message{}, hello: make(chan string, 1), events: make(chan message, 64), done: make(chan struct{})}
	go l.receive()
	return l
}

func (l *link) receive() {
	defer close(l.done)
	r := bufio.NewReaderSize(l.rw, maxLine)
	for {
		line, err := r.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			return
		}
		var m message
		if json.Unmarshal(line, &m) != nil { // boot messages of the chip
			continue
		}
		m.raw = append(json.RawMessage(nil), line...)
		switch {
		case m.Event == "hello":
			select {
			case l.hello <- m.Nonce:
			default:
			}
		case m.Event != "":
			select {
			case l.events <- m:
			default:
			}
		default:
			l.mu.Lock()
			c := l.waiting[m.ID]
			delete(l.waiting, m.ID)
			l.mu.Unlock()
			if c != nil {
				c <- m
			}
		}
	}
}

func (l *link) call(ctx context.Context, timeout time.Duration, cmd string, args map[string]any, out any) error {
	c := make(chan message, 1)
	l.mu.Lock()
	l.next++
	id := l.next
	l.waiting[id] = c
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.waiting, id)
		l.mu.Unlock()
	}()
	req := map[string]any{"id": id, "cmd": cmd}
	for k, v := range args {
		req[k] = v
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if _, err := l.rw.Write(append(raw, '\n')); err != nil {
		return ErrNotConnected
	}
	select {
	case m := <-c:
		if !m.OK {
			err := deviceError(m.Error)
			if m.Change != nil && (m.Error == "too_light" || m.Error == "noisy") {
				err = fmt.Errorf("%w (Signaländerung %.0f, Schwankung %.0f)", err, *m.Change, m.Spread)
			}
			return err
		}
		if out != nil {
			return json.Unmarshal(m.raw, out)
		}
		return nil
	case <-l.done:
		return ErrNotConnected
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(timeout):
		return errNoAnswer
	}
}

func deviceError(code string) error {
	switch code {
	case "no_tag":
		return ErrNoTag
	case "wrong_tag":
		return errors.New("Dieser Tag passt nicht. OpenPrintTag braucht NFC-V-Tags wie ICODE SLIX2, NTAG und MIFARE gehen nicht")
	case "wrong_key":
		return errWrongKey
	case "no_reader":
		return errors.New("Die Filament-Station findet ihren RFID-Reader nicht. Bitte die Kabel prüfen")
	case "several_tags":
		return errors.New("Auf der Filament-Station liegen mehrere Tags. Bitte nur einen auflegen")
	case "other_tag":
		return errors.New("auf dem Reader liegt ein anderer Tag")
	case "read_failed":
		return errors.New("Der Tag ließ sich nicht vollständig lesen. Bitte ruhig auflegen und noch einmal versuchen")
	case "no_sensor":
		return errors.New("Die Filament-Station findet ihren Farbsensor nicht. Bitte die Kabel prüfen")
	case "no_scale":
		return errors.New("Die Filament-Station findet ihre Waage nicht. Bitte die Kabel zum HX711 prüfen")
	case "scale_overload":
		return errors.New("Die Waage liefert keinen brauchbaren Messwert. Entweder ist ein Kabel der Wägezelle lose oder sie ist überlastet")
	case "not_tared":
		return errors.New("Bitte zuerst die leere Waage nullen")
	case "too_light":
		return errors.New("Die Waage spürt das Gewicht kaum. War sie beim Nullen leer? Sonst kann sich die Wägezelle nicht frei biegen oder eine der Adern E+ und E- hat keinen Kontakt")
	case "noisy":
		return errors.New("Die Messwerte der Waage springen zu stark. Vermutlich hat eine Ader der Wägezelle oder ein Kabel zum HX711 schlechten Kontakt")
	case "unstable":
		return errors.New("Die Waage ist noch unruhig. Bitte kurz warten und noch einmal versuchen")
	case "usb_only":
		return errors.New("Das geht nur, wenn die Station per USB angeschlossen ist")
	case "bad_pin":
		return errors.New("Dieser Pin ist nicht möglich")
	}
	return fmt.Errorf("Die Filament-Station meldet einen Fehler (%s)", code)
}

// Mac proves the key without sending it.
func Mac(key, nonce string) string {
	h := hmac.New(sha256.New, []byte(key))
	h.Write([]byte(nonce))
	return strings.ToUpper(hex.EncodeToString(h.Sum(nil)))
}

func (l *link) greet(ctx context.Context, key string) (*Info, error) {
	info := &Info{}
	if key != "" {
		select {
		case nonce := <-l.hello:
			if err := l.call(ctx, helloWait, "auth", map[string]any{"mac": Mac(key, nonce)}, nil); err != nil {
				return nil, err
			}
		case <-l.done:
			return nil, errNoAnswer
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(helloWait):
			return nil, errNoAnswer
		}
	}
	// Opening the port restarts some boards, so the first questions can get lost.
	for start := time.Now(); time.Since(start) < helloWait; {
		err := l.call(ctx, helloWait/8, "info", nil, info)
		if err == nil && info.Device == deviceName {
			return info, nil
		}
		if err != nil && !errors.Is(err, errNoAnswer) {
			return nil, errNoAnswer
		}
	}
	return nil, errNoAnswer
}

func (s *Station) serve(ctx context.Context, rw io.ReadWriteCloser, via, port, key string, replaced func() bool) error {
	l := newLink(rw)
	defer func() { rw.Close(); <-l.done }()
	info, err := l.greet(ctx, key)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.link = l
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.link = nil
		s.mu.Unlock()
	}()
	s.setState(func(st *State) { *st = State{Connected: true, Via: via, Port: port, Info: info} })
	if info.UID != "" {
		s.events.Tag(info.UID)
	}
	connected := time.Now()
	ping := time.NewTicker(pingPause)
	defer ping.Stop()
	look := time.NewTicker(searchPause)
	defer look.Stop()
	lost := make(chan struct{}, 1)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-l.done:
			return ErrNotConnected
		case <-lost:
			return ErrNotConnected
		case <-look.C:
			if replaced != nil && replaced() {
				return nil
			}
		case <-ping.C:
			go func() {
				if err := s.call(ctx, "ping", nil, nil); errors.Is(err, errNoAnswer) {
					select {
					case lost <- struct{}{}:
					default:
					}
				}
			}()
		case m := <-l.events:
			switch m.Event {
			case "tag":
				s.setState(func(st *State) {
					if st.Info != nil {
						c := *st.Info
						c.UID = m.UID
						st.Info = &c
					}
				})
				s.events.Tag(m.UID)
			case "button":
				if time.Since(connected) > settleTime {
					s.events.Button()
				}
			case "weight":
				if m.Grams != nil {
					s.events.Weight(*m.Grams, m.Stable)
				}
			case "signal":
				if m.Change != nil && s.events.Signal != nil {
					s.events.Signal(*m.Change, m.Spread)
				}
			case "status":
				go s.Refresh(ctx)
			}
		}
	}
}

func (s *Station) call(ctx context.Context, cmd string, args map[string]any, out any) error {
	s.callMu.Lock()
	defer s.callMu.Unlock()
	s.mu.Lock()
	l := s.link
	s.mu.Unlock()
	if l == nil {
		return ErrNotConnected
	}
	return l.call(ctx, callTimeout, cmd, args, out)
}

// --- commands --------------------------------------------------------------------------------

// Refresh asks the device for its state.
func (s *Station) Refresh(ctx context.Context) error {
	info := &Info{}
	if err := s.call(ctx, "info", nil, info); err != nil {
		return err
	}
	s.setState(func(st *State) {
		if st.Connected {
			st.Info = info
		}
	})
	return nil
}

// SetWifi stores the access to the home network on the device. An empty name removes it.
func (s *Station) SetWifi(ctx context.Context, ssid, password string) error {
	if err := s.call(ctx, "wifi", map[string]any{"ssid": ssid, "password": password}, nil); err != nil {
		return err
	}
	return s.Refresh(ctx)
}

// SetPins changes the wiring. The device restarts afterwards.
func (s *Station) SetPins(ctx context.Context, pins map[string]int) error {
	if err := s.call(ctx, "config", map[string]any{"pins": pins}, nil); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.link != nil {
		s.link.rw.Close() // connect again after the restart
	}
	return nil
}

// Tare makes the present weight the zero point.
func (s *Station) Tare(ctx context.Context) error {
	return s.scale(ctx, map[string]any{"action": "tare"})
}

// CalibrateScale tells the scale the weight that lies on it.
func (s *Station) CalibrateScale(ctx context.Context, grams float64) error {
	return s.scale(ctx, map[string]any{"action": "calibrate", "grams": grams})
}

// RestoreScale brings back an earlier calibration.
func (s *Station) RestoreScale(ctx context.Context, zero, factor float64) error {
	return s.scale(ctx, map[string]any{"action": "set", "zero": zero, "factor": factor})
}

func (s *Station) scale(ctx context.Context, args map[string]any) error {
	if err := s.call(ctx, "scale", args, nil); err != nil {
		return err
	}
	return s.Refresh(ctx)
}

// Live asks the display for the present weight.
type Live struct {
	Empty *float64 `json:"empty,omitempty"` // to show the remaining filament as well
	Note  string   `json:"note"`            // shown instead of the rest when it is unknown
}

// ShowLive is like Show with the weight in the middle. The lines appear while the scale is missing.
func (s *Station) ShowLive(ctx context.Context, title string, lines []string, color string, seconds int, live Live) error {
	return s.call(ctx, "display", map[string]any{"title": title, "lines": lines, "color": color, "seconds": seconds, "live": live}, nil)
}

// Show writes to the display. The text stays until the time is over or the tag changes.
func (s *Station) Show(ctx context.Context, title string, lines []string, color string, seconds int) error {
	return s.call(ctx, "display", map[string]any{"title": title, "lines": lines, "color": color, "seconds": seconds}, nil)
}

// Measure reads the color sensor with the given gain, or with a lower one if it is too bright.
func (s *Station) Measure(ctx context.Context, gain int) (Raw, error) {
	return measure(gain, math.Inf(1), s.color(ctx))
}

// MeasureWhite picks the gain for a new calibration.
func (s *Station) MeasureWhite(ctx context.Context) (Raw, error) {
	return measure(len(gains)-1, whiteLimit, s.color(ctx))
}

func (s *Station) color(ctx context.Context) func(int) (Raw, error) {
	return func(gain int) (Raw, error) {
		var r Raw
		err := s.call(ctx, "color", map[string]any{"gain": gain}, &r)
		return r, err
	}
}

// --- tag.Reader ------------------------------------------------------------------------------

func (s *Station) Name() string { return "Filament-Station" }

func (s *Station) Read(ctx context.Context) (*tag.Image, error) {
	var r struct {
		UID        string `json:"uid"`
		BlockSize  int    `json:"block_size"`
		Mem        string `json:"mem"`
		Unreadable []int  `json:"unreadable"`
	}
	if err := s.call(ctx, "read", nil, &r); err != nil {
		return nil, err
	}
	mem, err := hex.DecodeString(r.Mem)
	if err != nil || r.BlockSize <= 0 || len(mem)%r.BlockSize != 0 {
		return nil, errors.New("Die Filament-Station hat unlesbare Daten geschickt")
	}
	img := &tag.Image{UID: r.UID, BlockSize: r.BlockSize, Mem: mem, Locked: map[int]bool{}}
	for _, i := range r.Unreadable {
		img.Locked[i] = true
	}
	return img, nil
}

func (s *Station) WriteBlocks(ctx context.Context, uid string, blocks []tag.Block) error {
	list := make([]map[string]any, len(blocks))
	for i, b := range blocks {
		list[i] = map[string]any{"i": b.Index, "d": strings.ToUpper(hex.EncodeToString(b.Data))}
	}
	return s.call(ctx, "write", map[string]any{"uid": uid, "blocks": list}, nil)
}

// Address joins host and port.
func Address(host string, port int) string { return net.JoinHostPort(host, strconv.Itoa(port)) }
