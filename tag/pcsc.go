package tag

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// transmitter sends one APDU to the tag.
type transmitter interface {
	Transmit([]byte) ([]byte, error)
}

const pcscBlockSize = 4

var errNotNFCV = errors.New("das ist kein NFC-V-Tag. OpenPrintTag braucht ISO 15693, zum Beispiel ICODE SLIX2")

// PCSC drives any desktop reader with ISO 15693 support through the PC/SC service of the
// operating system, for example the ACS ACR1552U.
type PCSC struct {
	Reader string // name of the reader, empty means every connected one
}

// commands are the APDUs a reader uses for the memory of an ISO 15693 tag.
type commands struct {
	read  func(block int) []byte
	write func(b Block) []byte
}

var (
	// READ BINARY and UPDATE BINARY as defined by PC/SC part 3.
	standardCommands = commands{
		func(n int) []byte { return []byte{0xFF, 0xB0, 0, byte(n), pcscBlockSize} },
		func(b Block) []byte {
			return append([]byte{0xFF, 0xD6, 0, byte(b.Index), byte(len(b.Data))}, b.Data...)
		},
	}
	// Identiv documents these for the uTrust F family instead (Read and Write Single Block).
	identivCommands = commands{
		func(n int) []byte { return []byte{0xFF, 0xFC, 0, 0, 2, 0x20, byte(n), 0} },
		func(b Block) []byte {
			return append([]byte{0xFF, 0xFC, 0, 0, byte(2 + len(b.Data)), 0x21, byte(b.Index)}, b.Data...)
		},
	}
)

var identivName = regexp.MustCompile(`(?i)identiv|utrust|hirsch`)

func commandsFor(reader string) commands {
	if identivName.MatchString(reader) {
		return identivCommands
	}
	return standardCommands
}

func (p *PCSC) Name() string { return "PC/SC-Reader" }

func apdu(t transmitter, cmd ...byte) ([]byte, error) {
	rsp, err := t.Transmit(cmd)
	if err != nil {
		return nil, err
	}
	if len(rsp) < 2 || rsp[len(rsp)-2] != 0x90 || rsp[len(rsp)-1] != 0 {
		return nil, fmt.Errorf("Reader meldet Fehler %X", rsp)
	}
	return rsp[:len(rsp)-2], nil
}

func cardUID(t transmitter) (string, error) {
	uid, err := apdu(t, 0xFF, 0xCA, 0, 0, 0)
	if err != nil {
		return "", err
	}
	if len(uid) != 8 || (uid[7] != 0xE0 && uid[0] != 0xE0) {
		return "", errNotNFCV
	}
	if uid[7] == 0xE0 { // PC/SC reports the least significant byte first
		for i, j := 0, 7; i < j; i, j = i+1, j-1 {
			uid[i], uid[j] = uid[j], uid[i]
		}
	}
	return strings.ToUpper(hex.EncodeToString(uid)), nil
}

func readBlock(t transmitter, c commands, block int) ([]byte, error) {
	data, err := apdu(t, c.read(block)...)
	if err == nil && len(data) != pcscBlockSize {
		err = errors.New("falsche Blockgröße")
	}
	return data, err
}

func readCard(t transmitter, c commands) (*Image, error) {
	uid, err := cardUID(t)
	if err != nil {
		return nil, err
	}
	img := &Image{UID: uid, BlockSize: pcscBlockSize, Locked: map[int]bool{}}
	for block := 0; block < 256; block++ {
		data, err := readBlock(t, c, block)
		if err != nil {
			// The end of the memory answers with an error too, a second try tells them apart.
			if data, err = readBlock(t, c, block); err != nil {
				if block == 0 {
					return nil, fmt.Errorf("der Reader erkennt den Tag, kann seinen Speicher aber nicht lesen: %w", err)
				}
				break
			}
		}
		img.Mem = append(img.Mem, data...)
	}
	if blocks := len(img.Mem) / pcscBlockSize; blocks < 28 {
		return nil, errors.New("der Tag wurde nur teilweise gelesen. Bitte ruhig auflegen und noch einmal lesen")
	}
	return img, nil
}

func writeCard(t transmitter, c commands, uid string, blocks []Block) error {
	present, err := cardUID(t)
	if err != nil {
		return err
	}
	if present != uid {
		return errors.New("auf dem Reader liegt ein anderer Tag")
	}
	for _, b := range blocks {
		// Write compares the memory afterwards and repeats blocks that failed.
		_, _ = apdu(t, c.write(b)...)
	}
	return nil
}

func (p *PCSC) Read(context.Context) (img *Image, err error) {
	err = withCard(p.Reader, func(t transmitter, reader string) error {
		img, err = readCard(t, commandsFor(reader))
		return err
	})
	return img, err
}

func (p *PCSC) WriteBlocks(_ context.Context, uid string, blocks []Block) error {
	return withCard(p.Reader, func(t transmitter, reader string) error {
		return writeCard(t, commandsFor(reader), uid, blocks)
	})
}
