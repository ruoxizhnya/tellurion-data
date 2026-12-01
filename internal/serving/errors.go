package serving

import "errors"

// Fail-closed 哨兵。HTTP 映射（`tellurion-data:docs/api-schema.md` §1/§2）：
//   - ErrMissingParameter / ErrInvalidParameter / ErrUniverseAmbiguous / ErrUnexpectedSymbol ⇒ 400
//   - ErrEmptyUniverse / ErrEmptyCalendar ⇒ 409（明确失败，不返回空数据集）
//   - ErrSnapshotNotFound ⇒ 404（「没这个 hash」）
//   - ErrSnapshotMismatch ⇒ 500 + 告警（内容与 hash 不符 / 缓存串号）
//
// 哨兵只增不删、不改语义。
var (
	// ErrMissingParameter 是必填查询参数缺失。
	ErrMissingParameter = errors.New("serving: missing required parameter")
	// ErrInvalidParameter 是参数值非法（频率词表外 / 窗口倒置 / 复权口径不识别）。
	ErrInvalidParameter = errors.New("serving: invalid parameter")
	// ErrUniverseAmbiguous 是票池口径二义（universe 与 index_code 同时给，
	// 或显式 symbols 与票池同时给）—— 不静默挑一个优先级。
	ErrUniverseAmbiguous = errors.New("serving: universe is ambiguous")
	// ErrEmptyUniverse 是票池解析为空。返回空数据集等于把「没数据」谎报成
	// 「数据是空的」，必须明确失败。
	ErrEmptyUniverse = errors.New("serving: universe resolved to an empty set")
	// ErrEmptyCalendar 是窗口内交易日为空（日历缺失时算出的 calendar_hash
	// 会把任何窗口都映射成同一个 hash，必须拒）。
	ErrEmptyCalendar = errors.New("serving: trading calendar is empty for the window")
	// ErrUnexpectedSymbol 是 bar 源返回了票池外的 symbol —— 说明上游越界取数，
	// 静默丢弃会让「返回内容」与「metadata 回显」不一致。
	ErrUnexpectedSymbol = errors.New("serving: bar source returned a symbol outside the requested universe")
	// ErrSnapshotNotFound 是按 hash 取数据集时不存在（404）。
	ErrSnapshotNotFound = errors.New("serving: dataset snapshot not found")
	// ErrIdentityNotRegistered 是按 hash 查快照身份时该快照**从未登记过**
	// （或登记时 `data_version` 未登记、身份本就不成立）（404）。
	//
	// 语义是「没有这条登记」，不是「查询失败」：调用方必须据此拒绝复用 /
	// 拒绝把它当成某一版数据的身份，本包绝不现算当前库来填这个空
	// （ADR-043 D3：旧 hash 在数据订正后不可复算）。
	ErrIdentityNotRegistered = errors.New("serving: dataset identity is not registered")
	// ErrEvidenceNotFound 是按 content_hash 取证据归档时不存在（404）。
	// 「未摄取」是明确状态，不是 500：UI 据此标注「未摄取，不编造引用」。
	ErrEvidenceNotFound = errors.New("serving: evidence record not found")
	// ErrSnapshotMismatch 是内容与 hash 不符（500 + 告警）。
	ErrSnapshotMismatch = errors.New("serving: dataset snapshot content does not match its hash")
	// ErrExportPITViolation 是导出包里出现 `visible_at > as_of`（或缺 `visible_at`）
	// 的行。按 `ADR-042` D10 导出必须 fail-visible：静默丢弃「未来行」等于把
	// 一份被篡改的快照伪装成合法 PIT 包。
	ErrExportPITViolation = errors.New("serving: export package contains rows not visible at as_of")
	// ErrExportConflict 是同一 `export_id` 下出现不同字节。导出物不可变
	// （`ADR-042` D6）：内容变了必须是新 id，绝不覆盖已有对象。
	ErrExportConflict = errors.New("serving: export object already exists with different content")
	// ErrPITKnowledgeTimeMissing 是读面报「有行缺 knowledge_time」时的 fail-closed
	// 信号。这些行已被读面排除**并计数**（`store.PITReport.DroppedUnknown`）——
	// 数据不可用就要显式失败，不许把它们当成「没有这一天」
	// （ADR-049 D4：缺时点/降级必须显式）。
	ErrPITKnowledgeTimeMissing = errors.New("serving: bar source returned rows without knowledge_time")
)
