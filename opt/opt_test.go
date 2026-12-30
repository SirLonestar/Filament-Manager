package opt

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/fxamacker/cbor/v2"
)

func p(v float64) *float64 { return &v }

func sample() *Data {
	return &Data{InstanceUUID: "d1e2f3a4-0000-4000-8000-000000000001", MaterialType: "PETG", MaterialName: "PETG Galaxy Grün", Brand: "Prusament",
		Color: "#12AB34", TD: p(6.6), Density: p(1.27), Diameter: p(1.75), NominalWeight: p(1000), FullWeight: p(1012.5), EmptySpool: p(193),
		NozzleMin: p(230), NozzleMax: p(250), Preheat: p(170), BedMin: p(70), BedMax: p(90), ConsumedWeight: p(123.4), Location: "Regal B3"}
}

func update(mem []byte, d *Data) ([]byte, []string, error) {
	plan, err := NewPlan(mem, d, false)
	if err != nil {
		return nil, nil, err
	}
	out, err := Update(mem, d, plan)
	return out, append(plan.Omitted(), plan.Missing...), err
}

func create(size, blockSize int, d *Data) ([]byte, []string, error) {
	img, err := Blank(size, blockSize)
	if err != nil {
		return nil, nil, err
	}
	return update(img, d)
}

func TestRoundTrip(t *testing.T) {
	for _, size := range []int{312, 304, 256, 512, 2040} {
		img, dropped, err := create(size, 4, sample())
		if err != nil || len(dropped) != 0 || len(img) != size {
			t.Fatalf("size %d: %v %v %d", size, err, dropped, len(img))
		}
		d, err := Decode(img)
		if err != nil {
			t.Fatal(err)
		}
		if d.Brand != "Prusament" || d.MaterialName != "PETG Galaxy Grün" || d.Color != "#12AB34" || *d.TD < 6.59 || *d.TD > 6.61 || *d.FullWeight != 1012.5 || d.Location != "Regal B3" || d.InstanceUUID != sample().InstanceUUID {
			t.Fatalf("size %d: %+v", size, d)
		}
	}
}

func TestAllSizesStayConsistent(t *testing.T) {
	for size := 64; size <= 2040; size += 8 {
		img, _, err := create(size, 4, &Data{MaterialType: "PLA", Color: "#FF0000", NominalWeight: p(1000)})
		if err != nil {
			if size >= 104 {
				t.Fatalf("size %d: %v", size, err)
			}
			continue
		}
		if d, err := Decode(img); err != nil || d.MaterialType != "PLA" {
			t.Fatalf("size %d: %v", size, err)
		}
	}
}

func TestSmallTagDropsOptionalFields(t *testing.T) {
	img, dropped, err := create(112, 4, sample())
	if err != nil || len(dropped) == 0 {
		t.Fatalf("%v %v", err, dropped)
	}
	if d, _ := Decode(img); d.MaterialType != "PETG" || d.Color != "#12AB34" || *d.ConsumedWeight != 110.9 { // counted from the nominal weight now
		t.Fatalf("%+v", d)
	}
}

func TestOfficialSample(t *testing.T) {
	mem, err := os.ReadFile("testdata/official_sample.bin")
	if err != nil {
		t.Fatal(err)
	}
	d, err := Decode(mem)
	if err != nil {
		t.Fatal(err)
	}
	same, dropped, err := update(mem, d)
	if err != nil || len(dropped) != 0 || !bytes.Equal(same, mem) {
		t.Fatalf("an update without changes must not touch the tag: %v %v", err, dropped)
	}
	d.ConsumedWeight = p(250)
	d.Location = ""
	changed, _, err := update(mem, d)
	if err != nil {
		t.Fatal(err)
	}
	l, _ := locate(mem)
	first := bytes.Index(mem, l.main)
	if !bytes.Equal(changed[:first+len(l.main)], mem[:first+len(l.main)]) {
		t.Fatal("a new weight must only change the auxiliary region")
	}
}

func TestUnknownFieldsSurvive(t *testing.T) {
	img, _, _ := create(312, 4, sample())
	l, _ := locate(img)
	m, _, _ := decodeMap(l.main)
	raw, _ := cbor.Marshal("future")
	m.set(999, raw)
	b, _ := encodeMap(m, false)
	copy(l.main, b)
	d := sample()
	d.Color = "#000000"
	out, _, err := update(img, d)
	if err != nil {
		t.Fatal(err)
	}
	l, _ = locate(out)
	m, _, _ = decodeMap(l.main)
	if got, ok := m.get(999); !ok || !bytes.Equal(got, raw) {
		t.Fatal("unknown field lost")
	}
}

func TestDamagedInput(t *testing.T) {
	if _, err := Decode(make([]byte, 320)); !errors.Is(err, ErrNotOpenPrintTag) {
		t.Fatal(err)
	}
	img, _, _ := create(312, 4, sample())
	for i := range img { // no single damaged byte or cut may cause a panic
		c := bytes.Clone(img)
		c[i] ^= 0xFF
		_, _ = Decode(c)
		_, _, _ = update(c, sample())
		_, _ = Decode(img[:i])
	}
	if truncate(strings.Repeat("ü", 20), 31) != strings.Repeat("ü", 15) {
		t.Fatal("truncate must keep whole characters")
	}
}
