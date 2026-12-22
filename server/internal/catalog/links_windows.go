package catalog

import (
	"os"
	"syscall"
)

// Appending to a shared .part would also modify every other hard link.
func singleLink(f *os.File, _ os.FileInfo) bool {
	var data syscall.ByHandleFileInformation
	return syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &data) == nil && data.NumberOfLinks == 1
}
