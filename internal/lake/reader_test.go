package lake

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"
)

// TestReadRejectsTamperedManifest 覆盖读面的三条 fail-closed：
// hash 不符、行数不符、字节数不符都必须报错，不允许「读到了就当对」。
func TestReadRejectsTamperedManifest(t *testing.T) {
	t.Run("hash 不符", func(t *testing.T) {
		root, manifest := writeRealSnapshot(t, 64)
		path := manifestPathOf(root, manifest)
		rewriteManifest(t, path, func(m *Manifest) { m.ContentHash = strings.Repeat("0", 64) })
		if _, err := ReadHeap(path); !errors.Is(err, ErrHashMismatch) {
			t.Fatalf("未按 hash 不符拒绝: %v", err)
		}
	})

	t.Run("行数不符", func(t *testing.T) {
		root, manifest := writeRealSnapshot(t, 64)
		path := manifestPathOf(root, manifest)
		rewriteManifest(t, path, func(m *Manifest) { m.RowCount++ })
		if _, err := ReadHeap(path); !errors.Is(err, ErrRowCountMismatch) {
			t.Fatalf("未按行数不符拒绝: %v", err)
		}
	})

	t.Run("字节数不符", func(t *testing.T) {
		root, manifest := writeRealSnapshot(t, 64)
		path := manifestPathOf(root, manifest)
		rewriteManifest(t, path, func(m *Manifest) { m.DataBytes++ })
		if _, err := ReadHeap(path); err == nil {
			t.Fatal("字节数不符仍然读成功")
		}
	})

	t.Run("数据文件缺失", func(t *testing.T) {
		root, manifest := writeRealSnapshot(t, 64)
		if err := os.Remove(dataPathOf(root, manifest)); err != nil {
			t.Fatalf("删数据文件失败: %v", err)
		}
		if _, err := ReadHeap(manifestPathOf(root, manifest)); err == nil {
			t.Fatal("数据文件缺失仍然读成功")
		}
	})

	t.Run("Parquet 损坏", func(t *testing.T) {
		root, manifest := writeRealSnapshot(t, 64)
		dataPath := dataPathOf(root, manifest)
		garbage := []byte("not a parquet file")
		if err := os.WriteFile(dataPath, garbage, 0o644); err != nil {
			t.Fatalf("写坏数据文件失败: %v", err)
		}
		path := manifestPathOf(root, manifest)
		rewriteManifest(t, path, func(m *Manifest) { m.DataBytes = int64(len(garbage)) })
		if _, err := ReadHeap(path); err == nil || !strings.Contains(errText(err), "Parquet") {
			t.Fatalf("未按 Parquet 损坏拒绝: %v", err)
		}
	})

	t.Run("manifest 不是 JSON", func(t *testing.T) {
		root, manifest := writeRealSnapshot(t, 8)
		path := manifestPathOf(root, manifest)
		if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
			t.Fatalf("写坏 manifest 失败: %v", err)
		}
		if _, err := ReadHeap(path); err == nil {
			t.Fatal("坏 manifest 仍然读成功")
		}
	})

	t.Run("manifest 缺失", func(t *testing.T) {
		if _, err := ReadHeap("testdata/does-not-exist.manifest.json"); err == nil {
			t.Fatal("manifest 缺失仍然读成功")
		}
	})
}

// TestReadRejectsEmptyParquet 覆盖「文件能打开但没有行」：解码层必须显式失败，
// 不能让一份空文件冒充一份快照。
func TestReadRejectsEmptyParquet(t *testing.T) {
	root, manifest := writeRealSnapshot(t, 4)
	path := manifestPathOf(root, manifest)
	dataPath := dataPathOf(root, manifest)

	file, err := os.Create(dataPath)
	if err != nil {
		t.Fatalf("创建空 Parquet 失败: %v", err)
	}
	writer := parquet.NewGenericWriter[Row](file)
	if err := writer.Close(); err != nil {
		_ = file.Close()
		t.Fatalf("关闭空 writer 失败: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("关闭空数据文件失败: %v", err)
	}
	info, err := os.Stat(dataPath)
	if err != nil {
		t.Fatalf("取空数据文件信息失败: %v", err)
	}
	rewriteManifest(t, path, func(m *Manifest) {
		m.DataBytes = info.Size()
		m.RowCount = 1
	})
	if _, err := ReadHeap(path); !errors.Is(err, ErrRowCountMismatch) {
		t.Fatalf("空 Parquet 未按行数不符拒绝: %v", err)
	}
}

// TestRowVisibleAt 钉住定点时间到 time.Time 的还原口径（UTC）。
func TestRowVisibleAt(t *testing.T) {
	row := loadRealRows(t, 1)[0]
	want := row.VisibleAtUnixNano
	if got := row.VisibleAt().UnixNano(); got != want {
		t.Fatalf("VisibleAt 还原不一致: got=%d want=%d", got, want)
	}
}
