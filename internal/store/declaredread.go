package store

// 本文件是**按声明读表**（DATA-READ-SPEC-REGISTRY）：新 data_type 的读面
// 不再需要往本包加方法，只要有 `ReadSpec` 就能读。
//
// 与 `bars.go` 的关系：`ReadBars` 服务的是规范层 OHLCV（表名与列名写死，
// 因为那张表的列就是规范层字段）；本文件服务的是**声明过的**表——表名、列集
// 全部来自挂载期校验过的声明（`ingest.ReadSpec` + `ingest.WriteSpec`），
// 装配层负责把两者拼成 `store.ReadSpec`（见 `assembly.ReadSpecs`）。
//
// 三条硬口径：
//  1. **NULL 原样出**：扫进 `any`，NULL 就是 nil；这里**禁止** `COALESCE`
//     （`DATA-OHLCV-NULLABLE-FIELDS` 的同一把尺子）。
//  2. **PIT 只认声明的锚点列**：`visible_column <= as_of`，被挡下的行计数返回。
//  3. **不做 `SELECT *`**：列集来自声明，SQL 里逐列点名。

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"tellurion-data/internal/serving"
)

// ErrReadSpecConflict 是读面声明本身不合法（重复 data_type / 缺列）。
var ErrReadSpecConflict = errors.New("store: read spec is invalid")

// ReadSpec 是**可执行**的读面形状（由 `assembly.ReadSpecs` 从
// `ingest.WriteSpec` + `ingest.ReadSpec` 拼出）。
type ReadSpec struct {
	DataType string
	// Table 不带 schema 前缀（前缀由 `Store.table` 补）。
	Table string
	// Columns 是读面暴露的列（声明顺序，已去掉 Omit）。
	Columns []string
	// KeyColumns 是结果排序键（= 写面 PK，保证同输入同顺序）。
	KeyColumns []string
	// TimeColumn 是区间过滤列。
	TimeColumn string
	// VisibleColumn 是 PIT 锚点列。
	VisibleColumn string
}

// DeclaredReader 按声明读表；实现 `serving.DeclaredReader`。
type DeclaredReader struct {
	store *Store
	specs map[string]ReadSpec
	order []string
}

// NewDeclaredReader 校验并构造声明读面。空声明是合法状态（没有新类型）。
func NewDeclaredReader(st *Store, specs []ReadSpec) (*DeclaredReader, error) {
	if st == nil {
		return nil, errors.New("store: nil store for declared reader")
	}
	byType := make(map[string]ReadSpec, len(specs))
	order := make([]string, 0, len(specs))
	for _, spec := range specs {
		dataType := strings.TrimSpace(spec.DataType)
		if dataType == "" {
			return nil, fmt.Errorf("%w: empty data_type", ErrReadSpecConflict)
		}
		if _, dup := byType[dataType]; dup {
			return nil, fmt.Errorf("%w: data_type %q declared twice", ErrReadSpecConflict, dataType)
		}
		table := strings.TrimSpace(spec.Table)
		if table == "" {
			return nil, fmt.Errorf("%w: %q declares no table", ErrReadSpecConflict, dataType)
		}
		if len(spec.Columns) == 0 {
			return nil, fmt.Errorf("%w: %q declares no columns", ErrReadSpecConflict, dataType)
		}
		if spec.TimeColumn == "" || spec.VisibleColumn == "" {
			return nil, fmt.Errorf("%w: %q must declare time and visible columns", ErrReadSpecConflict, dataType)
		}
		spec.DataType = dataType
		spec.Table = table
		byType[dataType] = spec
		order = append(order, dataType)
	}
	sort.Strings(order)
	return &DeclaredReader{store: st, specs: byType, order: order}, nil
}

// ReadDeclared 实现 `serving.DeclaredReader`。
func (d *DeclaredReader) ReadDeclared(ctx context.Context, dataType string, from, to, asOf time.Time) (serving.DeclaredRead, error) {
	spec, ok := d.specs[dataType]
	if !ok {
		return serving.DeclaredRead{}, fmt.Errorf("%w: %q (declared: %s)", serving.ErrDataTypeNotDeclared, dataType, strings.Join(d.order, ", "))
	}
	if asOf.IsZero() {
		return serving.DeclaredRead{}, ErrPITAsOfRequired
	}

	table := d.store.table(spec.Table)
	selected := make([]string, len(spec.Columns))
	for i, col := range spec.Columns {
		selected[i] = quoteIdent(col)
	}
	args := []any{utcDate(from), utcDate(to), asOf.UTC()}

	// 被 PIT 挡下的行单独计数：`0 行` 与 `N 行不可见` 是两件事。
	droppedSQL := fmt.Sprintf(
		`SELECT COUNT(*) FROM %s WHERE %s >= $1 AND %s <= $2 AND (%s IS NULL OR %s > $3)`,
		table, quoteIdent(spec.TimeColumn), quoteIdent(spec.TimeColumn),
		quoteIdent(spec.VisibleColumn), quoteIdent(spec.VisibleColumn))
	var dropped int
	if err := d.store.scanAll(ctx, droppedSQL, args, func(rows Rows) error {
		return rows.Scan(&dropped)
	}); err != nil {
		return serving.DeclaredRead{}, fmt.Errorf("store: count hidden rows of %q: %w", dataType, err)
	}

	order := make([]string, 0, len(spec.KeyColumns))
	for _, col := range spec.KeyColumns {
		order = append(order, quoteIdent(col))
	}
	orderBy := ""
	if len(order) > 0 {
		orderBy = " ORDER BY " + strings.Join(order, ", ")
	}
	rowsSQL := fmt.Sprintf(
		`SELECT %s FROM %s WHERE %s >= $1 AND %s <= $2 AND %s <= $3%s`,
		strings.Join(selected, ", "), table,
		quoteIdent(spec.TimeColumn), quoteIdent(spec.TimeColumn), quoteIdent(spec.VisibleColumn), orderBy)

	out := serving.DeclaredRead{
		DataType: dataType,
		Columns:  append([]string(nil), spec.Columns...),
		Rows:     make([]map[string]any, 0, 256),
		Dropped:  dropped,
	}
	err := d.store.scanAll(ctx, rowsSQL, args, func(rows Rows) error {
		vals := make([]any, len(spec.Columns))
		dest := make([]any, len(spec.Columns))
		for i := range vals {
			dest[i] = &vals[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		row := make(map[string]any, len(spec.Columns))
		for i, col := range spec.Columns {
			// NULL ⇒ nil：这里不做任何兜底（禁止 COALESCE / 折 0）。
			row[col] = vals[i]
		}
		out.Rows = append(out.Rows, row)
		return nil
	})
	if err != nil {
		return serving.DeclaredRead{}, fmt.Errorf("store: read declared data_type %q: %w", dataType, err)
	}
	return out, nil
}

// DeclaredDataTypes 返回本进程可读的 data_type（升序）。
func (d *DeclaredReader) DeclaredDataTypes() []string {
	return append([]string(nil), d.order...)
}

// quoteIdent 给标识符加双引号：表名/列名来自声明（挂载期已校验），仍然逐段引用，
// 避免大小写与保留字把 SQL 改形。
func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
