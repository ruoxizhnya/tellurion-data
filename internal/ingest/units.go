package ingest

// 本文件是**单位门**（DATA-SCHEMA-UNIT-GATE，ADR-0016 第二栏第 3 条）。
//
// 背景：`SchemaField.Unit` 以前只是注释级信息，没有任何代码比对「声明 share、
// 实际存的是手」。DATA-04 的根因（契约写股、实存手，差 100 倍且无人报错）就是
// 这条缺口的产物。现在把它变成**可校验的声明**，三态各自有明确后果：
//
//   - 合法：单位在枚举内，且与该字段的规范口径一致 ⇒ 通过；
//   - 写错：单位不在枚举内，或与规范口径不符 ⇒ **注册期拒收**（启动期红）；
//   - 不可判：必填数值列**没声明**单位（源自己也说不清）⇒ **注册期拒收**，
//     报 `ErrUnitUndetermined` 并点名原因。不许默认成 share / yuan。
//
// 换算关系同样要能被验证：`SourceUnit` + `Scale` 把「源单位 → 规范单位」写成
// 声明的一部分，模块用 `SchemaField.Convert` 换算。声明与实现只剩一处
// （原来 altfeed 在 `parseRaw` 里硬写 ×100，声明说 share——两处就是漂移源）。

import (
	"errors"
	"fmt"
	"strings"
)

// 单位门的哨兵。分诊口径见文件头：undetermined = 源不可判；invalid = 枚举外；
// mismatch = 与规范口径不符；scale = 换算系数与单位声明自相矛盾。
var (
	ErrUnitUndetermined = errors.New("ingest: required numeric field has no declared unit")
	ErrUnitInvalid      = errors.New("ingest: unknown unit value")
	ErrUnitMismatch     = errors.New("ingest: unit does not match the canonical unit")
	ErrUnitScaleInvalid = errors.New("ingest: unit conversion scale contradicts the declared units")
)

// unitValues 是允许出现的规范单位。
//
// `usd` 在列表里是因为全球行情（`DataTypeGlobalOHLCV`）本来就以美元计价；
// 它只对「价格 / 金额类」字段放行，`volume` 仍然是 `share`。
var unitValues = map[string]bool{
	"yuan":    true,
	"share":   true,
	"percent": true,
	"usd":     true,
	// count 是**显式无量纲**：排名 / 天数 / 条数这类计数列必须写这个值，
	// 不能留空——留空是「源没声明」的第三态，两者不能混。
	"count": true,
}

// fieldUnitRules 是「字段名 → 允许的规范单位」。
//
// 白名单只覆盖已知字段；未列出的自定义字段只要求单位在 `unitValues` 里
// （不知道它的规范口径，就不能替它编一个）。
var fieldUnitRules = map[string][]string{
	// 数量：只能是股。
	"volume":        {"share"},
	"free_share":    {"share"},
	"float_share":   {"share"},
	"open_interest": {"share"},
	// 价格 / 金额：人民币资产用元，全球行情用美元。
	"open":        {"yuan", "usd"},
	"high":        {"yuan", "usd"},
	"low":         {"yuan", "usd"},
	"close":       {"yuan", "usd"},
	"adj_close":   {"yuan", "usd"},
	"price":       {"yuan", "usd"},
	"last_close":  {"yuan", "usd"},
	"limit_price": {"yuan", "usd"},
	"turnover":    {"yuan", "usd"},
	"amount":      {"yuan", "usd"},
	"net_buy":     {"yuan", "usd"},
	"buy_amount":  {"yuan", "usd"},
	"sell_amount": {"yuan", "usd"},
	"main_net":    {"yuan", "usd"},
	"large_net":   {"yuan", "usd"},
	"medium_net":  {"yuan", "usd"},
	"small_net":   {"yuan", "usd"},
	"super_net":   {"yuan", "usd"},
	"retail_net":  {"yuan", "usd"},
	// 比率：只能是百分比。
	"change_pct": {"percent"},
	// 无量纲计数：排名 / 交易日序号，必须显式声明为 count。
	"rank":       {"count"},
	"trade_days": {"count"},
}

// Convert 把源侧数值按声明换算到规范层。
//
// `Scale <= 0` 视为「没有换算点」（源单位就是规范单位），原样返回。
// 模块必须走这个方法，而不是自己写常数——常数写在两处就是漂移源。
func (f SchemaField) Convert(raw float64) float64 {
	if f.Scale <= 0 {
		return raw
	}
	return raw * f.Scale
}

// validateSchemaUnits 是注册门（启动期）的单位校验。
//
// `enabled` 的口径：能真正出网的 connector 必须把必填数值列的单位说清楚；
// 已挂起 / 关闸的模块（如 MootDX，接线真实源前无法实测单位）允许留空，但
// 会被记进 `Registry.UnitWarnings()`——**标记待补**，不是默认成股/元。
func validateSchemaUnits(c Connector) ([]string, error) {
	enabled := connectorEnabled(c)
	var warnings []string
	for _, dataType := range c.SupportedTypes() {
		schema, err := c.Schema(dataType)
		if err != nil {
			// 注册门历史上不要求 Schema 可解析（纯注册面 connector 可能只声明
			// 类型）；取数期会再问一次，错误在那里照样可见。单位门只校验
			// 「已经声明出来的形状」。
			continue
		}
		undetermined, err := validateDataSchemaUnits(c.Name(), dataType, schema, enabled)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, undetermined...)
	}
	return warnings, nil
}

// connectorEnabled 对没有 Enabled() 的纯注册面 connector 按「启用」处理（更严）。
func connectorEnabled(c Connector) bool {
	type enabledConnector interface{ Enabled() bool }
	if e, ok := c.(enabledConnector); ok {
		return e.Enabled()
	}
	return true
}

func validateDataSchemaUnits(connector, dataType string, schema DataSchema, enabled bool) ([]string, error) {
	var warnings []string
	for _, field := range schema.Fields {
		if !isNumericFieldType(field.Type) {
			continue
		}
		unit := strings.TrimSpace(field.Unit)
		if field.UnitFromRow {
			if err := validateUnitFromRow(connector, dataType, schema, field); err != nil {
				return nil, err
			}
			continue
		}
		if unit == "" {
			if field.Required {
				if enabled {
					// 第三态（源没声明）+ 能出网：拒收。不许默认成 share / yuan。
					return nil, fmt.Errorf("%w: %s.%s.%s is required but declares no unit (undetermined; refusing to default to share/yuan — declare Unit+SourceUnit+Scale, declare UnitFromRow with a required `unit` column, or drop the column)",
						ErrUnitUndetermined, connector, dataType, field.Name)
				}
				warnings = append(warnings, fmt.Sprintf("%s.%s.%s: unit undetermined (connector disabled; declare Unit+SourceUnit+Scale before enabling)",
					connector, dataType, field.Name))
				continue
			}
			continue
		}
		if !unitValues[unit] {
			return nil, fmt.Errorf("%w: %s.%s.%s declares unit %q (allowed: yuan/share/percent/usd/count)",
				ErrUnitInvalid, connector, dataType, field.Name, unit)
		}
		if allowed, ok := fieldUnitRules[field.Name]; ok && !unitIn(unit, allowed) {
			return nil, fmt.Errorf("%w: %s.%s.%s declares unit %q but canonical is %s",
				ErrUnitMismatch, connector, dataType, field.Name, unit, strings.Join(allowed, "/"))
		}
		source := strings.TrimSpace(field.SourceUnit)
		switch {
		case field.Scale < 0:
			return nil, fmt.Errorf("%w: %s.%s.%s declares negative scale %v", ErrUnitScaleInvalid, connector, dataType, field.Name, field.Scale)
		case source != "" && source != unit && field.Scale <= 1:
			// 声明了「源单位 ≠ 规范单位」，就必须真的带一个 >1 的换算系数。
			return nil, fmt.Errorf("%w: %s.%s.%s converts %q to %q but scale is %v (must be > 1)",
				ErrUnitScaleInvalid, connector, dataType, field.Name, source, unit, field.Scale)
		case source != "" && source == unit && field.Scale > 1:
			return nil, fmt.Errorf("%w: %s.%s.%s declares the same unit %q for source and canonical but scale is %v",
				ErrUnitScaleInvalid, connector, dataType, field.Name, unit, field.Scale)
		}
	}
	return warnings, nil
}

// validateUnitFromRow 校验「单位随行」这一声明自身是否成立（DATA-MACRO-UNIT-ROW）。
//
// 它只接受一种形态：数值列不声明静态单位 / 换算，且同一 schema 里有一列
// `unit`（必填 string）真正承载每行的单位。三条都不许少——
//   - 又写 UnitFromRow 又写 Unit/SourceUnit/Scale ⇒ 语义矛盾，拒收；
//   - 没有 `unit` 载体列（或它可空）⇒ 单位重新变成「不可判」，拒收；
//   - 载体列类型不是 string ⇒ 说不清单位，拒收。
func validateUnitFromRow(connector, dataType string, schema DataSchema, field SchemaField) error {
	if strings.TrimSpace(field.Unit) != "" || strings.TrimSpace(field.SourceUnit) != "" || field.Scale > 0 {
		return fmt.Errorf("%w: %s.%s.%s declares UnitFromRow together with Unit/SourceUnit/Scale (a column cannot have both a per-row and a static unit)",
			ErrUnitInvalid, connector, dataType, field.Name)
	}
	for _, candidate := range schema.Fields {
		if strings.TrimSpace(candidate.Name) != dataTypeUnitColumn {
			continue
		}
		if strings.ToLower(strings.TrimSpace(candidate.Type)) != "string" {
			return fmt.Errorf("%w: %s.%s.%s declares UnitFromRow but the %q column is type %q (must be string)",
				ErrUnitInvalid, connector, dataType, field.Name, dataTypeUnitColumn, candidate.Type)
		}
		if !candidate.Required {
			return fmt.Errorf("%w: %s.%s.%s declares UnitFromRow but the %q column is optional (a missing unit is undetermined again)",
				ErrUnitInvalid, connector, dataType, field.Name, dataTypeUnitColumn)
		}
		return nil
	}
	return fmt.Errorf("%w: %s.%s.%s declares UnitFromRow but schema has no %q column to carry the per-row unit",
		ErrUnitInvalid, connector, dataType, field.Name, dataTypeUnitColumn)
}

// dataTypeUnitColumn 是「单位随行」的载体列名。
const dataTypeUnitColumn = "unit"

func isNumericFieldType(fieldType string) bool {
	switch strings.ToLower(strings.TrimSpace(fieldType)) {
	case "float", "int":
		return true
	default:
		return false
	}
}

func unitIn(unit string, allowed []string) bool {
	for _, candidate := range allowed {
		if candidate == unit {
			return true
		}
	}
	return false
}

// UnitWarnings 返回「单位不可判、标记待补」的列（关闸模块才允许出现）。
// 启动日志应当把它打出来：挂了待补的列，就不能把该源当成口径可信的源。
func (r *Registry) UnitWarnings() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.unitWarnings) == 0 {
		return nil
	}
	out := make([]string, len(r.unitWarnings))
	copy(out, r.unitWarnings)
	return out
}
