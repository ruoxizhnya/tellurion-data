package schema_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/schema"
)

// newTablesAllowlist 声明「不在 `migrations/0001_x1d_set_schema*` 清单里、
// 直接建在 `market` 的新表」。
//
// 为什么需要这份白名单：0001 是 X1d 那一次 public → market / ingest 的**冻结**
// 搬迁清单。X1d 之后新增的表直接由本仓 DDL 建在 `market`，从不经 `public`，
// 因此不该进 up/down —— 尤其 `down.sql`：写进去会让回滚把它们 `SET SCHEMA public`，
// 把原生表搬走。
//
// 纪律：新增表必须在这里显式登记（一行一表 + 一行理由）；登记不存在的表、
// 或把 0001 里已有的表塞进来，`TestMigrationTableListMatchesSchema` 都会红。
var newTablesAllowlist = []string{
	// market.contracts：2026-12-01 ADR-050 §D4（D-14）新增的合约表，建表即在 market；
	// 写进 down.sql 会把合约主数据搬回 public，属于错误回滚。
	"market.contracts",
	// market.term_structure_points：同上，ADR-050 的期限结构点表（source 参与身份）。
	"market.term_structure_points",
	// market.clause_states：同上，ADR-050 的条款状态机表（主键含 version）。
	"market.clause_states",
	// market.margin_trading：2026-12-01 D-15（I-V16.P2）宽度补项的两融明细表，
	// 建表即在 market；写进 down.sql 会把两融数据搬回 public。
	"market.margin_trading",
	// market.share_unlock：同上，限售解禁表（公告日 + 解禁日双锚点）。
	"market.share_unlock",
	// market.share_pledge：同上，股权质押表（按公告日的质押比例）。
	"market.share_pledge",
	// market.etf_shares：同上，ETF 份额表。三张同批建在 market，均不经 public。
	"market.etf_shares",
	// market.overnight_indicators：2026-12-01 D-20（I-V32.P1）的隔夜指标表，
	// 建表即在 market；写进 down.sql 会让回滚把指标搬回 public。
	"market.overnight_indicators",
	// market.universe_specs：2026-12-06 V3 M0 UniverseSpec 的不可变版本账，
	// 建表即在 market；它从未在 public 存在过，写进 down.sql 会让回滚把登记账搬走。
	"market.universe_specs",
}

// migrationScriptNames 是必须与 TableNames() 对账的三份 X1d 脚本。
var migrationScriptNames = []string{
	"0001_x1d_set_schema.sql",
	"0001_x1d_set_schema.down.sql",
	"0001_x1d_set_schema.verify.sql",
}

// TestMigrationTableListMatchesSchema 钉住 X1d 搬迁脚本、本仓 DDL 与白名单
// 三方的关系：
//
//	TableNames() \ 0001清单 == newTablesAllowlist   （双向相等）
//
// 为什么不能只做 `⊆`：那等于给「以后任何新表」开了免登记的后门——加表只改
// Go 侧、忘了登记，守卫照样绿。双向等式把「多一张」和「少一张」都变成红。
func TestMigrationTableListMatchesSchema(t *testing.T) {
	owned := schema.TableNames()
	for _, name := range migrationScriptNames {
		scripted := readMigrationTableList(t, name)
		if err := reconcileMigrationTables(owned, scripted, newTablesAllowlist); err != nil {
			t.Fatalf("%s：%v", name, err)
		}
	}

	// 注入用例：白名单本身就是断言的一部分，登记错了必须红。
	t.Run("allowlist entry that is not a real table turns red", func(t *testing.T) {
		allow := append(append([]string{}, newTablesAllowlist...), "market.no_such_table")
		err := reconcileMigrationTables(owned, readMigrationTableList(t, migrationScriptNames[0]), allow)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "market.no_such_table")
	})

	t.Run("dropping a real new table from the allowlist turns red", func(t *testing.T) {
		allow := make([]string, 0, len(newTablesAllowlist))
		for _, table := range newTablesAllowlist {
			if table == "market.contracts" {
				continue
			}
			allow = append(allow, table)
		}
		err := reconcileMigrationTables(owned, readMigrationTableList(t, migrationScriptNames[0]), allow)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "market.contracts")
	})

	// 白名单反过来也不能夹带 0001 里已有的表：那会让等式两端同时偏移却不报错。
	t.Run("allowlist entry that is already in the 0001 list turns red", func(t *testing.T) {
		allow := append(append([]string{}, newTablesAllowlist...), "market.daily_basic")
		err := reconcileMigrationTables(owned, readMigrationTableList(t, migrationScriptNames[0]), allow)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "market.daily_basic")
	})
}

// reconcileMigrationTables 是三方对账，返回的错误把所有偏差一次列全（可 diff）。
//
// 三条判据：
//  1. 脚本清单 ⊆ TableNames()：表被删除/改名而脚本没跟上 ⇒ 红；
//  2. TableNames() \ 脚本清单 == allowlist：DDL 新增的表必须显式登记，
//     否则「加表忘了登记」会静默通过；
//  3. 白名单每一项都必须是真实表、且确实不在脚本清单里：登记不存在的表，
//     或把脚本里已有的表塞进白名单，都会让等式失真。
func reconcileMigrationTables(owned, scripted, allowlist []string) error {
	ownedSet := stringSet(owned)
	scriptSet := stringSet(scripted)
	allowSet := stringSet(allowlist)

	var problems []string

	for _, table := range sortedKeys(scripted) {
		if !ownedSet[table] {
			problems = append(problems,
				fmt.Sprintf("脚本清单里的 %s 不在 TableNames()：表被删除或改名，搬迁脚本没跟上", table))
		}
	}
	for _, table := range sortedKeys(owned) {
		if scriptSet[table] || allowSet[table] {
			continue
		}
		problems = append(problems,
			fmt.Sprintf("%s 既不在 0001 清单也不在 newTablesAllowlist：新增表必须显式登记，否则搬迁对账被绕过", table))
	}
	for _, table := range sortedKeys(allowlist) {
		switch {
		case !ownedSet[table]:
			problems = append(problems,
				fmt.Sprintf("newTablesAllowlist 里的 %s 不是 TableNames() 里的真实表", table))
		case scriptSet[table]:
			problems = append(problems,
				fmt.Sprintf("newTablesAllowlist 里的 %s 已在 0001 清单里：白名单只登记不在脚本里的新表", table))
		}
	}

	if len(problems) == 0 {
		return nil
	}
	return errors.New(strings.Join(problems, "；"))
}

// readMigrationTableList 抓 `('market', 'stocks')` 形状的字面量并排序去重。
var tablePairRE = regexp.MustCompile(`\('(market|ingest)',\s*'([a-z_]+)'\)`)

func readMigrationTableList(t *testing.T, name string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return extractTableList(string(raw))
}

func extractTableList(sql string) []string {
	seen := map[string]bool{}
	for _, m := range tablePairRE.FindAllStringSubmatch(sql, -1) {
		seen[m[1]+"."+m[2]] = true
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func stringSet(in []string) map[string]bool {
	out := make(map[string]bool, len(in))
	for _, v := range in {
		out[v] = true
	}
	return out
}

// sortedKeys 去重并排序，保证失败输出稳定可 diff（顺带挡住白名单里的重复行）。
func sortedKeys(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}
