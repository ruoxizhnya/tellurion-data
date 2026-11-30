package lake

// 生命周期（D-05：`I-V04.P6` + `I-V21.P6`）。
//
// 三件事，口径分开写，免得后人把「回收」与「归档」混成一件事：
//   - 保留策略**只出清单、不删分区**：`Plan` 回答「按这份策略，哪些分区已经超出窗口/预算」，
//     真正删除需要运维审批后单独执行。本包不提供静默删分区的入口——湖里每个文件都是
//     审计对象，误删无法从 identity 反推回来。
//   - 压缩把同一分区里的多个小文件并成一个，**内容不变**：合并后的行集合与合并前逐行一致，
//     身份用 D-01 冻结的 `contentHash` 口径复算（不引入第二套 hash）；合并结果落盘成功
//     之后才清旧文件，中途失败不会让任何一份内容只剩一半。
//   - 归档是「先复制、后标记」：原分区一个文件都不删，归档副本逐字节校验 + 按副本回读
//     自证通过之后才写 `archived.json` 标记与 `_archive/index.json` 索引；任一步失败都
//     保留原分区并产出一条告警（`Alert`）。
//
// 归档后的身份解析走 `LookupByHash`：分区带归档标记时从归档副本解析，副本损坏即
// `ErrArchiveCorrupt`——**不静默退回原分区**，否则归档腐坏永远发现不了。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// archiveRootName 是归档前缀目录名（湖根下与数据集目录同级）。
	archiveRootName = "_archive"
	// archiveIndexName 是归档索引文件名：content hash → 归档位置，保证归档后仍可按 hash 解析。
	archiveIndexName = "index.json"
	// archiveMarkerName 是分区目录里的「已归档」标记文件名。
	//
	// 它是**新增文件**而不是改 manifest：`Manifest` 的形状由 D-01 冻结，
	// 归档状态属于生命周期元数据，不该混进内容身份里。
	archiveMarkerName = "archived.json"
)

// 生命周期侧的显式失败语义。调用方用 errors.Is 判定，不靠错误文本。
var (
	// ErrPartitionNotFound 表示分区目录不存在或里面没有任何 manifest。
	ErrPartitionNotFound = errors.New("lake: 分区不存在或没有快照")
	// ErrArchiveFailed 表示归档/压缩的执行失败（原分区未被改动）。
	ErrArchiveFailed = errors.New("lake: 归档失败")
	// ErrArchiveCorrupt 表示归档副本与登记的身份不一致（或不可解析）。
	ErrArchiveCorrupt = errors.New("lake: 归档副本与身份不一致")
	// ErrHashNotFound 表示活动分区与归档索引里都没有该内容 hash。
	ErrHashNotFound = errors.New("lake: 湖里没有该内容 hash 的快照")
	// ErrInvalidContentHash 表示查询传入的 hash 不是 sha256 小写 hex。
	ErrInvalidContentHash = errors.New("lake: 内容 hash 形状不合法")
	// ErrInvalidPolicy 表示保留策略两项都为 0（空策略没有语义）。
	ErrInvalidPolicy = errors.New("lake: 保留策略为空")
)

// Alert 是一条生命周期告警：哪个动作、哪个分区、为什么。
//
// 归档/压缩失败时必定随结果返回至少一条——「失败但不告警」等于静默丢数据。
type Alert struct {
	Action    string    `json:"action"`
	Partition Partition `json:"partition"`
	Reason    string    `json:"reason"`
	At        time.Time `json:"at"`
}

// Lifecycle 是湖的生命周期入口（保留计划 / 压缩 / 归档 / 按 hash 解析）。
type Lifecycle struct {
	root string
}

// NewLifecycle 返回 root 下文件湖的生命周期入口。
func NewLifecycle(root string) *Lifecycle { return &Lifecycle{root: root} }

// RetentionPolicy 是保留策略：按天（`KeepDays`）与按大小（`KeepBytes`）可单用也可叠加。
//
// 语义取「或」：命中任一条的分区都进回收清单。
type RetentionPolicy struct {
	// KeepDays > 0 时保留从 now 往前 KeepDays 个自然日内结束的分区，
	// 结束日（`Partition.To`）早于截止日的分区进入回收清单。
	KeepDays int `json:"keep_days"`
	// KeepBytes > 0 时按分区从新到旧累计，预算用尽之后的分区进入回收清单。
	// 单个分区整块放不进剩余预算时**保留该分区**（不拆分区回收），更旧的全部进入清单。
	KeepBytes int64 `json:"keep_bytes"`
}

// ReclaimCandidate 是一个可回收分区（只出清单，不删）。
type ReclaimCandidate struct {
	Partition     Partition `json:"partition"`
	SnapshotCount int       `json:"snapshot_count"`
	DataBytes     int64     `json:"data_bytes"`
	Reason        string    `json:"reason"`
}

// RetentionPlan 是保留策略的评估结果。它不含任何删除动作。
type RetentionPlan struct {
	Policy      RetentionPolicy    `json:"policy"`
	Cutoff      string             `json:"cutoff,omitempty"`
	TotalBytes  int64              `json:"total_bytes"`
	RetainBytes int64              `json:"retain_bytes"`
	Candidates  []ReclaimCandidate `json:"candidates"`
}

// CompactionResult 是一次分区压缩的结果。
type CompactionResult struct {
	Partition   Partition `json:"partition"`
	InputFiles  int       `json:"input_files"`
	InputRows   int64     `json:"input_rows"`
	OutputHash  string    `json:"output_hash"`
	OutputRows  int64     `json:"output_rows"`
	OutputBytes int64     `json:"output_bytes"`
	Skipped     bool      `json:"skipped"`
	Reason      string    `json:"reason,omitempty"`
	Alerts      []Alert   `json:"alerts,omitempty"`
}

// ArchiveRecord 是一次归档的结果。
type ArchiveRecord struct {
	Partition       Partition `json:"partition"`
	ArchiveDir      string    `json:"archive_dir"`
	ContentHashes   []string  `json:"content_hashes"`
	RowCount        int64     `json:"row_count"`
	ArchivedAt      time.Time `json:"archived_at"`
	AlreadyArchived bool      `json:"already_archived"`
	Alerts          []Alert   `json:"alerts,omitempty"`
}

// LookupResult 是按内容 hash 解析出的快照：manifest + 已复算身份的行。
type LookupResult struct {
	Manifest     Manifest `json:"manifest"`
	ManifestPath string   `json:"manifest_path"`
	ArchiveDir   string   `json:"archive_dir,omitempty"`
	Rows         []Row    `json:"-"`
	Archived     bool     `json:"archived"`
}

// archiveMarker 是分区目录里的归档标记。
type archiveMarker struct {
	Partition     Partition `json:"partition"`
	ArchiveDir    string    `json:"archive_dir"`
	ContentHashes []string  `json:"content_hashes"`
	RowCount      int64     `json:"row_count"`
	ArchivedAt    time.Time `json:"archived_at"`
}

// archiveIndex 是 `_archive/index.json`：content hash → 归档位置。
//
// 存在的理由：`LookupByHash` 不能靠扫目录猜——归档后原分区可能被后续运维清掉，
// hash 到位置的映射必须显式落一份，否则「归档不丢身份」只是一句口号。
type archiveIndex struct {
	Entries map[string]archiveIndexEntry `json:"entries"`
}

// archiveIndexEntry 是索引里的一条：hash 在哪个归档目录、属于哪个分区、多少行。
type archiveIndexEntry struct {
	Partition  Partition `json:"partition"`
	ArchiveDir string    `json:"archive_dir"`
	RowCount   int64     `json:"row_count"`
}

// Plan 评估保留策略，返回可回收清单；**不删除任何文件**。
func (l *Lifecycle) Plan(policy RetentionPolicy, now time.Time) (RetentionPlan, error) {
	plan := RetentionPlan{Policy: policy}
	if policy.KeepDays <= 0 && policy.KeepBytes <= 0 {
		return plan, fmt.Errorf("%w: keep_days=%d keep_bytes=%d", ErrInvalidPolicy, policy.KeepDays, policy.KeepBytes)
	}
	usages, err := l.partitions()
	if err != nil {
		return plan, err
	}
	sort.Slice(usages, func(i, j int) bool {
		if usages[i].partition.To != usages[j].partition.To {
			return usages[i].partition.To < usages[j].partition.To
		}
		return usages[i].partition.Dataset < usages[j].partition.Dataset
	})

	reasons := map[Partition]string{}
	if policy.KeepDays > 0 {
		cutoff := now.UTC().AddDate(0, 0, -policy.KeepDays).Format(dateLayout)
		plan.Cutoff = cutoff
		for _, u := range usages {
			if u.partition.To < cutoff {
				reasons[u.partition] = fmt.Sprintf("结束日 %s 早于保留截止日 %s（keep_days=%d）",
					u.partition.To, cutoff, policy.KeepDays)
			}
		}
	}
	for _, u := range usages {
		plan.TotalBytes += u.bytes
	}
	if policy.KeepBytes > 0 {
		remaining := policy.KeepBytes
		budgetSpent := false
		for i := len(usages) - 1; i >= 0; i-- {
			u := usages[i]
			if _, already := reasons[u.partition]; already {
				continue
			}
			if !budgetSpent {
				if u.bytes <= remaining {
					remaining -= u.bytes
					continue
				}
				// 整块放不进剩余预算：保留这一块（不拆分区回收），更旧的全部进清单。
				budgetSpent = true
				continue
			}
			reasons[u.partition] = fmt.Sprintf("字节预算 %d 已用尽（更旧的分区整块回收，本分区 %d 字节）",
				policy.KeepBytes, u.bytes)
		}
	}

	for _, u := range usages {
		reason, ok := reasons[u.partition]
		if !ok {
			plan.RetainBytes += u.bytes
			continue
		}
		plan.Candidates = append(plan.Candidates, ReclaimCandidate{
			Partition:     u.partition,
			SnapshotCount: u.snapshots,
			DataBytes:     u.bytes,
			Reason:        reason,
		})
	}
	return plan, nil
}

// partitionUsage 是一个分区的聚合用量。
type partitionUsage struct {
	partition Partition
	snapshots int
	bytes     int64
}

// partitions 汇总湖根下（不含归档前缀）每个分区的快照数与字节数。
func (l *Lifecycle) partitions() ([]partitionUsage, error) {
	byDir := map[string]*partitionUsage{}
	err := filepath.WalkDir(l.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == archiveRootName && filepath.Dir(path) == l.root {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), manifestSuffix) {
			return nil
		}
		manifest, err := ReadManifest(path)
		if err != nil {
			return err
		}
		dir := filepath.Dir(path)
		usage, ok := byDir[dir]
		if !ok {
			usage = &partitionUsage{partition: manifest.Partition}
			byDir[dir] = usage
		}
		if usage.partition != manifest.Partition {
			return fmt.Errorf("%w: %s 里的 manifest 分区不一致（%+v vs %+v）",
				ErrInvalidManifest, dir, usage.partition, manifest.Partition)
		}
		usage.snapshots++
		usage.bytes += manifest.DataBytes
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("lake: 汇总分区用量失败: %w", err)
	}
	out := make([]partitionUsage, 0, len(byDir))
	for _, usage := range byDir {
		out = append(out, *usage)
	}
	return out, nil
}

// Compact 把同一分区里的多个小文件并成一个文件 + 一份 manifest（内容不变）。
//
// 只有一份快照时返回 `Skipped=true`——合并单文件除了改写字节没有收益，
// 反而会与「同一份内容任何时候写都是同一个 hash」的稳定性主张掺进 noise。
func (l *Lifecycle) Compact(p Partition) (CompactionResult, error) {
	res := CompactionResult{Partition: p}
	manifests, err := l.partitionSnapshots(p)
	if err != nil {
		return res, err
	}
	res.InputFiles = len(manifests)
	if len(manifests) == 1 {
		res.Skipped = true
		res.Reason = "分区只有一个文件，无需合并"
		res.InputRows = manifests[0].RowCount
		res.OutputHash = manifests[0].ContentHash
		res.OutputRows = manifests[0].RowCount
		res.OutputBytes = manifests[0].DataBytes
		return res, nil
	}

	rows := make([]Row, 0)
	for _, manifest := range manifests {
		read, err := ReadHeap(ManifestPath(l.root, p, manifest.ContentHash))
		if err != nil {
			res.Alerts = append(res.Alerts, l.alert("compact", p, err.Error()))
			return res, err
		}
		rows = append(rows, read.Rows...)
		res.InputRows += int64(len(read.Rows))
	}
	sortRows(rows)
	hash, err := contentHash(SchemaVersion, p.Dataset, rows)
	if err != nil {
		res.Alerts = append(res.Alerts, l.alert("compact", p, err.Error()))
		return res, err
	}

	dir := p.Dir(l.root)
	dataPath := filepath.Join(dir, hash+dataSuffix)
	if err := writeParquetFile(dataPath, rows); err != nil {
		res.Alerts = append(res.Alerts, l.alert("compact", p, err.Error()))
		return res, err
	}
	info, err := os.Stat(dataPath)
	if err != nil {
		res.Alerts = append(res.Alerts, l.alert("compact", p, err.Error()))
		return res, fmt.Errorf("lake: 读合并文件大小失败: %w", err)
	}
	merged := Manifest{
		SchemaVersion: SchemaVersion,
		Partition:     p,
		RowCount:      int64(len(rows)),
		ContentHash:   hash,
		VisibleAt:     DefaultVisibleAtRule(),
		DataFile:      hash + dataSuffix,
		DataBytes:     info.Size(),
		Compression:   CompressionSnappy,
		CreatedAt:     time.Now().UTC(),
	}
	if err := writeManifestFile(ManifestPath(l.root, p, hash), merged); err != nil {
		// 没有 manifest 的 Parquet 文件不构成快照，删掉避免留垃圾。
		_ = os.Remove(dataPath)
		res.Alerts = append(res.Alerts, l.alert("compact", p, err.Error()))
		return res, err
	}
	res.OutputHash = hash
	res.OutputRows = int64(len(rows))
	res.OutputBytes = info.Size()

	// 合并结果已可读，再清旧文件：先删 manifest（不让读者指向将被删的数据文件），
	// 再删数据文件。清理失败只留垃圾文件，不会让内容只剩一半。
	var removeErrs []string
	for _, manifest := range manifests {
		if manifest.ContentHash == hash {
			continue
		}
		if err := os.Remove(ManifestPath(l.root, p, manifest.ContentHash)); err != nil && !os.IsNotExist(err) {
			removeErrs = append(removeErrs, err.Error())
		}
	}
	for _, manifest := range manifests {
		if manifest.ContentHash == hash {
			continue
		}
		if err := os.Remove(filepath.Join(dir, manifest.DataFile)); err != nil && !os.IsNotExist(err) {
			removeErrs = append(removeErrs, err.Error())
		}
	}
	if len(removeErrs) > 0 {
		reason := "合并结果已落盘，但旧文件清理失败（不影响按合并结果读取）: " + strings.Join(removeErrs, "；")
		res.Alerts = append(res.Alerts, l.alert("compact", p, reason))
		return res, fmt.Errorf("lake: 压缩已完成但清理旧文件失败: %s", reason)
	}
	return res, nil
}

// Archive 把分区复制到归档前缀并打上「已归档」标记（原分区不动）。
//
// 幂等：已归档的分区再次调用返回 `AlreadyArchived=true` 与 nil 错误——
// 重复执行归档是运维常态（定时任务重跑），不该报错；但归档副本损坏时必须报错。
func (l *Lifecycle) Archive(p Partition) (ArchiveRecord, error) {
	rec := ArchiveRecord{Partition: p}
	markerPath := filepath.Join(p.Dir(l.root), archiveMarkerName)
	if raw, err := os.ReadFile(markerPath); err == nil {
		var marker archiveMarker
		if err := json.Unmarshal(raw, &marker); err != nil {
			rec.Alerts = append(rec.Alerts, l.alert("archive", p, "归档标记不可解析: "+err.Error()))
			return rec, fmt.Errorf("%w: %s 不是合法 JSON: %v", ErrArchiveCorrupt, markerPath, err)
		}
		if err := l.verifyArchive(marker); err != nil {
			rec.Alerts = append(rec.Alerts, l.alert("archive", p, err.Error()))
			return rec, err
		}
		rec.ArchiveDir = marker.ArchiveDir
		rec.ContentHashes = marker.ContentHashes
		rec.RowCount = marker.RowCount
		rec.ArchivedAt = marker.ArchivedAt
		rec.AlreadyArchived = true
		return rec, nil
	} else if !os.IsNotExist(err) {
		return rec, fmt.Errorf("lake: 读归档标记失败: %w", err)
	}

	manifests, err := l.partitionSnapshots(p)
	if err != nil {
		rec.Alerts = append(rec.Alerts, l.alert("archive", p, err.Error()))
		return rec, err
	}
	hashes := make([]string, 0, len(manifests))
	rowCount := map[string]int64{}
	for _, manifest := range manifests {
		hashes = append(hashes, manifest.ContentHash)
		rowCount[manifest.ContentHash] = manifest.RowCount
		rec.RowCount += manifest.RowCount
	}

	archiveDirRel := filepath.Join(archiveRootName, p.Dataset, p.From+"_"+p.To)
	archiveDir := filepath.Join(l.root, archiveDirRel)
	if err := l.stageArchive(p, manifests, archiveDir); err != nil {
		rec.Alerts = append(rec.Alerts, l.alert("archive", p, err.Error()))
		return rec, fmt.Errorf("%w: %v", ErrArchiveFailed, err)
	}

	now := time.Now().UTC()
	marker := archiveMarker{
		Partition:     p,
		ArchiveDir:    archiveDirRel,
		ContentHashes: hashes,
		RowCount:      rec.RowCount,
		ArchivedAt:    now,
	}
	// 先写索引再写标记：索引缺失时按 hash 解析会失败，标记先写则会出现
	// 「已归档但索引里没有」的悬挂态。
	if err := l.writeArchiveIndex(marker, rowCount); err != nil {
		rec.Alerts = append(rec.Alerts, l.alert("archive", p, "写归档索引失败: "+err.Error()))
		return rec, fmt.Errorf("%w: 写归档索引失败: %v", ErrArchiveFailed, err)
	}
	if err := writeJSONFile(markerPath, marker); err != nil {
		rec.Alerts = append(rec.Alerts, l.alert("archive", p, "写归档标记失败: "+err.Error()))
		return rec, fmt.Errorf("%w: 写归档标记失败: %v", ErrArchiveFailed, err)
	}

	rec.ArchiveDir = archiveDirRel
	rec.ContentHashes = hashes
	rec.ArchivedAt = now
	return rec, nil
}

// stageArchive 把分区文件复制到归档目录并自证：逐字节复制 → 按副本回读复算 hash。
//
// 全程不碰原分区的任何文件；失败时清掉本次的临时目录，归档目录最多留一份
// 已通过自证的副本（下次归档会复用它，不会重写）。
func (l *Lifecycle) stageArchive(p Partition, manifests []Manifest, archiveDir string) error {
	tmpDir := archiveDir + ".tmp"
	if err := os.RemoveAll(tmpDir); err != nil {
		return fmt.Errorf("清理临时归档目录失败: %w", err)
	}
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return fmt.Errorf("创建临时归档目录失败: %w", err)
	}
	for _, manifest := range manifests {
		for _, name := range []string{manifest.ContentHash + manifestSuffix, manifest.DataFile} {
			src := filepath.Join(p.Dir(l.root), name)
			dst := filepath.Join(tmpDir, name)
			if err := copyFileVerified(src, dst); err != nil {
				_ = os.RemoveAll(tmpDir)
				return err
			}
		}
	}
	if err := verifyArchiveManifests(tmpDir, manifests); err != nil {
		_ = os.RemoveAll(tmpDir)
		return fmt.Errorf("归档副本自检失败: %w", err)
	}

	if _, err := os.Stat(archiveDir); err == nil {
		// 目录已存在：只有通过自检的副本才复用，否则整块重来。
		if err := verifyArchiveManifests(archiveDir, manifests); err == nil {
			return os.RemoveAll(tmpDir)
		}
		if err := os.RemoveAll(archiveDir); err != nil {
			_ = os.RemoveAll(tmpDir)
			return fmt.Errorf("清理损坏的归档目录失败: %w", err)
		}
	} else if !os.IsNotExist(err) {
		_ = os.RemoveAll(tmpDir)
		return fmt.Errorf("读归档目录状态失败: %w", err)
	}
	if err := os.Rename(tmpDir, archiveDir); err != nil {
		_ = os.RemoveAll(tmpDir)
		return fmt.Errorf("落归档目录失败: %w", err)
	}
	return nil
}

// verifyArchiveManifests 按目录里的副本逐个回读：manifest 自洽 + 行数 + 内容 hash。
func verifyArchiveManifests(dir string, manifests []Manifest) error {
	for _, manifest := range manifests {
		path := filepath.Join(dir, manifest.ContentHash+manifestSuffix)
		copied, err := ReadManifest(path)
		if err != nil {
			return err
		}
		if copied.ContentHash != manifest.ContentHash || copied.DataBytes != manifest.DataBytes ||
			copied.RowCount != manifest.RowCount {
			return fmt.Errorf("%s 的副本身份与原件不一致", path)
		}
		if _, err := ReadHeap(path); err != nil {
			return err
		}
	}
	return nil
}

// verifyArchive 校验一份归档标记指向的副本仍可解析（幂等路径与查询路径共用）。
func (l *Lifecycle) verifyArchive(marker archiveMarker) error {
	if strings.TrimSpace(marker.ArchiveDir) == "" || len(marker.ContentHashes) == 0 {
		return fmt.Errorf("%w: 归档标记缺 archive_dir 或 content_hashes", ErrArchiveCorrupt)
	}
	dir := filepath.Join(l.root, marker.ArchiveDir)
	for _, hash := range marker.ContentHashes {
		path := filepath.Join(dir, hash+manifestSuffix)
		manifest, err := ReadManifest(path)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrArchiveCorrupt, err)
		}
		if manifest.ContentHash != hash {
			return fmt.Errorf("%w: %s 登记的是 %s", ErrArchiveCorrupt, path, manifest.ContentHash)
		}
		if _, err := ReadHeap(path); err != nil {
			return fmt.Errorf("%w: %v", ErrArchiveCorrupt, err)
		}
	}
	return nil
}

// writeArchiveIndex 把本批 hash 合并进 `_archive/index.json`。
func (l *Lifecycle) writeArchiveIndex(marker archiveMarker, rowCount map[string]int64) error {
	path := filepath.Join(l.root, archiveRootName, archiveIndexName)
	index := archiveIndex{Entries: map[string]archiveIndexEntry{}}
	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, &index); err != nil {
			return fmt.Errorf("%s 不是合法 JSON: %w", path, err)
		}
		if index.Entries == nil {
			index.Entries = map[string]archiveIndexEntry{}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	for _, hash := range marker.ContentHashes {
		index.Entries[hash] = archiveIndexEntry{
			Partition:  marker.Partition,
			ArchiveDir: marker.ArchiveDir,
			RowCount:   rowCount[hash],
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeJSONFile(path, index)
}

// LookupByHash 按内容 hash 解析快照：先找活动分区，再查归档索引。
//
// 活动分区带归档标记时**只从归档副本解析**：副本损坏返回 `ErrArchiveCorrupt`，
// 不静默退回原分区——原分区留在原处是为了灾备恢复，不是为了把归档腐坏藏起来。
func (l *Lifecycle) LookupByHash(hash string) (LookupResult, error) {
	if !isContentHash(hash) {
		return LookupResult{}, fmt.Errorf("%w: %q", ErrInvalidContentHash, hash)
	}
	activePath, err := l.findManifest(hash)
	if err != nil {
		return LookupResult{}, err
	}
	if activePath != "" {
		markerRaw, markerErr := os.ReadFile(filepath.Join(filepath.Dir(activePath), archiveMarkerName))
		if markerErr == nil {
			var marker archiveMarker
			if err := json.Unmarshal(markerRaw, &marker); err != nil {
				return LookupResult{}, fmt.Errorf("%w: 归档标记不可解析: %v", ErrArchiveCorrupt, err)
			}
			archivePath := filepath.Join(l.root, marker.ArchiveDir, hash+manifestSuffix)
			read, err := ReadHeap(archivePath)
			if err != nil {
				return LookupResult{}, fmt.Errorf("%w: %v", ErrArchiveCorrupt, err)
			}
			return LookupResult{
				Manifest:     read.Manifest,
				ManifestPath: archivePath,
				ArchiveDir:   marker.ArchiveDir,
				Rows:         read.Rows,
				Archived:     true,
			}, nil
		}
		if !os.IsNotExist(markerErr) {
			return LookupResult{}, fmt.Errorf("lake: 读归档标记失败: %w", markerErr)
		}
		read, err := ReadHeap(activePath)
		if err != nil {
			return LookupResult{}, err
		}
		return LookupResult{Manifest: read.Manifest, ManifestPath: activePath, Rows: read.Rows}, nil
	}

	index, err := l.readArchiveIndex()
	if err != nil {
		if os.IsNotExist(err) {
			return LookupResult{}, fmt.Errorf("%w: %s", ErrHashNotFound, hash)
		}
		return LookupResult{}, err
	}
	entry, ok := index.Entries[hash]
	if !ok {
		return LookupResult{}, fmt.Errorf("%w: %s", ErrHashNotFound, hash)
	}
	archivePath := filepath.Join(l.root, entry.ArchiveDir, hash+manifestSuffix)
	read, err := ReadHeap(archivePath)
	if err != nil {
		return LookupResult{}, fmt.Errorf("%w: %v", ErrArchiveCorrupt, err)
	}
	return LookupResult{
		Manifest:     read.Manifest,
		ManifestPath: archivePath,
		ArchiveDir:   entry.ArchiveDir,
		Rows:         read.Rows,
		Archived:     true,
	}, nil
}

// readArchiveIndex 读归档索引；不存在时返回的错误可被 os.IsNotExist 识别。
func (l *Lifecycle) readArchiveIndex() (archiveIndex, error) {
	path := filepath.Join(l.root, archiveRootName, archiveIndexName)
	raw, err := os.ReadFile(path)
	if err != nil {
		return archiveIndex{}, err
	}
	var index archiveIndex
	if err := json.Unmarshal(raw, &index); err != nil {
		return archiveIndex{}, fmt.Errorf("lake: 归档索引 %s 不是合法 JSON: %w", path, err)
	}
	return index, nil
}

// findManifest 在活动分区里找某 hash 的 manifest；找不到返回空串。
func (l *Lifecycle) findManifest(hash string) (string, error) {
	target := hash + manifestSuffix
	var found string
	err := filepath.WalkDir(l.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == archiveRootName && filepath.Dir(path) == l.root {
				return fs.SkipDir
			}
			return nil
		}
		if d.Name() == target {
			found = path
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("lake: 查找内容 hash 失败: %w", err)
	}
	return found, nil
}

// partitionSnapshots 列出分区目录里的全部 manifest（按 content_hash 排序）。
//
// 同时校验「文件名 == content_hash」与「manifest 分区 == 目录分区」：
// 这两条一破，按 hash 定位与归档索引就会指错东西。
func (l *Lifecycle) partitionSnapshots(p Partition) ([]Manifest, error) {
	dir := p.Dir(l.root)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s", ErrPartitionNotFound, dir)
		}
		return nil, fmt.Errorf("lake: 读分区目录失败: %w", err)
	}
	manifests := make([]Manifest, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, manifestSuffix) {
			continue
		}
		manifest, err := ReadManifest(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		if strings.TrimSuffix(name, manifestSuffix) != manifest.ContentHash {
			return nil, fmt.Errorf("%w: manifest 文件名 %q 与 content_hash %q 不一致",
				ErrInvalidManifest, name, manifest.ContentHash)
		}
		if manifest.Partition != p {
			return nil, fmt.Errorf("%w: %s 的分区 %+v 与目录分区 %+v 不一致",
				ErrInvalidManifest, name, manifest.Partition, p)
		}
		manifests = append(manifests, manifest)
	}
	if len(manifests) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrPartitionNotFound, dir)
	}
	sort.Slice(manifests, func(i, j int) bool { return manifests[i].ContentHash < manifests[j].ContentHash })
	return manifests, nil
}

// alert 造一条告警（At 取当前 UTC 时间，便于与日志对齐）。
func (l *Lifecycle) alert(action string, p Partition, reason string) Alert {
	return Alert{Action: action, Partition: p, Reason: reason, At: time.Now().UTC()}
}

// copyFileVerified 复制文件并校验：字节数 + sha256 都必须与源一致。
func copyFileVerified(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("打开源文件 %s 失败: %w", src, err)
	}
	defer func() { _ = in.Close() }()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("创建目标文件 %s 失败: %w", dst, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return fmt.Errorf("复制 %s → %s 失败: %w", src, dst, err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("关闭目标文件 %s 失败: %w", dst, err)
	}

	srcSum, err := fileSHA256(src)
	if err != nil {
		return err
	}
	dstSum, err := fileSHA256(dst)
	if err != nil {
		return err
	}
	if srcSum != dstSum {
		return fmt.Errorf("复制后字节不一致: %s=%s %s=%s", src, srcSum, dst, dstSum)
	}
	return nil
}

// fileSHA256 返回文件的 sha256 小写 hex。
func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("打开 %s 失败: %w", path, err)
	}
	defer func() { _ = file.Close() }()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return "", fmt.Errorf("读 %s 失败: %w", path, err)
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// writeJSONFile 原子写 JSON：先写 `.tmp` 再改名。
func writeJSONFile(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("lake: JSON 序列化失败: %w", err)
	}
	raw = append(raw, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return fmt.Errorf("lake: 写 %s 失败: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("lake: 落 %s 失败: %w", path, err)
	}
	return nil
}
