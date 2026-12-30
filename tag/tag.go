// Package tag talks to NFC readers that can access ISO 15693 (NFC-V) tags.
package tag

import (
	"bytes"
	"context"
	"errors"
	"fmt"
)

var (
	ErrNoTag    = errors.New("kein Tag auf dem Reader gefunden")
	ErrNoReader = errors.New("kein Reader gefunden")
)

// Image is the content of a tag. UID has the most significant byte (E0) first.
type Image struct {
	UID       string
	BlockSize int
	Mem       []byte
	Locked    map[int]bool
}

type Block struct {
	Index int
	Data  []byte
}

// Reader is the interface that every reader type implements.
type Reader interface {
	Name() string
	Read(ctx context.Context) (*Image, error)
	// WriteBlocks writes to the tag with this UID only. A failed block does not need to be
	// reported, because Write reads the tag again and compares it.
	WriteBlocks(ctx context.Context, uid string, blocks []Block) error
}

const writeRounds = 3

// Write changes only the blocks that differ, reads the tag again and repeats failed blocks.
func Write(ctx context.Context, r Reader, current *Image, target []byte) (*Image, error) {
	uid := current.UID
	for round := 0; ; round++ {
		blocks, err := diff(current, target)
		if err != nil {
			return nil, err
		}
		if len(blocks) == 0 {
			return current, nil
		}
		if round == writeRounds {
			return nil, fmt.Errorf("%d Blöcke ließen sich nicht schreiben. Tag ruhig auf den Reader legen und noch einmal schreiben", len(blocks))
		}
		if err := r.WriteBlocks(ctx, uid, blocks); err != nil {
			return nil, err
		}
		if current, err = r.Read(ctx); err != nil {
			return nil, fmt.Errorf("Prüfung nach dem Schreiben fehlgeschlagen: %w", err)
		}
		if current.UID != uid {
			return nil, errors.New("der Tag wurde während des Schreibens gewechselt")
		}
	}
}

// diff lists the blocks to write from the last to the first. The first block marks the tag as
// formatted, so an interrupted first write leaves a tag that is recognized as empty.
func diff(current *Image, target []byte) ([]Block, error) {
	size := current.BlockSize
	if size <= 0 || len(target) > len(current.Mem) || len(target)%size != 0 {
		return nil, errors.New("die Daten passen nicht auf den Tag")
	}
	var blocks []Block
	for i := len(target)/size - 1; i >= 0; i-- {
		data := target[i*size : (i+1)*size]
		if bytes.Equal(current.Mem[i*size:(i+1)*size], data) {
			continue
		}
		if current.Locked[i] {
			return nil, fmt.Errorf("Block %d ist schreibgeschützt. Dieser Tag lässt sich nicht ändern", i)
		}
		blocks = append(blocks, Block{Index: i, Data: data})
	}
	return blocks, nil
}
