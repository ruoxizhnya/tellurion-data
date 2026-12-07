package universe

import "errors"

// UniverseSpec owner 的 fail-closed 哨兵。
//
// 这些错误是 data 侧的**分诊口径**，与 contracts/research 的纯形状哨兵分开：
// 契约只回答「形状/ hash 是否成立」，本包把它的哨兵翻译成 HTTP 面能稳定映射的
// 类别（`unknown_field` / `unknown_enum` / `hash_mismatch` / …）。
// `docs/api-schema.md` §5 的错误码与这里一一对应；哨兵只增不删、不改语义。
var (
	// ErrUnknownField 是严格解码遇到未登记字段 / 尾部多余内容。
	ErrUnknownField = errors.New("universe: unknown field")
	// ErrUnknownEnum 是枚举值不在 M0 冻结词表。
	ErrUnknownEnum = errors.New("universe: unknown enum")
	// ErrInvalidVersion 是 version 缺失或不等于 v1。
	ErrInvalidVersion = errors.New("universe: unsupported version")
	// ErrHashMismatch 是 content_hash 缺失、形状不合法或与重算值不符。
	// 设计 §1.3 把「缺失」与「不匹配」都归到同一拒绝档：不得用空串补齐。
	ErrHashMismatch = errors.New("universe: content_hash mismatch or missing")
	// ErrInvalidSpec 是形状不自洽（缺字段、日期倒序、成员集合不一致等）。
	ErrInvalidSpec = errors.New("universe: invalid UniverseSpec")
	// ErrNotFound 是 (universe_id, version) 未登记（404，不是查询失败）。
	ErrNotFound = errors.New("universe: UniverseSpec is not registered")
	// ErrImmutable 是同一 (universe_id, version) 已登记为另一份内容：
	// 登记即冻结，修订只能新版本（409）。
	ErrImmutable = errors.New("universe: UniverseSpec identity is immutable")
	// ErrHashConflict 是同一 content_hash 已挂在另一身份上（409）：
	// 同字节不得用两个名字冒充两份票池。
	ErrHashConflict = errors.New("universe: content_hash is already registered under another identity")
	// ErrIntegrity 是库内 canonical 与登记元数据/hash 不符（500）：
	// 只读面拒绝把一个被改坏的登记账当成合法版本。
	ErrIntegrity = errors.New("universe: stored canonical content does not match its hash")
	// ErrInvalidAsOf 是 as_of 不是 `YYYY-MM-DD`。
	ErrInvalidAsOf = errors.New("universe: as_of is not a YYYY-MM-DD date")
	// ErrAsOfOutOfRange 是 as_of 落在票池生效区间之外（400）：
	// 不拿「区间外的某天」猜一个最近的版本。
	ErrAsOfOutOfRange = errors.New("universe: as_of is outside the universe effective range")
)
