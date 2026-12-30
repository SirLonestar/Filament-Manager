package tag

import (
	"context"
	"errors"
	"sync"
)

// Simulator is a virtual reader with an ICODE SLIX2 tag, to try the program without hardware.
type Simulator struct {
	mu  sync.Mutex
	img *Image
}

func NewSimulator() *Simulator {
	s := &Simulator{}
	s.NewTag("E004010000000001", 320)
	return s
}

func (s *Simulator) NewTag(uid string, size int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.img = &Image{UID: uid, BlockSize: 4, Mem: make([]byte, size), Locked: map[int]bool{}}
}

func (s *Simulator) Name() string { return "Simulator" }

func (s *Simulator) Read(context.Context) (*Image, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := *s.img
	c.Mem = append([]byte(nil), s.img.Mem...)
	return &c, nil
}

func (s *Simulator) WriteBlocks(_ context.Context, uid string, blocks []Block) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if uid != s.img.UID {
		return errors.New("auf dem Reader liegt ein anderer Tag")
	}
	for _, b := range blocks {
		copy(s.img.Mem[b.Index*s.img.BlockSize:], b.Data)
	}
	return nil
}
