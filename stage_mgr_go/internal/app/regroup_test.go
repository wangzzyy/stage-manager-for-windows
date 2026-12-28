package app
import ("testing"; "github.com/e1roy/stage_manager_for_windows/internal/settings")
func TestRegroupDue(t *testing.T) {
	s := settings.Default()
	s.SeparateWindows = false
	a := &App{settings:s.Clone(), grouping:s.Clone(), queued:map[*display]*switchRequest{}}
	if a.regroupDue() { t.Fatal("unchanged settings should not regroup") }
	a.settings.SeparateWindows = true
	if !a.regroupDue() { t.Fatal("split toggle should regroup") }
	a.grouping = a.settings.Clone()
	a.settings.KeepTogether = append(a.settings.KeepTogether, "mail")
	if !a.regroupDue() { t.Fatal("keep-together list change should regroup") }
	a.grouping = a.settings.Clone()
	a.settings.SeparateWindows, a.grouping.SeparateWindows = false, false
	if a.regroupDue() { t.Fatal("exceptions do not matter when windows are grouped") }
	a.queued[&display{}] = &switchRequest{}
	a.settings.SeparateWindows = true
	if a.regroupDue() { t.Fatal("queued switches must finish first") }
}
