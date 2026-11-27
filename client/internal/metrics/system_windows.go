//go:build windows

package metrics

import (
	"syscall"
	"unsafe"
)

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	procGetSystemTimes       = kernel32.NewProc("GetSystemTimes")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
)

type filetime struct {
	Low  uint32
	High uint32
}

func (value filetime) uint64() uint64 {
	return uint64(value.High)<<32 | uint64(value.Low)
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

func sampleSystem() (systemSample, error) {
	var idle, kernel, user filetime
	if result, _, callErr := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	); result == 0 {
		return systemSample{}, callErr
	}

	var status memoryStatusEx
	status.Length = uint32(unsafe.Sizeof(status))
	if result, _, callErr := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&status))); result == 0 {
		return systemSample{}, callErr
	}

	return systemSample{
		// GetSystemTimes counts idle time inside kernel time.
		CPUTotal:        kernel.uint64() + user.uint64(),
		CPUIdle:         idle.uint64(),
		MemoryTotal:     int64(status.TotalPhys),
		MemoryAvailable: int64(status.AvailPhys),
	}, nil
}
