package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"

	"tellurion-data/internal/serving"
)

// 本文件是 **G3 只读兼容面**（SVC-DATA-G3，2026-11-10）。
//
// 背景：core 的 `pkg/marketdata/http_provider.go` 仍按旧 cmd/data 的只读路由
// 取数（`/ohlcv/{symbol}`、`/stocks`、`/index/{code}/constituents`、
// `/api/v1/trading/calendar`、`/api/v1/stocks/{symbol}`、
// `POST /api/v1/ohlcv/bulk`）。旧服务已随 core 的数据面退役删除，这些路由在
// 本服务里**不存在**，读链实际是 404。
//
// 注意 `GET /fundamental/{symbol}` **不在**这组里（2026-11-12 归属裁决）：
// `stock_fundamentals` 是 core 自己的表（DDL 在 `pkg/storage/postgres.go`，
// 写者/读者都在 core）。本服务此前把它读成 `market.stock_fundamentals`，
// 而那张表从未建立 —— 空态被冒成 500。裁决后由 core 的
// `GET /api/fundamental/{symbol}` 读回 `public.stock_fundamentals`，本服务
// 删除该读路径，不补空表。
//
// 主任裁决（2026-11-10）：由本服务补上这组**只读兼容端点**，core 零改。它
// 推翻了 K1「data 不补齐 core 的 5 条旧读面」的字面口径，理由写在
// `docs/TASKS.md` SVC-DATA-G3 的施工记录里（产品读链优先，且这些形状是逐表
// 兼容、不是新的供给面）。
//
// 与供给面（`/datasets/resolve`）的分工：这里**不做** PIT 过滤、频率聚合、
// 快照哈希，只按表读、按旧字段名编码。任何新调用方都应该用供给面。

// WithDeclaredReads 注入声明驱动读面端口（DATA-READ-SPEC-REGISTRY）。
// nil = 没有声明任何新 data_type（`GET /declared/{data_type}` 503，其余面不受影响）。
func WithDeclaredReads(reader serving.DeclaredReader) Option {
	return func(s *Server) { s.declared = reader }
}

// WithLegacyReader 注入 G3 只读兼容面的端口。nil = 未接线 ⇒ 这组端点 503。
func WithLegacyReader(reader serving.LegacyReader) Option {
	return func(s *Server) { s.legacy = reader }
}

// legacyReadAsOf 是「没有 as_of 参数」的旧读面的缺省时点。
//
// `GET /index/{code}/constituents` 的旧形状没有时点参数，语义就是「现在的
// 成分」；这里显式读一次墙钟（store 层不读钟），并截到 UTC 日期。
func legacyReadAsOf() time.Time {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

// handleLegacyOHLCV 是 `GET /ohlcv/{symbol}`：core 的日线读面。
func (s *Server) handleLegacyOHLCV(w http.ResponseWriter, r *http.Request) {
	if !s.legacyReady(w, s.legacy) {
		return
	}
	q := r.URL.Query()
	from, err := parseCompactDateParam(q, "start_date")
	if err != nil {
		writeError(w, err)
		return
	}
	to, err := parseCompactDateParam(q, "end_date")
	if err != nil {
		writeError(w, err)
		return
	}
	bars, err := s.legacy.ReadBars(r.Context(), []string{r.PathValue("symbol")}, from, to, market.Freq1d)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ohlcv": bars})
}

// handleLegacyStocks 是 `GET /stocks[?exchange=]`。
//
// `latest_date` 是 2026-11-12 裁的**派生增加**：core 的 `/api/stocks/count`
// 需要「最近有数据的交易日」，而该信息本就在本仓读面（日线最大值）里，
// 不应为此新增一个端点。空库时为 null，不是 1970。
func (s *Server) handleLegacyStocks(w http.ResponseWriter, r *http.Request) {
	if !s.legacyReady(w, s.legacy) {
		return
	}
	stocks, err := s.legacy.Stocks(r.Context(), r.URL.Query().Get("exchange"))
	if err != nil {
		writeError(w, err)
		return
	}
	body := map[string]any{"stocks": stocks}
	if day, found, err := s.legacy.LatestTradeDate(r.Context()); err != nil {
		writeError(w, err)
		return
	} else if found {
		body["latest_date"] = day.Format("2006-01-02")
	} else {
		body["latest_date"] = nil
	}
	writeJSON(w, http.StatusOK, body)
}

// handleLegacyStock 是 `GET /api/v1/stocks/{symbol}`；不在库里 ⇒ 404。
func (s *Server) handleLegacyStock(w http.ResponseWriter, r *http.Request) {
	if !s.legacyReady(w, s.legacy) {
		return
	}
	stock, found, err := s.legacy.Stock(r.Context(), r.PathValue("symbol"))
	if err != nil {
		writeError(w, err)
		return
	}
	if !found {
		writeNotFound(w, "stock not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stock": stock})
}

// handleLegacyConstituents 是 `GET /index/{code}/constituents[?date=YYYYMMDD][&history=1]`。
//
// 两种读法：
//   - 默认（可带 `date`）：返回该时点生效的成分——`in_date <= as_of AND
//     (out_date IS NULL OR out_date > as_of)`，与 core 旧读面「现在的成分」
//     语义一致；
//   - `history=1`：返回该指数的全部 `[in_date, out_date)` 区间行，供票池解析
//     方按回测区间自己筛时点成分（只拿一期无法还原历史票池）。
//
// 口径自报：`pit_eligible` 不再写死。默认模式 = 该指数已有派生区间（存在
// `out_date` 非空行）且 `as_of ∈ [history_from, today]`；历史模式 = 是否已有
// 派生区间。即便 true，粒度也是**月末快照**——月内进出看不到，`usage` 里写明。
func (s *Server) handleLegacyConstituents(w http.ResponseWriter, r *http.Request) {
	if !s.legacyReady(w, s.legacy) {
		return
	}
	code := r.PathValue("code")
	q := r.URL.Query()

	from, hasHistory, err := s.legacy.IndexConstituentCoverage(r.Context(), code)
	if err != nil {
		writeError(w, err)
		return
	}

	if q.Get("history") == "1" || strings.EqualFold(q.Get("history"), "true") {
		items, err := s.legacy.IndexConstituentHistory(r.Context(), code)
		if err != nil {
			writeError(w, err)
			return
		}
		body := map[string]any{
			"constituents": items,
			"pit_eligible": hasHistory,
			"usage":        "monthly snapshots; membership intervals derived from adjacent month-end observations (no intra-month change dates)",
		}
		addConstituentCoverage(body, from, hasHistory)
		writeJSON(w, http.StatusOK, body)
		return
	}

	asOf := legacyReadAsOf()
	if raw := q.Get("date"); raw != "" {
		parsed, parseErr := time.Parse("20060102", raw)
		if parseErr != nil {
			writeError(w, fmt.Errorf("%w: date %q is not YYYYMMDD", serving.ErrInvalidParameter, raw))
			return
		}
		asOf = parsed
	}
	items, err := s.legacy.IndexConstituents(r.Context(), code, asOf)
	if err != nil {
		writeError(w, err)
		return
	}
	// PIT 可用的判据要带区间：早于 history_from 解析不出成分（未知 ≠ 空池），
	// 晚于今天则不属于回测域；两者都不报 true。
	pitEligible := hasHistory && !asOf.Before(from) && !asOf.After(legacyReadAsOf())
	body := map[string]any{
		"constituents": items,
		"as_of":        asOf.Format("2006-01-02"),
		"pit_eligible": pitEligible,
		"usage":        "as_of within [history_from, today] resolves membership from month-end snapshot intervals; before history_from it is empty",
	}
	addConstituentCoverage(body, from, hasHistory)
	writeJSON(w, http.StatusOK, body)
}

// addConstituentCoverage 只在确有区间数据时带 `history_from`（空态不编日期）。
func addConstituentCoverage(body map[string]any, from time.Time, hasHistory bool) {
	if hasHistory && !from.IsZero() {
		body["history_from"] = from.Format("2006-01-02")
	}
}

// handleLegacyCalendar 是 `GET /api/v1/trading/calendar?start=YYYY-MM-DD&end=YYYY-MM-DD`。
// 空窗口返回空数组（core 的 `IsTradingDay` 以「是否在数组里」为判据）。
func (s *Server) handleLegacyCalendar(w http.ResponseWriter, r *http.Request) {
	if !s.legacyReady(w, s.legacy) {
		return
	}
	q := r.URL.Query()
	from, err := parseISODateParam(q, "start")
	if err != nil {
		writeError(w, err)
		return
	}
	to, err := parseISODateParam(q, "end")
	if err != nil {
		writeError(w, err)
		return
	}
	days, err := s.legacy.TradingDays(r.Context(), from, to)
	if err != nil {
		writeError(w, err)
		return
	}
	out := make([]string, 0, len(days))
	for _, d := range days {
		out = append(out, d.Format("2006-01-02"))
	}
	writeJSON(w, http.StatusOK, map[string]any{"trading_days": out})
}

// legacyBulkRequest 是 `POST /api/v1/ohlcv/bulk` 的请求体（旧字段名）。
type legacyBulkRequest struct {
	Symbols   []string `json:"symbols"`
	StartDate string   `json:"start_date"`
	EndDate   string   `json:"end_date"`
}

// legacyBulkResult 是逐票结果；Error 非空时 core 跳过该票（不整体失败）。
type legacyBulkResult struct {
	Symbol string         `json:"symbol"`
	OHLCV  []market.OHLCV `json:"ohlcv"`
	Error  string         `json:"error,omitempty"`
}

// handleLegacyBulk 是 `POST /api/v1/ohlcv/bulk`（旧批量日线读面）。
func (s *Server) handleLegacyBulk(w http.ResponseWriter, r *http.Request) {
	if !s.legacyReady(w, s.legacy) {
		return
	}
	var req legacyBulkRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, err)
		return
	}
	if len(req.Symbols) == 0 {
		writeError(w, fmt.Errorf("%w: symbols", serving.ErrMissingParameter))
		return
	}
	from, err := parseCompactDate(req.StartDate, "start_date")
	if err != nil {
		writeError(w, err)
		return
	}
	to, err := parseCompactDate(req.EndDate, "end_date")
	if err != nil {
		writeError(w, err)
		return
	}
	results := make([]legacyBulkResult, 0, len(req.Symbols))
	for _, symbol := range req.Symbols {
		bars, err := s.legacy.ReadBars(r.Context(), []string{symbol}, from, to, market.Freq1d)
		if err != nil {
			results = append(results, legacyBulkResult{Symbol: symbol, Error: err.Error()})
			continue
		}
		results = append(results, legacyBulkResult{Symbol: symbol, OHLCV: bars})
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

// listingWindowBody 是一条上市窗口的 JSON 形状。日期一律 `YYYY-MM-DD`；
// `list_date: null` = 上市日未知（调用方不做左端过滤），
// `delist_date: null` = 尚未退市。
type listingWindowBody struct {
	ListDate   *string `json:"list_date"`
	DelistDate *string `json:"delist_date"`
	Delisted   bool    `json:"delisted"`
	Status     string  `json:"status"`
}

// handleLegacyListingWindows 是
// `GET /api/v1/stocks/listing-windows[?trade_date=YYYY-MM-DD]`。
//
// 用途（台账 `CORE-LISTING-SEED-UNWIRED`）：core 的 `SetListingWindows` 在真实
// run 里没有调用者，幸存者偏差修正从未生效。本端点给出**全量**上市窗口
// （含已退市票），core 装配层取一次即可注入。
//
// 两种模式：
//   - 不带 `trade_date`：返回全市场（含退市票），`windows` 就是
//     `map[symbol]{list_date, delist_date, delisted, status}`；
//   - 带 `trade_date`：只返回当日仍在市的票（`list_date <= trade_date <=
//     delist_date`，退市日当天仍算在市），可直接当「当日股票池」消费。
//
// `as_of` 是本响应生成日（UTC），不是数据截止日——`stocks` 是当前快照，
// 没有历史版本；已退市票的窗口靠 `delist_date` 表达，而不是快照回放。
func (s *Server) handleLegacyListingWindows(w http.ResponseWriter, r *http.Request) {
	if !s.legacyReady(w, s.legacy) {
		return
	}
	tradeDate, err := parseOptionalListingDate(r.URL.Query().Get("trade_date"))
	if err != nil {
		writeError(w, err)
		return
	}
	windows, err := s.legacy.ListingWindows(r.Context(), tradeDate)
	if err != nil {
		writeError(w, err)
		return
	}
	body := make(map[string]listingWindowBody, len(windows))
	for _, win := range windows {
		body[win.Symbol] = listingWindowBody{
			ListDate:   formatDatePtr(win.ListDate),
			DelistDate: formatTimePtr(win.DelistDate),
			Delisted:   win.Delisted,
			Status:     win.Status,
		}
	}
	resp := map[string]any{
		"as_of":   legacyReadAsOf().Format("2006-01-02"),
		"count":   len(body),
		"windows": body,
	}
	if tradeDate.IsZero() {
		resp["trade_date"] = nil
	} else {
		resp["trade_date"] = tradeDate.Format("2006-01-02")
	}
	writeJSON(w, http.StatusOK, resp)
}

// parseOptionalListingDate 接受 `YYYY-MM-DD` 或 `YYYYMMDD`；空 = 零值（全市场）。
// 空串**不是**参数缺失错误：两种模式由「给不给日期」区分。
func parseOptionalListingDate(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{"2006-01-02", "20060102"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%w: trade_date %q is not YYYY-MM-DD or YYYYMMDD",
		serving.ErrInvalidParameter, raw)
}

// formatDatePtr 把日期编码成 `YYYY-MM-DD`；零值 ⇒ null（未知，不是 1970）。
func formatDatePtr(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := t.Format("2006-01-02")
	return &s
}

// formatTimePtr 同上，入参可空。
func formatTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	return formatDatePtr(*t)
}

// legacyReady 是这组端点的统一前置：依赖可用门 + 端口接线检查。
func (s *Server) legacyReady(w http.ResponseWriter, reader serving.LegacyReader) bool {
	if !s.dependencyReady(w) {
		return false
	}
	if reader == nil {
		writeDependency(w, "legacy read面 is not wired (no PG store)")
		return false
	}
	return true
}

// writeNotFound 用与其它错误一致的 JSON 形状回 404。
func writeNotFound(w http.ResponseWriter, message string) {
	writeJSON(w, http.StatusNotFound, errorBody{Error: errPayload{Code: "not_found", Message: message}})
}

// parseCompactDateParam 解析必填的 YYYYMMDD 参数。
func parseCompactDateParam(q url.Values, name string) (time.Time, error) {
	return parseCompactDate(q.Get(name), name)
}

func parseCompactDate(raw, name string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, fmt.Errorf("%w: %s", serving.ErrMissingParameter, name)
	}
	t, err := time.Parse("20060102", raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: %s %q is not YYYYMMDD", serving.ErrInvalidParameter, name, raw)
	}
	return t, nil
}

// parseISODateParam 解析必填的 YYYY-MM-DD 参数（日历读面用）。
func parseISODateParam(q url.Values, name string) (time.Time, error) {
	raw := q.Get(name)
	if raw == "" {
		return time.Time{}, fmt.Errorf("%w: %s", serving.ErrMissingParameter, name)
	}
	t, err := time.Parse("2006-01-02", raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: %s %q is not YYYY-MM-DD", serving.ErrInvalidParameter, name, raw)
	}
	return t, nil
}

// decodeJSON 解析有界请求体（与 /ingest/points 同口径：拒绝未知字段）。
func decodeJSON(w http.ResponseWriter, r *http.Request, dest any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxIngestBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dest); err != nil {
		return fmt.Errorf("%w: body is not valid JSON: %v", serving.ErrInvalidParameter, err)
	}
	return nil
}
