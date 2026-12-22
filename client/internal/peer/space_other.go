//go:build !windows && !linux && !darwin

package peer

import (
	"errors"
	"os"
)

func singleLink(*os.File, os.FileInfo) bool { return false }

func freeBytes(string) (uint64, error) {
	return 0, errors.New("当前平台不支持部署空间检查")
}
