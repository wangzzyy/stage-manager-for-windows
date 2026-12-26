package app

import (
	"testing"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo/ui"
)

func TestCardThumbnailSourceBoundsUsesLiveWindowCoordinates(t *testing.T) {
	window := winapi.Rect{Left: -1920, Top: 40, Right: 0, Bottom: 1120}
	frame := winapi.Rect{Left: -1912, Top: 48, Right: -8, Bottom: 1112}
	got, ok := cardThumbnailSourceBounds(frame, window)
	want := winapi.Rect{Left: 8, Top: 8, Right: 1912, Bottom: 1072}
	if !ok || got != want {
		t.Fatalf("cardThumbnailSourceBounds() = %+v, %v; want %+v, true", got, ok, want)
	}
}

func TestCardThumbnailSourceBoundsFallsBackToWindowRect(t *testing.T) {
	window := winapi.Rect{Left: -1280, Top: 0, Right: 0, Bottom: 800}
	got, ok := cardThumbnailSourceBounds(winapi.Rect{}, window)
	want := winapi.Rect{Right: 1280, Bottom: 800}
	if !ok || got != want {
		t.Fatalf("cardThumbnailSourceBounds() = %+v, %v; want %+v, true", got, ok, want)
	}
}

func TestCardThumbnailBlendTargetPreservesTiltedAngleThreshold(t *testing.T) {
	for _, tc := range []struct {
		name          string
		tilt, restTilt float32
		want          float32
	}{
		{name: "tilted card remains static away from flat angle", tilt: 10, restTilt: 10, want: 0},
		{name: "tilted card goes live inside original threshold", tilt: 1, restTilt: 10, want: 1},
		{name: "flat legacy target remains immediate", want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := cardThumbnailBlendTarget(tc.tilt, tc.restTilt); got != tc.want {
				t.Fatalf("cardThumbnailBlendTarget(%v, %v) = %v, want %v", tc.tilt, tc.restTilt, got, tc.want)
			}
		})
	}
}

func TestCardThumbnailFlatBlendTargetUsesHoverDelay(t *testing.T) {
	if got := cardThumbnailFlatBlendTarget(false); got != 0 {
		t.Fatalf("flat target before delay = %v, want 0", got)
	}
	if got := cardThumbnailFlatBlendTarget(true); got != 1 {
		t.Fatalf("flat target after delay = %v, want 1", got)
	}
}

func TestCardThumbnailNeedsCorrectionTracksCenterOnly(t *testing.T) {
	cases := []struct {
		name string
		rendered, target ui.Rect
		want bool
	}{
		{name: "settled", rendered: ui.Rect{X: 10, Y: 20, W: 100, H: 80}, target: ui.Rect{X: 10, Y: 20, W: 100, H: 80}},
		{name: "moving", rendered: ui.Rect{X: 10, Y: 20, W: 100, H: 80}, target: ui.Rect{X: 30, Y: 20, W: 100, H: 80}, want: true},
		{name: "scale only", rendered: ui.Rect{X: 0, Y: 0, W: 120, H: 100}, target: ui.Rect{X: 10, Y: 10, W: 100, H: 80}},
		{name: "subpixel below half", rendered: ui.Rect{X: 0.25, Y: 0, W: 100, H: 80}, target: ui.Rect{W: 100, H: 80}},
		{name: "subpixel above half", rendered: ui.Rect{X: 0.75, Y: 0, W: 100, H: 80}, target: ui.Rect{W: 100, H: 80}, want: true},
		{name: "invalid rendered", rendered: ui.Rect{}, target: ui.Rect{W: 100, H: 80}},
		{name: "invalid target", rendered: ui.Rect{W: 100, H: 80}, target: ui.Rect{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cardThumbnailNeedsCorrection(tc.rendered, tc.target); got != tc.want {
				t.Fatalf("cardThumbnailNeedsCorrection() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCardThumbnailPoseKeepsRenderedBoundsWhenCorrectionIsOff(t *testing.T) {
	rendered := ui.Rect{X: 10, Y: 20, W: 100, H: 80}
	target := ui.Rect{X: 30, Y: 20, W: 100, H: 80}

	offBounds, offCorrection := cardThumbnailPose(rendered, target, false)
	onBounds, onCorrection := cardThumbnailPose(rendered, target, true)
	if offBounds != rendered || onBounds != rendered {
		t.Fatalf("thumbnail bounds differ by switch state: off=%+v on=%+v want=%+v", offBounds, onBounds, rendered)
	}
	if offCorrection || !onCorrection {
		t.Fatalf("correction requests: off=%v on=%v, want false/true", offCorrection, onCorrection)
	}
}

func TestCardThumbnailPoseFallsBackForInvalidRenderedBounds(t *testing.T) {
	target := ui.Rect{X: 30, Y: 40, W: 100, H: 80}
	for _, enabled := range []bool{false, true} {
		got, correction := cardThumbnailPose(ui.Rect{}, target, enabled)
		if got != target || correction {
			t.Fatalf("cardThumbnailPose(enabled=%v) = %+v, %v; want %+v, false", enabled, got, correction, target)
		}
	}
}

func TestCardThumbnailHoverDelayScalesWithTiltSpeed(t *testing.T) {
	for _, tc := range []struct {
		name  string
		speed float64
		want  time.Duration
	}{
		{name: "normal speed", speed: 1, want: 250 * time.Millisecond},
		{name: "fast", speed: 4, want: 62 * time.Millisecond + 500*time.Microsecond},
		{name: "minimum speed clamp", speed: 0.01, want: 2500 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := cardThumbnailHoverDelayFor(tc.speed); got != tc.want {
				t.Fatalf("cardThumbnailHoverDelayFor(%v) = %v, want %v", tc.speed, got, tc.want)
			}
		})
	}
}

func TestCardThumbnailDragAllowedOnlyForInStripDraggedCard(t *testing.T) {
	d := &display{}
	for _, tc := range []struct {
		name string
		drag *cardDrag
		want bool
	}{
		{name: "sorting card", drag: &cardDrag{from: d, key: "card-a", aim: aimSort}, want: true},
		{name: "returning card", drag: &cardDrag{from: d, key: "card-a", aim: aimBack}, want: true},
		{name: "merging card before release", drag: &cardDrag{from: d, key: "card-a", aim: aimMerge}, want: true},
		{name: "leaving strip", drag: &cardDrag{from: d, key: "card-a", aim: aimJoin}},
		{name: "moving to another strip", drag: &cardDrag{from: d, key: "card-a", aim: aimMove}},
		{name: "different card", drag: &cardDrag{from: d, key: "card-b", aim: aimSort}},
		{name: "different strip", drag: &cardDrag{from: &display{}, key: "card-a", aim: aimSort}},
		{name: "no active drag"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := cardThumbnailDragAllowed(tc.drag, d, "card-a"); got != tc.want {
				t.Fatalf("cardThumbnailDragAllowed() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCardThumbnailMergeTargetAllowedOnlyForActiveMergeTarget(t *testing.T) {
	d := &display{}
	for _, tc := range []struct {
		name string
		drag *cardDrag
		key  string
		want bool
	}{
		{name: "active target", drag: &cardDrag{from: d, aim: aimMerge, target: "target"}, key: "target", want: true},
		{name: "different card", drag: &cardDrag{from: d, aim: aimMerge, target: "target"}, key: "other"},
		{name: "not merging", drag: &cardDrag{from: d, aim: aimSort, target: "target"}, key: "target"},
		{name: "different strip", drag: &cardDrag{from: &display{}, aim: aimMerge, target: "target"}, key: "target"},
		{name: "no drag", key: "target"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := cardThumbnailMergeTargetAllowed(tc.drag, d, tc.key); got != tc.want {
				t.Fatalf("cardThumbnailMergeTargetAllowed() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCardThumbnailBoundsIncludesBothCardTransforms(t *testing.T) {
	card := ui.Rect{X: 100, Y: 200, W: 200, H: 100}
	window := ui.Rect{X: 20, Y: 10, W: 80, H: 40}
	got := cardThumbnailBounds(card, window, 0, 0.5, 5, 1.1, 7, -3, 1.2)
	want := struct{ left, top, right, bottom int32 }{113, 188, 219, 241}
	if got.Left != want.left || got.Top != want.top || got.Right != want.right || got.Bottom != want.bottom {
		t.Fatalf("cardThumbnailBounds = %+v, want %+v", got, want)
	}
}

func TestCardThumbnailBoundsRightEdgePivot(t *testing.T) {
	card := ui.Rect{X: 10, Y: 20, W: 100, H: 80}
	window := ui.Rect{X: 60, Y: 5, W: 30, H: 20}
	got := cardThumbnailBounds(card, window, 1, 0.5, 0, 1, 0, 0, 1)
	if got.Left != 70 || got.Top != 25 || got.Right != 100 || got.Bottom != 45 {
		t.Fatalf("right-edge pivot moved an unscaled flat window: %+v", got)
	}
}

func TestCardThumbnailRegistrationOrderTracksFrontToBackWindows(t *testing.T) {
	got := cardThumbnailRegistrationOrder([]catalog.Window{{HWND: 11}, {HWND: 22}, {HWND: 33}})
	want := []winapi.HWND{33, 22, 11}
	if len(got) != len(want) {
		t.Fatalf("registration order = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("registration order = %v, want %v", got, want)
		}
	}
}

func TestSameCardThumbnailOrderRequiresExactOrder(t *testing.T) {
	if sameCardThumbnailOrder(
		[]winapi.HWND{33, 22, 11},
		[]winapi.HWND{11, 33, 22},
	) {
		t.Fatal("different registration order must trigger thumbnail re-registration")
	}
	if !sameCardThumbnailOrder(
		[]winapi.HWND{33, 22, 11},
		[]winapi.HWND{33, 22, 11},
	) {
		t.Fatal("identical registration order should be preserved")
	}
}

func TestSameCardThumbnailOrderDetectsMembershipChanges(t *testing.T) {
	tests := []struct {
		name string
		a, b []winapi.HWND
	}{
		{name: "added", a: []winapi.HWND{11, 22}, b: []winapi.HWND{11, 22, 33}},
		{name: "removed", a: []winapi.HWND{11, 22}, b: []winapi.HWND{11}},
		{name: "replaced", a: []winapi.HWND{11, 22}, b: []winapi.HWND{11, 33}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if sameCardThumbnailOrder(tt.a, tt.b) {
				t.Fatalf("sameCardThumbnailOrder(%v, %v) = true, want false", tt.a, tt.b)
			}
		})
	}
}

func TestCardThumbnailRegistrationOrderSkipsZeroAndDuplicates(t *testing.T) {
	got := cardThumbnailRegistrationOrder([]catalog.Window{{HWND: 11}, {HWND: 22}, {HWND: 11}, {HWND: 0}, {HWND: 33}})
	want := []winapi.HWND{33, 11, 22}
	if len(got) != len(want) {
		t.Fatalf("registration order = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("registration order = %v, want %v", got, want)
		}
	}
}

func TestClipCardThumbnailKeepsOverlayInsideCardAndCropsSource(t *testing.T) {
	dest := winapi.Rect{Left: 0, Top: 0, Right: 100, Bottom: 100}
	source := winapi.Rect{Left: 10, Top: 20, Right: 210, Bottom: 220}
	clip := winapi.Rect{Left: 25, Top: 10, Right: 80, Bottom: 90}

	gotDest, gotSource, ok := clipCardThumbnail(dest, source, clip)
	if !ok {
		t.Fatal("clipCardThumbnail unexpectedly rejected an intersecting thumbnail")
	}
	wantDest := winapi.Rect{Left: 25, Top: 10, Right: 80, Bottom: 90}
	wantSource := winapi.Rect{Left: 60, Top: 40, Right: 170, Bottom: 200}
	if gotDest != wantDest || gotSource != wantSource {
		t.Fatalf("clipCardThumbnail = (%+v, %+v), want (%+v, %+v)", gotDest, gotSource, wantDest, wantSource)
	}
}

func TestClipCardThumbnailRejectsOutsideCard(t *testing.T) {
	dest := winapi.Rect{Left: 120, Top: 0, Right: 180, Bottom: 60}
	source := winapi.Rect{Left: 0, Top: 0, Right: 60, Bottom: 60}
	clip := winapi.Rect{Left: 0, Top: 0, Right: 100, Bottom: 100}
	if _, _, ok := clipCardThumbnail(dest, source, clip); ok {
		t.Fatal("clipCardThumbnail accepted a thumbnail outside the card")
	}
}

func TestPrepareCardThumbnailStackRegistersInOrder(t *testing.T) {
	var registered []winapi.HWND
	thumbs, ok := prepareCardThumbnailStack(
		[]winapi.HWND{33, 22, 11},
		func(h winapi.HWND) (winapi.Thumbnail, bool) {
			registered = append(registered, h)
			return winapi.Thumbnail(h), true
		},
		func(winapi.Thumbnail) {},
	)
	if !ok {
		t.Fatal("prepareCardThumbnailStack unexpectedly failed")
	}
	want := []winapi.HWND{33, 22, 11}
	if len(registered) != len(want) || len(thumbs) != len(want) {
		t.Fatalf("registered=%v thumbs=%v, want %v", registered, thumbs, want)
	}
	for i := range want {
		if registered[i] != want[i] || thumbs[want[i]] == nil {
			t.Fatalf("registration transaction = %v, want %v with all handles", registered, want)
		}
	}
}

func TestPrepareCardThumbnailStackDiscardsPartialReplacement(t *testing.T) {
	var registered, unregistered []winapi.HWND
	thumbs, ok := prepareCardThumbnailStack(
		[]winapi.HWND{33, 22, 11},
		func(h winapi.HWND) (winapi.Thumbnail, bool) {
			registered = append(registered, h)
			if h == 11 {
				return 0, false
			}
			return winapi.Thumbnail(h), true
		},
		func(th winapi.Thumbnail) {
			unregistered = append(unregistered, winapi.HWND(th))
		},
	)
	if ok || thumbs != nil {
		t.Fatalf("partial replacement = (%v, %v), want (nil, false)", thumbs, ok)
	}
	if len(registered) != 3 || len(unregistered) != 2 ||
		unregistered[0] != 33 || unregistered[1] != 22 {
		t.Fatalf("registered=%v unregistered=%v, want partial registrations cleaned up", registered, unregistered)
	}
}
