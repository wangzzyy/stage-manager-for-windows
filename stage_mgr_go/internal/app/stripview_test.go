package app

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/settings"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo/ui"
)

type request struct {
	act action
	app string
}

// testStrip builds a strip of two apps whose cards report what they ask
// for, without any window or the system behind them.
func testStrip(t *testing.T) (*strip, *[]request, *ui.Tester) {
	t.Helper()
	var got []request
	a := &App{settings: settings.Default(), media: newMedia(), ready: true}
	a.act = func(act action, _ *display, s *set) { got = append(got, request{act, s.key}) }
	d := &display{cards: map[string]*cardState{}, landing: map[string]bool{}}
	d.mon.Work = winapi.Rect{Right: 2000, Bottom: 900}
	for i, app := range []string{"mail", "notes"} {
		w := catalog.Window{HWND: winapi.HWND(i + 1), Title: app, App: app, Frame: winapi.Rect{Right: 1600, Bottom: 1000}}
		d.sets = append(d.sets, newSet([]*group{{app: app, name: app, windows: []catalog.Window{w}, z: i}}))
	}
	s := &strip{a: a, d: d, shown: true, scale: 1, rect: winapi.Rect{Right: 200, Bottom: 900}}
	d.strip = s
	tt := ui.NewTester(s.view, 200, 900)
	tt.Frame()
	return s, &got, tt
}

func center(r ui.Rect) (float32, float32) { return r.X + r.W/2, r.Y + r.H/2 }

func TestMergeReflowRetargetsFromCurrentVisualBounds(t *testing.T) {
	start := time.Unix(100, 0)
	st := &cardState{
		mergeFrom: ui.Rect{X: 0, Y: 10, W: 100, H: 80},
		mergeTo: ui.Rect{X: 100, Y: 110, W: 100, H: 80},
		mergeStarted: start,
		mergeAnimating: true,
	}
	at := start.Add(170 * time.Millisecond)
	before, stillAnimating := mergeReflowBounds(st, st.mergeTo, at)
	if !stillAnimating {
		t.Fatal("merge animation ended before its duration")
	}

	newTarget := ui.Rect{X: 220, Y: 240, W: 120, H: 90}
	first, stillAnimating := mergeReflowBounds(st, newTarget, at)
	if !stillAnimating {
		t.Fatal("retargeted merge animation ended immediately")
	}
	if first != before {
		t.Fatalf("retarget introduced a visual jump: before=%+v after=%+v", before, first)
	}

	last, stillAnimating := mergeReflowBounds(st, newTarget, at.Add(mergeReflow))
	if stillAnimating {
		t.Fatal("retargeted merge animation did not finish")
	}
	if last != newTarget {
		t.Fatalf("final bounds = %+v, want new target %+v", last, newTarget)
	}
}

func TestAbsorbMergeLayoutSlotsKeepsAllHistoryOnSurvivingCard(t *testing.T) {
	survivor := &cardState{mergeLayoutSlots: 2}
	absorbed := &cardState{mergeLayoutSlots: 3}

	absorbMergeLayoutSlots(survivor, absorbed)

	if survivor.mergeLayoutSlots != 6 {
		t.Fatalf("surviving card slots = %d, want 6", survivor.mergeLayoutSlots)
	}
	if absorbed.mergeLayoutSlots != 0 {
		t.Fatalf("absorbed card retained %d layout slots", absorbed.mergeLayoutSlots)
	}
}

func TestMergeLayoutSlotsStayStableWhenMergedCardMovesBetweenStripAndStage(t *testing.T) {
	cards := map[string]*cardState{
		"special": {mergeLayoutSlots: 1},
		"stale":   {mergeLayoutSlots: 4},
	}

	// The merged card is off-stage and appears as a normal strip card.
	offStage := []*set{{key: "special"}, {key: "other"}}
	offStageSlots := mergeLayoutSlotCount(offStage, []string{"active"}, cards)
	if offStageSlots != 1 {
		t.Fatalf("off-stage merge slots = %d, want 1", offStageSlots)
	}

	// Picking it replaces its strip slot with the previous stage card.
	// The merged set is now the stage, but its absorbed slot must still be
	// counted so the total layout footprint does not change.
	onStage := []*set{{key: "active"}, {key: "other"}}
	onStageSlots := mergeLayoutSlotCount(onStage, []string{"special", "target"}, cards)
	if onStageSlots != 1 {
		t.Fatalf("on-stage merge slots = %d, want 1", onStageSlots)
	}

	// Switching back replaces the selected card with the same merged set.
	returned := []*set{{key: "active"}, {key: "special"}}
	returnedSlots := mergeLayoutSlotCount(returned, []string{"other"}, cards)
	if returnedSlots != 1 {
		t.Fatalf("returned merge slots = %d, want 1", returnedSlots)
	}
	if len(offStage)+offStageSlots != len(onStage)+onStageSlots ||
		len(onStage)+onStageSlots != len(returned)+returnedSlots {
		t.Fatalf("logical layout count changed across stage switches: off=%d on=%d returned=%d",
			len(offStage)+offStageSlots, len(onStage)+onStageSlots, len(returned)+returnedSlots)
	}

	// A removed app's stale card state must not leave phantom slots behind.
	if got := mergeLayoutSlotCount([]*set{{key: "other"}}, []string{"active"}, cards); got != 0 {
		t.Fatalf("stale merge slots = %d, want 0", got)
	}
}

func TestClickPicksCard(t *testing.T) {
	s, got, tt := testStrip(t)
	x, y := center(s.d.layout.cards[1])
	tt.ClickAt(x, y)
	tt.Frame()
	if len(*got) != 1 || (*got)[0] != (request{actPick, "notes"}) {
		t.Fatalf("requests %v", *got)
	}
	if s.dragging {
		t.Fatal("a click left the strip dragging")
	}
}

func TestDragOutJoinsStage(t *testing.T) {
	s, got, tt := testStrip(t)
	x, y := center(s.d.layout.cards[0])
	tt.Move(x, y)
	tt.Frame()
	tt.Press(x, y)
	tt.Frame()
	for i := 1; i <= 10; i++ {
		tt.Move(x+float32(i)*25, y)
		tt.Frame()
	}
	if !s.dragging {
		t.Fatal("not dragging after the pointer moved")
	}
	tt.Release(x+250, y)
	tt.Frame()
	if len(*got) != 1 || (*got)[0] != (request{actJoin, "mail"}) {
		t.Fatalf("requests %v", *got)
	}
	if s.dragging {
		t.Fatal("still dragging after release")
	}
}

// From a strip on the right, the stage is leftward: a card dragged that
// way joins it, one dragged as far the other way does not.
func TestRightStripDragsLeftToStage(t *testing.T) {
	drag := func(dx float32) []request {
		s, got, tt := testStrip(t)
		s.a.settings.Sides = map[string]settings.Side{s.d.mon.Device: settings.Right}
		tt.Frame()
		x, y := center(s.d.layout.cards[0])
		if x < 100 {
			t.Fatalf("a card of a strip on the right at %v", x)
		}
		tt.Move(x, y)
		tt.Frame()
		tt.Press(x, y)
		tt.Frame()
		for i := 1; i <= 10; i++ {
			tt.Move(x+float32(i)*dx/10, y)
			tt.Frame()
		}
		tt.Release(x+dx, y)
		tt.Frame()
		return *got
	}
	if got := drag(-250); len(got) != 1 || got[0] != (request{actJoin, "mail"}) {
		t.Fatalf("dragged toward the stage: requests %v", got)
	}
	if got := drag(250); len(got) != 0 {
		t.Fatalf("dragged away from the stage: requests %v", got)
	}
}

func TestShortDragReturnsWithoutClick(t *testing.T) {
	s, got, tt := testStrip(t)
	x, y := center(s.d.layout.cards[0])
	tt.Move(x, y)
	tt.Frame()
	tt.Press(x, y)
	tt.Frame()
	for i := 1; i <= 4; i++ {
		tt.Move(x, y+float32(i)*10)
		tt.Frame()
	}
	tt.Release(x, y+40)
	tt.Frame()
	tt.Advance(time.Second)
	if len(*got) != 0 {
		t.Fatalf("a drag that went nowhere asked for %v", *got)
	}
}

func TestContextMenu(t *testing.T) {
	s, got, tt := testStrip(t)
	x, y := center(s.d.layout.cards[0])
	tt.RightClickAt(x, y)
	tt.Frame()
	if m := tt.Menu(); len(m) == 0 || m[0] != s.a.tr().PickStage {
		t.Fatalf("menu %v", m)
	}
	if err := tt.ChooseMenuItem(s.a.tr().CloseWindow); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(*got) != 1 || (*got)[0] != (request{actClose, "mail"}) {
		t.Fatalf("requests %v", *got)
	}
}

func TestHiddenStripHasNoHits(t *testing.T) {
	s, _, tt := testStrip(t)
	if len(s.hits) != 2 {
		t.Fatalf("hits %v", s.hits)
	}
	s.shown = false
	tt.Frame()
	if len(s.hits) != 0 {
		t.Fatalf("a hidden strip keeps hits %v", s.hits)
	}
	if s.footerHit.W != 0 {
		t.Fatalf("a hidden strip keeps its footer %v", s.footerHit)
	}
}

// A floating strip sliding out is away, for its window to hide, only once
// it has stopped, and in a frame that asks for no other: sooner, the frame
// left waiting would start the next slide in late and end it at once.
func TestStripAwayOnceStopped(t *testing.T) {
	s, _, tt := testStrip(t)
	s.shown = false
	tt.Frame()
	for at := time.Duration(0); at < 3*time.Second; at += 10 * time.Millisecond {
		if s.away {
			if tt.FramePending() {
				t.Fatalf("away at %v with a frame to come", at)
			}
			return
		}
		tt.Advance(10 * time.Millisecond)
	}
	t.Fatal("never away")
}

// The band at the bottom of the strip takes the pointer, to bring up the
// overview's button, and a click there opens the overview. While the
// overview shows, the band is gone.
func TestFooterOpensOverview(t *testing.T) {
	s, _, tt := testStrip(t)
	var got []action
	s.a.act = func(act action, d *display, _ *set) {
		if d != s.d {
			t.Errorf("asked for display %p, not %p", d, s.d)
		}
		got = append(got, act)
	}
	x, y := center(footerButton(200, 900, s.a.panel(), false))
	if !s.over(winapi.Point{X: int32(x), Y: int32(y)}) {
		t.Fatalf("the strip lets the pointer through at its footer %v", s.footerHit)
	}
	if s.over(winapi.Point{X: int32(x), Y: int32(s.footerHit.Y - 10)}) {
		t.Fatal("the strip takes the pointer above its footer, where no card is")
	}
	// A narrow panel leaves the bottom beside it to the desktop.
	s.a.settings.PanelWidth = 0.3
	tt.Frame()
	if s.over(winapi.Point{X: stripPadLeft + 4, Y: int32(y)}) {
		t.Fatalf("the strip takes the pointer beside a narrow panel, in %v", s.footerHit)
	}
	s.a.settings.PanelWidth = 1
	tt.Frame()
	tt.Move(x, y)
	tt.Frame()
	tt.ClickAt(x, y)
	tt.Frame()
	if len(got) != 1 || got[0] != actOverview {
		t.Fatalf("requests %v", got)
	}
	s.d.inOverview = true
	tt.Frame()
	if s.footerHit.W != 0 {
		t.Fatalf("the footer stays %v while the overview shows", s.footerHit)
	}
}

func TestShiftClickJoinsStage(t *testing.T) {
	s, got, tt := testStrip(t)
	s.d.model.Init("code", time.Now())
	x, y := center(s.d.layout.cards[1])
	tt.ClickAtWith(ui.Shift, x, y)
	tt.Frame()
	if len(*got) != 1 || (*got)[0] != (request{actJoin, "notes"}) {
		t.Fatalf("requests %v", *got)
	}
}

func TestSetCardSplits(t *testing.T) {
	s, got, tt := testStrip(t)
	s.d.sets = []*set{newSet([]*group{s.d.sets[0].apps[0], s.d.sets[1].apps[0]})}
	tt.Frame()
	// The card slides to its new place first.
	tt.Advance(time.Second)
	tt.Frame()
	if len(s.d.layout.cards) != 1 {
		t.Fatalf("%d cards for one set", len(s.d.layout.cards))
	}
	x, y := center(s.d.layout.cards[0])
	tt.RightClickAt(x, y)
	tt.Frame()
	if err := tt.ChooseMenuItem(s.a.tr().SplitSet); err != nil {
		t.Fatalf("%v; menu %v", err, tt.Menu())
	}
	tt.Frame()
	if len(*got) != 1 || (*got)[0] != (request{actSplit, "mail"}) {
		t.Fatalf("requests %v", *got)
	}
}

// The stage's own card, of two apps, splits too; the card menu no longer
// picks companions, which the settings do.
func TestStagedCardSplits(t *testing.T) {
	s, got, tt := testStrip(t)
	s.d.sets = []*set{newSet([]*group{s.d.sets[0].apps[0], s.d.sets[1].apps[0]})}
	s.d.sets[0].staged = true
	s.d.sets[0].windows[0].Exe = `C:\Tools\mail.exe`
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	x, y := center(s.d.layout.cards[0])
	tt.RightClickAt(x, y)
	tt.Frame()
	if err := tt.ChooseMenuItem(s.a.tr().CompanionLabel); err == nil {
		t.Fatal("the card menu picks companions")
	}
	tt.RightClickAt(x, y)
	tt.Frame()
	if err := tt.ChooseMenuItem(s.a.tr().SplitSet); err != nil {
		t.Fatalf("%v; menu %v", err, tt.Menu())
	}
	tt.Frame()
	if len(*got) != 1 || (*got)[0] != (request{actSplit, "mail"}) {
		t.Fatalf("requests %v", *got)
	}
}

// Dragged down past the next card, a card takes its place.
func TestDragDownReorders(t *testing.T) {
	s, got, tt := testStrip(t)
	x, y := center(s.d.layout.cards[0])
	step := s.d.layout.extent / 10
	tt.Move(x, y)
	tt.Frame()
	tt.Press(x, y)
	tt.Frame()
	for i := 1; i <= 10; i++ {
		tt.Move(x, y+float32(i)*step)
		tt.Frame()
	}
	if c := s.a.cardDrag; c == nil || c.aim != aimSort || c.at != 1 {
		t.Fatalf("dragged %+v", c)
	}
	tt.Release(x, y+10*step)
	tt.Frame()
	if len(*got) != 1 || (*got)[0] != (request{actReorder, "mail"}) {
		t.Fatalf("requests %v", *got)
	}
}

// Releasing a card onto a merge target must clear the global drag gate
// immediately; otherwise no card can respond to hover until another drag.
func TestMergeReleaseRestoresCardHover(t *testing.T) {
	s, got, _ := testStrip(t)
	source := s.d.sets[0]
	st := s.d.card(source.key)
	st.dragging = true
	s.a.setCardDrag(&cardDrag{from: s.d, key: source.key, aim: aimMerge, target: s.d.sets[1].key})

	s.letGo(source, st, s.d.layout.cards[0])

	if s.a.cardDrag != nil {
		t.Fatalf("card drag still blocks hover after merge release: %+v", s.a.cardDrag)
	}
	if st.dragging || s.dragging {
		t.Fatal("source card or strip is still marked as dragging")
	}
	if len(*got) != 1 || (*got)[0] != (request{actMerge, source.key}) {
		t.Fatalf("merge requests %v", *got)
	}
}

// The strip makes room for a card coming in from another display's strip,
// and around one of its own dragged up or down, which is drawn last.
func TestRoomForDraggedCard(t *testing.T) {
	s, _, _ := testStrip(t)
	other := &display{}
	s.a.cardDrag = &cardDrag{from: other, key: "music", aim: aimMove, to: s.d, at: 1}
	if slots, n, order := s.room(); !slices.Equal(slots, []int{0, 2}) || n != 3 || !slices.Equal(order, []int{0, 1}) {
		t.Fatalf("coming in: slots %v of %d, order %v", slots, n, order)
	}
	s.a.cardDrag = &cardDrag{from: s.d, key: "mail", aim: aimSort, to: s.d, at: 1}
	if slots, n, order := s.room(); !slices.Equal(slots, []int{0, 0}) || n != 2 || !slices.Equal(order, []int{1, 0}) {
		t.Fatalf("held: slots %v of %d, order %v", slots, n, order)
	}
	// Let go, it takes the slot it was dragged to till the strip has it.
	s.a.cardDrag.done = true
	if slots, _, order := s.room(); !slices.Equal(slots, []int{1, 0}) || !slices.Equal(order, []int{0, 1}) {
		t.Fatalf("let go: slots %v, order %v", slots, order)
	}
}

// The card of the stage last left is marked, whichever way the stage
// changed, and none is with the setting off.
func TestMarksPreviousStage(t *testing.T) {
	s, _, tt := testStrip(t)
	s.a.settings.MarkPrevious = true
	if s.previous != "" {
		t.Fatalf("%q marked before any switch", s.previous)
	}
	now := time.Now()
	s.d.model.Strip([]string{"mail", "notes", "code"})
	s.d.model.Switch([]string{"code"}, now)
	s.d.model.Switch([]string{"notes"}, now)
	tt.Frame()
	if s.previous != "code" {
		t.Fatalf("marked %q, want code", s.previous)
	}
	s.d.model.Switch([]string{"mail"}, now)
	tt.Frame()
	if s.previous != "notes" {
		t.Fatalf("marked %q, want notes", s.previous)
	}
	s.a.settings.MarkPrevious = false
	tt.Frame()
	if s.previous != "" {
		t.Fatalf("marked %q with the setting off", s.previous)
	}
}

// While the pointer is on a card, a button at its front window's top right
// turns red under the pointer and closes the card's windows, rather than
// the card taking the click.
func TestCardCloseButton(t *testing.T) {
	s, got, tt := testStrip(t)
	tt.Move(center(s.d.layout.cards[0]))
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	r, ok := tt.Find(s.a.tr().CloseWindow)
	if !ok {
		t.Fatalf("no close button on the hovered card: %q", tt.Texts())
	}
	x, y := center(r)
	tt.Move(x, y)
	tt.Advance(time.Second)
	if c := tt.Image().RGBAAt(int(x+r.W/4), int(y)); c.R < 150 || c.G > 100 {
		t.Fatalf("close button under the pointer is %v, not red", c)
	}
	tt.ClickAt(x, y)
	tt.Frame()
	if len(*got) != 1 || (*got)[0] != (request{actClose, "mail"}) {
		t.Fatalf("requests %v", *got)
	}
}


func TestCardDrawOrderReusesBufferAndRaisesHoveredCard(t *testing.T) {
	s, _, _ := testStrip(t)
	order := []int{0, 1}
	first := s.cardDrawOrder(order)
	if !slices.Equal(first, []int{0, 1}) {
		t.Fatalf("initial order %v", first)
	}
	if &first[0] != &s.cardDrawOrder(order)[0] {
		t.Fatal("unchanged order did not reuse its buffer")
	}

	s.d.cards["mail"] = &cardState{over: true}
	got := s.cardDrawOrder(order)
	if !slices.Equal(got, []int{1, 0}) {
		t.Fatalf("hovered card was not moved to the top: %v", got)
	}
	s.d.cards["mail"].over = false
	s.d.cards["notes"] = &cardState{over: true}
	got = s.cardDrawOrder(order)
	if !slices.Equal(got, []int{0, 1}) {
		t.Fatalf("new hovered card was not moved to the top: %v", got)
	}

	// With equal visual positions, retain the layout order as the stable tie-breaker.
	s.d.cards["notes"].over = false
	changed := []int{1, 0}
	got = s.cardDrawOrder(changed)
	if !slices.Equal(got, changed) {
		t.Fatalf("layout order change was not preserved: %v", got)
	}
}


// The close button belongs to the window nearest the strip's outside edge,
// not to the bounding box of the merged windows or the front window.
func TestOutermostWindow(t *testing.T) {
	windows := []ui.Rect{
		{X: 40, Y: 20, W: 100, H: 80},
		{X: 10, Y: 35, W: 90, H: 70},
		{X: 65, Y: 5, W: 120, H: 90},
	}
	if got, want := outermostWindow(windows, false), windows[2]; got != want {
		t.Fatalf("left strip outermost window = %v, want %v", got, want)
	}
	if got, want := outermostWindow(windows, true), windows[1]; got != want {
		t.Fatalf("right strip outermost window = %v, want %v", got, want)
	}
	if got := outermostWindow(nil, false); got != (ui.Rect{}) {
		t.Fatalf("empty windows returned %v", got)
	}
}

func TestCardDrawOrderTracksRenderedPositionsDuringReorder(t *testing.T) {
	s, _, _ := testStrip(t)
	s.d.cards["mail"].visualBox = ui.Rect{Y: 300, W: 100, H: 100}
	s.d.cards["notes"].visualBox = ui.Rect{Y: 100, W: 100, H: 100}

	got := s.cardDrawOrder([]int{0, 1})
	if !slices.Equal(got, []int{1, 0}) {
		t.Fatalf("draw order at the start of the crossing = %v, want [1 0]", got)
	}

	// Halfway through the automatic animation, the cards have crossed.
	// Their visual order changes with them, even though their model order
	// has already been committed to the destination slots.
	s.d.cards["mail"].visualBox = ui.Rect{Y: 100, W: 100, H: 100}
	s.d.cards["notes"].visualBox = ui.Rect{Y: 300, W: 100, H: 100}
	got = s.cardDrawOrder([]int{1, 0})
	if !slices.Equal(got, []int{0, 1}) {
		t.Fatalf("draw order after the cards cross = %v, want [0 1]", got)
	}
}

func TestCardDrawOrderKeepsHeldAndHoveredCardsOnTop(t *testing.T) {
	s, _, _ := testStrip(t)
	s.d.cards["mail"].visualBox = ui.Rect{Y: 100, W: 100, H: 100}
	s.d.cards["notes"].visualBox = ui.Rect{Y: 300, W: 100, H: 100}

	s.a.cardDrag = &cardDrag{from: s.d, key: "mail", aim: aimSort}
	got := s.cardDrawOrder([]int{0, 1})
	if !slices.Equal(got, []int{1, 0}) {
		t.Fatalf("held card draw order = %v, want held card last", got)
	}

	// Once the drag is committed, the card no longer gets a permanent
	// topmost exception: its layer follows its actual position.
	s.a.cardDrag.done = true
	got = s.cardDrawOrder([]int{1, 0})
	if !slices.Equal(got, []int{0, 1}) {
		t.Fatalf("released card draw order = %v, want visual order [0 1]", got)
	}

	s.a.cardDrag = nil
	s.d.cards["notes"].over = true
	got = s.cardDrawOrder([]int{0, 1})
	if got[len(got)-1] != 1 {
		t.Fatalf("hovered card is not last: %v", got)
	}
}


func TestCardIconOverlayKeysAreUniquePerWindow(t *testing.T) {
	first := cardIconOverlayKey("window:230af4", `E:\PROGRAM FILES\GPSOFTWARE\DIRECTORY OPUS\DOPUS.EXE`, 0x230af4)
	second := cardIconOverlayKey("window:230af4", `E:\PROGRAM FILES\GPSOFTWARE\DIRECTORY OPUS\DOPUS.EXE`, 0xe0578)
	if first == second {
		t.Fatalf("two windows in one merged card share overlay key %q", first)
	}
}

func TestSplitWindowCard(t *testing.T) {
	s, got, tt := testStrip(t)
	s.a.settings.SeparateWindows = false
	g := s.d.sets[0].apps[0]
	for _, ws := range [][]catalog.Window{g.windows, s.d.sets[0].windows} {
		ws[0].Exe, ws[0].Program, ws[0].Title = `C:\Tools\mail.exe`, `C:\TOOLS\MAIL.EXE`, "Inbox"
		ws[0].App = fmt.Sprintf("window:%x", ws[0].HWND)
	}
	// This test uses a synthetic executable path; do not ask Explorer's
	// shell icon resolver to look it up while the UI tester renders cards.
	s.a.media.icons[s.a.media.iconKey(g.front())] = nil
	if key:=groupKeyFor(s.a.settings,g.front()); key!=g.front().App {
		t.Fatalf("group key while split mode is off: %q",key)
	}
	x, y := center(s.d.layout.cards[0])
	tt.RightClickAt(x, y)
	tt.Frame()
	if err := tt.ChooseMenuItem(s.a.tr().KeepTogetherLabel); err == nil {
		t.Fatal("the menu keeps windows together while they are not split")
	}
	s.a.settings.SeparateWindows = true
	if key:=groupKeyFor(s.a.settings,g.front()); key!=fmt.Sprintf("window:%x",g.front().HWND) {
		t.Fatalf("split group key %q",key)
	}
	tt.RightClickAt(x, y)
	tt.Frame()
	if err := tt.ChooseMenuItem(s.a.tr().KeepTogetherLabel); err != nil {
		t.Fatalf("%v; menu %v", err, tt.Menu())
	}
	tt.Frame()
	if len(*got) != 1 || (*got)[0] != (request{actKeepTogether, "mail"}) {
		t.Fatalf("requests %v", *got)
	}
}


func TestCollectVisibleCardIconOverlaysReusesAndClearsMap(t *testing.T) {
	visible := map[string]bool{"stale-card": true}
	overlays := []cardIconOverlay{
		{cardKey: "mail"},
		{cardKey: "notes"},
		{cardKey: "mail"},
	}
	got := collectVisibleCardIconOverlays(overlays, visible)
	if len(got) != 2 || !got["mail"] || !got["notes"] {
		t.Fatalf("visible overlay cards = %v, want mail and notes only", got)
	}
	if _, ok := got["stale-card"]; ok {
		t.Fatalf("stale card survived map reuse: %v", got)
	}
	got = collectVisibleCardIconOverlays([]cardIconOverlay{{cardKey: "calendar"}}, got)
	if len(got) != 1 || !got["calendar"] {
		t.Fatalf("second frame membership = %v, want calendar only", got)
	}
	if _, ok := got["mail"]; ok {
		t.Fatalf("previous frame membership survived: %v", got)
	}
}

func TestCachedCardHoverBoundsReusesStableInputsAndInvalidatesChanges(t *testing.T) {
	var cache cardHoverBoundsCache
	first := cachedCardHoverBounds(&cache, 180, 100, 12, 1.04, 0, 0.5, 160, false)
	second := cachedCardHoverBounds(&cache, 180, 100, 12, 1.04, 0, 0.5, 160, false)
	if first != second {
		t.Fatalf("cached bounds changed: first=%+v second=%+v", first, second)
	}
	if !cache.valid || cache.bounds != first {
		t.Fatalf("cache was not populated: %+v", cache)
	}
	changed := cachedCardHoverBounds(&cache, 180, 100, 20, 1.04, 0, 0.5, 160, false)
	if changed == first || cache.tilt != 20 {
		t.Fatalf("changed pose did not invalidate cache: old=%+v new=%+v cache=%+v", first, changed, cache)
	}
}

func TestCardAtPointerPrefersTopmostActualCard(t *testing.T) {
	hits := []ui.Rect{
		{X: 0, Y: 0, W: 100, H: 100},
		{X: 40, Y: 0, W: 100, H: 100},
	}
	keys := []string{"mail", "notes"}
	if got := cardAtPointer(hits, keys, 50, 50); got != "notes" {
		t.Fatalf("overlapping hit bounds selected %q, want topmost notes", got)
	}
	if got := cardAtPointer(hits, keys, 20, 50); got != "mail" {
		t.Fatalf("single hit selected %q, want mail", got)
	}
	if got := cardAtPointer(hits, keys, 160, 50); got != "" {
		t.Fatalf("outside pointer selected %q, want none", got)
	}
	if got := cardAtPointer(hits, keys[:1], 50, 50); got != "mail" {
		t.Fatalf("mismatched hit/key lengths selected %q, want mail", got)
	}
}


func TestHoverCardLift(t *testing.T) {
	if got := hoverCardLift(0); got != 1.06 {
		t.Fatalf("zero tilt hover scale = %v, want 1.06", got)
	}
	for _, tilt := range []int{1, 5, 10} {
		if got := hoverCardLift(tilt); got != 1 {
			t.Fatalf("tilt %d hover scale = %v, want 1", tilt, got)
		}
	}
}
