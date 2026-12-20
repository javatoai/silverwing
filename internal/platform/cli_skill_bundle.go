package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"silverwing-go/internal/storage"
	"silverwing-go/skills"
)

type cliSkillBundleFile struct {
	path     string
	contents []byte
	previous []byte // Nil means the file was absent when checked.
}

func installCLISkillBundle(ctx context.Context, expected string) (CLIBundleInstallResult, error) {
	entry, err := cliBundleSkillPath()
	if err != nil {
		return CLIBundleInstallResult{}, err
	}
	locations, err := resolveCLIBundleLocations()
	if err != nil {
		return CLIBundleInstallResult{}, err
	}
	unlock, err := lockCLIBundle(ctx, locations.installed)
	if err != nil {
		return CLIBundleInstallResult{}, err
	}
	defer unlock()

	embedded, err := fs.Sub(skills.SilverwingTag, "silverwing-tag")
	if err != nil {
		return CLIBundleInstallResult{}, err
	}
	return writeCLISkillBundle(ctx, entry, embedded, expected)
}

func writeCLISkillBundle(ctx context.Context, entry string, embedded fs.FS, expected string) (CLIBundleInstallResult, error) {
	result := CLIBundleInstallResult{Path: entry}
	files, err := readCLISkillBundle(ctx, filepath.Dir(entry), embedded)
	if err != nil {
		return result, err
	}
	binding, replacesExisting := cliSkillBundleReplacement(files)
	if expected != "" && expected != binding {
		return result, errors.New("Skill 安装文件或内容已变化，请重新确认")
	}
	if expected == "" && replacesExisting {
		result.Replacement = binding
		return result, nil
	}
	return result, writeCLISkillFiles(ctx, files)
}

func cliSkillBundleReplacement(files []cliSkillBundleFile) (token string, replacesExisting bool) {
	hash := sha256.New()
	for _, file := range files {
		exists := file.previous != nil
		replacesExisting = replacesExisting || exists && !bytes.Equal(file.previous, file.contents)
		fmt.Fprintf(hash, "%q\x00%t\x00%x\x00%x\n", file.path, exists, sha256.Sum256(file.previous), sha256.Sum256(file.contents))
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), replacesExisting
}

func writeCLISkillFiles(ctx context.Context, files []cliSkillBundleFile) error {
	// References precede the entry. A failed or canceled write leaves the
	// existing entry available and the same bundle can be installed again.
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if bytes.Equal(file.previous, file.contents) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(file.path), 0o755); err != nil {
			return err
		}
		current, err := readCLISkillTarget(file.path)
		if err != nil {
			return err
		}
		if !bytes.Equal(current, file.previous) || (current == nil) != (file.previous == nil) {
			return fmt.Errorf("Skill 文件已变化，请重新确认：%s", file.path)
		}
		if err := storage.WriteFileAtomic(file.path, file.contents, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func readCLISkillBundle(ctx context.Context, destination string, embedded fs.FS) ([]cliSkillBundleFile, error) {
	files, err := cliSkillBundleDocuments(ctx, destination, embedded)
	if err != nil {
		return nil, err
	}
	for i := range files {
		files[i].previous, err = readCLISkillTarget(files[i].path)
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

func cliSkillBundleDocuments(ctx context.Context, destination string, embedded fs.FS) ([]cliSkillBundleFile, error) {
	var entry cliSkillBundleFile
	var references []cliSkillBundleFile
	err := fs.WalkDir(embedded, ".", func(name string, item fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if item.IsDir() && (name == "." || name == "references") {
			return nil
		}
		if !item.Type().IsRegular() || (name != "SKILL.md" && (path.Dir(name) != "references" || !strings.HasSuffix(name, ".md"))) {
			return fmt.Errorf("内置 Skill 文件路径不受支持：%s", name)
		}
		local, err := filepath.Localize(name)
		if err != nil {
			return err
		}
		data, err := fs.ReadFile(embedded, name)
		if err != nil {
			return err
		}
		if len(data) == 0 || len(data) > maxSkillBytes {
			return fmt.Errorf("内置 Skill 文档大小无效：%s", name)
		}
		file := cliSkillBundleFile{path: filepath.Join(destination, local), contents: data}
		if name == "SKILL.md" {
			entry = file
		} else {
			references = append(references, file)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if entry.path == "" || len(references) == 0 {
		return nil, errors.New("安装包缺少内置 Skill 入口或参考文档")
	}
	return append(references, entry), nil
}

func readCLISkillTarget(path string) ([]byte, error) {
	if err := checkCLIBundlePath(path); err != nil {
		return nil, err
	}
	data, err := readBounded(path, maxSkillBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err == nil && data == nil {
		data = []byte{}
	}
	return data, err
}
