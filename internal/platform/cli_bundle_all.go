package platform

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"silverwing-go/skills"
)

func resolveCLIBundleTargets() (cliBundleLocations, string, error) {
	locations, err := resolveCLIBundleLocations()
	if err != nil {
		return cliBundleLocations{}, "", err
	}
	entry, err := cliBundleSkillPath()
	return locations, entry, err
}

func (s *Service) installFullCLIBundle(ctx context.Context, locations cliBundleLocations, entry, expected string, registerPath func(context.Context, string) (string, error)) (CLIBundleInstallResult, error) {
	unlock, err := lockCLIBundle(ctx, locations.installed)
	if err != nil {
		return CLIBundleInstallResult{}, err
	}
	defer unlock()

	previous, bundled, data, err := readCLIInstallFiles(locations)
	if err != nil {
		return CLIBundleInstallResult{}, err
	}
	embedded, err := fs.Sub(skills.SilverwingTag, "silverwing-tag")
	if err != nil {
		return CLIBundleInstallResult{}, err
	}
	documents, err := readCLISkillBundle(ctx, filepath.Dir(entry), embedded)
	if err != nil {
		return CLIBundleInstallResult{}, fmt.Errorf("无法准备安装 silverwing-tag Skill。%w", err)
	}

	skillToken, replaceSkill := cliSkillBundleReplacement(documents)
	binding := fmt.Sprintf("%q\x00%q\x00%q\x00%x\x00%s", locations.installed, previous.uninstallToken(), bundled.path, bundled.digest, skillToken)
	token := fmt.Sprintf("%x", sha256.Sum256([]byte(binding)))
	replaceCLI := previous.path != "" && previous.digest != bundled.digest
	if expected != "" && expected != token {
		return CLIBundleInstallResult{}, errors.New("安装文件或内容已变化，请重新确认")
	}
	if expected == "" && (replaceCLI || replaceSkill) {
		status, err := s.readCLIBundleStatusAt(locations, entry)
		return CLIBundleInstallResult{Path: locations.installed, Replacement: token, Status: &status}, err
	}

	expectedCLI := ""
	if replaceCLI {
		expectedCLI = cliBundleFileReplacement(locations.installed, previous.digest, bundled.digest)
	}
	result, cliErr := s.applyCLIBundleInstall(ctx, locations, previous, bundled, data, expectedCLI, registerPath)
	if result.Replacement != "" || errors.Is(cliErr, errCLIBundleInstallChanged) {
		// A file appearing after the shared preflight must never be confirmed alone.
		return CLIBundleInstallResult{}, errCLIBundleInstallChanged
	}
	skillErr := writeCLISkillFiles(ctx, documents)
	if skillErr != nil {
		skillErr = fmt.Errorf("无法安装 silverwing-tag Skill。%w", skillErr)
	}
	if err := errors.Join(cliErr, skillErr); err != nil {
		return CLIBundleInstallResult{}, err
	}
	status, err := s.readCLIBundleStatusAt(locations, entry)
	result.Status = &status
	return result, err
}

type managedCLIBundle struct {
	cli   cliBundleFile
	skill []cliBundleFile
}

func readManagedCLIBundle(locations cliBundleLocations, entry string) (managedCLIBundle, error) {
	cli, cliErr := locations.defaultInstallation()
	if errors.Is(cliErr, fs.ErrNotExist) || errors.Is(cliErr, errUnmanagedBundleTarget) {
		cliErr = nil
	}
	cliErr = cliBundleFileError("检查", locations.installed, cliErr)
	result := managedCLIBundle{cli: cli}
	if entry == "" {
		return result, cliErr
	}
	embedded, err := fs.Sub(skills.SilverwingTag, "silverwing-tag")
	if err != nil {
		return result, errors.Join(cliErr, err)
	}
	documents, err := cliSkillBundleDocuments(context.Background(), filepath.Dir(entry), embedded)
	if err != nil {
		return result, errors.Join(cliErr, err)
	}
	var skillErr error
	for _, document := range documents {
		file, err := inspectBundleFile(document.path, fingerprintCLISkillFile)
		switch {
		case err == nil:
			result.skill = append(result.skill, file)
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, errUnmanagedBundleTarget):
		default:
			skillErr = errors.Join(skillErr, fmt.Errorf("无法检查 silverwing-tag Skill 中的 %s。%w", filepath.Base(document.path), err))
		}
	}
	return result, errors.Join(cliErr, skillErr)
}

func (files managedCLIBundle) uninstallToken() string {
	if files.cli.path == "" && len(files.skill) == 0 {
		return ""
	}
	hash := sha256.New()
	fmt.Fprintln(hash, files.cli.uninstallToken())
	for _, file := range files.skill {
		fmt.Fprintln(hash, file.uninstallToken())
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

func (s *Service) uninstallFullCLIBundle(ctx context.Context, locations cliBundleLocations, entry, expected string) (CLIBundleUninstallResult, error) {
	unlock, err := lockCLIBundle(ctx, locations.installed)
	if err != nil {
		return CLIBundleUninstallResult{}, err
	}
	defer unlock()
	files, err := readManagedCLIBundle(locations, entry)
	if err != nil {
		return CLIBundleUninstallResult{}, err
	}
	if expected == "" || expected != files.uninstallToken() {
		return CLIBundleUninstallResult{}, errors.New("安装文件已变化，请重新检测后再确认卸载")
	}
	if err := ctx.Err(); err != nil {
		return CLIBundleUninstallResult{}, err
	}

	var result CLIBundleUninstallResult
	var cliErr, skillErr error
	if file := files.cli; file.path != "" {
		cliErr = cliBundleFileError("卸载", file.path, removeCLIBundleFile(file))
		if cliErr == nil {
			result.RemovedPath = file.path
			result.RemovedPaths = append(result.RemovedPaths, file.path)
		}
	}
	// Deactivate the Skill entry before removing the documents it references.
	for i := len(files.skill) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			skillErr = err
			break
		}
		file := files.skill[i]
		if err := removeBundleFile(file, fingerprintCLISkillFile); err != nil {
			skillErr = fmt.Errorf("无法卸载 silverwing-tag Skill 中的 %s。%w", filepath.Base(file.path), err)
			break
		}
		result.RemovedPaths = append(result.RemovedPaths, file.path)
	}
	result.Status, err = s.readCLIBundleStatusAt(locations, entry)
	return result, errors.Join(cliErr, skillErr, err)
}
