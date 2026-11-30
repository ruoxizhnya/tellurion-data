package lake

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/parquet-go/parquet-go"
)

// benchDataFile 把全量真实夹具写成一份快照，返回数据文件路径与字节数。
func benchDataFile(b *testing.B) (string, int64) {
	b.Helper()
	root := b.TempDir()
	manifest, err := NewWriter(root).Write(Snapshot{
		SchemaVersion: SchemaVersion,
		Dataset:       realDataset,
		Rows:          loadRealRows(b, 0),
	})
	if err != nil {
		b.Fatalf("准备基准数据失败: %v", err)
	}
	path := dataPathOf(root, manifest)
	info, err := os.Stat(path)
	if err != nil {
		b.Fatalf("取基准数据文件信息失败: %v", err)
	}
	if manifest.RowCount != realFixtureRows {
		b.Fatalf("基准数据集行数变了: got=%d want=%d", manifest.RowCount, realFixtureRows)
	}
	return path, info.Size()
}

// inspectFile 是两条路径必须做的同一份工作（ADR-051 §4.D4 的判据口径）：
// 打开文件 → 读 footer/metadata → 数 row group。
//
// 行解码不计入零拷贝主张（ADR-051 §4.D3：零拷贝覆盖的是文件字节），
// 它的开销单列在 BenchmarkHeapScan / BenchmarkMmapScan。
func inspectFile(reader io.ReaderAt, size int64) error {
	file, err := parquet.OpenFile(reader, size)
	if err != nil {
		return err
	}
	if file.Metadata() == nil || len(file.RowGroups()) == 0 {
		return errors.New("metadata 或 row group 为空")
	}
	return nil
}

// BenchmarkHeapRead 是堆读基线：整份文件读进 Go 堆（`os.ReadFile`），
// 再以 `bytes.Reader` 交给 `parquet.OpenFile`。
func BenchmarkHeapRead(b *testing.B) {
	path, size := benchDataFile(b)
	b.SetBytes(size)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		raw, err := os.ReadFile(path)
		if err != nil {
			b.Fatalf("ReadFile 失败: %v", err)
		}
		if err := inspectFile(bytes.NewReader(raw), int64(len(raw))); err != nil {
			b.Fatalf("inspect 失败: %v", err)
		}
	}
}

// BenchmarkMmapRead 是 mmap 读：文件字节由调用方映射成只读视图，
// 以 `io.ReaderAt` 交给 `parquet.OpenFile`，Go 堆不持有文件内容。
func BenchmarkMmapRead(b *testing.B) {
	path, size := benchDataFile(b)
	b.SetBytes(size)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		view, release, err := mmapFile(path)
		if err != nil {
			b.Fatalf("mmap 失败: %v", err)
		}
		inspectErr := inspectFile(bytes.NewReader(view), int64(len(view)))
		releaseErr := release()
		if inspectErr != nil {
			b.Fatalf("inspect 失败: %v", inspectErr)
		}
		if releaseErr != nil {
			b.Fatalf("释放映射失败: %v", releaseErr)
		}
	}
}

// BenchmarkHeapScan 是全量解码的堆读路径：两条扫描路径的解码开销单列在这里，
// 进不了 ADR-051 §4.D4 的比值判据。
func BenchmarkHeapScan(b *testing.B) {
	path, _ := benchDataFile(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		raw, err := os.ReadFile(path)
		if err != nil {
			b.Fatalf("ReadFile 失败: %v", err)
		}
		rows, err := decodeRows(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			b.Fatalf("解码失败: %v", err)
		}
		if len(rows) != realFixtureRows {
			b.Fatalf("解码行数不对: %d", len(rows))
		}
	}
}

// BenchmarkMmapScan 是全量解码的 mmap 路径（同 BenchmarkHeapScan 的语义）。
func BenchmarkMmapScan(b *testing.B) {
	path, _ := benchDataFile(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		view, release, err := mmapFile(path)
		if err != nil {
			b.Fatalf("mmap 失败: %v", err)
		}
		rows, decodeErr := decodeRows(bytes.NewReader(view), int64(len(view)))
		releaseErr := release()
		if decodeErr != nil {
			b.Fatalf("解码失败: %v", decodeErr)
		}
		if releaseErr != nil {
			b.Fatalf("释放映射失败: %v", releaseErr)
		}
		if len(rows) != realFixtureRows {
			b.Fatalf("解码行数不对: %d", len(rows))
		}
	}
}
