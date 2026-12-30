package device

import (
	"context"
	"io"
	"strings"
	"testing"
)

type fakePort struct {
	in      *strings.Reader
	written strings.Builder
}

func (f *fakePort) Read(b []byte) (int, error) {
	if f.in.Len() == 0 {
		return 0, io.EOF
	}
	return f.in.Read(b[:min(len(b), 7)])
}
func (f *fakePort) Write(b []byte) (int, error) { return f.written.Write(b) }

func TestListen(t *testing.T) {
	for name, input := range map[string]string{
		"no error file": "No file named errors.txt\r\n",
		"error file":    "ready\n20\n2\n10\nfirst line\n10\nsecond\n",
		"silent start":  "",
	} {
		f := &fakePort{in: strings.NewReader(input + "1,,,,6.4,1a2b3c\r\nnoise\n2,,,,0.5,#FFFFFF\n")}
		var got []Scan
		listen(context.Background(), f, func(s Scan) { got = append(got, s) })
		if len(got) != 2 || got[0].Color != "#1A2B3C" || *got[0].TD != 6.4 || got[1].Color != "#FFFFFF" {
			t.Fatalf("%s: %+v", name, got)
		}
		acks := strings.Count(f.written.String(), "ready\n")
		if want := strings.Count(input, "10\n"); acks != want {
			t.Fatalf("%s: %d acknowledgements, want %d", name, acks, want)
		}
	}
}
