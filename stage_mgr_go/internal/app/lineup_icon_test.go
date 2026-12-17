package app
import "testing"
func TestLineupThumbnailsKeepClearOfAppIcons(t *testing.T) {
	for _,right:=range []bool{false,true} {
		l:=layoutLineup(4,200,900,right)
		for i,r:=range l.tiles {
			th:=l.thumbs[i]
			iconX:=r.X+lineupInset
			if right { iconX=r.X+r.W-lineupInset-lineupIcon }
			if th.X<iconX+lineupIcon && th.X+th.W>iconX { t.Fatalf("thumbnail %v overlaps icon in tile %v",th,r) }
		}
	}
}
