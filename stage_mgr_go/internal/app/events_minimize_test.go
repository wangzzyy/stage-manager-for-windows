//go:build windows
package app
import (
	"testing"
	"time"
	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/stage"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)
func TestMinimizeBringsBackPreviousStage(t *testing.T) {
	var m stage.Display
	m.Init("old",time.Now());m.Switch([]string{"editor"},time.Now())
	if got:=minimizeNext(&display{model:m},"editor");len(got)!=1||got[0]!="old"{t.Fatalf("previous stage = %v",got)}
}
func TestMinimizeLeftToWindowsKeepsAnimation(t *testing.T) {
	var m stage.Display;m.Init("editor",time.Now())
	a:=&App{displays:[]*display{{mon:winapi.Monitor{Handle:winapi.MonitorFromRect(winapi.Rect{}),Device:"on"},model:m}}}
	a.settings.HideInactive=true
	if a.calmWanted(catalog.Window{App:"editor"}){t.Fatal("native taskbar minimize should keep its animation")}
	a.settings.MinimizeToStrip=true
	if !a.calmWanted(catalog.Window{App:"editor"}){t.Fatal("sidebar minimize should disable the shrink animation")}
}
