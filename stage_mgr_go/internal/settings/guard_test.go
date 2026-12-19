package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExeName(t *testing.T) {
	for in, want := range map[string]string{
		"C:\\Apps\\Editor.EXE": "editor",
		"editor.exe": "editor",
		"EDITOR": "editor",
		"C:\\Apps\\": "",
	} {
		if got := ExeName(in); got != want { t.Errorf("ExeName(%q)=%q, want %q", in, got, want) }
	}
}

func TestLoadQuarantinesMalformedSettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil { t.Fatal(err) }
	got := NewStore(dir).Load()
	if !got.Equal(Default()) { t.Fatalf("malformed settings did not fall back to defaults: %+v", got) }
	if _, err := os.Stat(path); !os.IsNotExist(err) { t.Fatalf("broken settings file was not moved aside: %v", err) }
	matches, err := filepath.Glob(path + ".bad*")
	if err != nil || len(matches) != 1 { t.Fatalf("quarantined settings = %v, err=%v", matches, err) }
}

func TestWidthNormalizesToSliderStep(t *testing.T) {
	if got := (Settings{Width: 176}).Normalize().Width; got != 180 {
		t.Fatalf("width = %v, want 180", got)
	}
}
