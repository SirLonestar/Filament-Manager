// Package esp writes firmware to an ESP32 over its serial port. It talks to the loader in the ROM of
// the chip, as described in https://docs.espressif.com/projects/esptool/en/latest/esp32/advanced-topics/serial-protocol.html
package esp

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"go.bug.st/serial"
)

// Port is the part of serial.Port that is needed here. A read returns no data after a short time.
type Port interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	SetDTR(bool) error
	SetRTS(bool) error
	SetMode(*serial.Mode) error
	ResetInputBuffer() error
}

// Region is a part of the flash memory.
type Region struct {
	Offset uint32
	Data   []byte
}

type Stage string

const (
	Connecting Stage = "connect"
	PressBoot  Stage = "boot" // the board does not start its loader by itself
	Erasing    Stage = "erase"
	Writing    Stage = "write"
	Checking   Stage = "check"
)

var (
	ErrNoChip    = errors.New("Das Board antwortet nicht. Halte die Taste BOOT gedrückt und versuche es noch einmal. Prüfe auch, ob es der richtige Anschluss und ein USB-Datenkabel ist")
	ErrWrongChip = errors.New("Auf diesem Board sitzt kein klassischer ESP32. Es wurde nichts geändert")
	errTimeout   = errors.New("Das Board hat während der Übertragung nicht geantwortet")
)

// Variables, so that tests do not have to wait.
var connectTime = 30 * time.Second

const (
	slowBaud  = 115200
	fastBaud  = 460800
	flashSize = 4 << 20
	blockSize = 0x400
	chipReg   = 0x40001000
	chipESP32 = 0x00F01D83

	cmdBegin     = 0x02
	cmdData      = 0x03
	cmdSync      = 0x08
	cmdReadReg   = 0x0A
	cmdSetParams = 0x0B
	cmdAttach    = 0x0D
	cmdBaud      = 0x0F
	cmdMD5       = 0x13
)

type loader struct {
	port     Port
	progress func(Stage, int)
	in       []byte
}

// Flash writes the regions that differ and starts the firmware. progress gets a percentage while writing.
// Everything outside of the regions stays as it is.
func Flash(port Port, regions []Region, progress func(Stage, int)) error {
	l := &loader{port: port, progress: progress}
	defer l.start()
	var err error
	for _, baud := range []int{fastBaud, slowBaud} { // some cables and converters fail at the higher speed
		if err = l.connect(); err != nil {
			return err
		}
		if err = l.write(regions, baud); err == nil {
			return nil
		}
		l.mode(slowBaud)
	}
	return fmt.Errorf("%w. Bitte noch einmal aufspielen, das Board ist nicht beschädigt", err)
}

func (l *loader) mode(baud int) {
	// Without the status bits the library would switch both lines on.
	_ = l.port.SetMode(&serial.Mode{BaudRate: baud, InitialStatusBits: &serial.ModemOutputBits{}})
}

// lines sets EN and IO0 through the two transistors on the board: RTS pulls EN low, DTR pulls IO0 low.
func (l *loader) lines(dtr, rts bool) {
	_ = l.port.SetDTR(dtr)
	_ = l.port.SetRTS(rts)
	_ = l.port.SetDTR(dtr) // some Windows drivers pass a change of RTS on only together with DTR
}

func (l *loader) start() {
	l.mode(slowBaud)
	l.lines(false, true)
	time.Sleep(100 * time.Millisecond)
	l.lines(false, false)
}

func (l *loader) connect() error {
	l.progress(Connecting, 0)
	l.mode(slowBaud)
	sync := append([]byte{7, 7, 0x12, 0x20}, bytes.Repeat([]byte{0x55}, 32)...)
	for begin, try := time.Now(), 0; time.Since(begin) < connectTime; try++ {
		if try == 4 {
			l.progress(PressBoot, 0)
		}
		l.lines(false, true)
		time.Sleep(100 * time.Millisecond)
		l.lines(true, false)
		// Boards with a large capacitor at EN start later.
		time.Sleep([]time.Duration{50, 550}[try%2] * time.Millisecond)
		l.lines(false, false)
		for range 5 {
			_ = l.port.ResetInputBuffer()
			l.in = nil
			if _, _, err := l.command(cmdSync, sync, 0, 150*time.Millisecond); err != nil {
				continue
			}
			time.Sleep(100 * time.Millisecond) // the chip answers eight times
			_ = l.port.ResetInputBuffer()
			l.in = nil
			value, _, err := l.command(cmdReadReg, words(chipReg), 0, time.Second)
			if err != nil {
				continue
			}
			if value != chipESP32 {
				return ErrWrongChip
			}
			return nil
		}
	}
	return ErrNoChip
}

func (l *loader) write(regions []Region, baud int) error {
	if baud != slowBaud {
		if _, _, err := l.command(cmdBaud, words(l.romBaud(baud), 0), 0, time.Second); err != nil {
			return err
		}
		l.mode(baud)
		time.Sleep(50 * time.Millisecond)
		_ = l.port.ResetInputBuffer()
		l.in = nil
	}
	if _, err := l.check(cmdAttach, words(0, 0), 0, 3*time.Second); err != nil {
		return err
	}
	if _, err := l.check(cmdSetParams, words(0, flashSize, 64<<10, 4<<10, 256, 0xFFFF), 0, 3*time.Second); err != nil {
		return err
	}
	// The ROM could unpack compressed data as well, but it then writes up to 32 KB behind the end of a
	// region, and the settings of the station are stored there.
	type job struct {
		offset uint32
		data   []byte
	}
	var jobs []job
	total := 0
	for _, r := range regions {
		data := append([]byte(nil), r.Data...)
		for len(data)%blockSize != 0 {
			data = append(data, 0xFF)
		}
		if int(r.Offset)+len(data) > flashSize || r.Offset%0x1000 != 0 {
			return errors.New("Die Firmware passt nicht auf das Board")
		}
		l.progress(Checking, 0)
		same, err := l.holds(r.Offset, data)
		if err != nil {
			return err
		}
		if !same {
			jobs = append(jobs, job{r.Offset, data})
			total += len(data)
		}
	}
	sent := 0
	for _, j := range jobs {
		l.progress(Erasing, sent*100/total)
		blocks := len(j.data) / blockSize
		if _, err := l.check(cmdBegin, words(uint32(len(j.data)), uint32(blocks), blockSize, j.offset), 0, 10*time.Second+perMB(30, len(j.data))); err != nil {
			return err
		}
		for i := range blocks {
			part := j.data[i*blockSize : (i+1)*blockSize]
			sum := byte(0xEF)
			for _, c := range part {
				sum ^= c
			}
			if _, err := l.check(cmdData, append(words(blockSize, uint32(i), 0, 0), part...), uint32(sum), 5*time.Second); err != nil {
				return err
			}
			sent += blockSize
			l.progress(Writing, sent*100/total)
		}
		// The answer to another command means that the last block is stored.
		if _, _, err := l.command(cmdReadReg, words(chipReg), 0, 3*time.Second); err != nil {
			return err
		}
		l.progress(Checking, sent*100/total)
		same, err := l.holds(j.offset, j.data)
		if err != nil {
			return err
		}
		if !same {
			return errors.New("Die Prüfung nach dem Schreiben ist fehlgeschlagen")
		}
	}
	return nil
}

// romBaud corrects the speed for the error in the clock that the ROM measured at the start.
func (l *loader) romBaud(baud int) uint32 {
	cali, _, err1 := l.command(cmdReadReg, words(0x3FF5F06C), 0, time.Second)
	fuse, _, err2 := l.command(cmdReadReg, words(0x3FF5A010), 0, time.Second)
	freq := float64(cali>>7&0x1FFFFFF) * 15625 * float64(fuse&0xFF) / 40
	crystal := 26e6
	if freq > 33e6 {
		crystal = 40e6
	}
	if ratio := freq / crystal; err1 == nil && err2 == nil && ratio > 0.8 && ratio < 1.2 {
		return uint32(float64(baud) * ratio)
	}
	return uint32(baud)
}

func perMB(seconds, size int) time.Duration {
	return time.Duration(seconds) * time.Second * time.Duration(size) / (1 << 20)
}

// holds compares the checksum of the flash memory.
func (l *loader) holds(offset uint32, data []byte) (bool, error) {
	body, err := l.check(cmdMD5, words(offset, uint32(len(data)), 0, 0), 0, 5*time.Second+perMB(8, len(data)))
	if err != nil {
		return false, err
	}
	sum := md5.Sum(data)
	return string(body) == hex.EncodeToString(sum[:]), nil
}

// --- packets ---------------------------------------------------------------------------------

func words(v ...uint32) []byte {
	var b []byte
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, x)
	}
	return b
}

// check runs a command and returns its answer without the status.
func (l *loader) check(op byte, data []byte, sum uint32, timeout time.Duration) ([]byte, error) {
	_, body, err := l.command(op, data, sum, timeout)
	if err != nil {
		return nil, err
	}
	if len(body) < 4 {
		return nil, errors.New("Das Board hat unverständlich geantwortet")
	}
	status := body[len(body)-4:]
	if status[0] != 0 {
		return nil, fmt.Errorf("Das Board meldet Fehler %d bei Befehl %d", status[1], op)
	}
	return body[:len(body)-4], nil
}

func (l *loader) command(op byte, data []byte, sum uint32, timeout time.Duration) (uint32, []byte, error) {
	p := []byte{0, op}
	p = binary.LittleEndian.AppendUint16(p, uint16(len(data)))
	p = binary.LittleEndian.AppendUint32(p, sum)
	p = append(p, data...)
	frame := []byte{0xC0}
	for _, c := range p {
		switch c {
		case 0xC0:
			frame = append(frame, 0xDB, 0xDC)
		case 0xDB:
			frame = append(frame, 0xDB, 0xDD)
		default:
			frame = append(frame, c)
		}
	}
	if _, err := l.port.Write(append(frame, 0xC0)); err != nil {
		return 0, nil, err
	}
	for end := time.Now().Add(timeout); ; {
		a, err := l.packet(end)
		if err != nil {
			return 0, nil, err
		}
		if len(a) >= 8 && a[0] == 1 && a[1] == op {
			return binary.LittleEndian.Uint32(a[4:]), a[8:], nil
		}
	}
}

// packet returns the next packet. Text that the chip prints at the start is skipped.
func (l *loader) packet(end time.Time) ([]byte, error) {
	buf := make([]byte, 4096)
	for {
		if from := bytes.IndexByte(l.in, 0xC0); from < 0 {
			l.in = nil
		} else if to := bytes.IndexByte(l.in[from+1:], 0xC0); to == 0 {
			l.in = l.in[from+1:] // the end of one packet and the start of the next
			continue
		} else if to > 0 {
			raw := l.in[from+1 : from+1+to]
			l.in = l.in[from+1+to+1:]
			raw = bytes.ReplaceAll(raw, []byte{0xDB, 0xDC}, []byte{0xC0})
			return bytes.ReplaceAll(raw, []byte{0xDB, 0xDD}, []byte{0xDB}), nil
		}
		if time.Now().After(end) {
			return nil, errTimeout
		}
		n, err := l.port.Read(buf)
		if err != nil {
			return nil, err
		}
		l.in = append(l.in, buf[:n]...)
	}
}
