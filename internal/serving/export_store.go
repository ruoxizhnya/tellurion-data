package serving

import (
	"bytes"
	"fmt"
	"sync"
	"time"
)

// ExportTTL 是**未被任何 run / 研究任务引用**的导出物保留期（`ADR-042` D6）。
// 一旦被引用，保留期随引用 run（core 的 `CORE-RESULT-RETENTION`），不由本仓回收。
const ExportTTL = 7 * 24 * time.Hour

// ExportRetentionCutoff 返回清理截止时刻：`createdAt < cutoff` 且未被引用的
// 对象可回收。截止时间由调用方注入（测试用 `--as-of` 口径推进时间，不依赖真实等待）。
func ExportRetentionCutoff(now time.Time) time.Time { return now.Add(-ExportTTL) }

// ExportStore 是研究区对象存储的抽象（`ADR-042` D6）。
//
// 它存的是**导出包记录**（`Export.Bundle`，两种格式都是包本体的确定性 JSON）：
// Parquet 腿的行数据在 D-01 的文件湖里（内容寻址，`ExportPackage.Lake` 记坐标），
// 湖对象的保留/压缩/归档归 D-05，不由本接口回收。这样「同一 export_id 同字节」
// 的不可变语义对两种格式保持同一口径，接线对象存储时不必按格式分家。
//
// 今天宿主机**没有对象存储**：`httpapi.Server` 不装本接口时导出直接流式返回、
// 服务端零落盘（`ADR-042` D6 最后一条），清理器因此没有对象可清。接口先定形，
// 是为了「接线对象存储」时不改导出语义（`export_id` 与不可变规则已经固定）。
type ExportStore interface {
	// Put 落一个不可变对象。同 id 同字节是幂等命中；同 id 异字节 ⇒ ErrExportConflict。
	Put(id string, body []byte, createdAt time.Time) error
	// Get 按 id 读回对象字节。
	Get(id string) ([]byte, bool)
	// MarkReferenced 登记「该导出物被某个 run / 研究任务引用」。
	MarkReferenced(id string)
	// Reap 回收 `createdAt` 早于 cutoff 且未被引用的对象，返回回收数量。
	Reap(cutoff time.Time) int
}

// MemoryExportStore 是 ExportStore 的进程内实现：只用于测试与本机自证。
//
// 它不是生产形态（进程退出即丢、无容量上限）；生产要么接线对象存储，要么
// 保持流式导出（nil）。用它跑清理用例可以在不建表、不等 7 天的前提下钉住策略。
type MemoryExportStore struct {
	mu         sync.Mutex
	objects    map[string]exportObject
	referenced map[string]struct{}
}

type exportObject struct {
	body      []byte
	createdAt time.Time
}

// NewMemoryExportStore 返回空的进程内导出存储。
func NewMemoryExportStore() *MemoryExportStore {
	return &MemoryExportStore{
		objects:    make(map[string]exportObject),
		referenced: make(map[string]struct{}),
	}
}

// Put 实现 ExportStore。字节在入口处拷贝，调用方之后改自己的切片不影响已落对象。
func (s *MemoryExportStore) Put(id string, body []byte, createdAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.objects[id]; ok {
		if bytes.Equal(existing.body, body) {
			return nil
		}
		return fmt.Errorf("%w: %s", ErrExportConflict, id)
	}
	s.objects[id] = exportObject{body: append([]byte(nil), body...), createdAt: createdAt}
	return nil
}

// Get 实现 ExportStore。返回副本，防调用方改动已落对象。
func (s *MemoryExportStore) Get(id string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, ok := s.objects[id]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), obj.body...), true
}

// MarkReferenced 实现 ExportStore。
func (s *MemoryExportStore) MarkReferenced(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.referenced[id] = struct{}{}
}

// Reap 实现 ExportStore：只回收未被引用且早于 cutoff 的对象。
func (s *MemoryExportStore) Reap(cutoff time.Time) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	reaped := 0
	for id, obj := range s.objects {
		if _, referenced := s.referenced[id]; referenced {
			continue
		}
		if obj.createdAt.Before(cutoff) {
			delete(s.objects, id)
			reaped++
		}
	}
	return reaped
}
