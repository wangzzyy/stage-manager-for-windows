//go:build windows

package winapi

import (
	"fmt"
	"syscall"
	"unsafe"
)

var (
	displayModeDLL = syscall.NewLazyDLL("user32.dll")
	procEnumDisplaySettings = displayModeDLL.NewProc("EnumDisplaySettingsW")
	procChangeDisplaySettingsEx = displayModeDLL.NewProc("ChangeDisplaySettingsExW")
)

const (
	enumCurrentSettings = ^uintptr(0)
	dmDisplayOrientation = 0x00000080
	dmPelsWidth = 0x00080000
	dmPelsHeight = 0x00100000
	dmDisplayFrequency = 0x00400000
	cdsUpdateRegistry = 0x00000001
	dispChangeSuccessful = 0
)

// DisplayMode contains the physical display mode, not its DPI scaling.
type DisplayMode struct {
	Width, Height uint32
	Frequency     uint32
	Orientation   uint32
}

type devModeW struct {
	DeviceName [32]uint16
	SpecVersion, DriverVersion, Size, DriverExtra uint16
	Fields uint32
	PositionX, PositionY int32
	DisplayOrientation, DisplayFixedOutput uint32
	Color, Duplex, YResolution, TTOption, Collate int16
	FormName [32]uint16
	LogPixels uint16
	BitsPerPel, PelsWidth, PelsHeight, DisplayFlags, DisplayFrequency uint32
	ICMMethod, ICMIntent, MediaType, DitherType, Reserved1, Reserved2, PanningWidth, PanningHeight uint32
}

// CurrentDisplayMode reads the active mode for a \.DISPLAYn device.
func CurrentDisplayMode(device string) (DisplayMode, error) {
	name, err := syscall.UTF16PtrFromString(device)
	if err != nil { return DisplayMode{}, err }
	dm := devModeW{Size: uint16(unsafe.Sizeof(devModeW{}))}
	ok, _, callErr := procEnumDisplaySettings.Call(uintptr(unsafe.Pointer(name)), enumCurrentSettings, uintptr(unsafe.Pointer(&dm)))
	if ok == 0 { return DisplayMode{}, fmt.Errorf("read display mode for %s: %w", device, callErr) }
	return DisplayMode{Width: dm.PelsWidth, Height: dm.PelsHeight, Frequency: dm.DisplayFrequency, Orientation: dm.DisplayOrientation}, nil
}

// SetDisplayMode applies the source display's resolution, refresh rate and
// orientation to a Parsec virtual display. DPI scaling is deliberately not
// changed here: Windows DPI is independent of DEVMODE resolution.
func SetDisplayMode(device string, mode DisplayMode) error {
	name, err := syscall.UTF16PtrFromString(device)
	if err != nil { return err }
	dm := devModeW{
		Size: uint16(unsafe.Sizeof(devModeW{})),
		Fields: dmPelsWidth | dmPelsHeight | dmDisplayOrientation,
		PelsWidth: mode.Width, PelsHeight: mode.Height,
		DisplayOrientation: mode.Orientation,
	}
	if mode.Frequency > 0 {
		dm.Fields |= dmDisplayFrequency
		dm.DisplayFrequency = mode.Frequency
	}
	result, _, callErr := procChangeDisplaySettingsEx.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&dm)), 0, cdsUpdateRegistry, 0)
	if int32(result) != dispChangeSuccessful {
		return fmt.Errorf("set Parsec display %s mode %dx%d@%d orientation=%d (result %d): %w",
			device, mode.Width, mode.Height, mode.Frequency, mode.Orientation, int32(result), callErr)
	}
	return nil
}
