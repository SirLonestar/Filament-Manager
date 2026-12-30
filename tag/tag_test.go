package tag

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// dumpOutput has the format that print_blocks_15693 in the Iceman client prints.
func dumpOutput(blocks int) string {
	var b strings.Builder
	b.WriteString("[=] Session log\n[+] UID.... \x1b[32mE0 04 01 08 66 2F 6F BC\x1b[0m\n[+] TYPE MATCH NXP; IC SL2 ICS2602 ( SLIX2 )\n")
	b.WriteString("[=] Using scan mode\n[+] Reading memory\n\n[=] -----+-------------+---+-------\n[=]  blk | data        |lck| ascii\n[=] -----+-------------+---+-------\n")
	for i := 0; i < blocks; i++ {
		lock := "0"
		if i == 2 {
			lock = "\x1b[31m1\x1b[0m"
		}
		fmt.Fprintf(&b, "[=] %4d | %02X 00 11 7C | %s | .|.|\n", i, i, lock)
	}
	return b.String()
}

func TestParseDump(t *testing.T) {
	img, err := parseDump(ansi.ReplaceAllString(dumpOutput(80), ""))
	if err != nil || img.UID != "E0040108662F6FBC" || len(img.Mem) != 320 || img.BlockSize != 4 || !img.Locked[2] || len(img.Locked) != 1 || img.Mem[79*4] != 79 {
		t.Fatalf("%v %+v", err, img)
	}
	if _, err := parseDump("[!] no tag found"); !errors.Is(err, ErrNoTag) {
		t.Fatal(err)
	}
	gap := strings.Replace(dumpOutput(10), "[=]    4 |", "[=]  bad |", 1)
	if _, err := parseDump(ansi.ReplaceAllString(gap, "")); err == nil {
		t.Fatal("a dump with a missing block must be refused")
	}
}

func TestProxmarkClientCalls(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	dir := t.TempDir()
	client := filepath.Join(dir, "proxmark3")
	os.WriteFile(filepath.Join(dir, "dump.txt"), []byte(dumpOutput(80)), 0o644)
	os.WriteFile(client, []byte("#!/bin/sh\necho \"$@\" >> calls.txt\ncase \"$*\" in *dump*) cat dump.txt;; esac\n"), 0o755)
	p := &Proxmark{Client: client, Port: "COM7"}
	if _, err := p.Read(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := p.WriteBlocks(context.Background(), "E0040108662F6FBC", []Block{{3, []byte{1, 2, 3, 0xAB}}, {0, []byte{0xE1, 0x40, 0x27, 1}}}); err != nil {
		t.Fatal(err)
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls.txt"))
	want := "-p COM7 -f -c hf 15 reader;hf 15 dump --ns\n-p COM7 -f -c hf 15 wrbl -u E0040108662F6FBC -b 3 -d 010203AB;hf 15 wrbl -u E0040108662F6FBC -b 0 -d E1402701\n"
	if string(calls) != want {
		t.Fatalf("%s", calls)
	}
	if p.WriteBlocks(context.Background(), "E0;quit", nil) == nil {
		t.Fatal("invalid UID accepted")
	}
}

// flaky loses the first write of every block.
type flaky struct {
	*Simulator
	seen map[int]bool
}

func (f *flaky) WriteBlocks(ctx context.Context, uid string, blocks []Block) error {
	for _, b := range blocks {
		if f.seen[b.Index] {
			f.Simulator.WriteBlocks(ctx, uid, []Block{b})
		}
		f.seen[b.Index] = true
	}
	return nil
}

func TestWriteRepeatsAndVerifies(t *testing.T) {
	f := &flaky{NewSimulator(), map[int]bool{}}
	img, _ := f.Read(context.Background())
	target := bytes.Repeat([]byte{1, 2, 3, 4}, 78)
	got, err := Write(context.Background(), f, img, target)
	if err != nil || !bytes.Equal(got.Mem[:312], target) || !bytes.Equal(got.Mem[312:], make([]byte, 8)) {
		t.Fatalf("%v", err)
	}
	img.Locked[5] = true
	if _, err := Write(context.Background(), f, img, target); err == nil {
		t.Fatal("locked block accepted")
	}
}

type fakeCard struct {
	mem     []byte
	identiv bool
}

func (c *fakeCard) Transmit(cmd []byte) ([]byte, error) {
	ok := []byte{0x90, 0}
	if c.identiv && cmd[1] == 0xFC && int(cmd[4]) == len(cmd)-5-map[byte]int{0x20: 1}[cmd[5]] {
		off := int(cmd[6]) * 4
		if off < len(c.mem) && cmd[5] == 0x20 {
			return append(bytes.Clone(c.mem[off:off+4]), ok...), nil
		} else if off < len(c.mem) && cmd[5] == 0x21 {
			copy(c.mem[off:], cmd[7:])
			return ok, nil
		}
	}
	if c.identiv && cmd[1] != 0xCA {
		return []byte{0x6A, 0x81}, nil
	}
	switch cmd[1] {
	case 0xCA:
		return append([]byte{0xBC, 0x6F, 0x2F, 0x66, 0x08, 0x01, 0x04, 0xE0}, ok...), nil
	case 0xB0:
		if off := int(cmd[3]) * 4; off < len(c.mem) {
			return append(bytes.Clone(c.mem[off:off+4]), ok...), nil
		}
	case 0xD6:
		copy(c.mem[int(cmd[3])*4:], cmd[5:])
		return ok, nil
	}
	return []byte{0x63, 0}, nil
}

func TestPCSC(t *testing.T) {
	for name, identiv := range map[string]bool{"ACS ACR1552 1S CL Reader PICC 0": false, "Identiv uTrust 3720 Contactless Reader 0": true} {
		c, cmds := &fakeCard{make([]byte, 320), identiv}, commandsFor(name)
		if err := writeCard(c, cmds, "E0040108662F6FBC", []Block{{79, []byte{1, 2, 3, 4}}}); err != nil {
			t.Fatal(err)
		}
		img, err := readCard(c, cmds)
		if err != nil || img.UID != "E0040108662F6FBC" || len(img.Mem) != 320 || img.Mem[316] != 1 {
			t.Fatalf("%s %v %+v", name, err, img)
		}
		if writeCard(c, cmds, "E000000000000000", nil) == nil {
			t.Fatal("wrong tag accepted")
		}
	}
}
