// Package opt reads and writes OpenPrintTag memory images (NFC-V, NDEF, CBOR).
// Specification: https://specs.openprinttag.org
package opt

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/fxamacker/cbor/v2"
	"github.com/google/uuid"
	"github.com/x448/float16"
)

const MimeType = "application/vnd.openprinttag"

const auxRegionSize = 32

// ErrNotOpenPrintTag means the memory holds no OpenPrintTag record (for example an empty tag).
var ErrNotOpenPrintTag = errors.New("kein OpenPrintTag auf dem Tag gefunden")

//go:embed materials.json
var materialsJSON []byte

type MaterialType struct {
	Key      int                `json:"key"`
	Abbr     string             `json:"abbr"`
	Name     string             `json:"name"`
	Defaults map[string]float64 `json:"defaults"`
}

var Materials = func() []MaterialType {
	var m []MaterialType
	if err := json.Unmarshal(materialsJSON, &m); err != nil {
		panic(err)
	}
	return m
}()

// Data holds the fields this program understands. A nil or empty value means "not on the tag".
type Data struct {
	InstanceUUID   string   `json:"instance_uuid,omitempty"`
	MaterialType   string   `json:"material_type,omitempty"`
	MaterialName   string   `json:"material_name,omitempty"`
	Brand          string   `json:"brand,omitempty"`
	Color          string   `json:"color,omitempty"`
	TD             *float64 `json:"td,omitempty"`
	Density        *float64 `json:"density,omitempty"`
	Diameter       *float64 `json:"diameter,omitempty"`
	NominalWeight  *float64 `json:"nominal_weight,omitempty"`
	FullWeight     *float64 `json:"full_weight,omitempty"`
	EmptySpool     *float64 `json:"empty_spool,omitempty"`
	NozzleMin      *float64 `json:"nozzle_min,omitempty"`
	NozzleMax      *float64 `json:"nozzle_max,omitempty"`
	Preheat        *float64 `json:"preheat,omitempty"`
	BedMin         *float64 `json:"bed_min,omitempty"`
	BedMax         *float64 `json:"bed_max,omitempty"`
	ConsumedWeight *float64 `json:"consumed_weight,omitempty"`
	Location       string   `json:"location,omitempty"`
}

type kind int

const (
	kNumber kind = iota
	kInt
	kString
	kColor
	kUUID
	kMaterial
)

type field struct {
	key    int
	name   string
	kind   kind
	max    int // bytes, for strings
	drop   int // 0 is required, optional fields with the highest number are left out first when the tag is too small
	aux    bool
	number func(*Data) **float64
	text   func(*Data) *string
}

func num(f func(*Data) **float64) func(*Data) **float64 { return f }

var fields = []field{
	{key: 9, name: "Materialtyp", kind: kMaterial, text: func(d *Data) *string { return &d.MaterialType }},
	{key: 19, name: "Farbe", kind: kColor, text: func(d *Data) *string { return &d.Color }},
	{key: 16, name: "Nenngewicht", kind: kNumber, number: num(func(d *Data) **float64 { return &d.NominalWeight })},
	{key: 11, name: "Hersteller", kind: kString, max: 31, drop: 1, text: func(d *Data) *string { return &d.Brand }},
	{key: 10, name: "Bezeichnung", kind: kString, max: 63, drop: 2, text: func(d *Data) *string { return &d.MaterialName }},
	{key: 34, name: "Düse min.", kind: kInt, drop: 3, number: num(func(d *Data) **float64 { return &d.NozzleMin })},
	{key: 35, name: "Düse max.", kind: kInt, drop: 3, number: num(func(d *Data) **float64 { return &d.NozzleMax })},
	{key: 37, name: "Bett min.", kind: kInt, drop: 4, number: num(func(d *Data) **float64 { return &d.BedMin })},
	{key: 38, name: "Bett max.", kind: kInt, drop: 4, number: num(func(d *Data) **float64 { return &d.BedMax })},
	{key: 17, name: "Tatsächliches Vollgewicht", kind: kNumber, drop: 5, number: num(func(d *Data) **float64 { return &d.FullWeight })},
	{key: 18, name: "Leergewicht der Spule", kind: kNumber, drop: 6, number: num(func(d *Data) **float64 { return &d.EmptySpool })},
	{key: 29, name: "Dichte", kind: kNumber, drop: 7, number: num(func(d *Data) **float64 { return &d.Density })},
	{key: 36, name: "Vorheiztemperatur", kind: kInt, drop: 8, number: num(func(d *Data) **float64 { return &d.Preheat })},
	{key: 27, name: "TD-Wert", kind: kNumber, drop: 9, number: num(func(d *Data) **float64 { return &d.TD })},
	{key: 30, name: "Durchmesser", kind: kNumber, drop: 10, number: num(func(d *Data) **float64 { return &d.Diameter })},
	{key: 0, name: "Eindeutige Kennung (UUID)", kind: kUUID, drop: 11, text: func(d *Data) *string { return &d.InstanceUUID }},
	{key: 0, name: "Verbraucht", kind: kNumber, aux: true, number: num(func(d *Data) **float64 { return &d.ConsumedWeight })},
	{key: 4, name: "Lagerort", kind: kString, max: 8, aux: true, drop: 1, text: func(d *Data) *string { return &d.Location }},
}

type rawMap map[any]cbor.RawMessage

func (m rawMap) get(key int) (cbor.RawMessage, bool) {
	if v, ok := m[uint64(key)]; ok {
		return v, true
	}
	v, ok := m[int64(key)]
	return v, ok
}

func (m rawMap) set(key int, v cbor.RawMessage) { delete(m, int64(key)); m[uint64(key)] = v }
func (m rawMap) del(key int)                    { delete(m, int64(key)); delete(m, uint64(key)) }

// decodeMap reads the CBOR map at the start of b and ignores the padding after it.
func decodeMap(b []byte) (rawMap, int, error) {
	var m rawMap
	dec := cbor.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&m); err != nil {
		return nil, 0, err
	}
	if m == nil {
		return nil, 0, errors.New("CBOR-Map erwartet")
	}
	return m, dec.NumBytesRead(), nil
}

// encodeMap writes an indefinite-length map with sorted keys, as the specification recommends.
func encodeMap(m rawMap, definite bool) ([]byte, error) {
	type pair struct{ k, v []byte }
	pairs := make([]pair, 0, len(m))
	for k, v := range m {
		kb, err := cbor.Marshal(k)
		if err != nil {
			return nil, err
		}
		pairs = append(pairs, pair{kb, v})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if len(pairs[i].k) != len(pairs[j].k) {
			return len(pairs[i].k) < len(pairs[j].k)
		}
		return bytes.Compare(pairs[i].k, pairs[j].k) < 0
	})
	var out []byte
	if definite {
		if len(pairs) > 23 {
			return nil, errors.New("zu viele Einträge")
		}
		out = append(out, 0xA0|byte(len(pairs)))
	} else {
		out = append(out, 0xBF)
	}
	for _, p := range pairs {
		out = append(append(out, p.k...), p.v...)
	}
	if !definite {
		out = append(out, 0xFF)
	}
	return out, nil
}

// encodeNumber picks the shortest form that is exact to a thousandth.
func encodeNumber(v float64) (cbor.RawMessage, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, errors.New("ungültige Zahl")
	}
	if v == math.Trunc(v) && math.Abs(v) < 1<<53 {
		return cbor.Marshal(int64(v))
	}
	if h := float16.Fromfloat32(float32(v)); math.Abs(float64(h.Float32())-v) < 0.001 {
		return binary.BigEndian.AppendUint16([]byte{0xF9}, h.Bits()), nil
	}
	return binary.BigEndian.AppendUint32([]byte{0xFA}, math.Float32bits(float32(v))), nil
}

func (f *field) isEmpty(d *Data) bool {
	if f.number != nil {
		return *f.number(d) == nil
	}
	return *f.text(d) == ""
}

func truncate(s string, max int) string {
	for len(s) > max {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return s
}

func (f *field) encode(d *Data) (cbor.RawMessage, error) {
	switch f.kind {
	case kNumber:
		return encodeNumber(**f.number(d))
	case kInt:
		return encodeNumber(math.Round(**f.number(d)))
	case kString:
		return cbor.Marshal(truncate(*f.text(d), f.max))
	case kColor:
		b, err := hex.DecodeString(strings.TrimPrefix(*f.text(d), "#"))
		if err != nil || (len(b) != 3 && len(b) != 4) {
			return nil, fmt.Errorf("ungültige Farbe %q", *f.text(d))
		}
		return cbor.Marshal(b)
	case kUUID:
		id, err := uuid.Parse(*f.text(d))
		if err != nil {
			return nil, err
		}
		return cbor.Marshal(id[:])
	case kMaterial:
		for _, m := range Materials {
			if m.Abbr == *f.text(d) {
				return cbor.Marshal(m.Key)
			}
		}
		return nil, fmt.Errorf("unbekannter Materialtyp %q", *f.text(d))
	}
	return nil, errors.New("unbekannter Feldtyp")
}

// decode leaves the field empty when the value on the tag is invalid.
func (f *field) decode(raw cbor.RawMessage, d *Data) {
	switch f.kind {
	case kNumber, kInt:
		var v float64
		if cbor.Unmarshal(raw, &v) == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
			v = math.Round(v*1000) / 1000
			*f.number(d) = &v
		}
	case kString:
		_ = cbor.Unmarshal(raw, f.text(d))
	case kColor:
		var b []byte
		if cbor.Unmarshal(raw, &b) == nil && (len(b) == 3 || len(b) == 4) {
			*f.text(d) = "#" + strings.ToUpper(hex.EncodeToString(b))
		}
	case kUUID:
		var b []byte
		if cbor.Unmarshal(raw, &b) == nil {
			if id, err := uuid.FromBytes(b); err == nil {
				*f.text(d) = id.String()
			}
		}
	case kMaterial:
		var key int
		if cbor.Unmarshal(raw, &key) == nil {
			for _, m := range Materials {
				if m.Key == key {
					*f.text(d) = m.Abbr
				}
			}
		}
	}
}

type layout struct {
	main, aux []byte // views into the memory image
}

// locate finds the regions of the OpenPrintTag record in a tag memory image.
func locate(mem []byte) (*layout, error) {
	if len(mem) < 8 || (mem[0] != 0xE1 && mem[0] != 0xE2) {
		return nil, ErrNotOpenPrintTag
	}
	pos := 4
	if mem[2] == 0 { // 8 byte capability container
		pos = 8
	}
	for pos < len(mem) {
		tag := mem[pos]
		pos++
		if tag == 0x00 {
			continue
		}
		if tag == 0xFE || pos >= len(mem) {
			break
		}
		size := int(mem[pos])
		pos++
		if size == 0xFF {
			if pos+2 > len(mem) {
				break
			}
			size = int(binary.BigEndian.Uint16(mem[pos:]))
			pos += 2
		}
		if pos+size > len(mem) {
			break
		}
		if tag == 0x03 {
			if payload := findRecord(mem[pos : pos+size]); payload != nil {
				return regions(payload)
			}
		}
		pos += size
	}
	return nil, ErrNotOpenPrintTag
}

func findRecord(msg []byte) []byte {
	for pos := 0; pos+3 <= len(msg); {
		header := msg[pos]
		typeLen := int(msg[pos+1])
		pos += 2
		var payloadLen int
		if header&0x10 != 0 {
			payloadLen = int(msg[pos])
			pos++
		} else {
			if pos+4 > len(msg) {
				return nil
			}
			n := binary.BigEndian.Uint32(msg[pos:])
			if n > uint32(len(msg)) {
				return nil
			}
			payloadLen = int(n)
			pos += 4
		}
		idLen := 0
		if header&0x08 != 0 {
			if pos >= len(msg) {
				return nil
			}
			idLen = int(msg[pos])
			pos++
		}
		start := pos + typeLen + idLen
		end := start + payloadLen
		if end > len(msg) {
			return nil
		}
		if header&0x07 == 2 && string(msg[pos:pos+typeLen]) == MimeType {
			return msg[start:end:end]
		}
		pos = end
		if header&0x40 != 0 {
			break
		}
	}
	return nil
}

func regions(payload []byte) (*layout, error) {
	meta, metaLen, err := decodeMap(payload)
	if err != nil {
		return nil, fmt.Errorf("OpenPrintTag-Daten beschädigt: %w", err)
	}
	read := func(key, fallback int) int {
		v := fallback
		if raw, ok := meta.get(key); ok && cbor.Unmarshal(raw, &v) != nil {
			return -1
		}
		return v
	}
	mainOff, auxOff := read(0, metaLen), read(2, -1)
	_, hasAux := meta.get(2)
	stop := func(off int) int {
		end := len(payload)
		for _, o := range []int{mainOff, auxOff} {
			if o > off && o < end {
				end = o
			}
		}
		return end
	}
	slice := func(off, sizeKey int) ([]byte, error) {
		if off < 0 || off > len(payload) {
			return nil, errors.New("OpenPrintTag-Daten beschädigt: ungültiger Bereich")
		}
		size := read(sizeKey, stop(off)-off)
		if size < 0 || off+size > len(payload) {
			return nil, errors.New("OpenPrintTag-Daten beschädigt: ungültige Bereichsgröße")
		}
		return payload[off : off+size : off+size], nil
	}
	l := &layout{}
	if l.main, err = slice(mainOff, 1); err != nil {
		return nil, err
	}
	if hasAux {
		if l.aux, err = slice(auxOff, 3); err != nil {
			return nil, err
		}
	}
	return l, nil
}

// Decode reads the known fields from a tag memory image.
func Decode(mem []byte) (*Data, error) {
	l, err := locate(mem)
	if err != nil {
		return nil, err
	}
	main, _, err := decodeMap(l.main)
	if err != nil {
		return nil, fmt.Errorf("Hauptbereich beschädigt: %w", err)
	}
	d := &Data{}
	// Anyone can write to the auxiliary region, so a damaged one is treated as empty.
	aux, _, _ := decodeMap(l.aux)
	for i := range fields {
		f := &fields[i]
		section := main
		if f.aux {
			section = aux
		}
		if raw, ok := section.get(f.key); ok {
			f.decode(raw, d)
		}
	}
	return d, nil
}

// UserSize returns how many bytes of the tag memory hold user data.
func UserSize(uid string, memSize int) int {
	// The last block of an ICODE SLIX2 is a counter and does not hold user data.
	if memSize == 320 && strings.HasPrefix(strings.ToUpper(uid), "E00401") {
		return 316
	}
	return memSize
}

// UsableSize returns how many bytes of the tag memory an OpenPrintTag image may use.
func UsableSize(uid string, memSize int) int { return min(UserSize(uid, memSize)/8*8, 255*8) }

// Blank creates a fresh image without any fields.
func Blank(size, blockSize int) ([]byte, error) {
	if size < 64 || size%8 != 0 || size > 255*8 {
		return nil, fmt.Errorf("Taggröße %d Byte wird nicht unterstützt", size)
	}
	if blockSize < 1 {
		blockSize = 4
	}
	msgLen := size - 4 - 1 - 2
	tlv := []byte{0x03, byte(msgLen)}
	if msgLen > 0xFE {
		msgLen -= 2
		// A length below 255 may also be written in the long form.
		tlv = binary.BigEndian.AppendUint16([]byte{0x03, 0xFF}, uint16(msgLen))
	}
	payloadLen := msgLen - 3 - len(MimeType)
	record := []byte{0xD2, byte(len(MimeType)), byte(payloadLen)}
	if payloadLen > 255 {
		payloadLen -= 3
		record = binary.BigEndian.AppendUint32([]byte{0xC2, byte(len(MimeType))}, uint32(payloadLen))
	}
	img := make([]byte, 0, size)
	img = append(img, 0xE1, 0x40, byte(size/8), 0x01)
	img = append(img, tlv...)
	img = append(img, record...)
	img = append(img, MimeType...)
	start := len(img)
	if payloadLen < auxRegionSize+12 {
		return nil, errors.New("Der Tag ist zu klein für OpenPrintTag")
	}
	auxOff := payloadLen - auxRegionSize
	auxOff -= (start + auxOff) % blockSize
	rawOff, _ := cbor.Marshal(auxOff)
	meta, err := encodeMap(rawMap{uint64(2): rawOff}, true)
	if err != nil {
		return nil, err
	}
	// The specification limits each section to 512 bytes, the decoder uses the region as section.
	if auxOff-len(meta) > 512 {
		rawSize, _ := cbor.Marshal(512)
		if meta, err = encodeMap(rawMap{uint64(1): rawSize, uint64(2): rawOff}, true); err != nil {
			return nil, err
		}
	}
	payload := make([]byte, payloadLen)
	copy(payload, meta)
	copy(payload[len(meta):], []byte{0xBF, 0xFF})
	copy(payload[auxOff:], []byte{0xBF, 0xFF})
	img = append(img, payload...)
	img = append(img, 0xFE)
	for len(img) < size {
		img = append(img, 0)
	}
	return img, nil
}

// Update returns a copy of the image with the known fields set to d. Fields that the program
// does not know stay as they are, and so do values that already match. The entries that the plan
// does not select are removed from the tag.
func Update(mem []byte, d *Data, plan *Plan) ([]byte, error) {
	d, omit := plan.apply(d)
	out := bytes.Clone(mem)
	l, err := locate(out)
	if err != nil {
		return nil, err
	}
	current, err := Decode(out)
	if err != nil {
		return nil, err
	}
	main, _, err := decodeMap(l.main)
	if err != nil {
		return nil, err
	}
	main.setDefault(8, 0) // material_class FFF
	if err := updateRegion(l.main, main, false, current, d, omit); err != nil {
		return nil, fmt.Errorf("Hauptbereich: %w", err)
	}
	if l.aux == nil {
		return out, nil
	}
	aux, _, err := decodeMap(l.aux)
	if err != nil {
		aux = rawMap{}
	}
	if err := updateRegion(l.aux, aux, true, current, d, omit); err != nil {
		return nil, fmt.Errorf("Verbrauchsbereich: %w", err)
	}
	return out, nil
}

func (m rawMap) setDefault(key, v int) {
	if _, ok := m.get(key); !ok {
		raw, _ := cbor.Marshal(v)
		m.set(key, raw)
	}
}

func updateRegion(region []byte, section rawMap, aux bool, current, d *Data, omit map[string]bool) error {
	for i := range fields {
		f := &fields[i]
		if f.aux != aux {
			continue
		}
		if f.isEmpty(d) {
			// The identity of a spool is only removed from a tag when the user says so.
			if omit[f.id()] || f.kind != kUUID && !f.isEmpty(current) {
				section.del(f.key)
			}
			continue
		}
		raw, err := f.encode(d)
		if err != nil {
			return fmt.Errorf("%s: %w", f.name, err)
		}
		if !f.isEmpty(current) {
			if old, err := f.encode(current); err == nil && bytes.Equal(old, raw) {
				continue
			}
		}
		section.set(f.key, raw)
	}
	b, err := encodeMap(section, false)
	if err != nil {
		return err
	}
	if old, _, err := decodeMap(region); err == nil && sameMap(old, section) {
		return nil
	}
	if len(b) > len(region) {
		return errors.New("die Daten passen nicht auf den Tag")
	}
	clear(region)
	copy(region, b)
	return nil
}

func sameMap(a, b rawMap) bool {
	x, errX := encodeMap(a, false)
	y, errY := encodeMap(b, false)
	return errX == nil && errY == nil && bytes.Equal(x, y)
}
