package settings

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/i18n"
)

func TestConfiguredFullscreenGames(t *testing.T) {
	const gamePath = `C:\Games\Example.exe`
	const otherPath = `D:\Tools\Example.exe`

	s := (Settings{}).WithGame(gamePath, true)
	if !s.GameExe(gamePath) {
		t.Fatal("configured game should match its exact executable path")
	}
	if s.GameExe(otherPath) || s.GameExe("example.exe") {
		t.Fatal("a path-specific game rule must not match another app with the same filename")
	}
	if len(s.Games) != 1 || s.Games[0] != companion(gamePath) {
		t.Fatalf("path-specific rule was not stored canonically: %#v", s.Games)
	}

	clone := s.Clone()
	clone.Games[0] = "other"
	if !s.GameExe(gamePath) {
		t.Fatal("Clone should not share the games slice")
	}

	// Removing by the same executable path clears only this application's rule.
	s = s.WithGame(gamePath, false)
	if s.GameExe(gamePath) || len(s.Games) != 0 {
		t.Fatal("removing a configured game should clear its path entry")
	}

	// A legacy name-only entry remains supported for settings created by older versions.
	legacy := (Settings{Games: []string{"example"}}).Normalize()
	if !legacy.GameExe(gamePath) || !legacy.GameExe(otherPath) {
		t.Fatal("legacy name-based game entry should remain compatible")
	}

	// Repeated add/remove cycles must not accumulate duplicates or leave stale entries.
	for cycle := 0; cycle < 5; cycle++ {
		s = s.WithGame(gamePath, true)
		if !s.GameExe(gamePath) || len(s.Games) != 1 {
			t.Fatalf("cycle %d: adding a game failed: %#v", cycle+1, s.Games)
		}
		s = s.WithGame(gamePath, false)
		if s.GameExe(gamePath) || len(s.Games) != 0 {
			t.Fatalf("cycle %d: removing a game failed: %#v", cycle+1, s.Games)
		}
	}
}
func TestNormalizeClamps(t *testing.T) {
	s := Settings{Mode: "sideways", Width: 9000, IconScale: 0.1, Quality: "ultra"}.Normalize()
	if s.Mode != Fixed || s.Width != MaxWidth || s.IconScale != MinIconScale || s.Quality != Low {
		t.Fatalf("got %+v", s)
	}
	if s := (Settings{Quality: High}).Normalize(); s.Quality != High {
		t.Fatalf("high quality normalized to %q", s.Quality)
	}
	if s := (Settings{}).Normalize(); s.Width != 180 || s.IconScale != 1 || s.Quality != Low {
		t.Fatalf("zero settings normalized to %+v", s)
	}
}

func TestHideWhenCoveredPreference(t *testing.T) {
	st := NewStore(t.TempDir())
	if st.Load().HideWhenCovered {
		t.Fatal("covered-sidebar auto-hide should be off by default")
	}
	s := Default()
	s.HideWhenCovered = true
	if err := st.Save(s); err != nil {
		t.Fatal(err)
	}
	if !st.Load().HideWhenCovered {
		t.Fatal("enabled covered-sidebar auto-hide did not survive a settings round trip")
	}
	// Older settings omit the field and inherit the disabled default.
	if err := os.WriteFile(st.Path, []byte(`{"width": 240}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if st.Load().HideWhenCovered {
		t.Fatal("older settings unexpectedly enabled covered-sidebar auto-hide")
	}
}

func TestEdgeParkingAndDWMContinuousCorrectionPreference(t *testing.T) {
	st := NewStore(t.TempDir())
	if !st.Load().DWMContinuousCorrection {
		t.Fatal("continuous DWM correction should be enabled by default")
	}
	s := Default()
	s.DWMContinuousCorrection = false
	if err := st.Save(s); err != nil {
		t.Fatal(err)
	}
	if st.Load().DWMContinuousCorrection {
		t.Fatal("explicitly disabled DWM correction came back on")
	}
	if err := os.WriteFile(st.Path, []byte(`{"width": 240}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if !st.Load().DWMContinuousCorrection {
		t.Fatal("older settings should inherit enabled DWM correction")
	}
}

func TestShowCardTitlesPreference(t *testing.T) {
	st := NewStore(t.TempDir())
	if st.Load().ShowCardTitles {
		t.Fatal("card titles should be hidden by default")
	}
	s := Default()
	s.ShowCardTitles = true
	if err := st.Save(s); err != nil {
		t.Fatal(err)
	}
	if !st.Load().ShowCardTitles {
		t.Fatal("enabled card titles did not survive a settings round trip")
	}
	// Settings saved before this preference existed retain the old behavior.
	if err := os.WriteFile(st.Path, []byte(`{"width": 240}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if st.Load().ShowCardTitles {
		t.Fatal("older settings should inherit hidden card titles")
	}
}

func TestRequestedDefaults(t *testing.T) {
	s := Default()
	if s.Mode != Floating || s.HideWhenCovered || s.Width != 180 || s.FlightSpeed != 1.5 ||
		!s.HideInactive || !s.SeparateWindows || !s.ClickDesktopClears ||
		s.MinimizeToStrip || s.MinimizeToStripTipShown || s.IconScale != 1 ||
		s.Spacing != 20 || s.Tilt != 3 || s.TiltSpeed != 1.4 ||
		!s.DWMContinuousCorrection || s.CardsAt != 0.5 ||
		s.PanelWidth != 1 || s.PanelHeight != 38 || s.PanelOpacity != 0.55 ||
		s.PanelBlur != 16 || s.CornerWidth != 48 || !s.ShowOverviewButton ||
		!s.WinTab || s.Accent != "default" || s.Quality != Low ||
		s.LightFlights || s.CheckUpdates || s.StageList || s.MarkPrevious ||
		s.ShowCardTitles || s.AllStages || s.StagedOpacity != 0.4 || s.StagedGray != 0.6 {
		t.Fatalf("defaults do not match the requested preferences: %+v", s)
	}
	if !slices.Equal(s.Companions, []string{"tortoiseproc", "tortoisegitproc"}) {
		t.Fatalf("companions = %q", s.Companions)
	}
	if s.KeepTogether != nil {
		t.Fatalf("keepTogether = %#v, want nil", s.KeepTogether)
	}
	if !slices.Equal(s.Excluded, []string{"cmd", "powershell"}) {
		t.Fatalf("excluded = %q", s.Excluded)
	}
}

func TestStoreRoundTrip(t *testing.T) {
	st := NewStore(t.TempDir())
	if got := st.Load(); !got.Equal(Default()) {
		t.Fatalf("missing file loaded %+v", got)
	}
	s := Default()
	s.Mode = Floating
	s.Width = 240
	s.Displays = map[string]bool{`\\.\DISPLAY2`: false}
	if err := st.Save(s); err != nil {
		t.Fatal(err)
	}
	got := st.Load()
	if !got.Equal(s) || got.DisplayEnabled(`\\.\DISPLAY2`) || !got.DisplayEnabled(`\\.\DISPLAY1`) {
		t.Fatalf("loaded %+v", got)
	}
}

func TestSeparateWindowsPreference(t *testing.T) {
	st := NewStore(t.TempDir())
	// Existing settings files inherit independent window stages by default.
	if err := os.WriteFile(st.Path, []byte(`{"width": 240}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := st.Load(); !got.SeparateWindows {
		t.Fatal("older settings should inherit separate windows by default")
	}
	s := Default()
	s.SeparateWindows = false
	if err := st.Save(s); err != nil {
		t.Fatal(err)
	}
	if got := st.Load(); got.SeparateWindows {
		t.Fatal("disabled separateWindows did not survive a settings round trip")
	}
}

func TestSides(t *testing.T) {
	const second = `\\.\DISPLAY2`
	s := Default()
	s.Sides = map[string]Side{second: Right, `\\.\DISPLAY3`: Left, `\\.\DISPLAY4`: "top"}
	n := s.Normalize()
	if n.SideOf(second) != Right || n.SideOf(`\\.\DISPLAY1`) != Left || len(n.Sides) != 1 {
		t.Fatalf("sides normalized to %v", n.Sides)
	}
	// A strip moved right and back is as it never moved.
	if !(Settings{Sides: map[string]Side{"x": Left}}).Equal(Settings{}) {
		t.Fatal("a strip on the left differs from one not listed")
	}
	c := n.Clone()
	c.Sides[second] = Left
	if n.SideOf(second) != Right {
		t.Fatal("a clone shares its sides")
	}
}

func TestBrokenFileFallsBack(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{nope"), 0o644)
	if got := NewStore(dir).Load(); !got.Equal(Default()) {
		t.Fatalf("broken file loaded %+v", got)
	}
}

func TestCompanions(t *testing.T) {
	s := Settings{Companions: []string{" TortoiseProc.exe", `"D:/Tools/Paint.EXE"`, "", "tortoiseproc"}}.Normalize()
	if want := []string{"tortoiseproc", `d:\tools\paint.exe`}; !slices.Equal(s.Companions, want) {
		t.Fatalf("companions %q, want %q", s.Companions, want)
	}
	for exe, want := range map[string]bool{
		`C:\Program Files\TortoiseSVN\bin\TortoiseProc.exe`: true,
		`D:\Tools\paint.exe`: true,
		// A path is that copy only.
		`C:\Windows\paint.exe`:    false,
		`C:\Windows\explorer.exe`: false,
		"":                        false,
	} {
		if s.Companion(exe) != want {
			t.Errorf("companion %q = %v", exe, !want)
		}
	}
}

func TestWithCompanion(t *testing.T) {
	s := Settings{Companions: []string{"tortoiseproc", `d:\tools\paint.exe`}}
	s = s.WithCompanion(`C:\Apps\Notes.exe`, true)
	if want := []string{"tortoiseproc", `d:\tools\paint.exe`, "notes"}; !slices.Equal(s.Companions, want) {
		t.Fatalf("companions %q, want %q", s.Companions, want)
	}
	// Turning one off drops it however it is listed.
	s = s.WithCompanion(`D:\Tools\Paint.exe`, false).WithCompanion(`C:\x\TortoiseProc.exe`, false)
	if want := []string{"notes"}; !slices.Equal(s.Companions, want) {
		t.Fatalf("companions %q, want %q", s.Companions, want)
	}
}

func TestExcludedExecutables(t *testing.T) {
	s := (Settings{Excluded: []string{" Paint.EXE ", `"D:/Tools/Editor.exe"`, "paint"}}).Normalize()
	if want := []string{"paint", `d:\tools\editor.exe`}; !slices.Equal(s.Excluded, want) {
		t.Fatalf("excluded %q, want %q", s.Excluded, want)
	}
	if !s.ExcludedExe(`C:\Apps\Paint.exe`) || !s.ExcludedExe(`D:\Tools\Editor.exe`) || s.ExcludedExe(`C:\Windows\Editor.exe`) {
		t.Fatal("executable exclusion matching is incorrect")
	}
	s = s.WithExcluded(`C:\Apps\Notes.exe`, true)
	if !s.ExcludedExe(`D:\Other\Notes.exe`) { t.Fatal("new exclusion was not added") }
	s = s.WithExcluded(`C:\Apps\Paint.exe`, false)
	if s.ExcludedExe(`C:\Apps\Paint.exe`) { t.Fatal("removed exclusion still matches") }
	clone := s.Clone()
	clone.Excluded[0] = "changed"
	if s.Excluded[0] == "changed" { t.Fatal("clone shares exclusions") }
}

func TestNoCompanionsStaysEmpty(t *testing.T) {
	st := NewStore(t.TempDir())
	s := Default()
	s.Companions = nil
	if err := st.Save(s); err != nil {
		t.Fatal(err)
	}
	if got := st.Load(); len(got.Companions) != 0 {
		t.Fatalf("cleared companions loaded as %q", got.Companions)
	}
}

func TestTilt(t *testing.T) {
	if Default().Tilt != 3 || DefaultTilt != 3 {
		t.Fatalf("default tilt = %d, want 3", Default().Tilt)
	}
	if s := (Settings{Tilt: 99}).Normalize(); s.Tilt != MaxTilt {
		t.Fatalf("tilt 99 normalized to %d", s.Tilt)
	}
	if s := (Settings{Tilt: -1}).Normalize(); s.Tilt != 0 {
		t.Fatalf("tilt -1 normalized to %d", s.Tilt)
	}
	if got := Default().TiltSpeed; got != 1.4 {
		t.Fatalf("default tilt speed = %v, want 1.4", got)
	}
	for in, want := range map[float64]float64{-1: MinTiltSpeed, 0.05: MinTiltSpeed, 0: 1.4, 0.76: 0.8, 3: 3, 5: MaxTiltSpeed, math.NaN(): 1.4} {
		if got := (Settings{TiltSpeed: in}).Normalize().TiltSpeed; got != want {
			t.Errorf("tilt speed %v normalized to %v, want %v", in, got, want)
		}
	}
	// The perspective switch of older settings carries over.
	for json, want := range map[string]int{
		`{"perspective": false}`:            0,
		`{"perspective": true}`:             DefaultTilt,
		`{}`:                                DefaultTilt,
		`{"perspective": false, "tilt": 3}`: 3,
	} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "settings.json"), []byte(json), 0o644)
		if got := NewStore(dir).Load().Tilt; got != want {
			t.Errorf("%s loaded tilt %d, want %d", json, got, want)
		}
	}
}

func TestSpacing(t *testing.T) {
	if s := (Settings{Spacing: 500}).Normalize(); s.Spacing != MaxSpacing {
		t.Fatalf("spacing 500 normalized to %v", s.Spacing)
	}
	// Settings from before spacing had a setting keep the gap they had.
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"width": 240}`), 0o644)
	if got := NewStore(dir).Load().Spacing; got != Default().Spacing {
		t.Fatalf("loaded spacing %v", got)
	}
}

func TestCardsAt(t *testing.T) {
	for in, want := range map[float64]float64{0: 0.5, 0.1: MinCardsAt, 0.9: MaxCardsAt, 0.634: 0.63, math.NaN(): 0.5} {
		if s := (Settings{CardsAt: in}).Normalize(); s.CardsAt != want {
			t.Fatalf("cards at %v normalized to %v", in, s.CardsAt)
		}
	}
	// Settings from before it was a setting keep the cards in the middle.
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"width": 240}`), 0o644)
	if got := NewStore(dir).Load().CardsAt; got != 0.5 {
		t.Fatalf("loaded cards at %v", got)
	}
}

func TestPanel(t *testing.T) {
	s := (Settings{PanelWidth: 3, PanelHeight: 2}).Normalize()
	if s.PanelWidth != MaxPanelWidth || s.PanelHeight != MinPanelHeight {
		t.Fatalf("panel %v × %v", s.PanelWidth, s.PanelHeight)
	}
	// Settings from before the panel had a size keep the one it had.
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"width": 240}`), 0o644)
	if got, def := NewStore(dir).Load(), Default(); got.PanelWidth != def.PanelWidth || got.PanelHeight != def.PanelHeight {
		t.Fatalf("loaded panel %v × %v", got.PanelWidth, got.PanelHeight)
	}
}

// The panel's glass is clamped into its range, a blur of 0 is none, and
// settings from before it had one take the default.
func TestPanelGlass(t *testing.T) {
	s := (Settings{PanelOpacity: 3, PanelBlur: -4}).Normalize()
	if s.PanelOpacity != MaxPanelOpacity || s.PanelBlur != 0 {
		t.Fatalf("glass %v, blur %v", s.PanelOpacity, s.PanelBlur)
	}
	if s := (Settings{PanelOpacity: 0.01, PanelBlur: 99}).Normalize(); s.PanelOpacity != MinPanelOpacity || s.PanelBlur != MaxPanelBlur {
		t.Fatalf("glass %v, blur %v", s.PanelOpacity, s.PanelBlur)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"width": 240}`), 0o644)
	if got, def := NewStore(dir).Load(), Default(); got.PanelOpacity != def.PanelOpacity || got.PanelBlur != def.PanelBlur {
		t.Fatalf("loaded glass %v, blur %v", got.PanelOpacity, got.PanelBlur)
	}
}

func TestCornerWidth(t *testing.T) {
	if s := (Settings{CornerWidth: 9000}).Normalize(); s.CornerWidth != MaxCornerWidth {
		t.Fatalf("corner width 9000 normalized to %v", s.CornerWidth)
	}
	if s := (Settings{CornerWidth: 10}).Normalize(); s.CornerWidth != MinCornerWidth {
		t.Fatalf("corner width 10 normalized to %v", s.CornerWidth)
	}
	// Settings from before the corner had a width keep the button it had.
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"width": 240}`), 0o644)
	if got := NewStore(dir).Load().CornerWidth; got != Default().CornerWidth {
		t.Fatalf("loaded corner width %v", got)
	}
}

func TestWinTab(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	// Settings from before Win+Tab opened the overview have it do so.
	os.WriteFile(path, []byte(`{"width": 240}`), 0o644)
	if !NewStore(dir).Load().WinTab {
		t.Fatal("settings without winTab loaded it off")
	}
	os.WriteFile(path, []byte(`{"winTab": false}`), 0o644)
	if NewStore(dir).Load().WinTab {
		t.Fatal("winTab turned off loaded on")
	}
}

func TestStageList(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	// Settings from before the stage list was a setting inherit the new off default.
	os.WriteFile(path, []byte(`{"width": 240}`), 0o644)
	if NewStore(dir).Load().StageList {
		t.Fatal("settings without stageList should inherit the off default")
	}
	os.WriteFile(path, []byte(`{"stageList": false}`), 0o644)
	if NewStore(dir).Load().StageList {
		t.Fatal("stageList turned off loaded on")
	}
}

func TestMarkPrevious(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	// Settings from before the mark was a setting inherit the new off default.
	os.WriteFile(path, []byte(`{"width": 240}`), 0o644)
	if NewStore(dir).Load().MarkPrevious {
		t.Fatal("settings without markPrevious should inherit the off default")
	}
	os.WriteFile(path, []byte(`{"markPrevious": false}`), 0o644)
	if NewStore(dir).Load().MarkPrevious {
		t.Fatal("markPrevious turned off loaded on")
	}
}

func TestAccent(t *testing.T) {
	for in, want := range map[string]string{
		"":        AccentDefault, // settings from before the accent had a choice
		"default": AccentDefault,
		"none":    AccentNone,
		"#BF5AF2": "#bf5af2",
		"purple":  AccentDefault,
		"#12345":  AccentDefault,
		"#12345g": AccentDefault,
	} {
		if got := (Settings{Accent: in}).Normalize().Accent; got != want {
			t.Errorf("accent %q normalized to %q, want %q", in, got, want)
		}
	}
}

func TestLanguage(t *testing.T) {
	if s := (Settings{Language: "fr"}).Normalize(); s.Language != i18n.Auto {
		t.Fatalf("unknown language normalized to %q", s.Language)
	}
	if s := (Settings{Language: i18n.Japanese}).Normalize(); s.Language != i18n.Japanese {
		t.Fatalf("Japanese normalized to %q", s.Language)
	}
}

// Lighter flights are off by default, including for older settings, and can be enabled.
func TestLightFlights(t *testing.T) {
	st := NewStore(t.TempDir())
	if err := os.WriteFile(st.Path, []byte(`{"quality": "high"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if s := st.Load(); s.LightFlights || s.Quality != High {
		t.Fatalf("older settings loaded %+v", s)
	}
	s := Default()
	s.LightFlights = true
	if err := st.Save(s); err != nil {
		t.Fatal(err)
	}
	if !st.Load().LightFlights {
		t.Fatal("enabled lighter flights did not survive a settings round trip")
	}
}

// Settings saved before the flights' speed was a choice fly as they did;
// a speed out of range is clamped, in tenths.
func TestFlightSpeed(t *testing.T) {
	for in, want := range map[float64]float64{0: 1.5, math.NaN(): 1.5, 0.1: MinFlightSpeed, 9: MaxFlightSpeed, 1.74: 1.7} {
		if got := (Settings{FlightSpeed: in}).Normalize().FlightSpeed; got != want {
			t.Errorf("speed %v normalized to %v, want %v", in, got, want)
		}
	}
}

// Checking for updates is off by default, including for older settings, and can be enabled.
func TestCheckUpdates(t *testing.T) {
	st := NewStore(t.TempDir())
	if err := os.WriteFile(st.Path, []byte(`{"winTab": false}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if s := st.Load(); s.CheckUpdates {
		t.Fatalf("older settings loaded %+v", s)
	}
	s := Default()
	s.CheckUpdates = true
	if err := st.Save(s); err != nil {
		t.Fatal(err)
	}
	if !st.Load().CheckUpdates {
		t.Fatal("enabled update checking did not survive a settings round trip")
	}
}

func TestAllStages(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	// Off unless turned on, with the ghost of the stage's card as it is by
	// default in settings from before it.
	os.WriteFile(path, []byte(`{"width": 240}`), 0o644)
	got := NewStore(dir).Load()
	if got.AllStages || got.StagedOpacity != Default().StagedOpacity || got.StagedGray != Default().StagedGray {
		t.Fatalf("settings without allStages loaded %v %v %v", got.AllStages, got.StagedOpacity, got.StagedGray)
	}
	os.WriteFile(path, []byte(`{"allStages": true, "stagedOpacity": 0.7, "stagedGray": 0}`), 0o644)
	got = NewStore(dir).Load()
	if !got.AllStages || got.StagedOpacity != 0.7 || got.StagedGray != 0 {
		t.Fatalf("loaded %v %v %v", got.AllStages, got.StagedOpacity, got.StagedGray)
	}
	// A ghost out of its range is brought into it, but never to nothing.
	n := (Settings{StagedOpacity: 5, StagedGray: -1}).Normalize()
	if n.StagedOpacity != MaxStagedOpacity || n.StagedGray != 0 {
		t.Fatalf("normalized %v %v", n.StagedOpacity, n.StagedGray)
	}
	if n := (Settings{StagedOpacity: 0.01}).Normalize(); n.StagedOpacity != MinStagedOpacity {
		t.Fatalf("normalized %v", n.StagedOpacity)
	}
}

func TestKeepTogetherPreference(t *testing.T) {
	s := Default()
	if s.KeptTogether(`C:\Windows\explorer.exe`) { t.Fatal("KeepTogether should be empty by default") }
	s = s.WithKeepTogether(`C:\Tools\mail.exe`, true)
	if !s.KeptTogether(`C:\Tools\mail.exe`) { t.Fatal("added app was not grouped") }
	s = s.WithKeepTogether(`C:\Tools\mail.exe`, false)
	if s.KeptTogether(`C:\Tools\mail.exe`) { t.Fatal("removed app remained grouped") }
	s.SeparateWindows = true
	if !s.Splits("other.exe") || !s.Splits("explorer.exe") { t.Fatal("split policy mismatch") }
}
