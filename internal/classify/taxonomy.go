// Package classify defines the shot taxonomy and the signal-based rules
// that fill it in when no vision model is used.
package classify

// Kinds are assigned from signal statistics alone and are always present.
const (
	KindSpeech     = "speech"      // someone is speaking: vows, officiant, toasts, interviews
	KindMusic      = "music"       // music-led: processional, first dance, dance floor
	KindCrowd      = "crowd"       // applause, cheering, loud room
	KindBRoll      = "b-roll"      // picture without meaningful sound
	KindSlowMotion = "slow-motion" // shot at a higher rate than it plays (S&Q)
	KindNonContent = "non-content" // black, lens cap, accidental blip
)

// Kinds lists every kind in display order.
var Kinds = []string{KindSpeech, KindMusic, KindCrowd, KindBRoll, KindSlowMotion, KindNonContent}

// Motion classes.
const (
	MotionStatic  = "static"         // locked-off camera, little moving in frame
	MotionSubject = "subject-motion" // camera still, people or things moving
	MotionCamera  = "camera-move"    // the whole frame travels: pan, tilt, gimbal, slider
	MotionActive  = "active"         // large changes frame to frame: handheld in a crowd, dancing
)

// Light classes.
const (
	LightDark   = "dark"
	LightLow    = "low-light"
	LightNormal = "normal"
	LightBright = "bright"
)

// Shot scales.
const (
	ScaleClose  = "close"
	ScaleMedium = "medium"
	ScaleWide   = "wide"
	ScaleDetail = "detail" // objects, not people; only a vision model assigns this
)

// People counts.
const (
	PeopleNone  = "none"
	PeopleOne   = "one"
	PeopleTwo   = "two"
	PeopleGroup = "group"
)

// Beat is one story beat of a wedding day. A vision model picks one per
// sampled frame; the list can be replaced with --beats.
type Beat struct {
	Name string `json:"name"`
	Hint string `json:"hint"`
}

// DefaultBeats is the built-in story taxonomy, roughly in the order of the day.
var DefaultBeats = []Beat{
	{"establishing", "venue exterior or interior, landscape, signage, empty room, drone view; no specific person featured"},
	{"details", "close views of objects: rings, dress on a hanger, shoes, flowers, invitations, table settings, decor, cake before cutting"},
	{"getting-ready", "bride, groom or wedding party dressing, hair and make-up, buttoning, putting on jewellery, before the ceremony"},
	{"first-look", "couple or a parent seeing the bride or groom dressed for the first time, usually outdoors, just the two of them"},
	{"guests-arriving", "guests arriving, mingling or being seated before the ceremony"},
	{"processional", "wedding party or bride walking down the aisle toward the front"},
	{"ceremony", "couple standing at the front with an officiant, readings, vows, exchanging rings, cultural or religious rites"},
	{"kiss-recessional", "the kiss at the end of the ceremony, or the couple walking back up the aisle, guests cheering or throwing petals"},
	{"portraits-couple", "posed or directed shots of the couple alone, usually outdoors"},
	{"portraits-group", "posed family or wedding-party group photographs"},
	{"cocktail-hour", "guests standing with drinks and food, mingling, lawn games, between ceremony and dinner"},
	{"reception-entrance", "couple or wedding party entering the reception room, guests standing and clapping"},
	{"speeches-toasts", "someone standing with a microphone or glass giving a speech, or guests seated listening and reacting"},
	{"dinner", "guests seated and eating, table shots, servers"},
	{"first-dance", "the couple dancing alone on the dance floor while guests watch"},
	{"parent-dances", "bride dancing with her father or groom with his mother while guests watch"},
	{"cake-cutting", "couple cutting or feeding each other cake"},
	{"dancing", "many guests dancing, party lighting, band or DJ"},
	{"bouquet-garter", "bouquet toss or garter toss"},
	{"send-off", "couple leaving: sparklers, bubbles, getaway car"},
	{"interview", "a person speaking to the camera in a sit-down or stand-up interview"},
	{"unusable", "lens cap, floor, ceiling, badly out of focus, camera being set up or carried"},
	{"other", "none of the above"},
}

// BeatNames returns the names of a beat list.
func BeatNames(beats []Beat) []string {
	out := make([]string, len(beats))
	for i, b := range beats {
		out[i] = b.Name
	}
	return out
}
