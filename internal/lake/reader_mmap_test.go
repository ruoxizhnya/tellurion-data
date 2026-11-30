package lake

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestMmapEquivalence 是 `E-V04-1` 的另一条判据：同一文件 mmap 读与堆读
// 每个字段逐字节相等，且复算的内容 hash 相同。
func TestMmapEquivalence(t *testing.T) {
	root, manifest := writeRealSnapshot(t, 5000)
	path := manifestPathOf(root, manifest)

	heapStart := time.Now()
	heapResult, err := ReadHeap(path)
	if err != nil {
		t.Fatalf("堆读失败: %v", err)
	}
	heapTook := time.Since(heapStart)

	reader := NewMmapReader()
	mmapStart := time.Now()
	mmapResult, err := reader.Read(path)
	if err != nil {
		t.Fatalf("mmap 读失败: %v", err)
	}
	mmapTook := time.Since(mmapStart)
	t.Logf("E-V04-1 读耗时（含 hash 复算）：heap=%s mmap=%s", heapTook, mmapTook)
	if degradations := reader.Degradations(); len(degradations) != 0 {
		t.Fatalf("mmap 路径发生意外降级: %+v", degradations)
	}
	if mmapResult.Manifest.ContentHash != heapResult.Manifest.ContentHash {
		t.Fatalf("两条读路径 hash 不同: heap=%s mmap=%s",
			heapResult.Manifest.ContentHash, mmapResult.Manifest.ContentHash)
	}
	assertRowsIdentical(t, heapResult.Rows, mmapResult.Rows)
}

// TestMmapFallback 注入映射失败：必须回退堆读、返回值不变、并留下一条降级记录。
func TestMmapFallback(t *testing.T) {
	root, manifest := writeRealSnapshot(t, 128)
	path := manifestPathOf(root, manifest)

	want, err := ReadHeap(path)
	if err != nil {
		t.Fatalf("堆读失败: %v", err)
	}

	reader := NewMmapReader()
	reader.mapFile = func(string) ([]byte, func() error, error) {
		return nil, nil, errors.New("注入的映射失败")
	}
	got, err := reader.Read(path)
	if err != nil {
		t.Fatalf("降级后仍然失败: %v", err)
	}
	if got.Manifest.ContentHash != want.Manifest.ContentHash {
		t.Fatalf("降级后 hash 变了: got=%s want=%s", got.Manifest.ContentHash, want.Manifest.ContentHash)
	}
	assertRowsIdentical(t, want.Rows, got.Rows)

	degradations := reader.Degradations()
	if len(degradations) != 1 {
		t.Fatalf("降级记录条数不对: %d (%+v)", len(degradations), degradations)
	}
	record := degradations[0]
	if record.DataFile != manifest.DataFile {
		t.Fatalf("降级记录的数据文件不对: got=%s want=%s", record.DataFile, manifest.DataFile)
	}
	if !strings.Contains(record.Reason, "注入的映射失败") {
		t.Fatalf("降级记录没带原因: %q", record.Reason)
	}
	if record.At.IsZero() {
		t.Fatal("降级记录没有时间戳")
	}
}

// TestMmapFileErrors 覆盖映射入口的两条显式报错：文件不存在、文件为空。
// 它们决定降级记录的 Reason 是否有意义（而不是一句「打不开」）。
func TestMmapFileErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.parquet")
	if _, _, err := mmapFile(missing); err == nil {
		t.Fatal("映射不存在的文件却成功")
	} else if !strings.Contains(err.Error(), "missing.parquet") {
		t.Fatalf("映射失败信息没点名文件: %v", err)
	}

	empty := filepath.Join(t.TempDir(), "empty.parquet")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatalf("创建空文件失败: %v", err)
	}
	if _, _, err := mmapFile(empty); err == nil {
		t.Fatal("映射空文件却成功")
	} else if !strings.Contains(err.Error(), "为空") {
		t.Fatalf("空文件映射失败信息不对: %v", err)
	}
}

// TestMmapReadRejectsCorruptParquet 覆盖「映射成功但解码失败」：这条路径不降级
// （文件坏了，换堆读也读不出来），必须显式返回错误。
func TestMmapReadRejectsCorruptParquet(t *testing.T) {
	root, manifest := writeRealSnapshot(t, 8)
	path := manifestPathOf(root, manifest)
	garbage := []byte("not a parquet file")
	if err := os.WriteFile(dataPathOf(root, manifest), garbage, 0o644); err != nil {
		t.Fatalf("写坏数据文件失败: %v", err)
	}
	rewriteManifest(t, path, func(m *Manifest) { m.DataBytes = int64(len(garbage)) })

	reader := NewMmapReader()
	if _, err := reader.Read(path); err == nil {
		t.Fatal("损坏的 Parquet 仍然 mmap 读成功")
	}
	if degradations := reader.Degradations(); len(degradations) != 0 {
		t.Fatalf("解码失败不应记为降级: %+v", degradations)
	}
}

// TestDegradationsIsCopy 钉住「返回的是副本」：调用方改返回值不能污染内部记录。
func TestDegradationsIsCopy(t *testing.T) {
	root, manifest := writeRealSnapshot(t, 8)
	reader := NewMmapReader()
	reader.mapFile = func(string) ([]byte, func() error, error) {
		return nil, nil, errors.New("注入的映射失败")
	}
	if _, err := reader.Read(manifestPathOf(root, manifest)); err != nil {
		t.Fatalf("降级读失败: %v", err)
	}
	records := reader.Degradations()
	records[0].Reason = "被调用方改掉"
	if reader.Degradations()[0].Reason == "被调用方改掉" {
		t.Fatal("Degradations 返回的不是副本")
	}
}
