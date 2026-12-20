package platform

import (
	"crypto/sha256"
	"debug/buildinfo"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const cliBundleBinaryLimit = 64 << 20

var errUnmanagedBundleTarget = errors.New("文件不属于 Silverwing 安装")

type cliBundleFile struct {
	path     string
	identity string
	digest   [sha256.Size]byte
}

func sameCLIBundlePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func checkCLIBundlePath(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("必须使用绝对路径：%s", path)
	}
	for current := filepath.Clean(path); ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err == nil && cliBundleReparse(info) {
			return fmt.Errorf("路径包含链接或重解析点：%s（%w）", current, errUnmanagedBundleTarget)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if filepath.Dir(current) == current {
			return nil
		}
	}
}

func inspectCLIBundleFile(path string) (cliBundleFile, error) {
	return inspectBundleFile(path, fingerprintCLIBundleFile)
}

func inspectBundleFile(path string, fingerprint func(*os.File) (cliBundleFile, error)) (cliBundleFile, error) {
	if err := checkCLIBundlePath(path); err != nil {
		return cliBundleFile{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return cliBundleFile{}, err
	}
	if !info.Mode().IsRegular() || cliBundleReparse(info) {
		return cliBundleFile{}, fmt.Errorf("安装目标不是普通文件：%s（%w）", path, errUnmanagedBundleTarget)
	}
	file, err := os.Open(path)
	if err != nil {
		return cliBundleFile{}, err
	}
	defer file.Close()
	if opened, err := file.Stat(); err != nil || !os.SameFile(info, opened) {
		return cliBundleFile{}, fmt.Errorf("安装文件已变化：%s", path)
	}
	return fingerprint(file)
}

func fingerprintCLIBundleFile(file *os.File) (cliBundleFile, error) {
	info, err := file.Stat()
	if err != nil {
		return cliBundleFile{}, err
	}
	if !info.Mode().IsRegular() || cliBundleReparse(info) || info.Size() <= 0 ||
		(runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0) {
		return cliBundleFile{}, fmt.Errorf("sw 不是可用的普通可执行文件：%s（%w）", file.Name(), errUnmanagedBundleTarget)
	}
	if info.Size() > cliBundleBinaryLimit {
		return cliBundleFile{}, fmt.Errorf("sw 文件过大，无法核对：%s", file.Name())
	}
	// Read Go build metadata from the opened file without running it.
	build, err := buildinfo.Read(file)
	if err != nil || build.Path != "silverwing-go/cmd/sw" {
		return cliBundleFile{}, fmt.Errorf("文件不属于 Silverwing CLI：%s（%w）", file.Name(), errUnmanagedBundleTarget)
	}
	return bundleFileFingerprint(file, info, cliBundleBinaryLimit)
}

func fingerprintCLISkillFile(file *os.File) (cliBundleFile, error) {
	info, err := file.Stat()
	if err != nil {
		return cliBundleFile{}, err
	}
	if !info.Mode().IsRegular() || cliBundleReparse(info) {
		return cliBundleFile{}, fmt.Errorf("Skill 安装目标不是普通文档：%s（%w）", file.Name(), errUnmanagedBundleTarget)
	}
	if info.Size() > maxSkillBytes {
		return cliBundleFile{}, fmt.Errorf("Skill 文件过大，无法核对：%s", file.Name())
	}
	return bundleFileFingerprint(file, info, maxSkillBytes)
}

func bundleFileFingerprint(file *os.File, info os.FileInfo, limit int64) (cliBundleFile, error) {
	identity, err := cliBundleFileIdentity(file, info)
	if err != nil {
		return cliBundleFile{}, err
	}
	hash := sha256.New()
	if count, err := io.Copy(hash, io.LimitReader(file, limit+1)); err != nil || count != info.Size() {
		return cliBundleFile{}, fmt.Errorf("无法完整读取安装文件：%s", file.Name())
	}
	if after, err := file.Stat(); err != nil || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return cliBundleFile{}, fmt.Errorf("读取期间安装文件已变化：%s", file.Name())
	}
	var digest [sha256.Size]byte
	hash.Sum(digest[:0])
	return cliBundleFile{path: filepath.Clean(file.Name()), identity: identity, digest: digest}, nil
}

func removeCLIBundleFile(expected cliBundleFile) error {
	return removeBundleFile(expected, fingerprintCLIBundleFile)
}

func (file cliBundleFile) uninstallToken() string {
	binding := fmt.Sprintf("%s\x00%s\x00%x", file.path, file.identity, file.digest)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(binding)))
}

func cliBundleFileError(operation, path string, err error) error {
	if err == nil {
		return nil
	}
	if cliBundleFileBusy(err) {
		return fmt.Errorf("无法%s %s。请关闭正在使用 sw 的命令后重试：%w", operation, path, err)
	}
	return fmt.Errorf("无法%s %s：%w", operation, path, err)
}
