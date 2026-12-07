package universe

// spec.go 是 data 侧对 contracts/research 的**唯一适配层**：
//
//   - 形状、canonical、hash、Validate 全部由 `tellurion-contracts/research` 提供；
//     本包不复制任何字段/编码规则（设计 §3「编码只在这里做一次」）；
//   - 本包只做三件契约不做的事：① 把契约哨兵翻译成 data 的分诊哨兵；
//     ② 把登记行与 canonical 绑定（读回时重算并逐字节比对）；
//     ③ 解析/登记所需的记录形状（Record）。
//
// 严禁在此另建 `UniverseSpec` 镜像类型：镜像一旦漂移，data 会拿旧形状去
// 校验新契约，而 hash 看起来仍然「自洽」。

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	research "github.com/ruoxizhnya/tellurion-contracts/research"
)

// CanonicalSpec 是一份已通过契约校验的 UniverseSpec 及其规范字节/派生 hash。
type CanonicalSpec struct {
	Spec      research.UniverseSpec
	Canonical string
	Hash      string
}

// Record 是 `market.universe_specs` 的一行（canonical 是内容真源）。
//
// 派生列只用于 SQL 层可见性（研究用途 / 非 PIT）；读面必须用
// `ValidateRecord` 重算 canonical 并逐列比对，不信任列值本身。
type Record struct {
	UniverseID          string
	Version             string
	ContentHash         string
	Canonical           string
	RegistrationMode    string
	EvidenceEligibility string
	PITAssertion        string
	CreatedAt           time.Time
}

// NewRecord 从契约校验过的 spec 构造登记行。
func NewRecord(cs CanonicalSpec) Record {
	return Record{
		UniverseID:          cs.Spec.UniverseID,
		Version:             cs.Spec.Version,
		ContentHash:         cs.Hash,
		Canonical:           cs.Canonical,
		RegistrationMode:    string(cs.Spec.RegistrationMode),
		EvidenceEligibility: string(cs.Spec.EvidenceEligibility),
		PITAssertion:        string(cs.Spec.PITAssertion),
	}
}

// Parse 严格解码 + 契约校验 + 派生 canonical/hash。
//
// `research.ParseUniverseSpec` 已经是 DisallowUnknownFields + 尾部检查 +
// Validate（含 content_hash 比对）的唯一实现；本包只翻译哨兵。客户端提交的
// content_hash 缺失或不符都在这里被拒 —— 服务端不替调用方补一个派生值。
func Parse(raw []byte) (CanonicalSpec, error) {
	spec, err := research.ParseUniverseSpec(raw)
	if err != nil {
		return CanonicalSpec{}, classify(err)
	}
	canonical, err := spec.CanonicalBytes()
	if err != nil {
		return CanonicalSpec{}, classify(err)
	}
	hash, err := spec.Hash()
	if err != nil {
		return CanonicalSpec{}, classify(err)
	}
	return CanonicalSpec{Spec: spec, Canonical: string(canonical), Hash: hash}, nil
}

// Decode 把库内 canonical TEXT + 已登记 hash 读回成契约形状。
//
// canonical 本身不含 `content_hash`（hash 是 canonical 的派生值，不是被编码
// 的字段）。这里把登记 hash 以 JSON 字段的形式补回去交给契约的唯一 Parse：
// 于是「严格字段集」「hash 重算」两条都仍由 contracts 判定。
// 随后再要求重算出的 canonical 与库内字节**逐字节相等**：编码一旦漂移，
// 同一份内容会悄悄得到两个 hash，这正是设计 §3.1 要挡的。
func Decode(canonical, contentHash string) (CanonicalSpec, error) {
	if contentHash == "" {
		return CanonicalSpec{}, fmt.Errorf("%w: stored content_hash is empty", ErrIntegrity)
	}
	if len(canonical) < 2 || canonical[len(canonical)-1] != '}' {
		return CanonicalSpec{}, fmt.Errorf("%w: stored canonical bytes are not a JSON object", ErrIntegrity)
	}
	quotedHash, err := json.Marshal(contentHash)
	if err != nil {
		return CanonicalSpec{}, fmt.Errorf("%w: encode content_hash: %v", ErrIntegrity, err)
	}
	raw := canonical[:len(canonical)-1] + `,"content_hash":` + string(quotedHash) + `}`

	spec, err := research.ParseUniverseSpec([]byte(raw))
	if err != nil {
		// 这是**库内**字节，不是调用方报文：任何形状/hash 失败都是完整性失败
		// （500），不能降级成「调用方参数错误」（400）。
		return CanonicalSpec{}, fmt.Errorf("%w: stored canonical is invalid: %v", ErrIntegrity, classify(err))
	}
	recomputed, err := spec.CanonicalBytes()
	if err != nil {
		return CanonicalSpec{}, fmt.Errorf("%w: stored canonical is invalid: %v", ErrIntegrity, classify(err))
	}
	if string(recomputed) != canonical {
		return CanonicalSpec{}, fmt.Errorf("%w: canonical bytes do not round-trip", ErrIntegrity)
	}
	hash, err := spec.Hash()
	if err != nil {
		return CanonicalSpec{}, fmt.Errorf("%w: stored canonical is invalid: %v", ErrIntegrity, classify(err))
	}
	return CanonicalSpec{Spec: spec, Canonical: canonical, Hash: hash}, nil
}

// ValidateRecord 校验一条登记行：canonical/hash 成立，且派生列与 canonical
// 一致。任何一项不符都是库内完整性失败（500），不得降级成「查不到」。
func ValidateRecord(rec Record) (CanonicalSpec, error) {
	cs, err := Decode(rec.Canonical, rec.ContentHash)
	if err != nil {
		return CanonicalSpec{}, err
	}
	if cs.Spec.UniverseID != rec.UniverseID ||
		cs.Spec.Version != rec.Version ||
		string(cs.Spec.RegistrationMode) != rec.RegistrationMode ||
		string(cs.Spec.EvidenceEligibility) != rec.EvidenceEligibility ||
		string(cs.Spec.PITAssertion) != rec.PITAssertion {
		return CanonicalSpec{}, fmt.Errorf("%w: registry columns disagree with canonical (id=%s version=%s)",
			ErrIntegrity, rec.UniverseID, rec.Version)
	}
	return cs, nil
}

// classify 把 contracts/research 的纯形状哨兵翻译成 data 的分诊哨兵。
//
// 契约错误文本带字段名/期望值，原样保留在 message 里；调用方只按 errors.Is
// 分类，不做字符串匹配。
func classify(err error) error {
	switch {
	case errors.Is(err, research.ErrUnknownField):
		return fmt.Errorf("%w: %v", ErrUnknownField, err)
	case errors.Is(err, research.ErrInvalidVersion):
		return fmt.Errorf("%w: %v", ErrInvalidVersion, err)
	case errors.Is(err, research.ErrInvalidEnum):
		return fmt.Errorf("%w: %v", ErrUnknownEnum, err)
	case errors.Is(err, research.ErrHashMissing), errors.Is(err, research.ErrHashMismatch):
		return fmt.Errorf("%w: %v", ErrHashMismatch, err)
	case errors.Is(err, research.ErrInvalidSpec):
		return fmt.Errorf("%w: %v", ErrInvalidSpec, err)
	default:
		return fmt.Errorf("%w: %v", ErrInvalidSpec, err)
	}
}
