//go:build windows

package parking

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

func TestLegacyJournalFormat(t *testing.T) {
	const legacy = `[{"Handle":1311234,"HomeX":120,"HomeY":-40,"SpotX":5280,"SpotY":-40}]`
	var got []entry
	if err := json.Unmarshal([]byte(legacy), &got); err != nil {
		t.Fatal(err)
	}
	want := []entry{{Handle: 1311234, HomeX: 120, HomeY: -40, SpotX: 5280, SpotY: -40}}
	if len(got) != 1 || got[0] != want[0] {
		t.Fatalf("decoded journal = %+v, want %+v", got, want)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != legacy {
		t.Fatalf("journal round trip = %s, want %s", data, legacy)
	}
}

func TestSaveReplacesWholeJournal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested")
	s := New(dir)
	s.parked[winapi.HWND(1)] = parked{
		Home: winapi.Rect{Left: 10, Top: -20, Right: 110, Bottom: 80},
		Spot: winapi.Point{X: 5280, Y: -20},
	}
	s.save()

	s.parked = map[winapi.HWND]parked{
		2: {Home: winapi.Rect{Left: 20, Top: 30}, Spot: winapi.Point{X: 5000, Y: 30}},
		3: {Home: winapi.Rect{Left: 40, Top: 50}, Spot: winapi.Point{X: 5100, Y: 50}},
	}
	s.save()

	data, err := os.ReadFile(s.journal)
	if err != nil {
		t.Fatal(err)
	}
	var got []entry
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("journal has %d entries, want exactly 2: %s", len(got), data)
	}
	seen := map[uint64]bool{}
	for _, e := range got {
		seen[e.Handle] = true
	}
	if !seen[2] || !seen[3] || seen[1] {
		t.Fatalf("journal handles = %v, want only 2 and 3", seen)
	}
	if _, err := os.Stat(s.journal + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("temporary journal remains after replacement: %v", err)
	}
}

func TestRecoverKeepsBrokenJournal(t *testing.T) {
	s := New(t.TempDir())
	broken := []byte(`[{"Handle":1311234,"HomeX":12`)
	if err := os.WriteFile(s.journal, broken, 0o600); err != nil {
		t.Fatal(err)
	}
	s.Recover()
	kept, err := os.ReadFile(s.journal + ".bad")
	if err != nil || string(kept) != string(broken) {
		t.Fatalf("broken journal was not preserved: %q, %v", kept, err)
	}
}

func TestSecondBrokenJournalDoesNotReplaceFirst(t *testing.T) {
	s := New(t.TempDir())
	first := []byte(`[{"Handle":1,"HomeX":10`)
	second := []byte(`[{"Handle":2,"HomeX":20`)
	if err := os.WriteFile(s.journal, first, 0o600); err != nil {
		t.Fatal(err)
	}
	s.Recover()
	if err := os.WriteFile(s.journal, second, 0o600); err != nil {
		t.Fatal(err)
	}
	s.Recover()

	kept, err := os.ReadFile(s.journal + ".bad")
	if err != nil || string(kept) != string(first) {
		t.Fatalf("first broken journal was not preserved: %q, %v", kept, err)
	}
	matches, err := filepath.Glob(s.journal + ".bad.*")
	if err != nil || len(matches) == 0 {
		t.Fatalf("second broken journal was not kept separately: %v, %v", matches, err)
	}
}
