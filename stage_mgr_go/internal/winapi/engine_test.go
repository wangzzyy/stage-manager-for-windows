//go:build windows

package winapi

import "testing"

func TestKnownGameEngineModule(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"UnityPlayer.dll", true},
		{"UE4-Win64-Shipping.dll", true},
		{"UE5-Win64-Shipping.dll", true},
		{"UnrealEngine.dll", true},
		{"CrySystem.dll", true},
		{"Godot.windows.editor.x86_64.dll", true},
		{"chrome.dll", false},
		{"vlc.exe", false},
		{"d3d12.dll", false},
		{"dxgi.dll", false},
		{"UnityCrashHandler64.exe", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := KnownGameEngineModule(tt.name); got != tt.want {
				t.Fatalf("KnownGameEngineModule(%q) = %v, want %v", tt.name, got, tt.want)
			}
		})
	}
}
