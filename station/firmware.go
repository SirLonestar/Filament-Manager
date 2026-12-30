package station

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"errors"
	"io"
	"time"

	"filamentmanager/esp"

	"go.bug.st/serial"
)

// FirmwareVersion is the version of the file below. Both change together with src/main.cpp.
const FirmwareVersion = "0.2.3"

//go:embed firmware/esp32.bin.gz
var firmwareESP32 []byte

func firmwareRegions() ([]esp.Region, error) {
	z, err := gzip.NewReader(bytes.NewReader(firmwareESP32))
	if err != nil {
		return nil, err
	}
	img, err := io.ReadAll(z)
	if err != nil || len(img) < 0x20000 {
		return nil, errors.New("Die mitgelieferte Firmware ist beschädigt")
	}
	// The settings between 0x9000 and 0xE000 stay: WLAN, pins, key and scale.
	return []esp.Region{
		{Offset: 0x1000, Data: img[0x1000:0x8000]}, // boot loader
		{Offset: 0x8000, Data: img[0x8000:0x9000]}, // partition table
		{Offset: 0xE000, Data: img[0xE000:0x10000]},
		{Offset: 0x10000, Data: img[0x10000:]},
	}, nil
}

// WriteFirmware writes the firmware to the board at a serial port that nobody else uses.
func WriteFirmware(port string, progress func(esp.Stage, int)) error {
	regions, err := firmwareRegions()
	if err != nil {
		return err
	}
	p, err := serial.Open(port, &serial.Mode{BaudRate: 115200})
	if err != nil {
		return errors.New("Anschluss " + port + " lässt sich nicht öffnen. Bitte andere Programme schließen, die ihn nutzen, und das USB-Kabel prüfen")
	}
	defer p.Close()
	if err := p.SetReadTimeout(50 * time.Millisecond); err != nil {
		return err
	}
	return esp.Flash(p, regions, progress)
}
