package httpapi

// research_universe.go 是 V3 M0 UniverseSpec owner 的 HTTP 面
// （设计 `v3-0-m0-implementation-design.md` §7.2）：
//
//	POST /internal/research/universes                    登记（内部写，hash 校验）
//	GET  /internal/research/universes/{id}/{version}     读回（只读）
//	POST /internal/research/universes/{id}/{version}/resolve  按 as_of 解析成员
//
// 判定不在本层：严格解码 / 契约校验 / canonical+hash 重算在
// `internal/universe`，不可变登记与读回在 `internal/store`。本层只做
// 参数解析、哨兵 → HTTP 状态码映射与 JSON 编码。
//
// 两条边界必须显式写在响应里，不能被「看起来像普通数据集」的字段掩盖：
//   - resolve 恒回 `pit_assertion=not_asserted` 且 `pit_eligible=false`；
//     显式 symbols 不是历史 Universe PIT 合格，bar 读取仍走 ReadBarsAsOf。
//   - 缺 listing 数据 / 与 market.stocks 窗口不一致 ⇒ 该票 `unavailable`
//     且整体 `status=incomplete`，绝不放行。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"tellurion-data/internal/serving"
	"tellurion-data/internal/store"
	"tellurion-data/internal/universe"
)

// maxUniverseSpecBytes 是登记请求体的上限。50 票夹具约 15 KB；1 MiB 足够
// 容纳逐票来源说明，同时不让「整市场动态池」从这条内部写面挤进来。
const maxUniverseSpecBytes = 1 << 20

// UniverseSpecRegistry 是登记面的读写端口（`*store.UniverseSpecStore` 实现）。
// nil = 未接线 ⇒ 三条端点全部 503（与既有 fail-closed 口径一致）。
type UniverseSpecRegistry interface {
	Register(ctx context.Context, rec universe.Record) (bool, error)
	Get(ctx context.Context, universeID, version string) (universe.Record, error)
}

// UniverseListingWindows 是解析所需的上市窗口读面（`*store.Store` 实现）。
type UniverseListingWindows interface {
	ListingWindows(ctx context.Context, tradeDate time.Time) ([]serving.ListingWindow, error)
}

// WithUniverseSpecs 装配 UniverseSpec 登记面与解析用的市场窗口读面。
//
// 两个端口分开注入：登记面必须是可写 PG（`UniverseSpecStore`），窗口读面
// 复用只读 `store.Store`；任一为 nil 时对应端点 503，不假装「空票池」。
func WithUniverseSpecs(registry UniverseSpecRegistry, windows UniverseListingWindows) Option {
	return func(s *Server) {
		s.universeSpecs = registry
		s.universeWindows = windows
	}
}

// universeRegistrationBody 是登记响应：回显身份坐标与服务端首次登记时刻。
type universeRegistrationBody struct {
	UniverseID          string    `json:"universe_id"`
	Version             string    `json:"version"`
	ContentHash         string    `json:"content_hash"`
	RegistrationMode    string    `json:"registration_mode"`
	EvidenceEligibility string    `json:"evidence_eligibility"`
	PITAssertion        string    `json:"pit_assertion"`
	Created             bool      `json:"created"`
	CreatedAt           time.Time `json:"created_at"`
}

// universeReadBody 是读回响应：`canonical` 是库内规范字节原样（不含
// `content_hash`，hash 在顶层单独回显），client 可据此逐字节对拍。
type universeReadBody struct {
	UniverseID          string          `json:"universe_id"`
	Version             string          `json:"version"`
	ContentHash         string          `json:"content_hash"`
	Canonical           json.RawMessage `json:"canonical"`
	RegistrationMode    string          `json:"registration_mode"`
	EvidenceEligibility string          `json:"evidence_eligibility"`
	PITAssertion        string          `json:"pit_assertion"`
	CreatedAt           time.Time       `json:"created_at"`
}

// universeResolveRequest 是解析请求体。只接受 `as_of`，未知字段一律拒。
type universeResolveRequest struct {
	AsOf string `json:"as_of"`
}

// handleRegisterUniverse 是 `POST /internal/research/universes`。
//
// 幂等语义：
//   - 同身份同 hash 重复提交 ⇒ 200（created=false，保留首次 created_at）；
//   - 同身份异内容 ⇒ 409 universe_immutable；
//   - 同 hash 异身份 ⇒ 409 hash_conflict；
//   - hash 缺失/不符 ⇒ 400 hash_mismatch（服务端不补派生值）。
func (s *Server) handleRegisterUniverse(w http.ResponseWriter, r *http.Request) {
	if !s.dependencyReady(w) {
		return
	}
	if s.universeSpecs == nil {
		writeDependency(w, "universe spec registry is not wired (no PG store)")
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxUniverseSpecBytes))
	if err != nil {
		writeError(w, fmt.Errorf("%w: body exceeds %d bytes or is unreadable: %v",
			universe.ErrInvalidSpec, maxUniverseSpecBytes, err))
		return
	}
	cs, err := universe.Parse(body)
	if err != nil {
		writeError(w, err)
		return
	}

	rec := universe.NewRecord(cs)
	created, err := s.universeSpecs.Register(r.Context(), rec)
	if err != nil {
		writeError(w, err)
		return
	}
	// 读回是为了拿到首次 created_at（幂等命中时不覆盖首次可见时刻）。
	stored, err := s.universeSpecs.Get(r.Context(), rec.UniverseID, rec.Version)
	if err != nil {
		writeError(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, universeRegistrationBody{
		UniverseID:          stored.UniverseID,
		Version:             stored.Version,
		ContentHash:         stored.ContentHash,
		RegistrationMode:    stored.RegistrationMode,
		EvidenceEligibility: stored.EvidenceEligibility,
		PITAssertion:        stored.PITAssertion,
		Created:             created,
		CreatedAt:           stored.CreatedAt,
	})
}

// handleGetUniverse 是 `GET /internal/research/universes/{id}/{version}`。
func (s *Server) handleGetUniverse(w http.ResponseWriter, r *http.Request) {
	if !s.dependencyReady(w) {
		return
	}
	if s.universeSpecs == nil {
		writeDependency(w, "universe spec registry is not wired (no PG store)")
		return
	}

	rec, err := s.universeSpecs.Get(r.Context(), r.PathValue("id"), r.PathValue("version"))
	if err != nil {
		writeError(w, err)
		return
	}
	cs, err := universe.ValidateRecord(rec)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, universeReadBody{
		UniverseID:          rec.UniverseID,
		Version:             rec.Version,
		ContentHash:         rec.ContentHash,
		Canonical:           json.RawMessage(cs.Canonical),
		RegistrationMode:    rec.RegistrationMode,
		EvidenceEligibility: rec.EvidenceEligibility,
		PITAssertion:        rec.PITAssertion,
		CreatedAt:           rec.CreatedAt,
	})
}

// handleResolveUniverse 是 `POST /internal/research/universes/{id}/{version}/resolve`。
//
// 请求体：`{"as_of":"YYYY-MM-DD"}`。响应 200 恒为研究口径，即便部分/全部票
// 不可判：`status=incomplete` + 逐票 `unavailable` 是明确状态，不是错误。
// 只有 as_of 越界/格式坏、登记不存在或库内完整性失败才 4xx/5xx。
func (s *Server) handleResolveUniverse(w http.ResponseWriter, r *http.Request) {
	if !s.dependencyReady(w) {
		return
	}
	if s.universeSpecs == nil {
		writeDependency(w, "universe spec registry is not wired (no PG store)")
		return
	}
	if s.universeWindows == nil {
		writeDependency(w, "universe listing windows are not wired (no PG reader)")
		return
	}

	req, err := decodeUniverseResolveRequest(w, r)
	if err != nil {
		writeError(w, err)
		return
	}
	asOf, err := time.Parse("2006-01-02", req.AsOf)
	if err != nil || asOf.Format("2006-01-02") != req.AsOf {
		writeError(w, fmt.Errorf("%w: %q", universe.ErrInvalidAsOf, req.AsOf))
		return
	}

	rec, err := s.universeSpecs.Get(r.Context(), r.PathValue("id"), r.PathValue("version"))
	if err != nil {
		writeError(w, err)
		return
	}
	cs, err := universe.ValidateRecord(rec)
	if err != nil {
		writeError(w, err)
		return
	}

	// 取全市场窗口（tradeDate 零值 = 全量，含已退市票）：解析必须能同时看到
	// 上市与退市两端，只取「当日仍在市」会让退市票直接消失、无法证明是
	// 已知退市还是缺数据。
	windows, err := s.universeWindows.ListingWindows(r.Context(), time.Time{})
	if err != nil {
		writeError(w, err)
		return
	}
	bySymbol := make(map[string]universe.MarketWindow, len(windows))
	for _, win := range windows {
		bySymbol[win.Symbol] = universe.MarketWindow{
			Symbol:     win.Symbol,
			ListDate:   win.ListDate,
			DelistDate: win.DelistDate,
		}
	}

	res, err := universe.Resolve(cs, asOf, bySymbol)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// decodeUniverseResolveRequest 严格解析 resolve 请求体（未知字段/尾部内容都拒）。
func decodeUniverseResolveRequest(w http.ResponseWriter, r *http.Request) (universeResolveRequest, error) {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxUniverseSpecBytes))
	dec.DisallowUnknownFields()
	var req universeResolveRequest
	if err := dec.Decode(&req); err != nil {
		return universeResolveRequest{}, fmt.Errorf("%w: body must be {\"as_of\":\"YYYY-MM-DD\"}: %v",
			universe.ErrInvalidAsOf, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return universeResolveRequest{}, fmt.Errorf("%w: request body has trailing content", universe.ErrInvalidAsOf)
	}
	if req.AsOf == "" {
		return universeResolveRequest{}, fmt.Errorf("%w: as_of is required", universe.ErrInvalidAsOf)
	}
	return req, nil
}

// 编译期自证：登记面实现与窗口读面实现满足本文件的端口。
var (
	_ UniverseSpecRegistry   = (*store.UniverseSpecStore)(nil)
	_ UniverseListingWindows = (*store.Store)(nil)
)
