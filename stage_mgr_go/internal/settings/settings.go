// Package settings loads, normalizes and saves Stage Manager's preferences.
package settings

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/i18n"
)

// Mode is how the strip shares the screen with windows.
type Mode string

const (
	// Fixed reserves a band of the work area, as the taskbar does:
	// maximized windows leave the strip alone.
	Fixed Mode = "fixed"
	// Floating keeps the strip over the desktop while it has room and
	// moves it aside when a window on the stage covers it.
	Floating Mode = "floating"
)

// Quality is how sharp the stills windows fly between the strip and the
// stage with are, against the memory they take.
type Quality string

const (
	// Low flies windows out of the stage with their card's still and keeps
	// few stills at the size windows show.
	Low Quality = "low"
	// Medium flies windows out at the size they show too.
	Medium Quality = "medium"
	// High keeps many more stills at the size windows show, so that apps
	// switched to without a hover over their card still come in sharp.
	High Quality = "high"
)

// Side is the edge of a display its strip keeps to.
type Side string

const (
	// Left is where macOS keeps the strip.
	Left Side = "left"
	// Right mirrors it, for a display whose neighbor is on its left or a
	// user who reaches for the right.
	Right Side = "right"
)

// Limits of the adjustable values.
const (
	MinWidth     = 120
	MaxWidth     = 360
	WidthStep    = 10
	MinIconScale = 0.6
	MaxIconScale = 1.6
	MaxTilt      = 10
	MaxSpacing   = 80
	// The cards sit from a little above the middle of a strip to well
	// below it, where the hand is: further up is a reach, and further down
	// leaves the cards no room to be anywhere but at the bottom.
	MinCardsAt = 0.3
	MaxCardsAt = 0.7
	// The overview's panel is a share of the cards' width, and so many
	// DIPs tall.
	MinPanelWidth  = 0.2
	MaxPanelWidth  = 1
	MinPanelHeight = 12
	MaxPanelHeight = 80
	// The panel lets what is behind it through, from barely to not at
	// all, and blurs it by up to MaxPanelBlur DIPs: past that, nothing of
	// it is made out anyway.
	MinPanelOpacity = 0.1
	MaxPanelOpacity = 1
	MaxPanelBlur    = 40
	// The card of the stage in a strip that lists it (AllStages) stays at
	// least a little there to be seen, and may be as opaque as any other.
	MinStagedOpacity = 0.1
	MaxStagedOpacity = 1
	// The button over a display's bottom-left corner is a taskbar's
	// height, and as wide as the user wants; narrower than tall would
	// crowd its mark.
	MinCornerWidth = 48
	MaxCornerWidth = 320
	// Windows fly between a card and the stage in about a second, at half
	// their first speed, to about a sixth of one, at three times it:
	// slower drags, and faster is hardly seen to fly.
	MinFlightSpeed = 0.5
	MaxFlightSpeed = 3
	// TiltSpeed is a multiplier: 0.1 is one tenth speed, 4 is four times as fast.
	MinTiltSpeed = 0.1
	MaxTiltSpeed = 4
)

// Settings are the user's preferences.
type Settings struct {
	Mode Mode `json:"mode"`
	// HideWhenCovered hides the floating sidebar when a stage window overlaps its card area.
	HideWhenCovered bool `json:"hideWhenCovered"`
	// Width of a strip in DIPs.
	Width float64 `json:"width"`
	// FlightSpeed is how fast windows fly from a card to the stage and
	// back, as a multiple of the speed they had before it was a setting.
	FlightSpeed float64 `json:"flightSpeed"`
	// HideInactive moves the windows of apps that are not on the stage
	// off the desktop; otherwise the strip only lists them.
	HideInactive bool `json:"hideInactive"`
	// SeparateWindows gives each top-level window its own stage identity.
	SeparateWindows bool `json:"separateWindows"`
	// ClickDesktopClears sends the stage to the strip when the wallpaper
	// is clicked.
	ClickDesktopClears bool `json:"clickDesktopClears"`
	// MinimizeToStrip sends the stage to the strip when a staged window is minimized.
	MinimizeToStrip bool `json:"minimizeToStrip"`
	// MinimizeToStripTipShown records that the Shift bypass tip has been shown.
	MinimizeToStripTipShown bool `json:"minimizeToStripTipShown,omitempty"`
	// IconScale sizes the app icons on the cards.
	IconScale float64 `json:"iconScale"`
	// Spacing is the gap between the cards of a strip, in DIPs at their
	// full size.
	Spacing float64 `json:"spacing"`
	// Tilt controls perspective strength: 0 disables perspective distortion,
	// and MaxTilt brings the convergence point closest to the card.
	Tilt int `json:"tilt"`
	// TiltSpeed controls how quickly cards animate between their resting
	// inward tilt and the flat, pointer-hover pose, as a speed multiplier.
	TiltSpeed float64 `json:"tiltSpeed"`
	// DWMContinuousCorrection enables PR #93 edge parking and follows the
	// card's rendered position during reorder animations. Off restores PR #96
	// off-screen parking and disables continuous thumbnail correction.
	DWMContinuousCorrection bool `json:"dwmContinuousCorrection"`
	// CardsAt is where the middle of a strip's cards goes, as a share of the
	// way down it: 0.5, the middle, as on macOS, or lower, nearer to the
	// taskbar and the hand. Below the list of the stage's windows, it is a
	// share of the way down from the list instead, as far as the cards have
	// to keep away from it.
	CardsAt float64 `json:"cardsAt"`
	// PanelWidth and PanelHeight size the panel at the bottom of a strip
	// that opens the overview: its width a share of the cards', so it
	// follows the strip's width, and its height in DIPs.
	PanelWidth  float64 `json:"panelWidth"`
	PanelHeight float64 `json:"panelHeight"`
	// PanelOpacity is how opaque the panel, and the corner button joined
	// to it, are, 0 to 1, and PanelBlur how far, in DIPs, they blur what
	// is behind them, as frosted glass; 0 blurs nothing.
	PanelOpacity float64 `json:"panelOpacity"`
	PanelBlur    float64 `json:"panelBlur"`
	// CornerWidth is the width in DIPs of the button over the bottom-left
	// corner of a display, which opens the same overview; its height is a
	// taskbar's, which leaves that corner empty.
	CornerWidth float64 `json:"cornerWidth"`
	// ShowOverviewButton controls the overview button at the bottom of each sidebar.
	ShowOverviewButton bool `json:"showOverviewButton"`
	// WinTab takes Win+Tab from Task View for the same overview, of the
	// display the user is in. It is on unless turned off, settings from
	// before it included, as Load starts from Default.
	WinTab bool `json:"winTab"`
	// Accent is the color the overview's buttons take under the pointer:
	// AccentDefault, the blue of the overview's ring; AccentNone, which
	// keeps the borders they had; or a color, as "#rrggbb".
	Accent string `json:"accent"`
	// Quality sets how sharp flights are and how much memory they take.
	Quality Quality `json:"quality"`
	// LightFlights takes the stills windows fly with at the resolution of
	// their display at 100%, in DIPs, rather than in its pixels: on a
	// display scaled to 200%, a quarter of the pixels to upload and draw
	// each frame, for flights that keep up with the display. They blur a
	// little on the way; the window is sharp once it lands. It is on
	// unless turned off, settings from before it included.
	LightFlights bool `json:"lightFlights"`
	// CheckUpdates asks GitHub now and then for a newer release, which a
	// red dot on the tray icon and on the about pane tells. It is on
	// unless turned off, settings from before it included.
	CheckUpdates bool `json:"checkUpdates"`
	// Companions lists apps whose windows join the stage rather than take
	// it: tools used for a moment beside the app that opened them, as
	// TortoiseSVN's commit dialog is beside the file manager it was opened
	// from. An entry is an executable's name without ".exe", for every
	// copy of it, or its full path, for that one.
	Companions []string `json:"companions"`
	KeepTogether []string `json:"keepTogether"`
	// Excluded lists executables Stage Manager must leave alone.
	Excluded []string `json:"excluded,omitempty"`
	Games []string `json:"games,omitempty"`
	// Displays turns the strip off on some displays, by device name
	// (\\.\DISPLAY2). Displays not listed have one.
	Displays map[string]bool `json:"displays,omitempty"`
	// Sides puts the strip of some displays on their right, by device
	// name. Displays not listed keep it on the left.
	Sides map[string]Side `json:"sides,omitempty"`
	// StageList lists the windows on a display's stage at the top of its
	// strip, as small live pictures, once the stage has more than one:
	// macOS shows only the app in front, and a window behind another is
	// out of sight and mind. It is on unless turned off, settings from
	// before it included.
	StageList bool `json:"stageList"`
	// MarkPrevious outlines in dashes the card of the stage last left:
	// back from a detour to another app, the user sees at once what they
	// were in the middle of. It is on unless turned off, settings from
	// before it included.
	MarkPrevious bool `json:"markPrevious"`
	// ShowCardTitles controls the title pill shown on hovered cards. Older settings default to on.
	ShowCardTitles bool `json:"showCardTitles"`
	// AllStages lists the apps on the stage in the strip too, as a card in
	// its slot, so that the cards stay where they are whichever app the stage
	// is on: on macOS the apps leaving the stage take the slot of the card
	// coming in, and the strip drifts with every switch. The stage's card
	// shows as a ghost, StagedOpacity opaque and StagedGray gray, 0 to 1. It
	// is off unless turned on.
	AllStages     bool    `json:"allStages"`
	StagedOpacity float64 `json:"stagedOpacity"`
	StagedGray    float64 `json:"stagedGray"`
	// Language of the words shown; Auto follows Windows.
	Language i18n.Lang `json:"language,omitempty"`
}

// DefaultTilt is the initial perspective slider position.
const DefaultTilt = 3

// The accent the overview's buttons take under the pointer, besides a color
// of the user's: AccentDefault is the blue the overview rings with, and
// AccentNone keeps the borders the buttons had.
const (
	AccentDefault = "default"
	AccentNone    = "none"
)

// accent keeps the accent the user picked: AccentDefault, AccentNone, or a
// color in lower case; anything else is the default, as settings written
// before the accent had a choice have none.
func accent(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == AccentNone || s == AccentDefault {
		return s
	}
	if len(s) == 7 && s[0] == '#' && strings.Trim(s[1:], "0123456789abcdef") == "" {
		return s
	}
	return AccentDefault
}

// Default returns the settings of a first launch.
func Default() Settings {
	return Settings{
		Mode:                    Floating,
		HideWhenCovered:         false,
		Width:                   180,
		FlightSpeed:             1.5,
		HideInactive:            true,
		SeparateWindows:         true,
		ClickDesktopClears:      true,
		MinimizeToStrip:         false,
		MinimizeToStripTipShown: false,
		IconScale:               1,
		Spacing:                 20,
		Tilt:                    DefaultTilt,
		TiltSpeed:               1.4,
		DWMContinuousCorrection: true,
		CardsAt:                 0.5,
		PanelWidth:              1,
		PanelHeight:             38,
		PanelOpacity:            0.55,
		PanelBlur:               16,
		CornerWidth:             48,
		ShowOverviewButton:      true,
		WinTab:                  true,
		Accent:                  AccentDefault,
		Quality:                 Low,
		LightFlights:            false,
		CheckUpdates:            false,
		Companions:              []string{"tortoiseproc", "tortoisegitproc"},
		KeepTogether:            nil,
		Excluded:                []string{"cmd", "powershell"},
		StageList:               false,
		MarkPrevious:            false,
		ShowCardTitles:          false,
		AllStages:               false,
		StagedOpacity:           0.4,
		StagedGray:              0.6,
	}}

// DisplayEnabled reports whether a display has a strip.
func (s Settings) DisplayEnabled(device string) bool {
	on, listed := s.Displays[device]
	return !listed || on
}

// SideOf returns the edge a display's strip keeps to.
func (s Settings) SideOf(device string) Side {
	if s.Sides[device] == Right {
		return Right
	}
	return Left
}

// Normalize clamps values into their ranges and fills what is missing.
func (s Settings) Normalize() Settings {
	if s.Mode != Fixed && s.Mode != Floating {
		s.Mode = Fixed
	}
	// It cannot be 0, so 0 is one missing from older settings.
	if s.FlightSpeed == 0 || math.IsNaN(s.FlightSpeed) {
		s.FlightSpeed = Default().FlightSpeed
	}
	s.FlightSpeed = math.Round(min(max(s.FlightSpeed, MinFlightSpeed), MaxFlightSpeed)*10) / 10
	if s.TiltSpeed == 0 || math.IsNaN(s.TiltSpeed) || math.IsInf(s.TiltSpeed, 0) {
		s.TiltSpeed = Default().TiltSpeed
	}
	s.TiltSpeed = math.Round(min(max(s.TiltSpeed, MinTiltSpeed), MaxTiltSpeed)*10) / 10
	if s.Width == 0 || math.IsNaN(s.Width) {
		s.Width = Default().Width
	}
	s.Width = math.Round(min(max(s.Width, MinWidth), MaxWidth)/WidthStep) * WidthStep
	if s.IconScale == 0 || math.IsNaN(s.IconScale) {
		s.IconScale = 1
	}
	s.IconScale = min(max(s.IconScale, MinIconScale), MaxIconScale)
	if math.IsNaN(s.Spacing) {
		s.Spacing = Default().Spacing
	}
	s.Spacing = math.Round(min(max(s.Spacing, 0), MaxSpacing))
	s.Tilt = min(max(s.Tilt, 0), MaxTilt)
	// It cannot be 0, so 0 is one missing from older settings.
	if s.CardsAt == 0 || math.IsNaN(s.CardsAt) {
		s.CardsAt = Default().CardsAt
	}
	s.CardsAt = math.Round(min(max(s.CardsAt, MinCardsAt), MaxCardsAt)*100) / 100
	// Neither can be 0, so 0 is one missing from older settings.
	if s.PanelWidth == 0 || math.IsNaN(s.PanelWidth) {
		s.PanelWidth = Default().PanelWidth
	}
	s.PanelWidth = math.Round(min(max(s.PanelWidth, MinPanelWidth), MaxPanelWidth)*100) / 100
	if s.PanelHeight == 0 || math.IsNaN(s.PanelHeight) {
		s.PanelHeight = Default().PanelHeight
	}
	s.PanelHeight = math.Round(min(max(s.PanelHeight, MinPanelHeight), MaxPanelHeight))
	if math.IsNaN(s.PanelOpacity) {
		s.PanelOpacity = Default().PanelOpacity
	}
	s.PanelOpacity = math.Round(min(max(s.PanelOpacity, MinPanelOpacity), MaxPanelOpacity)*100) / 100
	if math.IsNaN(s.PanelBlur) {
		s.PanelBlur = Default().PanelBlur
	}
	s.PanelBlur = math.Round(min(max(s.PanelBlur, 0), MaxPanelBlur))
	if s.CornerWidth == 0 || math.IsNaN(s.CornerWidth) {
		s.CornerWidth = Default().CornerWidth
	}
	s.CornerWidth = math.Round(min(max(s.CornerWidth, MinCornerWidth), MaxCornerWidth))
	// A card that is not seen is no card, so 0 is one missing from older
	// settings; gray may be 0.
	if s.StagedOpacity == 0 || math.IsNaN(s.StagedOpacity) {
		s.StagedOpacity = Default().StagedOpacity
	}
	s.StagedOpacity = math.Round(min(max(s.StagedOpacity, MinStagedOpacity), MaxStagedOpacity)*100) / 100
	if math.IsNaN(s.StagedGray) {
		s.StagedGray = Default().StagedGray
	}
	s.StagedGray = math.Round(min(max(s.StagedGray, 0), 1)*100) / 100
	s.Accent = accent(s.Accent)
	if !i18n.Known(s.Language) {
		s.Language = i18n.Auto
	}
	if s.Quality != Low && s.Quality != Medium && s.Quality != High {
		s.Quality = Low
	}
	var companions []string
	for _, c := range s.Companions {
		if c = companion(c); c != "" && !slices.Contains(companions, c) {
			companions = append(companions, c)
		}
	}
	s.Companions = companions
	var together []string
	for _, e := range s.KeepTogether { if e = companion(e); e != "" && !slices.Contains(together, e) { together = append(together, e) } }
	s.KeepTogether = together
	var games []string
	for _, e := range s.Games { if e = companion(e); e != "" && !slices.Contains(games, e) { games = append(games, e) } }
	s.Games = games
	var excluded []string
	for _, e := range s.Excluded {
		if e = companion(e); e != "" && !slices.Contains(excluded, e) { excluded = append(excluded, e) }
	}
	s.Excluded = excluded
	// Only the right is kept, as the left is where an unlisted display's
	// strip is anyway: a strip moved there and back is as it was.
	var sides map[string]Side
	for k, v := range s.Sides {
		if v == Right {
			if sides == nil {
				sides = map[string]Side{}
			}
			sides[k] = v
		}
	}
	s.Sides = sides
	return s
}

// Companion reports whether the app of an executable, by its path, is a
// companion: listed by its name or by that path.
func (s Settings) Companion(exe string) bool {
	if exe == "" {
		return false
	}
	return slices.ContainsFunc(s.Companions, func(c string) bool { return CompanionMatches(c, exe) })
}

// CompanionMatches reports whether an entry of the companions, as Normalize
// keeps it, stands for the app of an executable, by its path.
func CompanionMatches(entry, exe string) bool {
	return exe != "" && (entry == companion(exe) || entry == exeName(exe))
}

// WithCompanion makes the app of an executable a companion, by its name,
// or no longer one, however it was listed.
func (s Settings) WithCompanion(exe string, on bool) Settings {
	path, name := companion(exe), exeName(exe)
	s.Companions = slices.DeleteFunc(slices.Clone(s.Companions), func(c string) bool { return c == path || c == name })
	if on && name != "" {
		s.Companions = append(s.Companions, name)
	}
	return s.Normalize()
}

func (s Settings) KeptTogether(exe string) bool {
	return exe != "" && slices.ContainsFunc(s.KeepTogether, func(e string) bool { return CompanionMatches(e, exe) })
}
func (s Settings) WithKeepTogether(exe string, on bool) Settings {
	path, name := companion(exe), exeName(exe)
	s.KeepTogether = slices.DeleteFunc(slices.Clone(s.KeepTogether), func(e string) bool { return e == path || e == name })
	if on && name != "" { s.KeepTogether = append(s.KeepTogether, name) }
	return s.Normalize()
}
func (s Settings) Splits(exe string) bool { return s.SeparateWindows && !s.KeptTogether(exe) }

// ExcludedExe reports whether an executable is permanently excluded.
func (s Settings) ExcludedExe(exe string) bool {
	return exe != "" && slices.ContainsFunc(s.Excluded, func(e string) bool { return CompanionMatches(e, exe) })
}

// WithExcluded adds or removes an executable from the permanent exclusions.
func (s Settings) WithExcluded(exe string, on bool) Settings {
	path, name := companion(exe), exeName(exe)
	s.Excluded = slices.DeleteFunc(slices.Clone(s.Excluded), func(e string) bool { return e == path || e == name })
	if on && name != "" { s.Excluded = append(s.Excluded, name) }
	return s.Normalize()
}

// GameExe reports whether exe belongs to an explicitly configured fullscreen
// game. New entries are full executable paths, so another application with
// the same filename cannot inherit the rule. Bare executable names remain
// supported for settings written by older versions.
func (s Settings) GameExe(exe string) bool {
	if exe == "" {
		return false
	}
	return slices.ContainsFunc(s.Games, func(entry string) bool {
		if strings.ContainsAny(entry, `\\/`) {
			return companion(entry) == companion(exe)
		}
		return entry == exeName(exe)
	})
}

// WithGame adds or removes an executable from the fullscreen game list.
// When given a path it stores that exact application identity; a bare name
// is retained only when no path is available. This keeps manually added apps
// isolated while preserving compatibility with older name-based entries.
func (s Settings) WithGame(exe string, on bool) Settings {
	entry := companion(exe)
	if entry == "" {
		return s.Normalize()
	}
	s.Games = slices.DeleteFunc(slices.Clone(s.Games), func(existing string) bool {
		// Remove the exact entry, plus a legacy name entry for this same app,
		// so upgrading an old setting does not leave a duplicate rule.
		return existing == entry || existing == exeName(entry) || (!strings.ContainsAny(existing, `\\/`) && existing == exeName(exe))
	})
	if on {
		s.Games = append(s.Games, entry)
	}
	return s.Normalize()
}

// companion returns an entry of the companions as it is kept: a path, told
// by its folder, in lower case with backslashes; else a name, as exeName
// returns it.
func companion(entry string) string {
	n := strings.ToLower(strings.Trim(strings.TrimSpace(entry), `"`))
	if !strings.ContainsAny(n, `\/`) {
		return exeName(n)
	}
	return strings.ReplaceAll(n, "/", `\`)
}

// exeName returns an executable's name as companions list it: lower case,
// without its folder or ".exe", so "C:\...\TortoiseProc.exe" is
// "tortoiseproc".
func exeName(path string) string {
	n := strings.ToLower(strings.TrimSpace(path))
	n = n[strings.LastIndexAny(n, `\/`)+1:]
	return strings.TrimSpace(strings.TrimSuffix(n, ".exe"))
}

// ExeName returns an executable's lower-case name without its path or suffix.
func ExeName(path string) string { return exeName(path) }

// Equal reports whether two settings are the same.
func (s Settings) Equal(o Settings) bool {
	a, _ := json.Marshal(s.Normalize())
	b, _ := json.Marshal(o.Normalize())
	return string(a) == string(b)
}

// Clone returns a copy that shares no map with s.
func (s Settings) Clone() Settings {
	s.Displays = maps.Clone(s.Displays)
	s.Sides = maps.Clone(s.Sides)
	s.Companions = slices.Clone(s.Companions)
	s.KeepTogether = slices.Clone(s.KeepTogether)
	s.Excluded = slices.Clone(s.Excluded)
	s.Games = slices.Clone(s.Games)
	return s
}

// Store keeps the settings in a JSON file.
type Store struct{ Path string }

// NewStore keeps settings.json in dir.
func NewStore(dir string) Store { return Store{Path: filepath.Join(dir, "settings.json")} }

// Load returns the saved settings, or the defaults when there are none or
// they cannot be read: broken settings must not keep the app from starting.
func (st Store) Load() Settings {
	s := Default()
	data, err := os.ReadFile(st.Path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			bad := aside(st.Path)
			log.Printf("stagebar: settings unreadable; moved aside to %s: %v", bad, err)
		}
		return s
	}
	if err := json.Unmarshal(data, &s); err != nil {
		bad := aside(st.Path)
		log.Printf("stagebar: settings invalid; moved aside to %s: %v", bad, err)
		return Default()
	}
	// Settings from before the tilt had a switch for the perspective,
	// whose off is a tilt of 0.
	var old struct {
		Perspective *bool `json:"perspective"`
		Tilt        *int  `json:"tilt"`
	}
	if json.Unmarshal(data, &old) == nil && old.Tilt == nil && old.Perspective != nil && !*old.Perspective {
		s.Tilt = 0
	}
	return s.Normalize()
}

// Save writes the settings atomically.
func (st Store) Save(s Settings) error {
	data, err := json.MarshalIndent(s.Normalize(), "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(st.Path), 0o755); err != nil {
		return err
	}
	tmp := st.Path + ".tmp"
	if err := writeSynced(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, st.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func writeSynced(path string, data []byte, mode fs.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil { return err }
	_, err = f.Write(data)
	if err == nil { err = f.Sync() }
	closeErr := f.Close()
	if err != nil { return err }
	return closeErr
}

// aside preserves a broken settings file so it can be inspected or recovered.
func aside(path string) string {
	bad := path + ".bad"
	if _, err := os.Stat(bad); err == nil {
		bad = path + ".bad." + time.Now().Format("20060102T150405.000000000")
	}
	if err := os.Rename(path, bad); err == nil { return bad }
	if data, err := os.ReadFile(path); err == nil {
		_ = os.WriteFile(bad, data, 0o600)
	}
	return bad
}
