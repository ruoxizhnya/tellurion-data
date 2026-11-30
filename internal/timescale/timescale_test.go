package timescale_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"tellurion-data/internal/schema"
	"tellurion-data/internal/timescale"
)

// stubRow 是 pgx.Row 的最小替身：只支持本包用到的两种扫描目标。
//
// 用它而不是真库，是为了让 `TestBootFailClosed` 在**任何**环境都能跑：
// 扩展缺失这条路径的判据是"错误文本里必须有修复命令"，与库无关。
type stubRow struct {
	version string
	missing []string
	err     error
}

func (r stubRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if len(dest) != 1 {
		return fmt.Errorf("stubRow 只支持单列扫描，收到 %d 个目标", len(dest))
	}
	switch d := dest[0].(type) {
	case *string:
		*d = r.version
	case *[]string:
		*d = r.missing
	default:
		return fmt.Errorf("stubRow 不支持扫描到 %T", dest[0])
	}
	return nil
}

type stubQuerier struct{ row pgx.Row }

func (q stubQuerier) QueryRow(context.Context, string, ...any) pgx.Row { return q.row }

// TestBootFailClosed 是启动门的验收用例（D-02 完成项 2 / ADR-047 D3）：
// 扩展缺失、版本过低、版本不可解析、查询失败四种情况都必须返回错误，
// 而不是 Warn 后继续；前三种的错误文本里必须带可执行的修复命令。
func TestBootFailClosed(t *testing.T) {
	cases := []struct {
		name    string
		row     pgx.Row
		wantErr bool
		wantRep string
	}{
		{
			name:    "扩展缺失",
			row:     stubRow{err: pgx.ErrNoRows},
			wantErr: true,
			wantRep: "CREATE EXTENSION IF NOT EXISTS timescaledb;",
		},
		{
			name:    "版本过低",
			row:     stubRow{version: "2.13.1"},
			wantErr: true,
			wantRep: "ALTER EXTENSION timescaledb UPDATE;",
		},
		{
			name:    "版本不可解析",
			row:     stubRow{version: "banana"},
			wantErr: true,
			wantRep: "ALTER EXTENSION timescaledb UPDATE;",
		},
		{
			name:    "查询失败",
			row:     stubRow{err: errors.New("connection refused")},
			wantErr: true,
		},
		{
			name: "版本达标",
			row:  stubRow{version: timescale.MinVersion},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := timescale.Boot(context.Background(), stubQuerier{row: tc.row})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Boot 没有失败：扩展不可用时必须启动失败（ADR-047 D3），返回版本 %q", got)
				}
				if tc.wantRep != "" && !strings.Contains(err.Error(), tc.wantRep) {
					t.Fatalf("错误文本缺修复命令 %q：\n%s", tc.wantRep, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("Boot 不该失败：%v", err)
			}
			if got != timescale.MinVersion {
				t.Fatalf("返回版本 = %q，want %q", got, timescale.MinVersion)
			}
		})
	}
}

// TestBootErrorKindAndUnwrap 钉住错误分类与底层错误可追溯性：
// 分类决定修复命令，Unwrap 决定日志里能不能看到驱动层的原始原因。
func TestBootErrorKindAndUnwrap(t *testing.T) {
	_, err := timescale.Boot(context.Background(), stubQuerier{row: stubRow{err: pgx.ErrNoRows}})
	var bootErr *timescale.BootError
	if !errors.As(err, &bootErr) {
		t.Fatalf("错误不是 *BootError：%T", err)
	}
	if bootErr.Kind != timescale.KindMissing {
		t.Fatalf("Kind = %q，want %q", bootErr.Kind, timescale.KindMissing)
	}
	if !strings.Contains(err.Error(), timescale.MinVersion) {
		t.Fatalf("错误文本没写门槛版本 %s：%s", timescale.MinVersion, err.Error())
	}

	root := errors.New("boom")
	_, err = timescale.Boot(context.Background(), stubQuerier{row: stubRow{err: root}})
	if !errors.Is(err, root) {
		t.Fatalf("查询失败没有 Unwrap 到原错误：%v", err)
	}

	if got := timescale.RepairSQL(timescale.KindQuery); got != "" {
		t.Fatalf("KindQuery 不该有修复 SQL（不是扩展问题），got %q", got)
	}
}

// TestBootVersionGate 钉版本比较：段比较、缺段补 0、后缀忽略。
func TestBootVersionGate(t *testing.T) {
	cases := []struct {
		version string
		wantOK  bool
	}{
		{"2.17.2", true},
		{"2.17.2-dev", true},
		{"2.17.10", true},
		{"2.18.0", true},
		{"3.0", true},
		{"2.17.1", false},
		{"2.16.9", false},
		{"2.9", false},
		{"1.7.5", false},
	}
	for _, tc := range cases {
		t.Run(tc.version, func(t *testing.T) {
			_, err := timescale.Boot(context.Background(), stubQuerier{row: stubRow{version: tc.version}})
			if tc.wantOK && err != nil {
				t.Fatalf("%s 应达标，却失败：%v", tc.version, err)
			}
			if !tc.wantOK && err == nil {
				t.Fatalf("%s 应被门槛拦下，却通过了", tc.version)
			}
		})
	}
}

// TestVerifyHypertables 钉住"缺席清单"的返回形状：原样返回、错误必须带上下文。
func TestVerifyHypertables(t *testing.T) {
	got, err := timescale.VerifyHypertables(context.Background(), stubQuerier{
		row: stubRow{missing: []string{"daily_basic"}},
	})
	if err != nil {
		t.Fatalf("不该失败：%v", err)
	}
	if len(got) != 1 || got[0] != "daily_basic" {
		t.Fatalf("缺席清单 = %v，want [daily_basic]", got)
	}

	_, err = timescale.VerifyHypertables(context.Background(), stubQuerier{row: stubRow{err: errors.New("no such table")}})
	if err == nil || !strings.Contains(err.Error(), "hypertable 缺席清单") {
		t.Fatalf("查询失败应带上下文返回，got %v", err)
	}
}

// tableDefs 从 `schema.MarketStatements()` 里抽出 market 表的建表语句。
func tableDefs(t *testing.T) map[string]string {
	t.Helper()
	defs := map[string]string{}
	re := regexp.MustCompile(`CREATE TABLE IF NOT EXISTS market\.([a-z_]+)`)
	for _, stmt := range schema.MarketStatements() {
		if m := re.FindStringSubmatch(stmt); m != nil {
			defs[m[1]] = stmt
		}
	}
	return defs
}

// TestHypertablesMatchSchema 是清单与真实表形状的对账守卫。
//
// 三条都可能悄悄漂移，且都不会编译报错：表被改名、分区列被改名、主键被改成
// 不含时间列（后一条在真库上会让 create_hypertable 直接报错，但 CI 没库时
// 发现不了）——所以在这里静态钉住。
func TestHypertablesMatchSchema(t *testing.T) {
	defs := tableDefs(t)
	owned := map[string]bool{}
	for _, name := range schema.TableNames() {
		owned[name] = true
	}

	seen := map[string]bool{}
	for _, h := range timescale.Hypertables() {
		if seen[h.Table] {
			t.Fatalf("hypertable 清单重复：%s", h.Table)
		}
		seen[h.Table] = true

		full := timescale.Domain + "." + h.Table
		if !owned[full] {
			t.Fatalf("%s 不在 schema.TableNames() 里：本包只能声明本仓自有表", full)
		}
		def, ok := defs[h.Table]
		if !ok {
			t.Fatalf("%s 没有建表语句：清单与 internal/schema 漂移", full)
		}

		colRE := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(h.TimeColumn) + `\s+[A-Z]`)
		if !colRE.MatchString(def) {
			t.Fatalf("%s 的建表语句里没有时间列 %q：清单写错了列名", full, h.TimeColumn)
		}

		pkRE := regexp.MustCompile(`PRIMARY KEY \(([^)]*)\)`)
		m := pkRE.FindStringSubmatch(def)
		if m == nil {
			t.Fatalf("%s 没有主键：hypertable 分区列必须落在主键/唯一约束里", full)
		}
		hasCol := false
		for _, col := range strings.Split(m[1], ",") {
			if strings.TrimSpace(col) == h.TimeColumn {
				hasCol = true
				break
			}
		}
		if !hasCol {
			t.Fatalf("%s 的主键 (%s) 不含分区列 %q：create_hypertable 会报 cannot create a unique index without the column",
				full, m[1], h.TimeColumn)
		}

		if strings.TrimSpace(h.ChunkInterval) == "" {
			t.Fatalf("%s 没给分块间隔：证据要可复现，不依赖扩展默认值", full)
		}
	}
}

// TestStatementsAreIdempotentAndScoped 钉住语句形状：重放安全、存量可转、
// 只碰 market schema（ADR-047 D4：不跨 schema 代建）。
func TestStatementsAreIdempotentAndScoped(t *testing.T) {
	stmts := timescale.Statements()
	if len(stmts) != len(timescale.Hypertables()) {
		t.Fatalf("语句数 %d != 清单数 %d", len(stmts), len(timescale.Hypertables()))
	}
	for i, stmt := range stmts {
		h := timescale.Hypertables()[i]
		wantPrefix := fmt.Sprintf("SELECT create_hypertable('%s.%s', '%s'", timescale.Domain, h.Table, h.TimeColumn)
		if !strings.HasPrefix(stmt, wantPrefix) {
			t.Fatalf("语句 %d 前缀不对：\n got: %s\nwant: %s", i, stmt, wantPrefix)
		}
		for _, needle := range []string{
			"chunk_time_interval => INTERVAL '" + h.ChunkInterval + "'",
			"if_not_exists => TRUE",
			"migrate_data => TRUE",
		} {
			if !strings.Contains(stmt, needle) {
				t.Fatalf("语句 %d 缺 %q：\n%s", i, needle, stmt)
			}
		}
		if strings.Contains(stmt, "quant.") || strings.Contains(stmt, "public.") || strings.Contains(stmt, "index_daily") {
			t.Fatalf("语句 %d 越界（只许 market.* 且不含 core 自持的 index_daily）：\n%s", i, stmt)
		}
	}
}

// migrationPairRE 抓 `create_hypertable('market.<table>', '<ts>'` 与分块间隔。
var (
	migrationHypertableRE = regexp.MustCompile(`create_hypertable\('market\.([a-z_]+)',\s*'([a-z_]+)',[^)]*INTERVAL\s*'([^']+)'`)
	migrationExpectedRE   = regexp.MustCompile(`(?m)^\s*\('([a-z_]+)',\s*'([a-z_]+)'\),?\s*$`)
)

// TestMigrationSQLMatchesDDL 钉住 `migrations/0002_*` 与 `ddl.go` 的一致性。
//
// 迁移脚本是手写 SQL，是**运维真正执行**的那份；Go 侧是唯一真相。两者漂移
// 不会编译报错，只会让"改了代码没改脚本"在生产静默少转一张表。
func TestMigrationSQLMatchesDDL(t *testing.T) {
	up := readMigration(t, "0002_market_hypertables.sql")
	verifySQL := readMigration(t, "0002_market_hypertables.verify.sql")
	down := readMigration(t, "0002_market_hypertables.down.sql")

	matches := migrationHypertableRE.FindAllStringSubmatch(up, -1)
	if len(matches) != len(timescale.Hypertables()) {
		t.Fatalf("0002 up 里 create_hypertable 条数 %d != 清单 %d", len(matches), len(timescale.Hypertables()))
	}
	for i, m := range matches {
		want := timescale.Hypertables()[i]
		if m[1] != want.Table || m[2] != want.TimeColumn || m[3] != want.ChunkInterval {
			t.Fatalf("0002 up 第 %d 条 (%s,%s,%s) != ddl.go (%s,%s,%s)",
				i, m[1], m[2], m[3], want.Table, want.TimeColumn, want.ChunkInterval)
		}
	}

	verifyPairs := migrationExpectedRE.FindAllStringSubmatch(verifySQL, -1)
	if len(verifyPairs) != len(timescale.Hypertables()) {
		t.Fatalf("0002 verify 的期望表 %d 行 != 清单 %d", len(verifyPairs), len(timescale.Hypertables()))
	}
	for i, m := range verifyPairs {
		want := timescale.Hypertables()[i]
		if m[1] != want.Table || m[2] != want.TimeColumn {
			t.Fatalf("0002 verify 第 %d 行 (%s,%s) != ddl.go (%s,%s)", i, m[1], m[2], want.Table, want.TimeColumn)
		}
	}

	// down 必须"拒绝降级"，不得提供把 hypertable 变回普通表的静默路径：
	// ADR-047 D5 —— 回滚以备份还原或演练过的重建为准。
	if !strings.Contains(down, "RAISE EXCEPTION") {
		t.Fatalf("0002 down 必须用 RAISE EXCEPTION 明确拒绝降级，实际没有")
	}
	if strings.Contains(strings.ToLower(down), "drop table") {
		t.Fatalf("0002 down 不得删表（回滚 = 备份还原，ADR-047 D5）")
	}
	if strings.Contains(strings.ToLower(down), "drop_chunks") {
		t.Fatalf("0002 down 不得删 chunk 冒充回滚（ADR-047 D5）")
	}
}

// readMigration 读 `migrations/` 下的脚本（测试在 internal/timescale 下跑）。
func readMigration(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", name))
	if err != nil {
		t.Fatalf("读 migrations/%s: %v", name, err)
	}
	return string(raw)
}
