package app

import (
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

// Keep the call sites available for targeted re-enablement, but disable the
// high-volume HWND snapshot diagnostics after the drag-flash investigation.
func logWindowDragState(phase string, h winapi.HWND, session time.Time, saved *windowDragSnapshot) {}
