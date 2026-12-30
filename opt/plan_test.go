package opt

import (
	"slices"
	"testing"

	"github.com/fxamacker/cbor/v2"
)

func plan(t *testing.T, mem []byte, d *Data, keep bool) *Plan {
	t.Helper()
	p, err := NewPlan(mem, d, keep)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPlanMatchesWhatIsWritten(t *testing.T) {
	for size := 104; size <= 320; size += 8 {
		blank, _ := Blank(size, 4)
		pl := plan(t, blank, sample(), false)
		img, err := Update(blank, sample(), pl)
		if err != nil {
			t.Fatalf("size %d: %v", size, err)
		}
		// The bytes that the plan counts are the bytes that the map grows by.
		l, _ := locate(img)
		_, n, _ := decodeMap(l.main)
		used := 0
		for _, c := range pl.Fields {
			if c.Selected && !c.Aux {
				used += c.Bytes
			}
		}
		if len(l.main)-n != pl.Free-used {
			t.Fatalf("size %d: %d bytes left, plan says %d", size, len(l.main)-n, pl.Free-used)
		}
		d, _ := Decode(img)
		if d.MaterialType != "PETG" || d.Color != "#12AB34" || *d.NominalWeight != 1000 || d.ConsumedWeight == nil {
			t.Fatalf("size %d: %+v", size, d)
		}
		full := *d.NominalWeight
		if d.FullWeight != nil {
			full = *d.FullWeight
		}
		if left := full - *d.ConsumedWeight; left < 889 || left > 889.2 {
			t.Fatalf("size %d: remaining weight %v", size, left)
		}
	}
}

func TestSelection(t *testing.T) {
	blank, _ := Blank(112, 4)
	pl := plan(t, blank, sample(), false)
	if pl.Complete() || pl.Select([]string{"0", "10", "11", "nozzle", "bed"}) {
		t.Fatal("this cannot fit")
	}
	if !pl.Select([]string{"27", "nozzle"}) {
		t.Fatal(pl)
	}
	img, err := Update(blank, sample(), pl)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := Decode(img)
	if d.MaterialType != "PETG" || d.TD == nil || *d.NozzleMax != 250 || d.Brand != "" || d.InstanceUUID != "" || d.Location != "" {
		t.Fatalf("%+v", d)
	}
	// The next time the suggestion starts from what is on the tag.
	if pl = plan(t, img, sample(), true); !slices.ContainsFunc(pl.Fields, func(c Choice) bool { return c.ID == "27" && c.Selected }) {
		t.Fatal(pl)
	}
	// What the user leaves out disappears from the tag, the UUID too.
	pl.Select([]string{"0"})
	if img, err = Update(img, sample(), pl); err != nil {
		t.Fatal(err)
	}
	if d, _ = Decode(img); d.InstanceUUID == "" || d.TD != nil {
		t.Fatalf("%+v", d)
	}
	pl = plan(t, img, sample(), true)
	pl.Select(nil)
	if img, err = Update(img, sample(), pl); err != nil {
		t.Fatal(err)
	}
	if d, _ = Decode(img); d.InstanceUUID != "" {
		t.Fatalf("%+v", d)
	}
}

func TestFullWeightIsRequiredWhenItCarriesTheRemainingWeight(t *testing.T) {
	blank, _ := Blank(112, 4)
	need := func(d *Data) bool {
		for _, c := range plan(t, blank, d, false).Fields {
			if c.ID == "17" {
				return c.Required
			}
		}
		return false
	}
	d := sample()
	if need(d) {
		t.Fatal("the nominal weight is enough")
	}
	d.ConsumedWeight = p(5) // 1007.5 g left of nominal 1000 g
	if !need(d) {
		t.Fatal("more than the nominal weight is left")
	}
	d = sample()
	d.NominalWeight = nil
	if !need(d) {
		t.Fatal("it is the only weight")
	}
}

func TestForeignDataAndTinyTags(t *testing.T) {
	blank, _ := Blank(112, 4)
	l, _ := locate(blank)
	raw, _ := cbor.Marshal("12345678901234567890123456")
	b, _ := encodeMap(rawMap{uint64(999): raw}, false)
	if len(b) > len(l.main) {
		t.Fatal(len(l.main))
	}
	copy(l.main, b)
	if _, err := NewPlan(blank, sample(), false); err == nil {
		t.Fatal("no space beside the data of another program")
	}
	tiny, err := Blank(88, 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewPlan(tiny, sample(), false); err == nil {
		t.Fatal("required fields do not fit")
	}
}
