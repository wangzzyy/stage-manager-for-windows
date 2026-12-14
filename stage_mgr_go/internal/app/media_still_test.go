package app

import "testing"

func TestPreferExistingFlight(t *testing.T) {
	if !preferExistingFlight(1920, 1042, 1169, 640) {
		t.Fatal("a card-sized maintenance capture must not replace a full-frame flight image")
	}
	if preferExistingFlight(1169, 640, 1920, 1042) {
		t.Fatal("a full-frame capture must replace a card-sized flight image")
	}
	if preferExistingFlight(1920, 1042, 1920, 1042) {
		t.Fatal("equal-sized captures should be allowed to refresh the flight image")
	}
	if preferExistingFlight(0, 0, 1169, 640) {
		t.Fatal("a missing existing image cannot be preferred")
	}
	if preferExistingFlight(1920, 1042, 0, 0) {
		t.Fatal("a missing incoming image must not trigger preservation")
	}
}
