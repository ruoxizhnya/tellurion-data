package serving

// 本文件是**声明驱动读面**的端口（DATA-READ-SPEC-REGISTRY）。
//
// 为什么要有它：写面早已按声明执行（`ingest.WriteSpec`），但读面此前只认
// `market.ohlcv_daily_qfq` 这一张表——新 data_type 进得来、读不出去。
// 现在模块可以声明「区间列 + 可见时间锚点」（`ingest.ReadSpec`），读面按声明
// 取数。
//
// 口径（与写面一致，不许打折）：
//   - **NULL 原样出**：未披露就是 `nil`（JSON `null`），本层不做 `COALESCE`；
//   - **PIT 由声明的锚点列推**：只返回 `visible_column <= as_of` 的行，
//     被挡下的行**计数**返回（`Dropped`），不许当成「这段时间没有数据」；
//   - **只透传**：不解释单位、不复权、不做重采样、不跨表联查。要这些语义
//     就得改 `internal/serving`，见 ADR-0016「新数据类型仍然必须改哪一处」。

import (
	"context"
	"errors"
	"time"
)

// ErrDataTypeNotDeclared 是该 data_type 没有读面声明（或根本没挂载）。
//
// 与「没有数据」必须分开：前者是装配问题（404），后者是空结果（200 + 空数组）。
var ErrDataTypeNotDeclared = errors.New("serving: data_type has no declared read shape")

// DeclaredRead 是按声明读出的结果。
//
// `Rows` 是「列名 → 值」的原始表行：值域是 JSON 可编码的标量，NULL ⇒ `nil`。
// 本类型**不**映射到 `market.OHLCV` 之类的规范层类型——映射意味着解释列语义，
// 那是核心的职责，不是声明的。
type DeclaredRead struct {
	// DataType 是逻辑数据类型（与作业 `job_type` 同名）。
	DataType string
	// Columns 是本次结果暴露的列名（与 `Rows` 的键一致，顺序为声明顺序）。
	Columns []string
	// Rows 是结果行。
	Rows []map[string]any
	// Dropped 是被 PIT 闸门挡下的行数（可见时刻缺失或晚于 as_of）。
	//
	// 它单独计数而不是默默消失：`0 行` 与 `有 N 行因不可见被挡` 是两件事，
	// 混在一起会让调用方把「还没到可见时间」读成「该区间没有数据」。
	Dropped int
}

// DeclaredReader 是按声明读新 data_type 的端口。
type DeclaredReader interface {
	// ReadDeclared 读 `[from, to]` 内、在 `asOf` 已可见的行。
	//
	// `asOf` 零值直接拒：与 `BarSource.ReadBarsAsOf` 同口径，不拿墙钟顶替。
	ReadDeclared(ctx context.Context, dataType string, from, to, asOf time.Time) (DeclaredRead, error)
	// DeclaredDataTypes 返回本进程可读的 data_type（升序），供 404 分诊与自省。
	DeclaredDataTypes() []string
}
