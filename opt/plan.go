package opt

import (
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/fxamacker/cbor/v2"
)

// Choice is one entry the user can leave out of a tag that is too small for everything.
type Choice struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Bytes    int    `json:"bytes"`
	Required bool   `json:"required"`
	Selected bool   `json:"selected"` // a selection that fits
	Aux      bool   `json:"aux"`      // counts against FreeAux instead of Free
	drop     int
	onTag    bool
}

// Plan says what a tag has room for.
type Plan struct {
	Fields  []Choice `json:"fields"`
	Free    int      `json:"free"`
	FreeAux int      `json:"free_aux"`
	Kept    int      `json:"kept"`              // bytes of values from other programs that stay on the tag
	Missing []string `json:"missing,omitempty"` // the tag has no region for these
}

// Fields that only make sense together share an entry.
func (f *field) id() string {
	switch {
	case f.aux:
		return fmt.Sprint("aux", f.key)
	case f.key == 34 || f.key == 35:
		return "nozzle"
	case f.key == 37 || f.key == 38:
		return "bed"
	}
	return fmt.Sprint(f.key)
}

func (f *field) title() string {
	switch f.id() {
	case "nozzle":
		return "Düsentemperatur"
	case "bed":
		return "Betttemperatur"
	}
	return f.name
}

// required tells whether the field must be on the tag. Without it the kind of filament or the
// remaining weight would be unknown.
func (f *field) required(d *Data) bool {
	if !f.aux && f.key == 17 && d.FullWeight != nil {
		return d.NominalWeight == nil || remaining(d) > *d.NominalWeight
	}
	return f.drop == 0
}

func remaining(d *Data) float64 {
	left := *d.FullWeight
	if d.ConsumedWeight != nil {
		left -= *d.ConsumedWeight
	}
	return left
}

// NewPlan compares the space in the image with the space that d needs. With keep, the entries
// that are on the tag already are preferred in the suggested selection.
func NewPlan(mem []byte, d *Data, keep bool) (*Plan, error) {
	l, err := locate(mem)
	if err != nil {
		return nil, err
	}
	current, err := Decode(mem)
	if err != nil {
		return nil, err
	}
	main, _, err := decodeMap(l.main)
	if err != nil {
		return nil, err
	}
	main.setDefault(8, 0)
	aux, _, err := decodeMap(l.aux)
	if err != nil {
		aux = rawMap{}
	}
	p := &Plan{}
	index := map[string]int{}
	for i := range fields {
		f := &fields[i]
		section := main
		if f.aux {
			section = aux
		}
		if f.isEmpty(d) {
			if f.kind != kUUID && !f.isEmpty(current) {
				section.del(f.key)
			}
			continue
		}
		section.del(f.key)
		if f.aux && l.aux == nil {
			if f.number == nil || **f.number(d) > 0 {
				p.Missing = append(p.Missing, f.name)
			}
			continue
		}
		raw, err := f.encode(d)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.name, err)
		}
		key, _ := cbor.Marshal(f.key)
		n, ok := index[f.id()]
		if !ok {
			n = len(p.Fields)
			index[f.id()] = n
			p.Fields = append(p.Fields, Choice{ID: f.id(), Name: f.title(), Required: f.required(d), Aux: f.aux, drop: f.drop})
		}
		p.Fields[n].Bytes += len(key) + len(raw)
		p.Fields[n].onTag = p.Fields[n].onTag || !f.isEmpty(current)
	}
	rest, err := encodeMap(main, false)
	if err != nil {
		return nil, err
	}
	base, _ := encodeMap(rawMap{uint64(8): main.must(8)}, false)
	p.Free, p.Kept = len(l.main)-len(rest), len(rest)-len(base)
	if l.aux != nil {
		if rest, err = encodeMap(aux, false); err != nil {
			return nil, err
		}
		p.FreeAux = len(l.aux) - len(rest)
	}

	order := make([]*Choice, len(p.Fields))
	for i := range p.Fields {
		order[i] = &p.Fields[i]
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, b := order[i], order[j]
		if a.Required != b.Required {
			return a.Required
		}
		if keep && a.onTag != b.onTag {
			return a.onTag
		}
		return a.drop < b.drop
	})
	free := map[bool]int{false: p.Free, true: p.FreeAux}
	for _, c := range order {
		if c.Bytes <= free[c.Aux] {
			c.Selected = true
			free[c.Aux] -= c.Bytes
		} else if c.Required {
			if p.Kept > 0 {
				return nil, errors.New("Neben den Daten anderer Programme ist auf dem Tag kein Platz für die notwendigen Angaben. Lösche beim Schreiben alle alten Daten oder nimm einen größeren Tag")
			}
			return nil, errors.New("Der Tag ist zu klein für die notwendigen Angaben. Empfohlen ist ICODE SLIX2 mit 320 Byte")
		}
	}
	return p, nil
}

func (m rawMap) must(key int) cbor.RawMessage { v, _ := m.get(key); return v }

// Complete tells whether everything fits.
func (p *Plan) Complete() bool {
	for _, c := range p.Fields {
		if !c.Selected {
			return false
		}
	}
	return true
}

// Select replaces the suggested selection. It returns false when ids do not fit on the tag, and
// then the suggestion stays. Required entries are always part of the selection.
func (p *Plan) Select(ids []string) bool {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	free := map[bool]int{false: p.Free, true: p.FreeAux}
	for _, c := range p.Fields {
		if c.Required || want[c.ID] {
			free[c.Aux] -= c.Bytes
		}
	}
	if free[false] < 0 || free[true] < 0 {
		return false
	}
	for i := range p.Fields {
		c := &p.Fields[i]
		c.Selected = c.Required || want[c.ID]
	}
	return true
}

// Omitted lists the names of the entries that are not selected.
func (p *Plan) Omitted() []string {
	var names []string
	for _, c := range p.Fields {
		if !c.Selected {
			names = append(names, c.Name)
		}
	}
	return names
}

// apply returns d without the entries that are not selected.
func (p *Plan) apply(d *Data) (*Data, map[string]bool) {
	out, omit := *d, map[string]bool{}
	for _, c := range p.Fields {
		omit[c.ID] = !c.Selected
	}
	for i := range fields {
		f := &fields[i]
		if !omit[f.id()] {
			continue
		}
		if f.number != nil {
			*f.number(&out) = nil
		} else {
			*f.text(&out) = ""
		}
	}
	// The used weight counts from the full weight that is on the tag.
	if d.FullWeight != nil && out.FullWeight == nil && d.NominalWeight != nil && d.ConsumedWeight != nil {
		used := math.Round(max(0, *d.NominalWeight-remaining(d))*10) / 10
		out.ConsumedWeight = &used
	}
	return &out, omit
}
