// Package device reads the color scanner.
package device

import (
	"context"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"go.bug.st/serial"
	"go.bug.st/serial/enumerator"
)

// Scan is one measurement of the BIQU AJAX TD1S.
type Scan struct {
	Color string    `json:"color"`        // #RRGGBB
	TD    *float64  `json:"td,omitempty"` // missing when the sensor cannot measure it
	At    time.Time `json:"at"`
}

type Status struct {
	Connected bool   `json:"connected"`
	Port      string `json:"port,omitempty"`
	Error     string `json:"error,omitempty"`
}

const (
	td1VID        = "E4B2"
	td1PID        = "0045"
	searchPause   = 3 * time.Second
	readPause     = 500 * time.Millisecond
	handshakeWait = 5 * time.Second
)

func findTD1() string {
	ports, err := enumerator.GetDetailedPortsList()
	if err != nil {
		return ""
	}
	for _, p := range ports {
		if strings.EqualFold(p.VID, td1VID) && strings.EqualFold(p.PID, td1PID) {
			return p.Name
		}
	}
	return ""
}

// WatchTD1S connects to the scanner whenever it is plugged in, until the context ends.
// A configured port is used in place of the search by USB id.
func WatchTD1S(ctx context.Context, configuredPort string, onScan func(Scan), onStatus func(Status)) {
	var last Status
	report := func(s Status) {
		if s != last {
			last = s
			onStatus(s)
		}
	}
	defer report(Status{})
	for ctx.Err() == nil {
		name := configuredPort
		if name == "" {
			name = findTD1()
		}
		if name == "" {
			report(Status{})
		} else if port, err := serial.Open(name, &serial.Mode{BaudRate: 115200}); err != nil {
			report(Status{Port: name, Error: "Anschluss " + name + " ist belegt oder nicht erreichbar. Läuft HueForge?"})
		} else {
			report(Status{Connected: true, Port: name})
			_ = port.SetReadTimeout(readPause)
			err := listen(ctx, port, onScan)
			port.Close()
			if err != nil {
				report(Status{})
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(searchPause):
		}
	}
}

type port interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
}

// listen runs the start sequence and then waits for measurements. The scanner starts to report
// after a host asked for its error file.
func listen(ctx context.Context, p port, onScan func(Scan)) error {
	request := func() error {
		_, err := p.Write([]byte("retrieve file\nerrors.txt\n"))
		return err
	}
	if err := request(); err != nil {
		return err
	}
	asked := time.Now()
	ready := false
	// The remaining lines of the error file: size, block count, then two lines for each block.
	fileLines, blocks := 0, 0
	var line []byte
	buf := make([]byte, 256)
	for ctx.Err() == nil {
		n, err := p.Read(buf)
		if err != nil {
			return err
		}
		if n == 0 && !ready && time.Since(asked) > handshakeWait {
			if err := request(); err != nil {
				return err
			}
			asked = time.Now()
		}
		for _, c := range buf[:n] {
			if c != '\n' {
				if len(line) < 4096 {
					line = append(line, c)
				}
				continue
			}
			text := strings.TrimSpace(string(line))
			line = line[:0]
			if scan, err := parseScan(text); err == nil {
				ready = true
				fileLines = 0
				onScan(scan)
				continue
			}
			switch {
			case fileLines == 0 && !ready && text == "ready":
				ready = true
				fileLines = 1
			case text == "No file named errors.txt":
				ready = true
			case fileLines == 1: // size
				fileLines = 2
			case fileLines == 2: // number of blocks
				blocks, _ = strconv.Atoi(text)
				fileLines = 0
				if blocks > 0 {
					fileLines = 3
				}
			case fileLines == 3: // size of the block
				fileLines = 4
			case fileLines == 4: // content of the block
				if _, err := p.Write([]byte("ready\n")); err != nil {
					return err
				}
				blocks--
				fileLines = 0
				if blocks > 0 {
					fileLines = 3
				}
			}
		}
	}
	return ctx.Err()
}

// parseScan reads a line such as "uid,brand,type,name,TD,RRGGBB".
func parseScan(line string) (Scan, error) {
	parts := strings.Split(line, ",")
	if len(parts) < 6 {
		return Scan{}, errors.New("keine Messung")
	}
	td, err := strconv.ParseFloat(strings.TrimSpace(parts[4]), 64)
	if err != nil {
		return Scan{}, err
	}
	color := strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(parts[5]), "#"))
	if b, err := hex.DecodeString(color); err != nil || len(b) != 3 {
		return Scan{}, errors.New("keine Farbe in der Messung")
	}
	return Scan{Color: "#" + color, TD: &td, At: time.Now()}, nil
}
