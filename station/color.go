package station

import (
	"errors"
	"fmt"
	"math"
	"strconv"
)

// Raw is a measurement of the color sensor in counts.
type Raw struct {
	R         float64 `json:"r"`
	G         float64 `json:"g"`
	B         float64 `json:"b"`
	C         float64 `json:"c"`
	Gain      int     `json:"gain"`
	Saturated bool    `json:"saturated"`
}

type vec [3]float64
type mat [3]vec

// Sample is a filament whose color is known, for example from a TD1S.
type Sample struct {
	Value vec    `json:"value"` // between black and white
	Color string `json:"color"` // #RRGGBB
}

// Calibration turns counts into a color. It belongs to one assembled device.
type Calibration struct {
	Gain    int      `json:"gain"`
	White   vec      `json:"white"`
	Black   vec      `json:"black"`
	Samples []Sample `json:"samples,omitempty"`
}

const maxSamples = 24

// The gains of the sensor. They differ from these values by a few percent, so the calibration and
// the measurements use the same one whenever possible.
var gains = [4]float64{1, 4, 16, 60}

// whiteLimit leaves room above white paper, because shiny filament can be three times as bright.
// The sensor ends at 65535 counts.
const whiteLimit = 20000

func (r Raw) highest() float64 { return max(r.R, r.G, r.B, r.C) }

// scale converts counts from the gain of the measurement to another one.
func (r Raw) scale(gain int) (float64, bool) {
	if r.Gain < 0 || r.Gain >= len(gains) || gain < 0 || gain >= len(gains) {
		return 0, false
	}
	return gains[gain] / gains[r.Gain], true
}

// Light is the brightness without the influence of the gain.
func (r Raw) Light() float64 {
	f, _ := r.scale(0)
	return r.highest() * f
}

// measure starts with the given gain and takes a lower one while the light is above the limit.
// A shorter exposure would not help, because the sensor then also ends at fewer counts.
func measure(gain int, limit float64, read func(gain int) (Raw, error)) (Raw, error) {
	for ; ; gain-- {
		r, err := read(gain)
		if err != nil || gain <= 0 || !r.Saturated && r.highest() <= limit {
			return r, err
		}
	}
}

var (
	ErrNotCalibrated = errors.New("Der Farbsensor braucht zuerst den Abgleich auf Weiß (Einstellungen, Filament-Station)")
	errTooBright     = errors.New("Der Farbsensor ist selbst in der unempfindlichsten Stufe überblendet. Bitte Fremdlicht abschirmen oder einen anderen Abstand wählen")
)

// response says how strongly each channel (row) answers to red, green and blue light: the middle
// of the ranges in the data sheet of the TCS34725 for 615, 525 and 465 nm. Each row is scaled to 1,
// because the calibration maps white to 1.
var response = mat{
	{0.95, 0.145, 0.075},
	{0.07, 0.725, 0.26},
	{0.145, 0.275, 0.765},
}

var standard = func() mat {
	m := response
	for i := range m {
		sum := m[i][0] + m[i][1] + m[i][2]
		for j := range m[i] {
			m[i][j] /= sum
		}
	}
	var inv mat
	for col := range 3 {
		var unit vec
		unit[col] = 1
		x, _ := solve(m, unit)
		for row := range 3 {
			inv[row][col] = x[row]
		}
	}
	return inv
}()

func det(m mat) float64 {
	return m[0][0]*(m[1][1]*m[2][2]-m[1][2]*m[2][1]) - m[0][1]*(m[1][0]*m[2][2]-m[1][2]*m[2][0]) + m[0][2]*(m[1][0]*m[2][1]-m[1][1]*m[2][0])
}

// solve finds x with m·x = b.
func solve(m mat, b vec) (vec, bool) {
	d := det(m)
	if math.Abs(d) < 1e-12 {
		return vec{}, false
	}
	var x vec
	for col := range 3 {
		c := m
		for row := range 3 {
			c[row][col] = b[row]
		}
		x[col] = det(c) / d
	}
	return x, true
}

// matrix fits the known samples. Few samples change the standard only a little, and white stays white.
func (c *Calibration) matrix() mat {
	const keepStandard, keepWhite = 0.03, 100.0
	out := standard
	if len(c.Samples) == 0 {
		return out
	}
	for ch := range 3 {
		var a mat
		var b vec
		add := func(x vec, want, weight float64) {
			for i := range 3 {
				for j := range 3 {
					a[i][j] += weight * x[i] * x[j]
				}
				b[i] += weight * x[i] * want
			}
		}
		add(vec{1, 1, 1}, 1, keepWhite)
		for _, s := range c.Samples {
			if want, err := toLinear(s.Color); err == nil {
				add(s.Value, want[ch], 1)
			}
		}
		for i := range 3 {
			a[i][i] += keepStandard
			b[i] += keepStandard * standard[ch][i]
		}
		if x, ok := solve(a, b); ok {
			out[ch] = x
		}
	}
	return out
}

// SetWhite starts a new calibration, since the samples depend on it.
func SetWhite(r Raw) (*Calibration, error) {
	if r.Saturated {
		return nil, errTooBright
	}
	if min(r.R, r.G, r.B) < 200 {
		return nil, errors.New("Zu wenig Licht für den Abgleich. Leuchtet die LED des Farbsensors und liegt etwas Weißes davor?")
	}
	return &Calibration{Gain: r.Gain, White: vec{r.R, r.G, r.B}}, nil
}

// SetBlack removes the light that reaches the sensor without a spool, for example from the housing.
func (c *Calibration) SetBlack(r Raw) error {
	b, err := c.counts(r)
	if err != nil {
		return err
	}
	for i := range b {
		if b[i] > c.White[i]*0.5 {
			return errors.New("Das ist zu hell für den Abgleich auf Schwarz")
		}
	}
	c.Black, c.Samples = b, nil
	return nil
}

// counts returns the measurement as if it was made with the gain of the calibration.
func (c *Calibration) counts(r Raw) (vec, error) {
	if r.Saturated {
		return vec{}, errTooBright
	}
	f, ok := r.scale(c.Gain)
	if !ok {
		return vec{}, ErrNotCalibrated
	}
	return vec{r.R * f, r.G * f, r.B * f}, nil
}

func (c *Calibration) value(r Raw) (vec, error) {
	raw, err := c.counts(r)
	if err != nil {
		return vec{}, err
	}
	var v vec
	for i := range v {
		v[i] = max(0, (raw[i]-c.Black[i])/(c.White[i]-c.Black[i]))
	}
	return v, nil
}

func (c *Calibration) AddSample(r Raw, color string) error {
	if _, err := toLinear(color); err != nil {
		return err
	}
	v, err := c.value(r)
	if err != nil {
		return err
	}
	c.Samples = append(c.Samples, Sample{v, color})
	if n := len(c.Samples); n > maxSamples {
		c.Samples = c.Samples[n-maxSamples:]
	}
	return nil
}

// Color returns the measured color as #RRGGBB.
func (c *Calibration) Color(r Raw) (string, error) {
	v, err := c.value(r)
	if err != nil {
		return "", err
	}
	m := c.matrix()
	var light vec
	for i := range light {
		light[i] = max(0, m[i][0]*v[0]+m[i][1]*v[1]+m[i][2]*v[2])
	}
	// Shiny filament can be brighter than the white paper. Dividing all channels keeps its hue.
	top := max(1, light[0], light[1], light[2])
	var out [3]int
	for i := range out {
		x := light[i] / top
		if x <= 0.0031308 {
			x *= 12.92
		} else {
			x = 1.055*math.Pow(x, 1/2.4) - 0.055
		}
		out[i] = int(math.Round(x * 255))
	}
	return fmt.Sprintf("#%02X%02X%02X", out[0], out[1], out[2]), nil
}

func toLinear(color string) (vec, error) {
	n, err := strconv.ParseUint(color[min(1, len(color)):], 16, 32)
	if err != nil || len(color) != 7 || color[0] != '#' {
		return vec{}, errors.New("Die Farbe muss die Form #RRGGBB haben")
	}
	var v vec
	for i := range v {
		x := float64(n>>(16-8*i)&255) / 255
		if x <= 0.04045 {
			x /= 12.92
		} else {
			x = math.Pow((x+0.055)/1.055, 2.4)
		}
		v[i] = x
	}
	return v, nil
}
