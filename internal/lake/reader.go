package lake

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/parquet-go/parquet-go"
)

// ReadResult 是读回结果：manifest（身份与形状）+ 已排序且复算过内容 hash 的行。
type ReadResult struct {
	Manifest Manifest
	Rows     []Row
}

// ReadHeap 是堆读路径：整份数据文件读进 Go 堆，再以 `bytes.Reader` 交给
// `parquet.OpenFile`。它既是 mmap 不可用时的回退，也是 ADR-051 §4.D4 的基线口径
// （`os.ReadFile` + `bytes.Reader` + `OpenFile`）。
func ReadHeap(manifestPath string) (ReadResult, error) {
	manifest, err := ReadManifest(manifestPath)
	if err != nil {
		return ReadResult{}, err
	}
	return readHeapData(manifest, manifestPath)
}

// readHeapData 是堆读的实现主体；mmap 回退时复用已解析好的 manifest。
func readHeapData(manifest Manifest, manifestPath string) (ReadResult, error) {
	dataPath := filepath.Join(filepath.Dir(manifestPath), manifest.DataFile)
	raw, err := os.ReadFile(dataPath)
	if err != nil {
		return ReadResult{}, fmt.Errorf("lake: 堆读数据文件失败: %w", err)
	}
	if int64(len(raw)) != manifest.DataBytes {
		return ReadResult{}, fmt.Errorf(
			"lake: 数据文件字节数与 manifest 不一致: manifest=%d 实际=%d", manifest.DataBytes, len(raw))
	}
	rows, err := decodeRows(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return ReadResult{}, err
	}
	return verifyRows(manifest, rows)
}

// decodeRows 解码整份 Parquet 文件的所有行。
func decodeRows(reader io.ReaderAt, size int64) ([]Row, error) {
	file, err := parquet.OpenFile(reader, size)
	if err != nil {
		return nil, fmt.Errorf("lake: 打开 Parquet 失败: %w", err)
	}
	generic := parquet.NewGenericReader[Row](file)
	defer func() { _ = generic.Close() }()

	total := generic.NumRows()
	if total <= 0 {
		return nil, fmt.Errorf("%w: Parquet 文件没有行", ErrRowCountMismatch)
	}
	rows := make([]Row, total)
	read := 0
	for read < len(rows) {
		n, err := generic.Read(rows[read:])
		read += n
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("lake: 解码 Parquet 行失败: %w", err)
		}
		if n == 0 {
			break
		}
	}
	if read != len(rows) {
		return nil, fmt.Errorf("%w: 声明 %d 行，实际解出 %d 行", ErrRowCountMismatch, len(rows), read)
	}
	return rows, nil
}

// verifyRows 复算内容 hash 并校验行数：任一不符都拒绝返回数据（fail-closed）。
//
// 复算前重排一次，是因为 hash 的口径是「排序后的行」——读回来的物理顺序不参与身份，
// 这样「写 → 读 → 再写」不依赖任何写入顺序假设。
func verifyRows(manifest Manifest, rows []Row) (ReadResult, error) {
	if int64(len(rows)) != manifest.RowCount {
		return ReadResult{}, fmt.Errorf(
			"%w: manifest=%d parquet=%d", ErrRowCountMismatch, manifest.RowCount, len(rows))
	}
	sorted := append([]Row(nil), rows...)
	sortRows(sorted)
	hash, err := contentHash(manifest.SchemaVersion, manifest.Partition.Dataset, sorted)
	if err != nil {
		return ReadResult{}, err
	}
	if hash != manifest.ContentHash {
		return ReadResult{}, fmt.Errorf("%w: manifest=%s 复算=%s", ErrHashMismatch, manifest.ContentHash, hash)
	}
	return ReadResult{Manifest: manifest, Rows: sorted}, nil
}
