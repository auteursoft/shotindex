package analyze

import (
	"math"
	"testing"
)

// Feature values measured on the synthetic test set (scripts/synth_audio.py
// and ffmpeg's flite voices). They pin the rules to known behaviour; they do
// not prove accuracy on real recordings.
func TestClassifySecond(t *testing.T) {
	cases := []struct {
		name string
		s    Second
		want string
	}{
		{"single voice", Second{DB: -21, Flat: 0.00, Cent: 395, Mod: 0.49, Depth: 0.68, LowE: 0.44, Beat: 0.13, Bass: 0.23}, AudioSpeech},
		{"vows", Second{DB: -20.6, Flat: 0.00, Cent: 364, Mod: 0.63, Depth: 0.77, LowE: 0.47, Beat: 0.13, Bass: 0.16}, AudioSpeech},
		{"dance track", Second{DB: -20.9, Flat: 0.01, Cent: 157, Mod: 0.33, Depth: 0.40, LowE: 0.29, Beat: 0.80, Bass: 0.72}, AudioMusic},
		{"ballad", Second{DB: -19.3, Flat: 0.00, Cent: 364, Mod: 0.59, Depth: 0.13, LowE: 0.01, Beat: 0.91, Bass: 0.20}, AudioMusic},
		{"applause", Second{DB: -37.4, Flat: 0.53, Cent: 4052, Mod: 0.35, Depth: 0.19, LowE: 0.07, Beat: 0.12, Bass: 0.01}, AudioCrowd},
		{"mains hum", Second{DB: -35.8, Flat: 0.00, Cent: 74, Mod: 0.65, Depth: 0.02, LowE: 0.00, Beat: 0.11, Bass: 0.98}, AudioAmbient},
		{"room tone", Second{DB: -63.6, Flat: 0.30, Cent: 1104, Mod: 0.36, Depth: 0.12, LowE: 0.00, Beat: 0.11, Bass: 0.36}, AudioSilent},
		{"quiet room", Second{DB: -52, Flat: 0.30, Cent: 1104, Depth: 0.12}, AudioAmbient},
		{"wind", Second{DB: -30, Flat: 0.45, Cent: 300, Depth: 0.3, Bass: 0.5}, AudioAmbient},
		{"speech over a beat", Second{DB: -18, Flat: 0.02, Cent: 600, Mod: 0.45, Depth: 0.62, LowE: 0.45, Beat: 0.6, Bass: 0.3}, AudioMixed},
	}
	for _, c := range cases {
		if got := classifySecond(c.s); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestFFT(t *testing.T) {
	// A pure tone in bin 5 of a 64-point transform.
	x := make([]complex128, 64)
	for i := range x {
		x[i] = complex(cosTable(5, i, 64), 0)
	}
	fft(x)
	for k := range x {
		mag := real(x[k])*real(x[k]) + imag(x[k])*imag(x[k])
		if (k == 5 || k == 59) != (mag > 1) {
			t.Fatalf("bin %d has power %.3f", k, mag)
		}
	}
}

func TestMotion(t *testing.T) {
	a := make([]uint8, tinyW*tinyH)
	b := make([]uint8, tinyW*tinyH)
	for y := 0; y < tinyH; y++ {
		for x := 0; x < tinyW; x++ {
			a[y*tinyW+x] = uint8((x*37 + y*91 + (x*y)%13*17) % 256)
		}
	}
	// b is a shifted three pixels right and one down.
	for y := 0; y < tinyH; y++ {
		for x := 0; x < tinyW; x++ {
			sx, sy := x-3, y-1
			if sx >= 0 && sy >= 0 {
				b[y*tinyW+x] = a[sy*tinyW+sx]
			}
		}
	}
	diff, resid, shift := motion(a, b)
	if resid != 0 || diff < 10 || shift < 3.1 || shift > 3.2 {
		t.Errorf("pan: diff %.1f resid %.1f shift %.2f", diff, resid, shift)
	}
	diff, resid, shift = motion(a, a)
	if diff != 0 || resid != 0 || shift != 0 {
		t.Errorf("identical frames: diff %.1f resid %.1f shift %.2f", diff, resid, shift)
	}
}

func TestSLog3LUT(t *testing.T) {
	lut := SLog3LUT()
	// S-Log3 puts 18% grey at code 420 of 1023; video-range expansion to
	// 8 bit puts that at (420-64)/876*255 = 104. It should come out near
	// display mid-grey, and the curve must be monotonic.
	if g := lut[104]; g < 105 || g > 125 {
		t.Errorf("mid grey maps to %d", g)
	}
	for i := 1; i < 256; i++ {
		if lut[i] < lut[i-1] {
			t.Fatalf("LUT not monotonic at %d", i)
		}
	}
	if lut[0] != 0 || lut[255] < 240 {
		t.Errorf("ends: %d %d", lut[0], lut[255])
	}
}

func cosTable(bin, i, n int) float64 {
	return math.Cos(2 * math.Pi * float64(bin) * float64(i) / float64(n))
}
