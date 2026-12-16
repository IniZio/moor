package web

import (
	"context"
	"strings"
	"testing"
)

func renderCharacter(t *testing.T, c CharacterProps) string {
	t.Helper()
	var html strings.Builder
	if err := Character(c).Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	return html.String()
}

func TestEveryPlacementIsDecorationShowingItsPoseUnderItsStableID(t *testing.T) {
	cases := []struct {
		name  string
		props CharacterProps
		file  string
		size  string
	}{
		{"working slot", CharacterProps{ID: "run-1-bird", Pose: PoseWorking, Slot: SlotWorking}, "working.webp", "--mo-size:32px"},
		{"waiting slot", CharacterProps{ID: "ask-4-bird", Pose: PoseWaiting, Slot: SlotWaiting}, "waiting.webp", "--mo-size:44px"},
		{"end slot passed", CharacterProps{ID: "end-bird", Pose: PoseCheer, Slot: SlotEnd}, "cheer.webp", "--mo-size:56px"},
		{"end slot failed", CharacterProps{ID: "end-bird", Pose: PoseFailed, Slot: SlotEnd}, "failed.webp", "--mo-size:56px"},
		{"empty inbox", CharacterProps{ID: "inbox-empty", Pose: PoseCheer, Slot: SlotFigure, Size: 64}, "cheer.webp", "--mo-size:64px"},
		{"home", CharacterProps{ID: "home-bird", Pose: PoseRest, Slot: SlotFigure, Size: 112}, "rest.webp", "--mo-size:112px"},
		{"sign-in nod", CharacterProps{ID: "signin-bird", Pose: PoseNod, Slot: SlotFigure, Size: 96}, "happy.webp", "--mo-size:96px"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			html := renderCharacter(t, c.props)
			hasAll(t, html, `id="`+c.props.ID+`"`, `aria-hidden="true"`, `alt=""`, `src="/static/character/moorhen/`+c.file+`"`, `data-slot="`+string(c.props.Slot)+`"`, c.size)
			if n := strings.Count(html, "<img"); n != 1 {
				t.Errorf("an element shows %d images, want one pose", n)
			}
		})
	}
}

func TestAnInsetMovesTheMoorhenFromItsSlotDefault(t *testing.T) {
	if html := renderCharacter(t, CharacterProps{ID: "a", Pose: PoseWorking, Slot: SlotWorking}); strings.Contains(html, "--mo-at") {
		t.Errorf("no inset given, yet one is set: %s", html)
	}
	if html := renderCharacter(t, CharacterProps{ID: "a", Pose: PoseWorking, Slot: SlotWorking, Inset: 40}); !strings.Contains(html, "--mo-at:40px") {
		t.Errorf("an inset of 40 is missing: %s", html)
	}
}

func TestEveryPoseHasItsImageInTheBuild(t *testing.T) {
	for _, p := range []CharacterPose{PoseRest, PoseNod, PoseWorking, PoseWaiting, PoseCheer, PoseFailed} {
		img, err := staticFiles.ReadFile("static/character/moorhen/" + string(p) + ".webp")
		if err != nil || len(img) == 0 {
			t.Errorf("pose %q has no embedded image: %v", p, err)
		}
	}
}
