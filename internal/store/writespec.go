package store

// 本文件是写面的**形状注册面**（DATA-WRITE-SPEC-REGISTRY，ADR-0016）。
//
// 分工：
//   - `writeSpecs`（write.go）仍是 12 个内置 data_type 的映射表——它们是本仓
//     自己的口径，不随模块变化；
//   - 模块声明的**新** data_type 经 `SetWriteSpecs` 进来，和内置表同权解析；
//   - 声明在挂载期已由 `ingest` 做过无库结构校验，这里只做「带库」那一半：
//     `ValidateWriteSpecs` 在 DDL 应用之后核对表存在、列存在、类型对得上。
//
// 「未声明」不等于「放行」：两张表都没有的 data_type 仍然 `ErrUnmappedDataType`。

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// WriteSpec 是模块声明的写面形状（与 `ingest.WriteSpec` 同形，装配层转换）。
type WriteSpec struct {
	DataType    string
	Table       string
	Columns     []string
	PK          []string
	Numeric     []string
	DateColumns []string
}

// SetWriteSpecs 把模块声明的形状并入本 Writer（装配期调用，重复调用幂等）。
//
// 这里不覆盖内置映射：同一 data_type 若已有内置形状，内置优先——两条形状同时
// 生效的分歧由 `ingest.attachWriteSpecs` 在挂载期就拒掉，这里是第二道防线。
func (w *Writer) SetWriteSpecs(specs []WriteSpec) {
	if len(specs) == 0 {
		return
	}
	if w.specs == nil {
		w.specs = make(map[string]writeSpec, len(specs))
	}
	for _, spec := range specs {
		dataType := strings.TrimSpace(spec.DataType)
		if dataType == "" {
			continue
		}
		if _, builtin := writeSpecs[dataType]; builtin {
			continue
		}
		w.specs[dataType] = writeSpec{
			Table:       strings.TrimSpace(spec.Table),
			Columns:     spec.Columns,
			PK:          spec.PK,
			Numeric:     spec.Numeric,
			DateColumns: spec.DateColumns,
		}
	}
}

// ValidateWriteSpecs 是启动期（DDL 已应用）的带库校验：
// 表存在、每个声明的列存在、Numeric / DateColumns 的列类型与声明相符。
//
// marketSchema 口径与 `Options.MarketSchema` 一致（空串 = public）。
// 任何一条不符都返回错误——启动期拒起，而不是等作业写库时才炸。
func ValidateWriteSpecs(ctx context.Context, q Querier, marketSchema string, specs []WriteSpec) error {
	if len(specs) == 0 {
		return nil
	}
	if q == nil {
		return fmt.Errorf("store: nil querier for write spec validation")
	}
	prefix := strings.TrimSpace(marketSchema)
	if prefix == "" {
		prefix = "public"
	}
	for _, spec := range specs {
		table := strings.TrimSpace(spec.Table)
		types, err := tableColumnTypes(ctx, q, prefix, table)
		if err != nil {
			return err
		}
		if len(types) == 0 {
			return fmt.Errorf("store: write spec %q declares table %q which does not exist in schema %q",
				spec.DataType, table, prefix)
		}
		for _, raw := range spec.Columns {
			col := strings.TrimSpace(raw)
			if _, ok := types[col]; !ok {
				return fmt.Errorf("store: write spec %q declares column %q which does not exist on %s.%s",
					spec.DataType, col, prefix, table)
			}
		}
		for _, raw := range spec.Numeric {
			col := strings.TrimSpace(raw)
			if !isNumericColumnType(types[col]) {
				return fmt.Errorf("store: write spec %q declares numeric column %q of type %q on %s.%s",
					spec.DataType, col, types[col], prefix, table)
			}
		}
		for _, raw := range spec.DateColumns {
			col := strings.TrimSpace(raw)
			if !isDateColumnType(types[col]) {
				return fmt.Errorf("store: write spec %q declares date column %q of type %q on %s.%s",
					spec.DataType, col, types[col], prefix, table)
			}
		}
	}
	return nil
}

// tableColumnTypes 返回 `schema.table` 的列名 → information_schema 类型名。
func tableColumnTypes(ctx context.Context, q Querier, schemaName, table string) (map[string]string, error) {
	rows, err := q.Query(ctx,
		`SELECT column_name, data_type FROM information_schema.columns
		 WHERE table_schema = $1 AND table_name = $2`, schemaName, table)
	if err != nil {
		return nil, fmt.Errorf("store: read columns of %s.%s: %w", schemaName, table, err)
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var name, dataType string
		if err := rows.Scan(&name, &dataType); err != nil {
			return nil, fmt.Errorf("store: scan columns of %s.%s: %w", schemaName, table, err)
		}
		out[name] = dataType
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate columns of %s.%s: %w", schemaName, table, err)
	}
	return out, nil
}

func isNumericColumnType(dataType string) bool {
	switch strings.ToLower(dataType) {
	case "double precision", "real", "numeric", "integer", "bigint", "smallint":
		return true
	default:
		return false
	}
}

func isDateColumnType(dataType string) bool {
	switch strings.ToLower(dataType) {
	case "date", "timestamp without time zone", "timestamp with time zone":
		return true
	default:
		return false
	}
}

// WriteSpecTables 返回声明涉及的表名（排序去重；诊断与文档用）。
func WriteSpecTables(specs []WriteSpec) []string {
	seen := make(map[string]bool, len(specs))
	for _, spec := range specs {
		seen[strings.TrimSpace(spec.Table)] = true
	}
	out := make([]string, 0, len(seen))
	for table := range seen {
		if table == "" {
			continue
		}
		out = append(out, table)
	}
	sort.Strings(out)
	return out
}
