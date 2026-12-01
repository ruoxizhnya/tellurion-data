package ingest

// 本文件是**写面形状声明**的接入面（DATA-WRITE-SPEC-REGISTRY，ADR-0016 第二栏第 1 条）。
//
// 背景：写面原先用 `store.writeSpecs` 这张硬编码表把 `data_type → 表 / 列 / PK`
// 钉在核心，接一个**新数据类型**必须先改核心。现在模块可以在挂载期声明自己的
// 写面形状，写面按声明执行——但**建表权不下放**：表必须在 `internal/schema`
// 的 DDL 里登记、且属于可写 A 集，模块不能自己建表。
//
// 两层校验，缺一不可：
//   - 本文件 `validate`：挂载期（无库）结构校验——列集自洽、PK 在列里、表已登记且在 A 集；
//   - `store.ValidateWriteSpecs`：启动期（DDL 已应用）带库校验——表真的存在、每个声明
//     的列真的存在且类型对得上。
//
// 「未声明」不等于「放行」：没有声明、也没有内置映射的 data_type 仍然
// `store.ErrUnmappedDataType`。

import (
	"errors"
	"fmt"
	"strings"

	"tellurion-data/internal/schema"
)

// ErrWriteSpecInvalid 是模块声明的写面形状不合法（挂载期 fail-closed）。
var ErrWriteSpecInvalid = errors.New("ingest: write spec is invalid")

// WriteSpec 是模块对写面形状的声明。
//
// 字段口径与 `store.writeSpec` 一致：
//   - Columns 必须覆盖该表除默认值外所有 NOT NULL 的列（启动期带库校验会核对）；
//   - PK 必须是 Columns 的子集，且与库里的主键一致（启动期核对到「列存在」为止）；
//   - Numeric 里的列会被强转 `float64`；DateColumns 里的列按 `date` 比对。
type WriteSpec struct {
	// DataType 是这个形状服务的逻辑数据类型（作业 `job_type` 同名）。
	DataType string
	// Table 必须是 `internal/schema` 已登记、且属于可写 A 集的表名（不带 schema 前缀）。
	Table   string
	Columns []string
	PK      []string
	Numeric []string
	// DateColumns 是 DATE 类型列（比对时显式 `::date`）。
	DateColumns []string
}

// validate 是挂载期的结构校验（不碰库）。
func (s WriteSpec) validate() error {
	dataType := strings.TrimSpace(s.DataType)
	table := strings.TrimSpace(s.Table)
	if dataType == "" {
		return fmt.Errorf("%w: empty data_type", ErrWriteSpecInvalid)
	}
	if table == "" {
		return fmt.Errorf("%w: %s declares an empty table", ErrWriteSpecInvalid, dataType)
	}

	seen := make(map[string]bool, len(s.Columns))
	for _, raw := range s.Columns {
		col := strings.TrimSpace(raw)
		if col == "" {
			return fmt.Errorf("%w: %s has an empty column name", ErrWriteSpecInvalid, dataType)
		}
		if seen[col] {
			return fmt.Errorf("%w: %s lists column %q twice", ErrWriteSpecInvalid, dataType, col)
		}
		seen[col] = true
	}
	if len(seen) == 0 {
		return fmt.Errorf("%w: %s declares no columns", ErrWriteSpecInvalid, dataType)
	}
	if len(s.PK) == 0 {
		return fmt.Errorf("%w: %s declares no primary key", ErrWriteSpecInvalid, dataType)
	}
	for _, raw := range s.PK {
		col := strings.TrimSpace(raw)
		if !seen[col] {
			return fmt.Errorf("%w: %s primary key column %q is not in Columns", ErrWriteSpecInvalid, dataType, col)
		}
	}
	for _, group := range []struct {
		name string
		cols []string
	}{{"Numeric", s.Numeric}, {"DateColumns", s.DateColumns}} {
		for _, raw := range group.cols {
			col := strings.TrimSpace(raw)
			if !seen[col] {
				return fmt.Errorf("%w: %s %s column %q is not in Columns", ErrWriteSpecInvalid, dataType, group.name, col)
			}
		}
	}
	for _, raw := range s.Numeric {
		col := strings.TrimSpace(raw)
		if containsColumn(s.DateColumns, col) {
			return fmt.Errorf("%w: %s column %q is both Numeric and DateColumns", ErrWriteSpecInvalid, dataType, col)
		}
	}

	// 建表权不下放：表必须已由 `internal/schema` 登记，且属于可写 A 集。
	class, known := schema.GateClassFor(table)
	if !known {
		return fmt.Errorf("%w: %s declares table %q which is not registered in internal/schema", ErrWriteSpecInvalid, dataType, table)
	}
	if class != schema.GateClassA {
		return fmt.Errorf("%w: %s declares table %q (gate class %q, writable requires %q)", ErrWriteSpecInvalid, dataType, table, class, schema.GateClassA)
	}
	return nil
}

// validateWriteSpecs 校验一个模块的全部声明：逐条结构校验 + 同模块内不许重复声明。
func validateWriteSpecs(module string, specs []WriteSpec) error {
	seen := make(map[string]bool, len(specs))
	for _, spec := range specs {
		dataType := strings.TrimSpace(spec.DataType)
		if seen[dataType] {
			return fmt.Errorf("%w: module %q declares data_type %q twice", ErrWriteSpecInvalid, module, dataType)
		}
		seen[dataType] = true
		if err := spec.validate(); err != nil {
			return fmt.Errorf("module %q: %w", module, err)
		}
	}
	return nil
}

func containsColumn(cols []string, target string) bool {
	for _, c := range cols {
		if strings.TrimSpace(c) == target {
			return true
		}
	}
	return false
}

// setWriteSpecs 把挂载期校验通过的声明挂到注册表上（装配层据此交给写面）。
func (r *Registry) setWriteSpecs(specs []WriteSpec) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.specs = specs
}

// WriteSpecs 返回挂载期通过校验的写面声明（快照，调用方可安全持有）。
func (r *Registry) WriteSpecs() []WriteSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.specs) == 0 {
		return nil
	}
	out := make([]WriteSpec, len(r.specs))
	copy(out, r.specs)
	return out
}
