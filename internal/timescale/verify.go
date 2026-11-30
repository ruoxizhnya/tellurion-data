package timescale

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// MinVersion 是本仓要求的最低 TimescaleDB 扩展版本。
//
// 取值 = W1-02 验证容器钉死的 `timescaledb-version: 2.17.2`
// （`tellurion:deploy/timescale-verify/pin.txt`）。ADR-047 D3 要求环境与验收
// 用同一扩展版本；门槛按"不低于钉子"判定，低于它一律启动失败。
const MinVersion = "2.17.2"

// Querier 是启动门需要的最小查询面（`*pgxpool.Pool` / `*pgx.Conn` / `pgx.Tx`
// 都满足）。收窄成单行查询是为了让"扩展缺失"这条主路径不依赖连接池细节。
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Kind 是启动门失败的分类；不同分类给不同修复命令。
type Kind string

const (
	// KindMissing：`pg_extension` 里没有 timescaledb。
	KindMissing Kind = "missing"
	// KindTooOld：装了但版本低于 MinVersion。
	KindTooOld Kind = "too_old"
	// KindUnparsable：版本串无法解析（例如被改成了非数字标识）。
	KindUnparsable Kind = "unparsable"
	// KindQuery：查询本身失败（连不上、权限不足等）。
	KindQuery Kind = "query"
)

// RepairSQL 返回该分类对应的修复 SQL：缺失要建扩展，版本不符要升级。
func RepairSQL(k Kind) string {
	switch k {
	case KindMissing:
		return "CREATE EXTENSION IF NOT EXISTS timescaledb;"
	case KindTooOld, KindUnparsable:
		return "ALTER EXTENSION timescaledb UPDATE;"
	default:
		return ""
	}
}

// BootError 是"宽表 boot 不可继续"的显式错误。
//
// 错误文本必须自带修复命令：启动失败时运维只看得到一行日志（ADR-047 D3 的
// "失败并给出修复命令"），所以命令写在 Error() 里，而不是只写在文档里。
type BootError struct {
	Kind  Kind
	Found string
	err   error
}

func (e *BootError) Error() string {
	switch e.Kind {
	case KindMissing:
		return fmt.Sprintf(
			"timescaledb 扩展缺失：V1 生产宽表要求 timescaledb >= %s，当前库 pg_extension 里没有它（ADR-047 D3：扩展缺失即启动失败，不得 Warn 后继续）。修复命令：psql \"$DATABASE_URL\" -c %q",
			MinVersion, RepairSQL(e.Kind))
	case KindTooOld:
		return fmt.Sprintf(
			"timescaledb 扩展版本过低：当前 %s < 要求 %s（ADR-047 D3：版本不符即启动失败，不得降级继续）。修复命令：psql \"$DATABASE_URL\" -c %q",
			e.Found, MinVersion, RepairSQL(e.Kind))
	case KindUnparsable:
		return fmt.Sprintf(
			"timescaledb 扩展版本无法解析：%q（要求 >= %s）。修复命令：psql \"$DATABASE_URL\" -c %q",
			e.Found, MinVersion, RepairSQL(e.Kind))
	default:
		return fmt.Sprintf(
			"读取 timescaledb 扩展版本失败（要求 >= %s）：%v；修复：确认 DATABASE_URL 可连且启动账号能读 pg_extension，修好后重启（不得降级继续）",
			MinVersion, e.err)
	}
}

// Unwrap 让调用方能用 errors.Is/As 继续追溯底层驱动错误。
func (e *BootError) Unwrap() error { return e.err }

// Boot 是宽表启动门：`pg_extension` 必须有 timescaledb 且版本 >= MinVersion。
//
// 返回读到的扩展版本（成功时），失败返回 *BootError。它**不**建扩展、**不**
// 尝试修复：缺扩展要超级用户显式执行修复命令，静默自建会把"环境没准备好"
// 藏成一次成功的启动（ADR-047 D3）。
func Boot(ctx context.Context, q Querier) (string, error) {
	var version string
	err := q.QueryRow(ctx, `SELECT extversion FROM pg_extension WHERE extname = $1`, ExtensionName).Scan(&version)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", &BootError{Kind: KindMissing}
		}
		return "", &BootError{Kind: KindQuery, err: err}
	}

	got, parseErr := parseVersion(version)
	if parseErr != nil {
		return version, &BootError{Kind: KindUnparsable, Found: version, err: parseErr}
	}
	floor, err := parseVersion(MinVersion)
	if err != nil {
		// MinVersion 是包内常量，解析不了就是代码错，不是环境错。
		return version, fmt.Errorf("timescale: MinVersion %q 无法解析：%w", MinVersion, err)
	}
	if compareVersion(got, floor) < 0 {
		return version, &BootError{Kind: KindTooOld, Found: version}
	}
	return version, nil
}

// VerifyHypertables 返回声明清单里**还不是** hypertable 的表（按表名排序）。
//
// 空切片 = 形态达标。它只回答"这些表在不在 hypertables 视图里"，不检查分块
// 间隔与压缩策略——那些由 `migrations/0002_*.verify.sql` 的 `[Q]` 证据对拍。
func VerifyHypertables(ctx context.Context, q Querier) ([]string, error) {
	var missing []string
	if err := q.QueryRow(ctx, missingHypertablesSQL()).Scan(&missing); err != nil {
		return nil, fmt.Errorf("查询 hypertable 缺席清单失败（timescaledb 扩展是否已装？）：%w", err)
	}
	return missing, nil
}

// missingHypertablesSQL 把声明清单摊成 VALUES，一次往返算出缺席集合。
func missingHypertablesSQL() string {
	rows := make([]string, 0, len(Hypertables()))
	for _, h := range Hypertables() {
		rows = append(rows, fmt.Sprintf("('%s')", h.Table))
	}
	return fmt.Sprintf(`SELECT COALESCE(array_agg(e.table_name ORDER BY e.table_name), ARRAY[]::text[])
FROM (VALUES %s) AS e(table_name)
WHERE NOT EXISTS (
    SELECT 1 FROM timescaledb_information.hypertables h
    WHERE h.hypertable_schema = '%s' AND h.hypertable_name = e.table_name
)`, strings.Join(rows, ", "), Domain)
}

// versionPrefix 抓版本串开头的数字段（`2.17.2` / `2.17.2-dev` / `2.17.2+ts`）。
var versionPrefix = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)*`)

// parseVersion 把 `2.17.2` 解析成 [2,17,2]；后缀（`-dev` / `+ts`）忽略。
func parseVersion(v string) ([]int, error) {
	m := versionPrefix.FindString(strings.TrimSpace(v))
	if m == "" {
		return nil, fmt.Errorf("版本串 %q 不以数字开头", v)
	}
	parts := strings.Split(m, ".")
	out := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, fmt.Errorf("版本段 %q 不是整数：%w", p, err)
		}
		out[i] = n
	}
	return out, nil
}

// compareVersion 按段比较，缺段补 0（`2.17` == `2.17.0`）。
func compareVersion(a, b []int) int {
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}
