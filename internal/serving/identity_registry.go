package serving

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 快照身份登记面（`DATA-V2-DATASET-IDENTITY-READ`，ADR-043 D3 / T2）。
//
// 为什么需要它：`dataset_snapshot_hash` 只由六分量派生，它回答「这份快照是
// 什么」，不回答「这份快照**何时**被物化过、当时登记的是哪一版」。而按 hash
// 取数（`/datasets/{hash}`）只读进程内缓存，重启后连「这个 hash 存在过」都
// 说不出来；`/datasets/{hash}/export` 又会重新物化当前库内数据，数据订正后
// 旧 hash 不可复算 —— 两者都不能冒充历史身份查询。
//
// 本文件补的就是那一条只读登记：`resolve` 成功且身份成立时追加一条
// `(dataset_hash, data_version, as_of, resolved_at, 采样口径)`，此后按 hash
// 查回**当时登记的值**，绝不现算当前库。
//
// 三条硬口径：
//   - **登记即事实**：同一 hash 第二次登记必须与第一次完全相同（`ResolvedAt`
//     除外，保留首次可见时刻）；不同即 `ErrIdentityMismatch`，绝不覆盖
//     ——否则历史 hash 会被悄悄指向另一份数据；
//   - **只登记身份成立的快照**：`data_version` 为空串 = 身份不成立（
//     `ErrIdentityMissing`），不登记，查询侧得到 404 而不是空对象；非空但
//     不是登记形状仍登记，但 `data_version_registered=false` 明确标注；
//   - **不新建表**：文件形态是追加式 JSONL 轻量索引（ADR-043 T2 允许的
//     「轻量索引」），不建 Manifest 表、不建版本表。

// RegisteredSnapshot 是一条已登记的快照身份（身份面返回的正是这个形状）。
//
// `Identity` 是六分量与采样口径的原样装箱（与 `/datasets/resolve` 的
// `identity` 同源同值）；`AsOf` 是这次物化的可见上界；`ResolvedAt` 是**首次**
// 登记时刻——「什么时候可见」问的就是它。
type RegisteredSnapshot struct {
	Identity DatasetIdentity `json:"identity"`
	// DataVersionRegistered 与 `Identity.DataVersion` 同源派生（`IsRegisteredDataVersion`）。
	//
	// 它回答的是 ADR-043 D2 的第二种事实：版本串**是不是登记形状**。不是
	// （供应商批次号 / 旧值）时该快照仍会被登记（hash 确实存在过），但消费方
	// 必须据此拒绝把它用于重放一致性判定与校准复用 —— 这正是「同一段行情
	// 两次取数不同却都叫成功」要挡住的入口。
	DataVersionRegistered bool      `json:"data_version_registered"`
	AsOf                  time.Time `json:"as_of"`
	ResolvedAt            time.Time `json:"resolved_at"`
	// PITEligible 是票池能否按 as_of 原样还原（显式 symbols 恒 true，
	// 指数受成分历史约束）。它是这次解析的来源事实，不进身份 hash。
	PITEligible bool `json:"pit_eligible"`
}

// IdentityRegistry 是快照身份登记面。
//
// 实现约定：`Register` 必须幂等且拒绝覆盖（同 hash 异内容 ⇒
// `ErrIdentityMismatch`）；`Lookup` 未登记 ⇒ `ErrIdentityNotRegistered`，
// 不许现算当前库、不许返回零值冒充。
type IdentityRegistry interface {
	Register(snapshot RegisteredSnapshot) error
	Lookup(hash string) (RegisteredSnapshot, error)
}

// normalizeRegistration 校验一条登记并给出它的确定性指纹。
//
// 指纹用于判重：`IdentityPayload` 已含 hash、六分量与采样口径，再补上
// `as_of`（求值坐标，不进身份 hash 但进「这次物化是什么」）与 `pit_eligible`。
// `ResolvedAt` 刻意不进指纹：同一份内容被两次 resolve 是常态，第二次不该
// 因为时刻不同就判成「另一条登记」。
func normalizeRegistration(snapshot RegisteredSnapshot) (RegisteredSnapshot, string, error) {
	hash := strings.TrimSpace(snapshot.Identity.Hash)
	if hash == "" {
		return RegisteredSnapshot{}, "", fmt.Errorf("%w: dataset_snapshot_hash", ErrMissingParameter)
	}
	if strings.TrimSpace(snapshot.Identity.DataVersion) == "" {
		return RegisteredSnapshot{}, "", fmt.Errorf("%w: data_version", ErrIdentityMissing)
	}
	if snapshot.ResolvedAt.IsZero() {
		return RegisteredSnapshot{}, "", fmt.Errorf("%w: resolved_at", ErrMissingParameter)
	}
	payload, err := snapshot.Identity.IdentityPayload()
	if err != nil {
		return RegisteredSnapshot{}, "", err
	}
	fingerprint := string(payload) +
		"|as_of=" + snapshot.AsOf.UTC().Format(time.RFC3339Nano) +
		"|pit_eligible=" + strconv.FormatBool(snapshot.PITEligible)
	out := snapshot
	out.Identity.Hash = hash
	out.Identity.DataVersion = snapshot.Identity.DataVersion
	out.DataVersionRegistered = IsRegisteredDataVersion(snapshot.Identity.DataVersion)
	out.AsOf = snapshot.AsOf.UTC()
	out.ResolvedAt = snapshot.ResolvedAt.UTC()
	return out, fingerprint, nil
}

// checkDuplicate 判「这个 hash 之前有没有登记过」。
//
// 返回 (已登记记录, true, nil) 表示幂等命中，(零值, false, nil) 表示可以追加，
// 其余是冲突。幂等命中时保留**首次**的 `ResolvedAt`：可见时刻是历史事实，
// 第二次 resolve 不该把它推后。
func checkDuplicate(existing RegisteredSnapshot, existingFingerprint string, incoming RegisteredSnapshot, incomingFingerprint string) (RegisteredSnapshot, bool, error) {
	if existingFingerprint == "" {
		return RegisteredSnapshot{}, false, nil
	}
	if existingFingerprint != incomingFingerprint {
		return RegisteredSnapshot{}, false, fmt.Errorf("%w: %s 已登记为 %s，拒绝改写成 %s",
			ErrIdentityMismatch, incoming.Identity.Hash, existing.Identity.DataVersion, incoming.Identity.DataVersion)
	}
	return existing, true, nil
}

// MemoryIdentityRegistry 是进程内登记面（缺省形态）。
//
// 它不是生产形态：进程退出即丢，重启后身份面一律 404（fail-closed，不会给出
// 错值）。生产接线用 `NewFileIdentityRegistry`。
type MemoryIdentityRegistry struct {
	mu           sync.RWMutex
	records      map[string]RegisteredSnapshot
	fingerprints map[string]string
}

// NewMemoryIdentityRegistry 返回空的进程内登记面。
func NewMemoryIdentityRegistry() *MemoryIdentityRegistry {
	return &MemoryIdentityRegistry{
		records:      make(map[string]RegisteredSnapshot),
		fingerprints: make(map[string]string),
	}
}

// Register 实现 IdentityRegistry。
func (r *MemoryIdentityRegistry) Register(snapshot RegisteredSnapshot) error {
	normalized, fingerprint, err := normalizeRegistration(snapshot)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok, err := checkDuplicate(r.records[normalized.Identity.Hash], r.fingerprints[normalized.Identity.Hash], normalized, fingerprint); err != nil {
		return err
	} else if ok {
		return nil
	}
	r.records[normalized.Identity.Hash] = normalized
	r.fingerprints[normalized.Identity.Hash] = fingerprint
	return nil
}

// Lookup 实现 IdentityRegistry。
func (r *MemoryIdentityRegistry) Lookup(hash string) (RegisteredSnapshot, error) {
	trimmed := strings.TrimSpace(hash)
	if trimmed == "" {
		return RegisteredSnapshot{}, fmt.Errorf("%w: dataset hash is empty", ErrMissingParameter)
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	record, ok := r.records[trimmed]
	if !ok {
		return RegisteredSnapshot{}, fmt.Errorf("%w: %s", ErrIdentityNotRegistered, trimmed)
	}
	return record, nil
}

// identityRecordFile 是登记面的文件名（一个目录一份索引）。
const identityRecordFile = "dataset-identity.jsonl"

// FileIdentityRegistry 是追加式文件登记面：跨重启可查（`ADR-043` T2 的「轻量索引」）。
//
// 形态是一行一条 `RegisteredSnapshot` 的 JSONL。选择追加而不是建表：
//   - 身份是**只追加事实**，没有更新语义（同 hash 异内容一律拒绝）；
//   - 不引入 DDL / 迁移顺序，不碰生产宽表；
//   - 读面按 hash 查，进程启动时全量装入内存索引（条目数 = resolve 过的
//     快照数，量级远小于行情行数）。
type FileIdentityRegistry struct {
	mu           sync.RWMutex
	path         string
	file         *os.File
	records      map[string]RegisteredSnapshot
	fingerprints map[string]string
}

// NewFileIdentityRegistry 打开（必要时创建）`dir` 下的登记索引并装入内存。
//
// 索引不自洽（重复 hash 且内容不同 / 坏行）⇒ 报错，不「跳过坏行继续跑」：
// 那会把一份被改坏的登记集伪装成完整。
func NewFileIdentityRegistry(dir string) (*FileIdentityRegistry, error) {
	root := strings.TrimSpace(dir)
	if root == "" {
		return nil, fmt.Errorf("%w: identity registry dir is empty", ErrMissingParameter)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("serving: create identity registry dir %s: %w", root, err)
	}
	registry := &FileIdentityRegistry{
		path:         filepath.Join(root, identityRecordFile),
		records:      make(map[string]RegisteredSnapshot),
		fingerprints: make(map[string]string),
	}
	if err := registry.load(); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(registry.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("serving: open identity registry %s: %w", registry.path, err)
	}
	registry.file = file
	return registry, nil
}

// load 把已落盘的行装进内存索引（坏行即失败，行号可读）。
func (r *FileIdentityRegistry) load() error {
	raw, err := os.ReadFile(r.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("serving: read identity registry %s: %w", r.path, err)
	}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	line := 0
	for scanner.Scan() {
		line++
		text := strings.TrimSpace(scanner.Text())
		if text == "" {
			continue
		}
		var record RegisteredSnapshot
		if err := json.Unmarshal([]byte(text), &record); err != nil {
			return fmt.Errorf("serving: identity registry %s 第 %d 行不是合法 JSON: %w", r.path, line, err)
		}
		normalized, fingerprint, err := normalizeRegistration(record)
		if err != nil {
			return fmt.Errorf("serving: identity registry %s 第 %d 行无效: %w", r.path, line, err)
		}
		existing, ok, err := checkDuplicate(r.records[normalized.Identity.Hash], r.fingerprints[normalized.Identity.Hash], normalized, fingerprint)
		if err != nil {
			return fmt.Errorf("serving: identity registry %s 第 %d 行冲突: %w", r.path, line, err)
		}
		if ok {
			// 重复登记（幂等重放留下的行）：保留首次可见时刻。
			r.records[normalized.Identity.Hash] = existing
			continue
		}
		r.records[normalized.Identity.Hash] = normalized
		r.fingerprints[normalized.Identity.Hash] = fingerprint
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("serving: scan identity registry %s: %w", r.path, err)
	}
	return nil
}

// Register 实现 IdentityRegistry：先判重，再追加一行并落盘（fsync）。
//
// 顺序是刻意的：判重失败时**零写入**；落盘失败时内存索引不更新，并返回错误
// 让 resolve 失败 —— 「登记不成立」就不能对外声称这份快照有身份。
func (r *FileIdentityRegistry) Register(snapshot RegisteredSnapshot) error {
	normalized, fingerprint, err := normalizeRegistration(snapshot)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok, err := checkDuplicate(r.records[normalized.Identity.Hash], r.fingerprints[normalized.Identity.Hash], normalized, fingerprint); err != nil {
		return err
	} else if ok {
		return nil
	}
	line, err := json.Marshal(normalized)
	if err != nil {
		return fmt.Errorf("serving: encode identity record: %w", err)
	}
	if _, err := r.file.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("serving: append identity registry %s: %w", r.path, err)
	}
	if err := r.file.Sync(); err != nil {
		return fmt.Errorf("serving: sync identity registry %s: %w", r.path, err)
	}
	r.records[normalized.Identity.Hash] = normalized
	r.fingerprints[normalized.Identity.Hash] = fingerprint
	return nil
}

// Lookup 实现 IdentityRegistry。
func (r *FileIdentityRegistry) Lookup(hash string) (RegisteredSnapshot, error) {
	trimmed := strings.TrimSpace(hash)
	if trimmed == "" {
		return RegisteredSnapshot{}, fmt.Errorf("%w: dataset hash is empty", ErrMissingParameter)
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	record, ok := r.records[trimmed]
	if !ok {
		return RegisteredSnapshot{}, fmt.Errorf("%w: %s", ErrIdentityNotRegistered, trimmed)
	}
	return record, nil
}

// Close 关闭落盘句柄（测试里必须关，否则临时目录删不掉）。
func (r *FileIdentityRegistry) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		return nil
	}
	err := r.file.Close()
	r.file = nil
	if err != nil {
		return fmt.Errorf("serving: close identity registry %s: %w", r.path, err)
	}
	return nil
}
