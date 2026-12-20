package application

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"
	"silverwing-go/internal/storage"
)

type ProductionDeliveryStatus struct {
	Pending bool                           `json:"pending"`
	Message string                         `json:"message,omitempty"`
	Tags    []ProductionDeliveryPendingTag `json:"tags,omitempty"`
}

type ProductionDeliveryPendingTag struct {
	BatchID     string   `json:"batchId"`
	ServiceName string   `json:"serviceName"`
	Tag         string   `json:"tag"`
	Reason      string   `json:"reason"`
	Paths       []string `json:"paths,omitempty"`
	ManualOnly  bool     `json:"manualOnly,omitempty"`
	Evidence    string   `json:"evidence,omitempty"`
}

// This journal is separate from the releasable batch history. Clearing a
// release in the production page must not discard unrecorded delivery evidence.
type productionDeliveryJournal struct {
	Schema    int                           `json:"schema"`
	BatchID   string                        `json:"batchId"`
	ProfileID string                        `json:"profileId"`
	Owners    map[string]TaskProgressTarget `json:"owners,omitempty"`
	// Candidates pin the visible identity observed during an incomplete
	// scan. A zero target means the scan did not establish a sole candidate.
	Candidates map[string]TaskProgressTarget `json:"candidates,omitempty"`
	Receipts   []productionDeliveryReceipt   `json:"receipts,omitempty"`
	Checked    map[string]bool               `json:"checked,omitempty"`
}

type productionDeliveryReceipt struct {
	EvidenceKey string                    `json:"evidenceKey"`
	Tag         string                    `json:"tag"`
	Commit      string                    `json:"commit"`
	PushedAt    string                    `json:"pushedAt"`
	Root        string                    `json:"taskRoot"`
	Target      productionDeliveryTarget  `json:"target"`
	Merges      []production.MergedBranch `json:"merges"`
	Reason      string                    `json:"reason"`
	Paths       []string                  `json:"paths,omitempty"`
}

type productionDeliveryTarget struct {
	ServiceID, ServiceName, RepositoryID, Repository string
}

func (target productionDeliveryTarget) identified() bool {
	return target.ServiceID != "" && target.RepositoryID != "" && target.Repository != ""
}

func deliveryTarget(target production.Target) productionDeliveryTarget {
	return productionDeliveryTarget{
		ServiceID: target.ServiceID, ServiceName: target.ServiceName,
		RepositoryID: target.RepositoryID, Repository: target.Repository,
	}
}

func (target productionDeliveryTarget) owns(w domain.ServiceWorkspace, branch string) bool {
	return readyWorkspace(w) && w.Branch == branch &&
		w.GroupServiceID == target.ServiceID && w.RepositoryID == target.RepositoryID &&
		w.RepositoryPath != "" && sameTaskContextPath(w.RepositoryPath, target.Repository)
}

func productionMergeKey(root string, target productionDeliveryTarget, merge production.MergedBranch) string {
	return deliveryID("生产合并归属", root, target.ServiceID, target.RepositoryID, target.Repository,
		merge.Branch, merge.Commit, merge.SourceSHA, merge.At)
}

func (j *productionDeliveryJournal) add(r productionDeliveryReceipt) bool {
	if j.Checked[r.EvidenceKey] || slices.ContainsFunc(j.Receipts, func(old productionDeliveryReceipt) bool { return old.EvidenceKey == r.EvidenceKey }) {
		return false
	}
	j.Receipts = append(j.Receipts, r)
	return true
}

func (j productionDeliveryJournal) status() ProductionDeliveryStatus {
	status := ProductionDeliveryStatus{Pending: len(j.Receipts) > 0}
	if status.Pending {
		status.Message = fmt.Sprintf("%d 个生产 Tag 的任务进展待补记。补记只检查本机记录。", len(j.Receipts))
	}
	for _, r := range j.Receipts {
		tag := ProductionDeliveryPendingTag{
			BatchID: j.BatchID, ServiceName: r.Target.ServiceName, Tag: r.Tag, Reason: r.Reason, Paths: r.Paths,
			ManualOnly: j.requiresManualOwnership(r),
		}
		if tag.ManualOnly {
			tag.Reason = productionDeliveryManualReason(r)
			tag.Evidence = r.manualEvidence()
		}
		status.Tags = append(status.Tags, tag)
	}
	return status
}

func (a *App) productionDeliveryPath(batchID string) string {
	return filepath.Join(a.Paths.Home, "production-delivery", fmt.Sprintf("%x.json", sha256.Sum256([]byte(batchID))))
}

func (a *App) loadProductionDelivery(batchID string) (productionDeliveryJournal, error) {
	j := productionDeliveryJournal{
		Schema: 1, BatchID: batchID, ProfileID: a.Paths.ProfileID,
		Owners: make(map[string]TaskProgressTarget), Candidates: make(map[string]TaskProgressTarget), Checked: make(map[string]bool),
	}
	path := a.productionDeliveryPath(batchID)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return j, nil
	}
	if err != nil {
		return j, err
	}
	if !info.Mode().IsRegular() {
		return j, errors.New("生产交付补记记录不是普通文件")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return j, err
	}
	var saved productionDeliveryJournal
	if err := json.Unmarshal(data, &saved); err != nil {
		return j, fmt.Errorf("无法读取生产交付补记记录：%w", err)
	}
	if saved.Schema != 1 || saved.BatchID != batchID || saved.ProfileID != a.Paths.ProfileID {
		return j, errors.New("生产交付补记记录所属批次或数据目录已变化")
	}
	if saved.Owners == nil {
		saved.Owners = j.Owners
	}
	if saved.Candidates == nil {
		saved.Candidates = j.Candidates
	}
	if saved.Checked == nil {
		saved.Checked = j.Checked
	}
	for _, receipt := range saved.Receipts {
		if receipt.EvidenceKey == "" || receipt.Tag == "" || receipt.Commit == "" || receipt.PushedAt == "" || len(receipt.Merges) == 0 {
			return j, errors.New("生产交付补记记录没有完整的推送信息")
		}
	}
	return saved, nil
}

func (a *App) saveProductionDelivery(j productionDeliveryJournal) error {
	path := a.productionDeliveryPath(j.BatchID)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("生产交付补记目录不是普通目录")
	}
	data, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	return storage.WriteFileAtomic(path, append(data, '\n'), 0o600)
}

func (a *App) withProductionDelivery(ctx context.Context, batchID string, fn func(*productionDeliveryJournal) error) error {
	lockPath := filepath.Join(a.Paths.Locks, fmt.Sprintf("production-delivery-%x.lock", sha256.Sum256([]byte(batchID))))
	var release func()
	if err := waitForTaskLock(ctx, func() error {
		var err error
		release, err = storage.AcquireLock(lockPath)
		return err
	}); err != nil {
		return err
	}
	defer release()
	j, err := a.loadProductionDelivery(batchID)
	if err != nil {
		return err
	}
	return fn(&j)
}

func (a *App) deliveryRoot(target production.Target) string {
	parent := filepath.Dir(target.WorktreeRoot)
	if a.Paths.ProfileID != "" && filepath.IsAbs(target.WorktreeRoot) &&
		filepath.Base(target.WorktreeRoot) == "production-worktrees" && filepath.Base(parent) == "silverwing-"+a.Paths.ProfileID {
		return filepath.Dir(parent)
	}
	return ""
}

func productionDeliveryManualReason(r productionDeliveryReceipt) string {
	switch {
	case r.Root == "":
		return "旧回执缺少原任务根目录，需对照原仓库和任务历史人工核实"
	case !r.Target.identified():
		return "旧回执缺少原服务或仓库身份，需对照原仓库和任务历史人工核实"
	default:
		return "合入分支缺少可核实的原任务归属，需对照原仓库和任务历史人工核实"
	}
}

// A user may need to identify the original task after clearing the batch.
// Show only local evidence, without exposing remote URLs or credentials.
func (r productionDeliveryReceipt) manualEvidence() string {
	lines := []string{"Tag 提交 " + r.Commit}
	if filepath.IsAbs(r.Target.Repository) {
		lines = append(lines, "本地仓库 "+r.Target.Repository)
	} else if r.Target.RepositoryID != "" {
		lines = append(lines, "仓库编号 "+r.Target.RepositoryID)
	}
	for _, merge := range r.Merges {
		lines = append(lines, "合入 "+merge.Branch+" · "+merge.Commit)
	}
	return strings.Join(lines, "\n")
}

func (j productionDeliveryJournal) requiresManualOwnership(r productionDeliveryReceipt) bool {
	if r.Root == "" || !r.Target.identified() {
		return true
	}
	for _, merge := range r.Merges {
		key := productionMergeKey(r.Root, r.Target, merge)
		if _, found := j.Owners[key]; found || j.Candidates[key].TaskID != "" {
			return false
		}
	}
	return true
}

func productionReceipt(b production.Batch, tag production.Tag, root string) (productionDeliveryReceipt, bool) {
	r := productionDeliveryReceipt{
		Tag: tag.Name, Commit: tag.Commit, PushedAt: tag.PushedAt, Root: root, Target: deliveryTarget(b.Target),
		Reason: "已确认 Tag 推送，等待核对任务归属",
	}
	if b.ID == "" || tag.Name == "" || tag.Commit == "" || tag.PushedAt == "" {
		return r, false
	}
	pushed, pushErr := domain.ParseSilverWingTime(tag.PushedAt)
	for _, m := range b.Branches {
		if m.Branch == "" || m.Commit == "" {
			continue
		}
		merged, mergeErr := domain.ParseSilverWingTime(m.At)
		if mergeErr == nil && pushErr == nil && merged.After(pushed) {
			continue
		}
		r.Merges = append(r.Merges, m)
	}
	// Reconciliation keeps only the unfinished merges. Preserve the full
	// confirmed history in the lookup key, even after some branches complete.
	keys := []string{r.Tag, r.Commit, r.PushedAt, r.Target.ServiceID, r.Target.RepositoryID, r.Target.Repository}
	for _, merge := range r.Merges {
		keys = append(keys, merge.Branch, merge.Commit, merge.SourceSHA, merge.At)
	}
	r.EvidenceKey = deliveryID("生产 Tag 回执", keys...)
	return r, len(r.Merges) > 0
}

func deliveryScanPaths(scan storage.ManifestScanResult) []string {
	var paths []string
	for path := range scan.Failures {
		paths = append(paths, path)
	}
	paths = append(paths, scan.UnsupportedPaths...)
	slices.Sort(paths)
	return slices.Compact(paths)
}

// Scan accepts a missing root as an empty task list for normal startup.
// Attribution needs to tell an unreadable or replaced root from a genuine
// complete scan with no matching owner.
func (a *App) scanProductionDeliveryTasks(root string) (storage.ManifestScanResult, error) {
	info, err := os.Stat(root)
	if err != nil {
		return storage.ManifestScanResult{}, err
	}
	if !info.IsDir() {
		return storage.ManifestScanResult{}, errors.New("任务根目录不是目录")
	}
	scan, err := a.Manifests.Scan(root)
	if err != nil {
		return scan, err
	}
	current, err := os.Stat(root)
	if err != nil {
		return scan, err
	}
	if !os.SameFile(info, current) {
		return scan, errors.New("扫描期间任务根目录已变化")
	}
	return scan, nil
}

func productionDeliveryOwners(entries []storage.ManifestEntry, target productionDeliveryTarget, branch string) []TaskProgressTarget {
	var owners []TaskProgressTarget
	for _, entry := range entries {
		if entry.Manifest.LifecycleStatus == domain.TaskArchived {
			continue
		}
		if slices.ContainsFunc(entry.Manifest.Services, func(w domain.ServiceWorkspace) bool { return target.owns(w, branch) }) {
			owners = append(owners, TaskProgressTarget{
				TaskID: entry.Manifest.TaskDirectoryName, Path: entry.Path,
				CreatedAt: entry.Manifest.CreatedAt, Requirement: entry.Manifest.RequirementLink,
			})
		}
	}
	return owners
}

// Capture assignment evidence at merge confirmation. Only a complete scan
// establishes a unique owner. A partial scan can pin a visible candidate
// for later verification, but cannot assign the merge to a task.
func (a *App) rememberProductionMerge(ctx context.Context, b production.Batch, merge production.MergedBranch) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := a.captureProductionMergeOwner(ctx, b, merge); err != nil {
		slog.Warn("功能分支已合入，未能保存任务归属", "batch", b.ID, "error", err)
	}
}

func (a *App) captureProductionMergeOwner(ctx context.Context, b production.Batch, merge production.MergedBranch) error {
	cfg, err := a.cliTaskConfig(ctx)
	if err != nil {
		return err
	}
	root := value(cfg.TaskRoot)
	keyRoot := root
	if expected := a.deliveryRoot(b.Target); expected != "" {
		if !sameTaskContextPath(root, expected) {
			return errors.New("生产批次和当前任务根目录不一致")
		}
		keyRoot = expected
	}
	scan, err := a.scanProductionDeliveryTasks(root)
	if err != nil {
		return err
	}
	complete := len(scan.Failures) == 0 && len(scan.UnsupportedPaths) == 0
	target := deliveryTarget(b.Target)
	owners := productionDeliveryOwners(scan.Current, target, merge.Branch)
	merged, err := domain.ParseSilverWingTime(merge.At)
	if err != nil {
		return err
	}
	var candidate TaskProgressTarget
	if len(owners) == 1 {
		created, err := domain.ParseSilverWingTime(owners[0].CreatedAt)
		if err == nil && !created.After(merged) {
			candidate = owners[0]
		}
	}
	return a.withProductionDelivery(ctx, b.ID, func(j *productionDeliveryJournal) error {
		key := productionMergeKey(keyRoot, target, merge)
		if _, exists := j.Owners[key]; exists {
			return nil
		}
		if _, exists := j.Candidates[key]; exists {
			return nil
		}
		if complete && (candidate.TaskID != "" || len(owners) == 0) {
			// A zero owner with a complete scan records an explicitly
			// unassigned merge, for example from work outside Silverwing.
			j.Owners[key] = candidate
		} else {
			j.Candidates[key] = candidate
		}
		return a.saveProductionDelivery(*j)
	})
}

// The caller has already saved the successful push. Persist a pending receipt
// before inspecting tasks so retries can continue with the original merges.
func (a *App) rememberProduction(ctx context.Context, b production.Batch) {
	if len(b.Tags) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	root := a.deliveryRoot(b.Target)
	if root == "" {
		cfg, _ := a.cliTaskConfig(ctx)
		root = value(cfg.TaskRoot)
	}
	r, ok := productionReceipt(b, b.Tags[len(b.Tags)-1], root)
	if !ok {
		return
	}
	if err := a.withProductionDelivery(ctx, b.ID, func(j *productionDeliveryJournal) error {
		if j.add(r) {
			if err := a.saveProductionDelivery(*j); err != nil {
				return err
			}
		}
		return a.reconcileProductionReceipts(ctx, j)
	}); err != nil {
		slog.Warn("生产 Tag 已推送，任务进展补记尚未完成", "batch", b.ID, "tag", r.Tag, "error", err)
	}
}

func productionDeliveryMergeOwner(j *productionDeliveryJournal, r productionDeliveryReceipt, merge production.MergedBranch,
	scan storage.ManifestScanResult, failedPaths []string) (owner TaskProgressTarget, reason string, paths []string) {
	merged, err := domain.ParseSilverWingTime(merge.At)
	if err != nil {
		return owner, "无法核对功能分支的合入时间", nil
	}
	pushed, err := domain.ParseSilverWingTime(r.PushedAt)
	if err != nil || merged.After(pushed) {
		return owner, "无法核对功能分支与原 Tag 的先后顺序", nil
	}
	key := productionMergeKey(r.Root, r.Target, merge)
	original, confirmed := j.Owners[key]
	if confirmed && original.TaskID == "" {
		return owner, "", nil
	}
	candidate := j.Candidates[key]
	if !confirmed && candidate.TaskID == "" {
		return owner, fmt.Sprintf("分支 %s 缺少合入时的任务归属证据，请对照原仓库和任务历史人工核实", merge.Branch), nil
	}
	owners := productionDeliveryOwners(scan.Current, r.Target, merge.Branch)
	if len(owners) > 1 {
		paths := make([]string, 0, len(owners))
		for _, t := range owners {
			paths = append(paths, t.Path)
		}
		return owner, fmt.Sprintf("分支 %s 归属多个活跃任务", merge.Branch), paths
	}
	if confirmed {
		if len(owners) != 1 || !sameProductionDeliveryOwner(original, owners[0]) {
			return owner, "原任务的分支归属已变化或不可读，请核实该任务", []string{original.Path}
		}
		return original, "", nil
	}
	if len(failedPaths) > 0 {
		return owner, "任务清单读取不完整，无法确认功能分支唯一归属", failedPaths
	}
	if len(owners) != 1 || !sameProductionDeliveryOwner(candidate, owners[0]) {
		return owner, "当前归属与合入时识别的任务不符，请核实原任务和分支", []string{candidate.Path}
	}
	return candidate, "", nil
}

func sameProductionDeliveryOwner(left, right TaskProgressTarget) bool {
	return left.TaskID == right.TaskID && left.CreatedAt == right.CreatedAt && left.Requirement == right.Requirement &&
		sameTaskContextPath(left.Path, right.Path)
}

func (a *App) saveProductionDeliveryFact(ctx context.Context, batchID string, owner TaskProgressTarget, r productionDeliveryReceipt, branch string) error {
	return a.withCommandTask(ctx, TaskLocation{TaskID: owner.TaskID}, func(t commandTask) error {
		if !sameTaskContextPath(t.Path, owner.Path) || t.Manifest.CreatedAt != owner.CreatedAt ||
			t.Manifest.RequirementLink != owner.Requirement || !sameTaskContextPath(value(t.config.TaskRoot), r.Root) ||
			!slices.ContainsFunc(t.Manifest.Services, func(w domain.ServiceWorkspace) bool { return r.Target.owns(w, branch) }) {
			return errors.New("原任务或工作区已变化")
		}
		text := fmt.Sprintf("%s · %s 已推送 · 提交 %s", r.Target.ServiceName, r.Tag, r.Commit)
		fact := deliveryFact("生产 Tag", text, batchID, r.Tag, r.Commit)
		_, err := t.progress(ctx, TaskProgressRequest{Change: &fact})
		return err
	})
}

func (a *App) reconcileProductionReceipts(ctx context.Context, j *productionDeliveryJournal) error {
	if len(j.Receipts) == 0 {
		return nil
	}
	cfg, err := a.cliTaskConfig(ctx)
	if err != nil {
		for i := range j.Receipts {
			j.Receipts[i].Reason = "无法读取任务根目录配置或任务根目录迁移未结束"
			j.Receipts[i].Paths = nil
		}
		return a.saveProductionDelivery(*j)
	}
	root := value(cfg.TaskRoot)
	scan, err := a.scanProductionDeliveryTasks(root)
	failed := deliveryScanPaths(scan)
	pending := make([]productionDeliveryReceipt, 0, len(j.Receipts))
	for _, r := range j.Receipts {
		switch {
		case r.Root == "":
			r.Reason = productionDeliveryManualReason(r)
		case !r.Target.identified():
			r.Reason = productionDeliveryManualReason(r)
		case !sameTaskContextPath(root, r.Root):
			r.Reason, r.Paths = "原任务根目录与当前配置不同", []string{r.Root}
		case err != nil:
			r.Reason, r.Paths = "无法读取原任务根目录", []string{r.Root}
		default:
			var remaining []production.MergedBranch
			var reasons, paths []string
			for _, merge := range r.Merges {
				owner, reason, badPaths := productionDeliveryMergeOwner(j, r, merge, scan, failed)
				if reason == "" && owner.TaskID != "" {
					if err := a.saveProductionDeliveryFact(ctx, j.BatchID, owner, r, merge.Branch); err != nil {
						reason, badPaths = "任务进展不可写或原工作区已变化", []string{owner.Path}
						slog.Warn("未能补记生产交付", "task", owner.TaskID, "batch", j.BatchID, "tag", r.Tag, "error", err)
					}
				}
				if reason != "" {
					remaining = append(remaining, merge)
					paths = append(paths, badPaths...)
					if !slices.Contains(reasons, reason) {
						reasons = append(reasons, reason)
					}
				}
			}
			if len(remaining) == 0 {
				j.Checked[r.EvidenceKey] = true
				continue
			}
			slices.Sort(paths)
			r.Merges, r.Reason, r.Paths = remaining, strings.Join(reasons, "。"), slices.Compact(paths)
		}
		pending = append(pending, r)
	}
	j.Receipts = pending
	return a.saveProductionDelivery(*j)
}

func (a *App) checkProductionDeliveryScope(expectedHome, batchID string) error {
	if expectedHome != a.Paths.Home || batchID == "" || strings.TrimSpace(batchID) != batchID || len(batchID) > 128 {
		return errors.New("生产交付所属数据目录或批次已变化")
	}
	return nil
}

// Older batches and a crash between saving the push and saving a pending
// receipt can use the already confirmed local history. No remote read or
// mutation is necessary. The saved push time bounds the merged branch list.
func (a *App) addSavedProductionReceipts(j *productionDeliveryJournal) error {
	b, err := production.New(a.Paths, nil, nil, nil).Store.Load(j.BatchID)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, r := range a.productionReceipts(b) {
		j.add(r)
	}
	return nil
}

func (a *App) productionReceipts(b production.Batch) []productionDeliveryReceipt {
	var receipts []productionDeliveryReceipt
	root := a.deliveryRoot(b.Target)
	for _, tag := range b.Tags {
		if r, ok := productionReceipt(b, tag, root); ok {
			receipts = append(receipts, r)
		}
	}
	return receipts
}

// The batch is already locked and confirmed for deletion. Preserve its
// receipts without scanning tasks or resolving any platform credentials.
// Reconciliation reads the batch file atomically, never taking its lock
// while holding the delivery journal lock.
func (a *App) preserveProductionReceipts(ctx context.Context, b production.Batch) error {
	receipts := a.productionReceipts(b)
	if len(receipts) == 0 {
		return nil
	}
	return a.withProductionDelivery(ctx, b.ID, func(j *productionDeliveryJournal) error {
		changed := false
		for _, r := range receipts {
			changed = j.add(r) || changed
		}
		if !changed {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return a.saveProductionDelivery(*j)
	})
}

func (a *App) ProductionDeliveryPending(ctx context.Context, expectedHome, batchID string) (ProductionDeliveryStatus, error) {
	if expectedHome == a.Paths.Home && batchID == "" {
		return a.pendingProductionDeliveries(ctx)
	}
	if err := a.checkProductionDeliveryScope(expectedHome, batchID); err != nil {
		return ProductionDeliveryStatus{}, err
	}
	if err := ctx.Err(); err != nil {
		return ProductionDeliveryStatus{}, err
	}
	j, err := a.loadProductionDelivery(batchID)
	if err != nil {
		return ProductionDeliveryStatus{}, err
	}
	if err := a.addSavedProductionReceipts(&j); err != nil && len(j.Receipts) == 0 {
		return ProductionDeliveryStatus{}, err
	}
	return j.status(), nil
}

// The aggregate is limited to persisted pending receipts, so it also exposes
// receipts from batches the user cleared while keeping ordinary history reads
// cheap. An unreadable receipt cannot hide the other pending batches.
func (a *App) pendingProductionDeliveries(ctx context.Context) (ProductionDeliveryStatus, error) {
	var status ProductionDeliveryStatus
	if err := ctx.Err(); err != nil {
		return status, err
	}
	dir := filepath.Join(a.Paths.Home, "production-delivery")
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return status, nil
	}
	if err != nil {
		return status, err
	}
	if !info.IsDir() {
		return status, errors.New("生产交付补记目录不是普通目录")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return status, err
	}
	unreadable := 0
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return status, err
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(path)
		var j productionDeliveryJournal
		if err != nil || json.Unmarshal(data, &j) != nil || j.Schema != 1 || j.BatchID == "" ||
			a.productionDeliveryPath(j.BatchID) != path || j.ProfileID != a.Paths.ProfileID {
			unreadable++
			continue
		}
		status.Tags = append(status.Tags, j.status().Tags...)
	}
	slices.SortFunc(status.Tags, func(left, right ProductionDeliveryPendingTag) int {
		return cmp.Or(cmp.Compare(left.ServiceName, right.ServiceName), cmp.Compare(left.BatchID, right.BatchID), cmp.Compare(left.Tag, right.Tag))
	})
	status.Pending = len(status.Tags) > 0
	if status.Pending {
		status.Message = fmt.Sprintf("%d 个生产 Tag 的任务进展待补记", len(status.Tags))
	}
	if unreadable > 0 {
		if status.Message != "" {
			status.Message += "。"
		}
		status.Message += fmt.Sprintf("%d 份本地补记记录无法读取", unreadable)
	}
	return status, nil
}

func (a *App) ReconcileProductionDelivery(ctx context.Context, expectedHome, batchID string) (status ProductionDeliveryStatus, err error) {
	if err := a.checkProductionDeliveryScope(expectedHome, batchID); err != nil {
		return status, err
	}
	err = a.withProductionDelivery(ctx, batchID, func(j *productionDeliveryJournal) error {
		if err := a.addSavedProductionReceipts(j); err != nil {
			if len(j.Receipts) == 0 {
				return err
			}
			slog.Warn("生产批次历史无法读取，继续核对已保存的交付回执", "batch", batchID, "error", err)
		}
		if len(j.Receipts) == 0 {
			status.Message = "该批次没有待补记的生产 Tag"
			return nil
		}
		if err := a.saveProductionDelivery(*j); err != nil {
			return err
		}
		if err := a.reconcileProductionReceipts(ctx, j); err != nil {
			return err
		}
		status = j.status()
		if !status.Pending {
			status.Message = "已完成本批次生产 Tag 的任务进展核对"
		}
		return nil
	})
	return status, err
}
