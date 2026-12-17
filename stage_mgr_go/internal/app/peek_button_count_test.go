package app
import "testing"
func TestButtonCount(t *testing.T) {
	for name,want:=range map[string]int{
		"微信 - 1 个运行窗口 已固定":1,
		"Google Chrome - 2 个运行窗口 已固定":2,
		"Notepad - 1 running window":1,
		"Microsoft Edge 已固定":0,
		"a - b - 12 windows":12,
	} {
		if got:=buttonCount(name);got!=want{t.Errorf("buttonCount(%q)=%d,want %d",name,got,want)}
	}
}
