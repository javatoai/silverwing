package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/process"
)

const documentsCheckoutMismatch = "本地 Git 元数据与所选仓库目录不一致"

var errDocumentsCheckoutMismatch = errors.New(documentsCheckoutMismatch)

type documentsMetadataReadError struct {
	message string
	cause   error
}

func (e *documentsMetadataReadError) Error() string { return e.message }
func (e *documentsMetadataReadError) Unwrap() error { return e.cause }

type LocalDocumentsCheckout struct {
	Root, RemoteName, URL, Branch string
}

// InspectLocalDocumentsCheckout uses local Git metadata only. It accepts a
// real clone root and never initializes, reconfigures, or contacts the remote.
func (s *MaterialsGitSyncService) InspectLocalDocumentsCheckout(ctx context.Context, path string) (LocalDocumentsCheckout, error) {
	if path == "" || !filepath.IsAbs(path) {
		return LocalDocumentsCheckout{}, errors.New("请选择本地 Git 仓库的根目录")
	}
	root, err := filepath.EvalSymlinks(path)
	if err != nil {
		return LocalDocumentsCheckout{}, err
	}
	root = filepath.Clean(root)
	if filepath.Dir(root) == root {
		return LocalDocumentsCheckout{}, errors.New("请选择本地 Git 仓库的根目录")
	}
	scope := MaterialsGitScope{Root: root}
	local := *s
	local.Git = localDocumentsGitClient(s.Git)
	if err := local.verifyDocumentsCheckoutRoot(ctx, scope); err != nil {
		return LocalDocumentsCheckout{}, err
	}
	name, address, err := local.localDocumentsRemote(ctx, scope)
	if err != nil {
		return LocalDocumentsCheckout{}, err
	}
	branch, err := local.managedRead(ctx, scope, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return LocalDocumentsCheckout{}, errors.New("本地仓库处于分离 HEAD，请先切换到分支")
	}
	if _, err := local.managedRead(ctx, scope, "rev-parse", "--verify", "HEAD^{commit}"); err != nil {
		return LocalDocumentsCheckout{}, errors.New("本地仓库还没有检出的提交")
	}
	return LocalDocumentsCheckout{Root: root, RemoteName: name, URL: address, Branch: strings.TrimSpace(branch.Stdout)}, nil
}

func (s *MaterialsGitSyncService) verifyDocumentsCheckoutRoot(ctx context.Context, scope MaterialsGitScope) error {
	cloned, err := managedRepositoryDirectory(scope.Root)
	if err != nil {
		return err
	}
	if !cloned {
		return errors.New("请选择已克隆的独立 Git 仓库根目录")
	}
	metadata := filepath.Join(scope.Root, ".git")
	for _, item := range []struct{ label, arg, expected string }{
		{"工作区根目录", "--show-toplevel", scope.Root},
		{"Git 元数据目录", "--absolute-git-dir", metadata},
		{"Git 公共目录", "--git-common-dir", metadata},
	} {
		if err := s.verifyDocumentsCheckoutPath(ctx, scope, item.label, item.arg, item.expected); err != nil {
			return err
		}
	}
	return nil
}

func (s *MaterialsGitSyncService) verifyDocumentsCheckoutPath(ctx context.Context, scope MaterialsGitScope, label, arg, expected string) error {
	const attempts = 3
	for attempt := 1; ; attempt++ {
		var value process.Result
		err := s.checkRemoteScope(ctx)
		if err == nil {
			value, err = s.Git.runReadBudget(ctx, scope.Root, 10*time.Second, 64*1024, "rev-parse", "--path-format=absolute", arg)
		}
		if process.IsCleanupFailure(err) {
			return fmt.Errorf("读取%s失败（git rev-parse %s）\n%w", label, arg, err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, ErrMaterialsGitScopeChanged) {
			return err
		}
		if err == nil {
			path := strings.TrimRight(value.Stdout, "\r\n")
			if filepath.IsAbs(path) && !strings.ContainsRune(path, 0) {
				if samePath(path, expected) {
					return nil
				}
				if !strings.ContainsAny(path, "\r\n") {
					return fmt.Errorf("%w（%s，git rev-parse %s）\n预期路径 %s\n实际路径 %s", errDocumentsCheckoutMismatch, label, arg, expected, path)
				}
			}
			err = errors.New("Git 未返回有效的绝对路径")
		}
		if attempt == attempts {
			detail := []rune(err.Error())
			if len(detail) > 1024 {
				detail = append(detail[:1024], '…')
			}
			return &documentsMetadataReadError{
				message: fmt.Sprintf("读取%s失败（git rev-parse %s，已尝试 %d 次）\n%s", label, arg, attempt, string(detail)),
				cause:   err,
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt) * 100 * time.Millisecond):
		}
	}
}

func (s *MaterialsGitSyncService) localDocumentsRemote(ctx context.Context, scope MaterialsGitScope) (string, string, error) {
	remotes, err := s.managedRead(ctx, scope, "remote")
	if err != nil {
		return "", "", err
	}
	name := strings.TrimRight(remotes.Stdout, "\r\n")
	if name == "" || strings.HasPrefix(name, "-") || strings.ContainsAny(name, "\r\n") || domain.ValidateGitRef(&name) != nil {
		return "", "", errors.New("资料仓库必须配置且仅配置一个 Git 远端")
	}
	readURL := func(args ...string) (string, error) {
		result, err := s.managedRead(ctx, scope, append(args, "--", name)...)
		if err != nil {
			return "", err
		}
		address := strings.TrimRight(result.Stdout, "\r\n")
		if address == "" || strings.ContainsAny(address, "\r\n") {
			return "", errors.New("Git 远端必须各配置一个拉取和推送地址")
		}
		return address, nil
	}
	url, err := readURL("remote", "get-url", "--all")
	if err != nil {
		return "", "", err
	}
	pushURL, err := readURL("remote", "get-url", "--push", "--all")
	if err != nil {
		return "", "", err
	}
	if url != pushURL {
		return "", "", errors.New("该远端的拉取和推送地址不同，请先在 Git 中将两者设为同一个地址")
	}
	if filepath.IsAbs(url) {
		url = filepath.Clean(url)
	}
	if err := domain.ValidateLocalDocumentsGitURL(url); err != nil {
		return "", "", err
	}
	return name, url, nil
}

func (s *MaterialsGitSyncService) verifyLocalDocumentsRemote(ctx context.Context, scope MaterialsGitScope) error {
	name, url, err := s.localDocumentsRemote(ctx, scope)
	if err != nil {
		return err
	}
	if scope.RemoteName != name || scope.URL != url {
		return errors.New("本地资料仓库的 Git 远端已变化，请重新选择仓库或恢复原远端")
	}
	return nil
}

// SameDocumentsCheckout also detects path aliases that resolve to the same
// physical directory on the current volume.
func SameDocumentsCheckout(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if samePath(a, b) {
		return true
	}
	left, leftErr := os.Stat(a)
	right, rightErr := os.Stat(b)
	return leftErr == nil && rightErr == nil && os.SameFile(left, right)
}

func localDocumentsGitClient(source *GitClient) *GitClient {
	local := *source
	local.RemoveEnvironment = append(append([]string(nil), local.RemoveEnvironment...),
		"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_SHALLOW_FILE", "GIT_GRAFT_FILE",
		"GIT_CONFIG", "GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS",
	)
	local.Environment = make(map[string]string, len(source.Environment)+1)
	for key, value := range source.Environment {
		local.Environment[key] = value
	}
	local.Environment["GIT_NO_REPLACE_OBJECTS"] = "1"
	return &local
}
