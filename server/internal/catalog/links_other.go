//go:build !unix && !windows

package catalog

import "os"

// Never append when the filesystem cannot establish exclusive ownership.
func singleLink(*os.File, os.FileInfo) bool { return false }
