package store

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"tellurion-data/internal/serving"
)

// indexAliases 把「人类写法」的指数标识映射到库里存的代码。
//
// 口径照抄 core `pkg/backtest/index_alias.go`（DATA-01，2026-10-21 实测）：
// 探索链路默认写 `csi300`，而 `index_constituents` 里存 `000300.SH`。两边
// 对不上就是「票池为空 → 回测 fail-loud」，看起来像数据没灌，实际是口径
// 不一致。本表只登记**确有数据源**的指数，不认识的原样返回（随后展开为空，
// 由调用方按既有语义 fail-loud），**不静默猜一个**。
var indexAliases = map[string]string{
	"csi300": "000300.SH",
	"hs300":  "000300.SH",
	"沪深300":  "000300.SH",
	"csi500": "000905.SH",
	"zz500":  "000905.SH",
	"中证500":  "000905.SH",
	"csi800": "000906.SH",
	"zz800":  "000906.SH",
	"中证800":  "000906.SH",
	"sse50":  "000016.SH",
	"上证50":   "000016.SH",
}

// ResolveUniverse 实现 `serving.UniverseResolver`。
//
// 三条互斥入口（`serving.ResolveRequest.Validate` 已挡掉二义）：
//   - 显式 `Symbols`：归一化（去空 / 去重 / 排序）后直接返回；
//   - `IndexCode`：别名归一 → 按 `as_of` 取当时仍在成分内的标的；
//   - `Name`：先当别名表查（`csi300` 一类），查不到即拒。
//
// ⚠️ **as-of 语义**（幸存者偏差）：`in_date <= as_of AND (out_date IS NULL
// OR out_date > as_of)`。拿「今天的成分」跑三年前的回测会系统性高估收益，
// 而曲线照样漂亮——这条比较是本函数存在的理由。
//
// ⚠️ **PIT 可还原性**：与 legacy 读面同一条判据 —— 该指数是否已有派生区间
// （`IndexConstituentCoverage`：存在 `out_date` 非空行）且 `as_of ∈
// [history_from, today]`。回填前 `index_constituents` 只有一份 Tushare
// `index_weight` 月频快照（`in_date` = 快照日、`out_date` 恒 NULL），按历史
// as_of 解析等于拿今天的成分冒充过去，那时恒报 false；DATA-INDEX-CONSTITUENTS-HISTORY
// 落库后区间行可还原，才由本函数自报 true。显式 symbols 不经过本仓推导，
// 恒 true。
//
// 上界「today」由调用方（aggregator）给：本层不读墙钟。
func (s *Store) ResolveUniverse(ctx context.Context, req serving.UniverseRequest) (serving.UniverseResolution, error) {
	if len(req.Symbols) > 0 {
		return serving.UniverseResolution{Symbols: normalizeSymbols(req.Symbols), PITEligible: true}, nil
	}
	if req.AsOf.IsZero() {
		// 成分是时变的；没有 as_of 就没有正确的成分表，不拿「今天」顶替。
		return serving.UniverseResolution{}, fmt.Errorf("%w: universe resolution requires as_of", serving.ErrMissingParameter)
	}

	code := strings.TrimSpace(req.IndexCode)
	if code == "" {
		name := strings.TrimSpace(req.Name)
		if name == "" {
			return serving.UniverseResolution{}, fmt.Errorf("%w: empty universe", serving.ErrMissingParameter)
		}
		mapped, ok := indexAliases[strings.ToLower(name)]
		if !ok {
			return serving.UniverseResolution{}, fmt.Errorf("%w: %q (known aliases: %v)", ErrUnknownUniverse, name, knownAliasKeys())
		}
		code = mapped
	}

	symbols, err := s.constituentsAsOf(ctx, code, req.AsOf)
	if err != nil {
		return serving.UniverseResolution{}, err
	}
	eligible, err := s.pitEligibleAsOf(ctx, code, req.AsOf, req.Today)
	if err != nil {
		return serving.UniverseResolution{}, err
	}
	return serving.UniverseResolution{Symbols: normalizeSymbols(symbols), PITEligible: eligible}, nil
}

// pitEligibleAsOf 判断「这个指数能不能按 asOf 原样还原」。
//
// 判据（与 legacy 读面逐条一致）：已有派生区间（存在 out_date 非空行）且
// `asOf ∈ [history_from, today]`。早于 history_from 是**未知**（不是空池），
// 晚于今天是在问未来的成分 —— 两者都不报 PIT 可用。today 为零值表示调用方
// 没给上界，此时不封顶（本层不读钟）。
func (s *Store) pitEligibleAsOf(ctx context.Context, indexCode string, asOf, today time.Time) (bool, error) {
	from, hasHistory, err := s.IndexConstituentCoverage(ctx, indexCode)
	if err != nil {
		return false, err
	}
	if !hasHistory {
		return false, nil
	}
	day := utcDate(asOf)
	if day.Before(utcDate(from)) {
		return false, nil
	}
	if !today.IsZero() && day.After(utcDate(today)) {
		return false, nil
	}
	return true, nil
}

// constituentsAsOf 取某指数在 asOf 时点的成分。
func (s *Store) constituentsAsOf(ctx context.Context, indexCode string, asOf time.Time) ([]string, error) {
	sql := `SELECT DISTINCT symbol FROM ` + s.table("index_constituents") + `
		WHERE index_code = $1
		  AND (in_date IS NULL OR in_date <= $2)
		  AND (out_date IS NULL OR out_date > $2)
		ORDER BY symbol`
	out := make([]string, 0, 300)
	err := s.scanAll(ctx, sql, []any{indexCode, utcDate(asOf)}, func(rows Rows) error {
		var symbol string
		if err := rows.Scan(&symbol); err != nil {
			return err
		}
		out = append(out, symbol)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("store: index constituents %s: %w", indexCode, err)
	}
	return out, nil
}

// normalizeSymbols 去空、去重、排序。空 symbol 是参数错误，不静默丢
// （与 `serving.normalizeSymbols` 同口径；两处都留是因为一个在 port 内、
// 一个是 aggregator 的二次防线）。
func normalizeSymbols(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, raw := range in {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// knownAliasKeys 把别名表的键排序后返回，用于「不认识」时的错误信息
// ——让调用方看见「我们知道哪些」，而不是只看到一句拒绝。
func knownAliasKeys() []string {
	out := make([]string, 0, len(indexAliases))
	for k := range indexAliases {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
