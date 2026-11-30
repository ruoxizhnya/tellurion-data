package lake

import (
	"bytes"
	"fmt"
	"path/filepath"
	"time"
)

// Degradation 是一次「mmap 不可用 → 回退堆读」的记录。
//
// 必须可观测：静默换路径会让「零拷贝」的证据变成一句无法核对的话，
// 也会让「读到的是同一份内容」失去可追溯性。
type Degradation struct {
	DataFile string
	Reason   string
	At       time.Time
}

// MmapReader 是 mmap 读路径：文件字节由调用方映射成只读视图（Windows
// `CreateFileMapping` + `MapViewOfFile`，unix `mmap(2)`），视图以 `io.ReaderAt`
// 交给 `parquet.OpenFile`，文件内容不进 Go 堆（ADR-051 §4.D3：零拷贝覆盖的是
// 文件字节，不是解码后的列值）。
//
// 映射失败不改变调用方语义：回退 `ReadHeap` 并在 `Degradations()` 里留一条记录。
type MmapReader struct {
	mapFile      func(path string) ([]byte, func() error, error)
	degradations []Degradation
}

// NewMmapReader 返回使用平台默认映射实现的 reader。
func NewMmapReader() *MmapReader {
	return &MmapReader{mapFile: mmapFile}
}

// Read 读回快照：优先 mmap；映射失败则回退堆读并留痕，返回值与堆读逐字节一致。
func (m *MmapReader) Read(manifestPath string) (ReadResult, error) {
	manifest, err := ReadManifest(manifestPath)
	if err != nil {
		return ReadResult{}, err
	}
	dataPath := filepath.Join(filepath.Dir(manifestPath), manifest.DataFile)
	view, release, err := m.mapFile(dataPath)
	if err != nil {
		m.degradations = append(m.degradations, Degradation{
			DataFile: manifest.DataFile,
			Reason:   err.Error(),
			At:       time.Now().UTC(),
		})
		return readHeapData(manifest, manifestPath)
	}
	defer func() { _ = release() }()

	rows, err := decodeRows(bytes.NewReader(view), int64(len(view)))
	if err != nil {
		return ReadResult{}, err
	}
	return verifyRows(manifest, rows)
}

// Degradations 返回已记录的回退（副本，调用方改不到内部状态）。
func (m *MmapReader) Degradations() []Degradation {
	out := make([]Degradation, len(m.degradations))
	copy(out, m.degradations)
	return out
}

// mappingError 统一 mmap 失败的错误形状，便于降级记录里能看出「是哪个文件、为什么」。
func mappingError(path string, err error) error {
	return fmt.Errorf("lake: mmap %s 失败: %w", filepath.Base(path), err)
}
