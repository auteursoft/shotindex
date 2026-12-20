package analyze

import (
	"math"
	"math/cmplx"
)

// fft computes an in-place radix-2 FFT. len(x) must be a power of two.
func fft(x []complex128) {
	n := len(x)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		w := cmplx.Rect(1, -2*math.Pi/float64(size))
		for start := 0; start < n; start += size {
			wk := complex(1, 0)
			for k := 0; k < size/2; k++ {
				a, b := x[start+k], x[start+k+size/2]*wk
				x[start+k], x[start+k+size/2] = a+b, a-b
				wk *= w
			}
		}
	}
}

// decimator low-passes and keeps every third sample: 48 kHz in, 16 kHz out.
type decimator struct {
	taps  []float64
	hist  []float64
	pos   int
	phase int
}

func newDecimator() *decimator {
	const n = 47
	taps := make([]float64, n)
	fc := 7000.0 / 48000.0 // cutoff as a fraction of the input rate
	var sum float64
	for i := range taps {
		m := float64(i) - float64(n-1)/2
		s := 2 * fc
		if m != 0 {
			s = math.Sin(2*math.Pi*fc*m) / (math.Pi * m)
		}
		w := 0.54 - 0.46*math.Cos(2*math.Pi*float64(i)/float64(n-1))
		taps[i] = s * w
		sum += taps[i]
	}
	for i := range taps {
		taps[i] /= sum
	}
	return &decimator{taps: taps, hist: make([]float64, n)}
}

// push feeds one input sample and reports an output sample every third call.
func (d *decimator) push(x float64) (float64, bool) {
	d.hist[d.pos] = x
	d.pos = (d.pos + 1) % len(d.hist)
	d.phase++
	if d.phase < 3 {
		return 0, false
	}
	d.phase = 0
	var acc float64
	j := d.pos
	for _, t := range d.taps {
		acc += t * d.hist[j]
		j++
		if j == len(d.hist) {
			j = 0
		}
	}
	return acc, true
}

// goertzel accumulates the power of one frequency over a block of samples.
type goertzel struct {
	coeff  float64
	s1, s2 float64
}

func newGoertzel(freq, rate float64) goertzel {
	return goertzel{coeff: 2 * math.Cos(2*math.Pi*freq/rate)}
}

func (g *goertzel) push(x float64) {
	s := x + g.coeff*g.s1 - g.s2
	g.s2, g.s1 = g.s1, s
}

// power returns the squared magnitude and resets the filter.
func (g *goertzel) power() float64 {
	p := g.s1*g.s1 + g.s2*g.s2 - g.coeff*g.s1*g.s2
	g.s1, g.s2 = 0, 0
	return p
}

func db(power float64) float64 {
	if power <= 1e-12 {
		return -120
	}
	return 10 * math.Log10(power)
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	i := int(p * float64(len(sorted)-1))
	return sorted[i]
}
