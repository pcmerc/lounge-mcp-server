package chat

import (
	"strings"
	"testing"
)

// Models write their [image: …] lines in many ways; all are drawn and none
// show in the reply.
func TestMarkerVariants(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("a cat ", 250))
	for in, draws := range map[string]string{
		"[image: a red fox in snow | seed=12 | steps=30]":                 "a red fox in snow | seed=12 | steps=30",
		"`[image: a red fox in snow | seed=12]`":                          "a red fox in snow | seed=12",
		"**[image: a red fox in snow]**":                                  "a red fox in snow",
		"![image: a red fox in snow]":                                     "a red fox in snow",
		"[Image prompt: a red fox in snow]":                               "a red fox in snow",
		"[image: a red fox [winter coat] in snow]":                        "a red fox [winter coat] in snow",
		"[image:\na red fox in snow\n| seed=12]":                          "a red fox in snow | seed=12",
		"```\n[image: a red fox in snow | seed=12]\n```":                  "a red fox in snow | seed=12",
		"> [image: a red fox in snow]":                                    "a red fox in snow",
		"- [image: a red fox in snow]":                                    "a red fox in snow",
		"[image: a fox | negative=blurry, [bad hands] | shape=landscape]": "a fox | negative=blurry, [bad hands] | shape=landscape",
		"[image: " + long + "]":                                           long,
		"(picture: a red fox in snow, seed 12)":                           "",
		"(seed 12: pass seed 12 to make another with the same look)":      "",
	} {
		text := "Here you go!\n" + in + "\nEnjoy."
		if got := withoutMarkers(text); got != "Here you go!\nEnjoy." && got != "Here you go!\n\nEnjoy." {
			t.Errorf("%q left %q", in, got)
		}
		m := inlineRe.FindStringSubmatch(text)
		got := ""
		if m != nil {
			got = strings.Join(strings.Fields(m[1]), " ")
		}
		if got != draws {
			t.Errorf("%q draws %q, want %q", in, got, draws)
		}
	}
	// Ordinary brackets and text stay.
	for _, keep := range []string{"See [the docs](https://x.y) and [1].", "An image: here's how it works.", "**Bold** and `code`"} {
		if got := withoutMarkers(keep); got != keep {
			t.Errorf("%q changed to %q", keep, got)
		}
	}
}

// With the troubleshooting switch on, the lines stay.
func TestPictureMarkersSwitch(t *testing.T) {
	svc, ctx := newService(t, &scripted{})
	reply := "Here you go!\n**[image: a red fox | seed=12]**"
	if got := svc.stripPictureMarkers(reply); got != "Here you go!" {
		t.Errorf("off: %q", got)
	}
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeaturePictureMarkers: true}); err != nil {
		t.Fatal(err)
	}
	if got := svc.stripPictureMarkers(reply); got != reply {
		t.Errorf("on: %q", got)
	}
}
