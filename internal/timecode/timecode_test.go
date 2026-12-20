package timecode

import "testing"

func TestDropFrameRoundTrip(t *testing.T) {
	cases := []string{"00:00:00;00", "00:00:59;29", "00:01:00;02", "00:09:59;29", "00:10:00;00", "01:00:00;00", "05:11:51;05", "23:59:59;29"}
	for _, s := range cases {
		tc, err := Parse(s, 30)
		if err != nil {
			t.Fatal(err)
		}
		if !tc.Drop {
			t.Fatalf("%s: drop flag lost", s)
		}
		if got := tc.String(); got != s {
			t.Errorf("round trip %s -> %s", s, got)
		}
	}
}

func TestDropFrameArithmetic(t *testing.T) {
	// Values taken from a real Sony sidecar: frame 0 is 05:11:51;05 and
	// frame 464 is 05:12:06;21.
	tc, _ := Parse("05:11:51;05", 30)
	if got := tc.Add(464).String(); got != "05:12:06;21" {
		t.Errorf("got %s", got)
	}
	tc, _ = Parse("00:00:59;29", 30)
	if got := tc.Add(1).String(); got != "00:01:00;02" {
		t.Errorf("minute boundary: got %s", got)
	}
	tc, _ = Parse("00:09:59;29", 30)
	if got := tc.Add(1).String(); got != "00:10:00;00" {
		t.Errorf("tenth minute: got %s", got)
	}
	tc, _ = Parse("23:59:59;29", 30)
	if got := tc.Add(1).String(); got != "00:00:00;00" {
		t.Errorf("midnight wrap: got %s", got)
	}
	// One hour of 29.97 drop-frame is exactly 107892 frames.
	tc, _ = Parse("01:00:00;00", 30)
	if tc.Frames != 107892 {
		t.Errorf("1h DF = %d frames", tc.Frames)
	}
}

func TestNonDrop(t *testing.T) {
	tc, _ := Parse("14:05:10:00", 24)
	if got := tc.Add(144).String(); got != "14:05:16:00" {
		t.Errorf("got %s", got)
	}
	if _, err := Parse("00:00:00:24", 24); err == nil {
		t.Error("frame 24 at base 24 must be rejected")
	}
}

func TestBaseAndClock(t *testing.T) {
	for _, c := range []struct {
		r         Rate
		base, per int
		label     string
	}{
		{Rate{24000, 1001}, 24, 1, "23.976"},
		{Rate{25, 1}, 25, 1, "25"},
		{Rate{30000, 1001}, 30, 1, "29.97"},
		{Rate{50, 1}, 25, 2, "50"},
		{Rate{60000, 1001}, 30, 2, "59.94"},
		{Rate{120000, 1001}, 30, 4, "119.88"},
	} {
		b, p := Base(c.r)
		if b != c.base || p != c.per || c.r.Label() != c.label {
			t.Errorf("%v: base %d per %d label %s", c.r, b, p, c.r.Label())
		}
	}
	start, _ := Parse("10:00:00;00", 30)
	ck := NewClock(start, Rate{60000, 1001})
	// 10 s of 59.94p is frame 599, i.e. timecode frame 299 = 00:00:09;29.
	if got := ck.At(10).String(); got != "10:00:09;29" {
		t.Errorf("59.94 clock: %s", got)
	}
	if got := ck.EndExclusive(601).String(); got != "10:00:10;01" {
		t.Errorf("end exclusive: %s", got)
	}
}

func TestFromFloat(t *testing.T) {
	if r := FromFloat(23.976); r != (Rate{24000, 1001}) {
		t.Errorf("%v", r)
	}
	if r := FromFloat(59.94); r != (Rate{60000, 1001}) {
		t.Errorf("%v", r)
	}
	if r := FromFloat(25); r != (Rate{25, 1}) {
		t.Errorf("%v", r)
	}
}
