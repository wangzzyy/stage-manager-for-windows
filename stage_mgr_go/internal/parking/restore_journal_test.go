package parking

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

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
		got.Restore.ToolWindow != want.Restore.ToolWindow {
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
