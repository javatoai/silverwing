//go:build !windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func cliBundleReparse(info os.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }

func cliBundleFileIdentity(_ *os.File, info os.FileInfo) (string, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.New("无法辨认安装文件")
	}
	return fmt.Sprintf("%x:%x", stat.Dev, stat.Ino), nil
}

func cliBundleFileBusy(err error) bool { return errors.Is(err, syscall.ETXTBSY) }

func removeBundleFile(expected cliBundleFile, fingerprint func(*os.File) (cliBundleFile, error)) error {
	actual, err := inspectBundleFile(expected.path, fingerprint)
	if err != nil || actual != expected {
		return errors.New("安装文件已变化，请重新检测")
	}
	return os.Remove(expected.path)
}
