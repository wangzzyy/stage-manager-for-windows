package parking

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)


func TestHasRestoreStateDistinguishesParkedAndEscapedRecords(t *testing.T) {
	h := winapi.HWND(789)
	state := &RestoreState{Mode: RestoreModeSnapped}
	service := &Service{
		parked: map[winapi.HWND]parked{
			h: {Home: winapi.Rect{Left: 10, Top: 20, Right: 810, Bottom: 620}},
		},
		escaped: map[winapi.HWND]parked{
			h + 1: {Home: winapi.Rect{Left: 20, Top: 30, Right: 820, Bottom: 630}, Restore: state},
		},
	}
	if service.HasRestoreState(h) {
		t.Fatal("ordinary parked window unexpectedly has native restore state")
	}
	if !service.HasRestoreState(h + 1) {
		t.Fatal("escaped window lost its native restore state")
	}
	service.parked[h] = parked{Restore: state}
	if !service.HasRestoreState(h) {
		t.Fatal("parked window native restore state was not detected")
	}
}

func TestParkingEntryRoundTripsNativeRestoreState(t *testing.T) {
	want := entry{
		Handle: 123,
		HomeX: 40, HomeY: 60,
		SpotX: -2000, SpotY: 80,
		Restore: &RestoreState{
			Mode: RestoreModeSnapped,
			PlacementValid: true,
			Placement: winapi.WindowPlacementSnapshot{
				Flags: 2, ShowCmd: 1,
				NormalPosition: winapi.Rect{Left: 100, Top: 120, Right: 900, Bottom: 720},
			},
			Rect: winapi.Rect{Left: 0, Top: 0, Right: 960, Bottom: 1080},
			Frame: winapi.Rect{Left: 0, Top: 0, Right: 960, Bottom: 1080},
			Work: winapi.Rect{Left: 0, Top: 40, Right: 1920, Bottom: 1040},
			Monitor: winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080},
			ToolWindow: true,
			DPI: 144,
		},
	}
	data, err := json.Marshal(want)
	if err != nil { t.Fatal(err) }
	var got entry
	if err := json.Unmarshal(data, &got); err != nil { t.Fatal(err) }
	if got.Handle != want.Handle || got.HomeX != want.HomeX || got.HomeY != want.HomeY {
		t.Fatalf("journal entry home/handle changed: got %#v want %#v", got, want)
	}
	if got.Restore == nil || got.Restore.Mode != RestoreModeSnapped ||
		got.Restore.Rect != want.Restore.Rect ||
		got.Restore.Placement.NormalPosition != want.Restore.Placement.NormalPosition ||
		got.Restore.Work != want.Restore.Work || got.Restore.Monitor != want.Restore.Monitor ||
		got.Restore.ToolWindow != want.Restore.ToolWindow || got.Restore.DPI != want.Restore.DPI {
		t.Fatalf("native restore state did not round-trip: got %#v want %#v", got.Restore, want.Restore)
	}
}

func TestOldParkingJournalEntryWithoutRestoreRemainsValid(t *testing.T) {
	const old = `{"Handle":123,"HomeX":10,"HomeY":20,"SpotX":-2000,"SpotY":30}`
	var got entry
	if err := json.Unmarshal([]byte(old), &got); err != nil { t.Fatal(err) }
	if got.Handle != 123 || got.Restore != nil {
		t.Fatalf("old journal compatibility failed: %#v", got)
	}
}

func TestScaleRestoreRectBetweenMonitors(t *testing.T) {
	from := winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	to := winapi.Rect{Left: 1920, Top: 0, Right: 3840, Bottom: 1080}
	input := winapi.Rect{Left: 0, Top: 0, Right: 960, Bottom: 540}
	want := winapi.Rect{Left: 1920, Top: 0, Right: 2880, Bottom: 540}
	if got := scaleRestoreRect(input, from, to); got != want {
		t.Fatalf("scaleRestoreRect() = %#v, want %#v", got, want)
	}
}

func TestVisibleWindowRestoreStateIsJournaledWithoutParking(t *testing.T) {
	service := New(t.TempDir())
	h := winapi.HWND(456)
	home := winapi.Rect{Left: 120, Top: 80, Right: 920, Bottom: 680}
	state := RestoreState{
		Mode: RestoreModeMaximized,
		PlacementValid: true,
		Placement: winapi.WindowPlacementSnapshot{
			ShowCmd: 1,
			NormalPosition: winapi.Rect{Left: 120, Top: 80, Right: 920, Bottom: 680},
		},
	}
	service.RememberRestoreState(h, home, state)
	data, err := os.ReadFile(service.journal)
	if err != nil { t.Fatal(err) }
	var entries []entry
	if err := json.Unmarshal(data, &entries); err != nil { t.Fatal(err) }
	if len(entries) != 1 || entries[0].Handle != uint64(h) ||
		entries[0].SpotX != home.Left || entries[0].SpotY != home.Top ||
		entries[0].Restore == nil || entries[0].Restore.Mode != RestoreModeMaximized {
		t.Fatalf("visible restore journal entry = %#v", entries)
	}
	service.ClearRestoreState(h)
	if _, err := os.Stat(service.journal); !os.IsNotExist(err) {
		t.Fatalf("restore-only journal remains after clear: %v", err)
	}
}
 
func TestSnappedNormalPlacementPreservesPreDragRestorePosition(t *testing.T) {
	original := winapi.WindowPlacementSnapshot{
		Flags: 2,
		ShowCmd: 3,
		NormalPosition: winapi.Rect{Left: 140, Top: 90, Right: 1140, Bottom: 790},
	}
	got := snappedNormalPlacement(original)
	if got.ShowCmd != 1 {
		t.Fatalf("snapped normal placement ShowCmd = %d, want SW_SHOWNORMAL (1)", got.ShowCmd)
	}
	if got.NormalPosition != original.NormalPosition {
		t.Fatalf("snapped normal placement NormalPosition = %#v, want pre-drag position %#v", got.NormalPosition, original.NormalPosition)
	}
	if got.Flags != original.Flags {
		t.Fatalf("snapped normal placement Flags = %d, want %d", got.Flags, original.Flags)
	}
	if original.ShowCmd != 3 {
		t.Fatalf("helper mutated snapshot ShowCmd = %d, want original 3", original.ShowCmd)
	}
}

func TestReparkAfterEscapePreservesOriginalHomeAndNativeMode(t *testing.T) {
	originalHome := winapi.Rect{Left: 273, Top: 59, Right: 1760, Bottom: 983}
	transientHome := winapi.Rect{Left: 0, Top: 10, Right: 1487, Bottom: 934}
	state := &RestoreState{
		Mode: RestoreModeSnapped,
		PlacementValid: true,
		Placement: winapi.WindowPlacementSnapshot{
			ShowCmd: 1,
			NormalPosition: originalHome,
		},
		Rect: winapi.Rect{Left: 0, Top: 0, Right: 960, Bottom: 1042},
	}
	previous := parked{
		Home: originalHome,
		Spot: winapi.Point{X: -1485, Y: 51},
		Restore: state,
	}
	current := parked{
		Home: transientHome,
		Spot: winapi.Point{X: -1485, Y: 10},
	}
	got := preserveEscapedParking(current, previous, true)
	if got.Home != originalHome {
		t.Fatalf("reparked home = %#v, want original %#v", got.Home, originalHome)
	}
	if got.Spot != current.Spot {
		t.Fatalf("reparked spot = %#v, want newly calculated spot %#v", got.Spot, current.Spot)
	}
	if got.Restore == nil || got.Restore.Mode != RestoreModeSnapped ||
		got.Restore.Placement.NormalPosition != originalHome || got.Restore.Rect != state.Rect {
		t.Fatalf("native restore transaction was not preserved: %#v", got.Restore)
	}
	if state.Placement.NormalPosition != originalHome {
		t.Fatalf("preservation mutated source state: %#v", state)
	}
}

func TestReparkWithoutEscapeDoesNotReuseStaleHome(t *testing.T) {
	currentHome := winapi.Rect{Left: 0, Top: 10, Right: 1487, Bottom: 934}
	previous := parked{Home: winapi.Rect{Left: 273, Top: 59, Right: 1760, Bottom: 983}}
	current := parked{Home: currentHome, Spot: winapi.Point{X: -1485, Y: 10}}
	got := preserveEscapedParking(current, previous, false)
	if got.Home != currentHome {
		t.Fatalf("ordinary parking reused stale home: got %#v want %#v", got.Home, currentHome)
	}
}

func TestEscapedParkingTransactionRemainsInRecoveryJournal(t *testing.T) {
	service := New(t.TempDir())
	h := winapi.HWND(789)
	home := winapi.Rect{Left: 273, Top: 59, Right: 1760, Bottom: 983}
	state := &RestoreState{Mode: RestoreModeSnapped, Rect: winapi.Rect{Left: 0, Top: 0, Right: 960, Bottom: 1042}}
	service.escaped[h] = parked{
		Home: home,
		Spot: winapi.Point{X: -1485, Y: 51},
		Restore: state,
	}
	service.save()
	data, err := os.ReadFile(service.journal)
	if err != nil {
		t.Fatal(err)
	}
	var entries []entry
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Handle != uint64(h) ||
		entries[0].HomeX != home.Left || entries[0].HomeY != home.Top ||
		entries[0].Restore == nil || entries[0].Restore.Mode != RestoreModeSnapped {
		t.Fatalf("escaped transaction missing from journal: %#v", entries)
	}
}


func TestSetRestoreStateUpdatesEscapedParkingTransaction(t *testing.T) {
	service := New(t.TempDir())
	h := winapi.HWND(790)
	home := winapi.Rect{Left: 296, Top: 124, Right: 1783, Bottom: 1048}
	service.escaped[h] = parked{
		Home: home,
		Spot: winapi.Point{X: -1485, Y: 61},
	}
	state := RestoreState{
		Mode: RestoreModeSnapped,
		PlacementValid: true,
		Placement: winapi.WindowPlacementSnapshot{
			ShowCmd: 1,
			NormalPosition: winapi.Rect{Left: 296, Top: 124, Right: 1783, Bottom: 1048},
		},
		Rect: winapi.Rect{Left: 0, Top: 0, Right: 960, Bottom: 1042},
	}
	service.SetRestoreState(h, state)
	got := service.escaped[h]
	if got.Restore == nil || got.Restore.Mode != RestoreModeSnapped ||
		got.Restore.Placement.NormalPosition != state.Placement.NormalPosition ||
		got.Home != home {
		t.Fatalf("escaped parking transaction was not updated: %#v", got)
	}
	data, err := os.ReadFile(service.journal)
	if err != nil { t.Fatal(err) }
	var entries []entry
	if err := json.Unmarshal(data, &entries); err != nil { t.Fatal(err) }
	if len(entries) != 1 || entries[0].Restore == nil ||
		entries[0].Restore.Placement.NormalPosition != state.Placement.NormalPosition {
		t.Fatalf("updated escaped native state missing from journal: %#v", entries)
	}
}

func TestClearRestoreStateClearsEscapedParkingTransaction(t *testing.T) {
	service := New(t.TempDir())
	h := winapi.HWND(792)
	home := winapi.Rect{Left: 296, Top: 124, Right: 1783, Bottom: 1048}
	service.escaped[h] = parked{
		Home: home,
		Restore: &RestoreState{
			Mode: RestoreModeSnapped,
			Rect: winapi.Rect{Left: 0, Top: 0, Right: 960, Bottom: 1042},
		},
	}

	service.ClearRestoreState(h)
	if got := service.escaped[h]; got.Restore != nil {
		t.Fatalf("escaped restore state was not cleared: %#v", got.Restore)
	}
	if got, ok := service.Home(h); !ok || got != home {
		t.Fatalf("clearing restore state lost escaped home: %#v, %v", got, ok)
	}
}

func TestHomeAndParkingRecordRemainAvailableAfterEscape(t *testing.T) {
	service := New(t.TempDir())
	h := winapi.HWND(791)
	home := winapi.Rect{Left: 296, Top: 124, Right: 1783, Bottom: 1048}
	service.escaped[h] = parked{Home: home}

	if service.IsParked(h) {
		t.Fatal("escaped HWND must not be reported as actively parked")
	}
	if !service.HasParkingRecord(h) {
		t.Fatal("escaped HWND lost its parking transaction")
	}
	if got, ok := service.Home(h); !ok || got != home {
		t.Fatalf("escaped home = %#v, %v; want %#v, true", got, ok, home)
	}
}

func TestRestoreNeedsHomeMove(t *testing.T) {
	cases := []struct {
		mode RestoreMode
		want bool
	}{
		{mode: RestoreModeMaximized, want: false},
		{mode: RestoreModeSnapped, want: false},
		{mode: RestoreModeFullscreen, want: true},
	}
	for _, tc := range cases {
		if got := restoreNeedsHomeMove(tc.mode); got != tc.want {
			t.Errorf("restoreNeedsHomeMove(%v) = %v, want %v", tc.mode, got, tc.want)
		}
	}
}

