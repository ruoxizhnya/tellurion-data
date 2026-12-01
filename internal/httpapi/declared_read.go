package httpapi

// 本文件是**声明驱动读面**的 HTTP 端点（DATA-READ-SPEC-REGISTRY）。
//
// 一条路由服务所有已声明读面形状的新 data_type：`GET /declared/{data_type}`。
// 它不是「万能端点」——表名、列集、区间列、PIT 锚点全部来自模块在挂载期声明、
// 且经挂载期与启动期两道校验的形状；请求里只能选 data_type 与时间窗，
// **不能**指定表或列。没有声明的 data_type 一律 404，不猜、不兜底。
//
// 响应口径与写面一致：
//   - NULL 原样出 `null`（未披露就是未披露，不做 `COALESCE`）；
//   - `dropped_by_pit` 报「可见时刻缺失或晚于 as_of」被挡下的行数——
//     `0 行` 与 `N 行不可见` 必须可分。

import (
	"fmt"
	"net/http"
	"time"

	"tellurion-data/internal/serving"
)

// DeclaredRead 返回按 data_type 声明读出的行。未注解读面端口 ⇒ 503。
func (s *Server) handleDeclaredRead(w http.ResponseWriter, r *http.Request) {
	if s.declared == nil {
		writeDependency(w, "declared read face is not wired")
		return
	}
	if !s.dependencyReady(w) {
		return
	}
	query := r.URL.Query()
	from, err := parseTimeParam(query, "start_date")
	if err != nil {
		writeError(w, err)
		return
	}
	to, err := parseTimeParam(query, "end_date")
	if err != nil {
		writeError(w, err)
		return
	}
	if to.Before(from) {
		writeError(w, fmt.Errorf("%w: end_date is before start_date", serving.ErrInvalidParameter))
		return
	}
	asOf, err := parseTimeParam(query, "as_of")
	if err != nil {
		writeError(w, err)
		return
	}

	result, err := s.declared.ReadDeclared(r.Context(), r.PathValue("data_type"), from, to, asOf)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, declaredReadResponse{
		DataType:     result.DataType,
		Columns:      result.Columns,
		Rows:         result.Rows,
		DroppedByPIT: result.Dropped,
		AsOf:         asOf.UTC().Format(time.RFC3339),
		PITRule:      "visible <= as_of，锚点列由 data_type 的读面声明给出",
	})
}

// declaredReadResponse 是 `GET /declared/{data_type}` 的响应体。
//
// `Columns` 显式给出列名与顺序：行是原始表行（`map` 无序），消费方靠它
// 还原声明的列序，也才知道哪些列可能为 `null`。
type declaredReadResponse struct {
	DataType     string           `json:"data_type"`
	Columns      []string         `json:"columns"`
	Rows         []map[string]any `json:"rows"`
	DroppedByPIT int              `json:"dropped_by_pit"`
	AsOf         string           `json:"as_of"`
	PITRule      string           `json:"pit_rule"`
}
