package analyze

// Audio classes. These are decided from signal statistics alone, in the
// tradition of the classic speech/music discriminators (Saunders 1996;
// Scheirer & Slaney 1997): speech alternates syllables and pauses at 3–6 Hz,
// music holds a steadier level with a regular pulse, applause and crowd
// noise are loud and spectrally flat. No trained model is involved, so the
// result is a guide to where to look, not a transcript.
const (
	AudioNone    = "none"    // the clip has no audio
	AudioSilent  = "silent"  // nothing above the noise floor
	AudioAmbient = "ambient" // room tone, wind, distant activity
	AudioSpeech  = "speech"  // one voice at a time: vows, officiant, toasts, interviews
	AudioMusic   = "music"   // music-led: processional, first dance, dance floor
	AudioMixed   = "mixed"   // speech over music, or a busy mix of both
	AudioCrowd   = "crowd"   // applause, cheering, loud room chatter
)

// AudioClasses lists every class in display order.
var AudioClasses = []string{AudioSpeech, AudioMusic, AudioMixed, AudioCrowd, AudioAmbient, AudioSilent, AudioNone}

func classifySecond(s Second) string {
	switch {
	case s.DB < -62:
		return AudioSilent
	case s.DB < -48:
		return AudioAmbient
	}
	// A steady low tone is mains hum or rumble, not music.
	if s.Bass > 0.9 && s.Beat < 0.3 {
		return AudioAmbient
	}
	// Evidence for speech: deep modulation at syllable rate, with pauses.
	speech := 0
	if s.Depth > 0.55 {
		speech++
	}
	if s.Depth > 0.8 {
		speech++
	}
	if s.Depth > 0.3 && s.Mod > 0.30 { // the modulation spectrum means nothing when the envelope is flat
		speech++
	}
	if s.LowE > 0.42 {
		speech++
	}
	// Evidence for music: a regular pulse, bass, and a steady tonal envelope.
	music := 0
	if s.Beat > 0.35 {
		music++
	}
	if s.Beat > 0.55 {
		music++
	}
	if s.Bass > 0.15 {
		music++
	}
	if s.Depth < 0.30 && s.Flat < 0.25 {
		music++
	}
	// Applause, cheering and room chatter are bright as well as steady;
	// wind, surf and air handling are not. Level alone cannot separate
	// them, because recording gain varies from camera to camera.
	loud := s.DB > -45 && s.Cent > 1500
	switch {
	case s.Flat > 0.30 && s.Depth < 0.55 && music < 2 && speech < 2:
		if loud {
			return AudioCrowd
		}
		return AudioAmbient
	case speech >= 2 && music >= 2:
		return AudioMixed
	case speech >= 2 && speech > music:
		return AudioSpeech
	case music >= 2:
		return AudioMusic
	case speech == 1 && s.Depth < 0.55 && s.LowE < 0.32:
		// Voice-like but with no pauses: many people talking at once.
		if s.DB > -40 {
			return AudioCrowd
		}
		return AudioAmbient
	case speech >= 1:
		return AudioSpeech
	case s.DB > -40 && s.Flat > 0.2:
		return AudioCrowd
	}
	return AudioAmbient
}

// classifySeconds assigns a raw class to every second.
func classifySeconds(secs []Second) {
	for i := range secs {
		secs[i].Class = classifySecond(secs[i])
	}
}
