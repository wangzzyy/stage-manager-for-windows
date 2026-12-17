package app

import "testing"

func TestOverviewPhaseTransitions(t *testing.T) {
	var p overviewPhase
	for _, next := range []overviewPhase{ovShooting,ovShowing,ovHolding,ovOpening,ovOpen,ovClosing,ovLanding,ovLanded,ovHidden} {
		if !p.to(next) { t.Fatalf("transition to %s rejected from %s",next,p) }
	}
	if p.to(ovOpening) { t.Fatal("hidden overview transitioned directly to opening") }
}

func TestOverviewPhaseCapabilities(t *testing.T) {
	if ovShooting.opened() || ovShowing.opened() || ovHolding.opened() { t.Fatal("pre-takeoff phase reported opened") }
	if !ovOpening.opened() || !ovOpen.opened() { t.Fatal("visible overview did not report opened") }
	if !ovOpening.moving() || !ovClosing.moving() || ovOpen.moving() { t.Fatal("moving phase classification is wrong") }
	if !ovClosing.closing() || !ovLanding.closing() || !ovLanded.closing() { t.Fatal("closing phase classification is wrong") }
	if !ovHolding.live() || !ovOpening.live() || !ovOpen.live() || ovClosing.live() { t.Fatal("interactive phase classification is wrong") }
}
