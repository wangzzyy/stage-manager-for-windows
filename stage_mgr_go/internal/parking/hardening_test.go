//go:build windows

package parking

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

func TestClosePreventsNewParking(t *testing.T) {
	s:=New(t.TempDir())
	s.Close()
	if s.parkUsing(0,nil,nil,false) { t.Fatal("closed service accepted a new park") }
}

func TestHomesKeepsOwnerBeforeOwnedWindows(t *testing.T) {
	s:=New(t.TempDir())
	s.parked[winapi.HWND(1)]=parked{Home:winapi.Rect{Left:100,Top:100,Right:500,Bottom:400},Spot:winapi.Point{X:-1000,Y:100}}
	s.parked[winapi.HWND(2)]=parked{Owner:winapi.HWND(1),Home:winapi.Rect{Left:140,Top:150,Right:340,Bottom:300},Spot:winapi.Point{X:-960,Y:150}}
	got:=s.homes(winapi.HWND(1))
	if len(got)!=2||got[0].h!=1||got[1].h!=2 { t.Fatalf("home group order = %+v",got) }
}

func TestAsideJournalPreservesCorruptFile(t *testing.T) {
	path:=filepath.Join(t.TempDir(),"parked-windows.json")
	if err:=os.WriteFile(path,[]byte("{bad"),0o600);err!=nil{t.Fatal(err)}
	bad:=asideJournal(path)
	if _,err:=os.Stat(path);!os.IsNotExist(err){t.Fatalf("original journal still exists: %v",err)}
	data,err:=os.ReadFile(bad)
	if err!=nil||string(data)!="{bad"{t.Fatalf("aside journal = %q, err=%v",data,err)}
}
