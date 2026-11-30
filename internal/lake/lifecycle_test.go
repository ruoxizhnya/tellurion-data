package lake

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

// loadGroupedFixture 把真实夹具按标的奇偶拆成两组，并裁到**两组共有的交易日窗口**。
//
// 两组都覆盖同一批交易日的首末两天，因此 `partitionOf` 落到同一个分区目录，
// 才能构造出「同一分区里有多个小文件」这个压缩/归档的真实场景。
func loadGroupedFixture(t *testing.T) (left, right []Row) {
	t.Helper()
	rows := loadRealRows(t, 20000)
	bySymbol := map[string][]Row{}
	for _, row := range rows {
		bySymbol[row.Symbol] = append(bySymbol[row.Symbol], row)
	}
	symbols := make([]string, 0, len(bySymbol))
	for symbol := range bySymbol {
		symbols = append(symbols, symbol)
	}
	sort.Strings(symbols)
	if len(symbols) < 4 {
		t.Fatalf("夹具标的太少，拆不成两组: %d", len(symbols))
	}
	for i, symbol := range symbols {
		if i%2 == 0 {
			left = append(left, bySymbol[symbol]...)
			continue
		}
		right = append(right, bySymbol[symbol]...)
	}

	datesOf := func(group []Row) map[string]bool {
		out := map[string]bool{}
		for _, row := range group {
			out[row.TradeDate] = true
		}
		return out
	}
	rightDates := datesOf(right)
	common := map[string]bool{}
	for date := range datesOf(left) {
		if rightDates[date] {
			common[date] = true
		}
	}
	if len(common) < 3 {
		t.Fatalf("两组共同交易日太少，构造不出同一分区: %d", len(common))
	}
	keep := func(group []Row) []Row {
		out := make([]Row, 0, len(group))
		for _, row := range group {
			if common[row.TradeDate] {
				out = append(out, row)
			}
		}
		return out
	}
	left, right = keep(left), keep(right)
	if len(left) == 0 || len(right) == 0 {
		t.Fatalf("分组后有空组: left=%d right=%d", len(left), len(right))
	}
	return left, right
}

// writeSnapshots 把若干组行写进同一个湖根，返回各自的 manifest。
func writeSnapshots(t *testing.T, root string, groups ...[]Row) []Manifest {
	t.Helper()
	manifests := make([]Manifest, 0, len(groups))
	for i, group := range groups {
		manifest, err := NewWriter(root).Write(Snapshot{
			SchemaVersion: SchemaVersion,
			Dataset:       realDataset,
			Rows:          group,
		})
		if err != nil {
			t.Fatalf("写第 %d 份快照失败: %v", i, err)
		}
		manifests = append(manifests, manifest)
	}
	return manifests
}

// writePartitionPair 在同一分区写两份快照，返回分区与两份 manifest。
func writePartitionPair(t *testing.T) (string, Partition, []Manifest) {
	t.Helper()
	left, right := loadGroupedFixture(t)
	root := t.TempDir()
	manifests := writeSnapshots(t, root, left, right)
	if manifests[0].Partition != manifests[1].Partition {
		t.Fatalf("两份快照落到了不同分区，夹具构造失效: %+v vs %+v",
			manifests[0].Partition, manifests[1].Partition)
	}
	return root, manifests[0].Partition, manifests
}

// readAll 读出某 hash 的行（用于「前后同内容」的比对基线）。
func readAll(t *testing.T, root string, partition Partition, contentHash string) []Row {
	t.Helper()
	read, err := ReadHeap(ManifestPath(root, partition, contentHash))
	if err != nil {
		t.Fatalf("读快照 %s 失败: %v", contentHash, err)
	}
	return read.Rows
}

// snapshotDirFiles 返回分区目录里的文件名（排序）。
func snapshotDirFiles(t *testing.T, root string, partition Partition) []string {
	t.Helper()
	entries, err := os.ReadDir(partition.Dir(root))
	if err != nil {
		t.Fatalf("读分区目录失败: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	return names
}

// walkFiles 返回 root 下全部文件路径（排序），用于「没有多删/少删」的计数。
func walkFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		out = append(out, path)
		return nil
	})
	if err != nil {
		t.Fatalf("遍历 %s 失败: %v", root, err)
	}
	sort.Strings(out)
	return out
}

// TestLifecycle 是 `I-V04.P6` 的具名用例：压缩不改内容、归档标记与幂等、归档失败保留原分区、
// 保留策略只出清单不删。
func TestLifecycle(t *testing.T) {
	t.Run("压缩前后行数与内容hash不变", func(t *testing.T) {
		root, partition, manifests := writePartitionPair(t)
		life := NewLifecycle(root)

		union := make([]Row, 0)
		var inputRows int64
		for _, manifest := range manifests {
			rows := readAll(t, root, partition, manifest.ContentHash)
			union = append(union, rows...)
			inputRows += int64(len(rows))
		}
		union = sortedCopy(union)
		unionHash, err := contentHash(SchemaVersion, partition.Dataset, union)
		if err != nil {
			t.Fatalf("复算合并内容 hash 失败: %v", err)
		}

		result, err := life.Compact(partition)
		if err != nil {
			t.Fatalf("压缩失败: %v", err)
		}
		if result.Skipped {
			t.Fatalf("两个文件的分区不该跳过压缩: %+v", result)
		}
		if result.InputFiles != len(manifests) {
			t.Fatalf("输入文件数不符: got=%d want=%d", result.InputFiles, len(manifests))
		}
		if result.InputRows != inputRows || result.OutputRows != int64(len(union)) {
			t.Fatalf("行数变了: input=%d output=%d union=%d", result.InputRows, result.OutputRows, len(union))
		}
		if result.OutputHash != unionHash {
			t.Fatalf("合并后内容 hash 变了: got=%s want=%s", result.OutputHash, unionHash)
		}
		merged := readAll(t, root, partition, result.OutputHash)
		assertRowsIdentical(t, union, merged)

		names := snapshotDirFiles(t, root, partition)
		if len(names) != 2 {
			t.Fatalf("压缩后分区目录应只剩 1 个数据文件 + 1 个 manifest，实际 %v", names)
		}
		t.Logf("I-V04.P6 压缩：input_files=%d input_rows=%d output_rows=%d output_hash=%s output_bytes=%d",
			result.InputFiles, result.InputRows, result.OutputRows, result.OutputHash, result.OutputBytes)

		// 幂等：再压缩一次应跳过，而不是又合并一遍。
		again, err := life.Compact(partition)
		if err != nil {
			t.Fatalf("重复压缩失败: %v", err)
		}
		if !again.Skipped || again.OutputHash != result.OutputHash {
			t.Fatalf("重复压缩没有跳过: %+v", again)
		}
	})

	t.Run("归档标记与幂等", func(t *testing.T) {
		root, partition, manifests := writePartitionPair(t)
		life := NewLifecycle(root)

		record, err := life.Archive(partition)
		if err != nil {
			t.Fatalf("归档失败: %v", err)
		}
		if record.AlreadyArchived || len(record.ContentHashes) != len(manifests) {
			t.Fatalf("首次归档记录不符: %+v", record)
		}
		t.Logf("I-V21.P6 归档：partition=%s/%s_%s snapshots=%d rows=%d archive_dir=%s",
			partition.Dataset, partition.From, partition.To, len(record.ContentHashes), record.RowCount, record.ArchiveDir)
		for _, manifest := range manifests {
			t.Logf("  快照 hash=%s rows=%d bytes=%d", manifest.ContentHash, manifest.RowCount, manifest.DataBytes)
		}

		markerPath := filepath.Join(partition.Dir(root), archiveMarkerName)
		raw, err := os.ReadFile(markerPath)
		if err != nil {
			t.Fatalf("归档后没有标记文件: %v", err)
		}
		var marker archiveMarker
		if err := json.Unmarshal(raw, &marker); err != nil {
			t.Fatalf("归档标记不是合法 JSON: %v", err)
		}
		if marker.Partition != partition || marker.ArchiveDir != record.ArchiveDir {
			t.Fatalf("归档标记内容不符: %+v", marker)
		}
		if len(marker.ContentHashes) != len(manifests) {
			t.Fatalf("归档标记没有保留全部 hash 索引: %v", marker.ContentHashes)
		}

		// 原分区一个文件都没少：数据文件与 manifest 都还在，且字节数不变。
		for _, manifest := range manifests {
			info, err := os.Stat(dataPathOf(root, manifest))
			if err != nil {
				t.Fatalf("归档后原数据文件丢了: %v", err)
			}
			if info.Size() != manifest.DataBytes {
				t.Fatalf("归档后原数据文件字节数变了: got=%d want=%d", info.Size(), manifest.DataBytes)
			}
			if _, err := os.Stat(ManifestPath(root, partition, manifest.ContentHash)); err != nil {
				t.Fatalf("归档后原 manifest 丢了: %v", err)
			}
		}

		// 归档副本逐字节一致。
		for _, manifest := range manifests {
			for _, name := range []string{manifest.ContentHash + manifestSuffix, manifest.DataFile} {
				srcSum, err := fileSHA256(filepath.Join(partition.Dir(root), name))
				if err != nil {
					t.Fatalf("算原件 hash 失败: %v", err)
				}
				dstSum, err := fileSHA256(filepath.Join(root, record.ArchiveDir, name))
				if err != nil {
					t.Fatalf("算归档副本 hash 失败: %v", err)
				}
				if srcSum != dstSum {
					t.Fatalf("%s 归档副本与原件不一致", name)
				}
			}
		}

		// 幂等：重复归档返回「已归档」而不是报错，且不再新增任何文件。
		filesBeforeRepeat := walkFiles(t, root)
		again, err := life.Archive(partition)
		if err != nil {
			t.Fatalf("重复归档报错了: %v", err)
		}
		if !again.AlreadyArchived {
			t.Fatalf("重复归档没有标记 already_archived: %+v", again)
		}
		if again.ArchivedAt != record.ArchivedAt {
			t.Fatalf("重复归档改写了归档时间: got=%s want=%s", again.ArchivedAt, record.ArchivedAt)
		}
		if filesAfterRepeat := walkFiles(t, root); len(filesAfterRepeat) != len(filesBeforeRepeat) {
			t.Fatalf("重复归档又写了文件: before=%d after=%d", len(filesBeforeRepeat), len(filesAfterRepeat))
		}
	})

	t.Run("归档失败保留原分区并告警", func(t *testing.T) {
		root, partition, manifests := writePartitionPair(t)
		life := NewLifecycle(root)

		// 用同名文件占住归档前缀，让归档目录建不出来（模拟落盘失败）。
		blocker := filepath.Join(root, archiveRootName)
		if err := os.WriteFile(blocker, []byte("blocked"), 0o644); err != nil {
			t.Fatalf("占位归档前缀失败: %v", err)
		}
		before := walkFiles(t, root)

		record, err := life.Archive(partition)
		if !errors.Is(err, ErrArchiveFailed) {
			t.Fatalf("归档失败没有返回 ErrArchiveFailed: %v", err)
		}
		if len(record.Alerts) == 0 {
			t.Fatal("归档失败没有产出告警")
		}
		if _, err := os.Stat(filepath.Join(partition.Dir(root), archiveMarkerName)); !os.IsNotExist(err) {
			t.Fatalf("归档失败却写了归档标记: %v", err)
		}
		after := walkFiles(t, root)
		if len(after) != len(before) {
			t.Fatalf("归档失败改了原分区文件集: before=%d after=%d", len(before), len(after))
		}
		for _, manifest := range manifests {
			info, err := os.Stat(dataPathOf(root, manifest))
			if err != nil {
				t.Fatalf("归档失败后原数据文件丢了: %v", err)
			}
			if info.Size() != manifest.DataBytes {
				t.Fatalf("归档失败后原数据文件被截断: %d vs %d", info.Size(), manifest.DataBytes)
			}
		}
		if err := os.Remove(blocker); err != nil {
			t.Fatalf("清理占位文件失败: %v", err)
		}
		if _, err := life.Archive(partition); err != nil {
			t.Fatalf("清掉占位后归档仍失败: %v", err)
		}
	})

	t.Run("保留策略只出清单不删文件", func(t *testing.T) {
		left, right := loadGroupedFixture(t)
		dates := make([]string, 0)
		seen := map[string]bool{}
		for _, row := range left {
			if !seen[row.TradeDate] {
				seen[row.TradeDate] = true
				dates = append(dates, row.TradeDate)
			}
		}
		sort.Strings(dates)
		if len(dates) < 3 {
			t.Fatalf("共同交易日不足以构造新旧分区: %d", len(dates))
		}
		earlyCut := dates[0]
		lateFrom := dates[len(dates)-1]
		early := filterRows(left, func(r Row) bool { return r.TradeDate <= earlyCut })
		late := filterRows(right, func(r Row) bool { return r.TradeDate >= lateFrom })

		root := t.TempDir()
		manifests := writeSnapshots(t, root, early, late)
		before := walkFiles(t, root)

		now, err := time.Parse(dateLayout, dates[len(dates)-1])
		if err != nil {
			t.Fatalf("解析参考日失败: %v", err)
		}
		life := NewLifecycle(root)
		plan, err := life.Plan(RetentionPolicy{KeepDays: 2}, now)
		if err != nil {
			t.Fatalf("评估保留策略失败: %v", err)
		}
		if len(plan.Candidates) != 1 || plan.Candidates[0].Partition != manifests[0].Partition {
			t.Fatalf("按天策略的回收清单不符: %+v", plan.Candidates)
		}
		if plan.Cutoff != now.AddDate(0, 0, -2).Format(dateLayout) {
			t.Fatalf("截止日不符: %s", plan.Cutoff)
		}
		if plan.TotalBytes != manifests[0].DataBytes+manifests[1].DataBytes {
			t.Fatalf("总字节不符: %d", plan.TotalBytes)
		}
		if plan.RetainBytes != manifests[1].DataBytes {
			t.Fatalf("保留字节不符: %d want=%d", plan.RetainBytes, manifests[1].DataBytes)
		}

		// 按字节：预算极小 ⇒ 最新的整块保留（不拆分区回收），更旧的进清单。
		bytePlan, err := life.Plan(RetentionPolicy{KeepBytes: 1}, now)
		if err != nil {
			t.Fatalf("按字节策略评估失败: %v", err)
		}
		if len(bytePlan.Candidates) != 1 || bytePlan.Candidates[0].Partition != manifests[0].Partition {
			t.Fatalf("按字节策略的回收清单不符: %+v", bytePlan.Candidates)
		}
		if bytePlan.RetainBytes != manifests[1].DataBytes {
			t.Fatalf("按字节策略没有保留最新分区: %d", bytePlan.RetainBytes)
		}

		// 出清单不落删：文件集与字节数都不变。
		after := walkFiles(t, root)
		if len(after) != len(before) {
			t.Fatalf("保留策略评估删了文件: before=%d after=%d", len(before), len(after))
		}
		for _, manifest := range manifests {
			info, err := os.Stat(dataPathOf(root, manifest))
			if err != nil {
				t.Fatalf("保留策略评估后数据文件丢了: %v", err)
			}
			if info.Size() != manifest.DataBytes {
				t.Fatalf("保留策略评估后数据文件变了: %d vs %d", info.Size(), manifest.DataBytes)
			}
		}

		if _, err := life.Plan(RetentionPolicy{}, now); !errors.Is(err, ErrInvalidPolicy) {
			t.Fatalf("空策略没有拒绝: %v", err)
		}
	})
}

// TestArchiveIdentity 是 `I-V21.P6` 的具名用例：归档后按原 hash 仍解析出同一内容；
// 归档副本被损坏时返回错误，且原分区保持完好。
func TestArchiveIdentity(t *testing.T) {
	root, partition, manifests := writePartitionPair(t)
	life := NewLifecycle(root)

	before := map[string][]Row{}
	for _, manifest := range manifests {
		before[manifest.ContentHash] = readAll(t, root, partition, manifest.ContentHash)
	}
	record, err := life.Archive(partition)
	if err != nil {
		t.Fatalf("归档失败: %v", err)
	}

	for _, manifest := range manifests {
		result, err := life.LookupByHash(manifest.ContentHash)
		if err != nil {
			t.Fatalf("归档后按原 hash 解析失败: %v", err)
		}
		if !result.Archived {
			t.Fatalf("归档后解析没有走归档副本: %+v", result)
		}
		if result.Manifest.ContentHash != manifest.ContentHash || result.Manifest.RowCount != manifest.RowCount {
			t.Fatalf("归档后解析出的身份不符: %+v want hash=%s rows=%d",
				result.Manifest, manifest.ContentHash, manifest.RowCount)
		}
		if result.ArchiveDir != record.ArchiveDir {
			t.Fatalf("归档路径不符: got=%s want=%s", result.ArchiveDir, record.ArchiveDir)
		}
		assertRowsIdentical(t, before[manifest.ContentHash], result.Rows)
	}

	// 归档前（活动分区）也要能解析：未归档分区不带标记，走原分区。
	freshRoot, freshPartition, freshManifests := writePartitionPair(t)
	fresh := NewLifecycle(freshRoot)
	active, err := fresh.LookupByHash(freshManifests[0].ContentHash)
	if err != nil {
		t.Fatalf("活动分区解析失败: %v", err)
	}
	if active.Archived {
		t.Fatalf("未归档分区被标成 archived: %+v", active)
	}
	if active.Manifest.Partition != freshPartition {
		t.Fatalf("活动分区解析出的分区不符: %+v", active.Manifest.Partition)
	}

	// 人为损坏归档副本：截断归档目录里的数据文件。
	victim := manifests[0]
	archivedData := filepath.Join(root, record.ArchiveDir, victim.DataFile)
	info, err := os.Stat(archivedData)
	if err != nil {
		t.Fatalf("归档副本不存在: %v", err)
	}
	if err := os.Truncate(archivedData, info.Size()/2); err != nil {
		t.Fatalf("截断归档副本失败: %v", err)
	}

	if _, err := life.LookupByHash(victim.ContentHash); !errors.Is(err, ErrArchiveCorrupt) {
		t.Fatalf("归档副本损坏时没有返回 ErrArchiveCorrupt: %v", err)
	}
	// 未受影响的另一份归档副本仍可解析。
	if _, err := life.LookupByHash(manifests[1].ContentHash); err != nil {
		t.Fatalf("未损坏的归档副本解析失败: %v", err)
	}
	// 原分区保持完好：直接读原分区仍是同一份内容。
	readBack, err := ReadHeap(ManifestPath(root, partition, victim.ContentHash))
	if err != nil {
		t.Fatalf("归档副本损坏后原分区不可读: %v", err)
	}
	assertRowsIdentical(t, before[victim.ContentHash], readBack.Rows)
	// 重复归档走幂等路径时也必须把腐坏暴露出来，不能吞成「已归档」。
	if _, err := life.Archive(partition); !errors.Is(err, ErrArchiveCorrupt) {
		t.Fatalf("重复归档没有暴露归档副本损坏: %v", err)
	}

	// 查不存在的 hash 与形状不合法的 hash 都要显式失败。
	if _, err := life.LookupByHash("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"); !errors.Is(err, ErrHashNotFound) {
		t.Fatalf("不存在的 hash 没有返回 ErrHashNotFound: %v", err)
	}
	if _, err := life.LookupByHash("not-a-hash"); !errors.Is(err, ErrInvalidContentHash) {
		t.Fatalf("形状不合法的 hash 没有返回 ErrInvalidContentHash: %v", err)
	}
}

// filterRows 按谓词筛选行。
func filterRows(rows []Row, keep func(Row) bool) []Row {
	out := make([]Row, 0, len(rows))
	for _, row := range rows {
		if keep(row) {
			out = append(out, row)
		}
	}
	return out
}
