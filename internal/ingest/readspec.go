package ingest

// 本文件是**读面形状声明**的接入面（DATA-READ-SPEC-REGISTRY，ADR-0016 第二栏续）。
//
// 背景：写面已经做到「模块登记 + 声明写面形状」就能接新 data_type（见 writespec.go），
// 但读面此前没有任何承载位——兼容读面（`internal/httpapi/legacy_read.go`）与
// `store.ReadBars` 都把表名 `ohlcv_daily_qfq` 与列名写死在代码里，新类型进得来、
// 读不出去。
//
// 读面所需的形状**大部分已经在写面声明里**（表、列集、PK）。真正缺的只有两件
// *只能由源端语义回答*的事：
//
//   - `TimeColumn`：按哪个列做区间过滤（`trade_date` / `ts` / `as_of` …）；
//   - `VisibleColumn`：哪一列是**可见时间锚点**（PIT 闸门 `<= as_of` 就打在它上面）。
//
// 因此 ReadSpec **不重复列集**，只声明这两列 + 读面不暴露的列（`Omit`，如内部
// 审计列）。列集从 WriteSpec 派生，天然不会与写面漂移。
//
// 挂载期校验（无库）：必须存在同名 WriteSpec；两列必须在该 WriteSpec 的 Columns
// 里；`Omit` 必须是 Columns 的子集且不能把它们俩排除掉。
//
// **不做的事**：不解释列语义（单位、复权口径、频率）、不做重采样、不跨表联查。
// 那些仍属 `internal/serving` 的职责，见 ADR-0016「新数据类型仍然必须改哪一处」。

import (
	"errors"
	"fmt"
	"strings"
)

// ErrReadSpecInvalid 是模块声明的读面形状不合法（挂载期 fail-closed）。
var ErrReadSpecInvalid = errors.New("ingest: read spec is invalid")

// ReadSpec 是模块对**读面**的声明（派生自同名 WriteSpec，不重复列集）。
type ReadSpec struct {
	// DataType 必须与某个 WriteSpec 同名——读面读的就是写面写的那张表。
	DataType string
	// TimeColumn 是区间过滤列（DATE 或 timestamptz）。
	TimeColumn string
	// VisibleColumn 是可见时间锚点列（PIT：只返回 `<= as_of` 的行）。
	VisibleColumn string
	// Omit 是读面**不暴露**的列（内部审计列等），必须是写面列集的子集。
	Omit []string
}

// validate 做挂载期结构校验：与同名 WriteSpec 对齐，不碰库。
func (s ReadSpec) validate(writes map[string]WriteSpec) (ReadSpec, error) {
	dataType := strings.TrimSpace(s.DataType)
	if dataType == "" {
		return ReadSpec{}, fmt.Errorf("%w: empty data_type", ErrReadSpecInvalid)
	}
	write, ok := writes[dataType]
	if !ok {
		return ReadSpec{}, fmt.Errorf("%w: data_type %q has no write spec (read shape is derived from it)", ErrReadSpecInvalid, dataType)
	}

	timeColumn := strings.TrimSpace(s.TimeColumn)
	visibleColumn := strings.TrimSpace(s.VisibleColumn)
	if timeColumn == "" {
		return ReadSpec{}, fmt.Errorf("%w: %q declares no time column", ErrReadSpecInvalid, dataType)
	}
	if visibleColumn == "" {
		return ReadSpec{}, fmt.Errorf("%w: %q declares no visible column (PIT anchor)", ErrReadSpecInvalid, dataType)
	}
	if !containsColumn(write.Columns, timeColumn) {
		return ReadSpec{}, fmt.Errorf("%w: %q time column %q is not in its write spec columns", ErrReadSpecInvalid, dataType, timeColumn)
	}
	if !containsColumn(write.Columns, visibleColumn) {
		return ReadSpec{}, fmt.Errorf("%w: %q visible column %q is not in its write spec columns", ErrReadSpecInvalid, dataType, visibleColumn)
	}

	omitted := make([]string, 0, len(s.Omit))
	seen := make(map[string]bool, len(s.Omit))
	for _, raw := range s.Omit {
		col := strings.TrimSpace(raw)
		if col == "" {
			return ReadSpec{}, fmt.Errorf("%w: %q has an empty omitted column name", ErrReadSpecInvalid, dataType)
		}
		if !containsColumn(write.Columns, col) {
			return ReadSpec{}, fmt.Errorf("%w: %q omits column %q which is not in its write spec columns", ErrReadSpecInvalid, dataType, col)
		}
		if col == timeColumn || col == visibleColumn {
			return ReadSpec{}, fmt.Errorf("%w: %q omits %q, which the read face needs for range/PIT", ErrReadSpecInvalid, dataType, col)
		}
		if seen[col] {
			return ReadSpec{}, fmt.Errorf("%w: %q lists omitted column %q twice", ErrReadSpecInvalid, dataType, col)
		}
		seen[col] = true
		omitted = append(omitted, col)
	}
	if len(omitted) == len(write.Columns) {
		return ReadSpec{}, fmt.Errorf("%w: %q omits every column", ErrReadSpecInvalid, dataType)
	}

	return ReadSpec{
		DataType:      dataType,
		TimeColumn:    timeColumn,
		VisibleColumn: visibleColumn,
		Omit:          omitted,
	}, nil
}

// attachReadSpecs 校验挂载期读面声明并挂到注册表上。
//
// 前置：`attachWriteSpecs` 已跑过（读面形状派生自写面声明）。
func attachReadSpecs(reg *Registry, order []string, known map[string]SourceModule) error {
	writes := make(map[string]WriteSpec)
	for _, spec := range reg.WriteSpecs() {
		writes[strings.TrimSpace(spec.DataType)] = spec
	}

	claimed := make(map[string]string)
	var specs []ReadSpec
	for _, name := range order {
		module := known[name]
		for _, raw := range module.ReadSpecs {
			spec, err := raw.validate(writes)
			if err != nil {
				return fmt.Errorf("%w (module %q)", err, name)
			}
			if owner, ok := claimed[spec.DataType]; ok {
				return fmt.Errorf("%w: data_type %q read-declared by both %q and %q", ErrReadSpecInvalid, spec.DataType, owner, name)
			}
			claimed[spec.DataType] = name
			specs = append(specs, spec)
		}
	}
	reg.setReadSpecs(specs)
	return nil
}

// setReadSpecs 把挂载期校验通过的读面声明挂到注册表上。
func (r *Registry) setReadSpecs(specs []ReadSpec) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.readSpecs = specs
}

// ReadSpecs 返回挂载期通过校验的读面声明（快照）。
func (r *Registry) ReadSpecs() []ReadSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.readSpecs) == 0 {
		return nil
	}
	out := make([]ReadSpec, len(r.readSpecs))
	copy(out, r.readSpecs)
	return out
}
