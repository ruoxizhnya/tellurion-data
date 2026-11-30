package schema_test

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"testing"

	"tellurion-data/internal/schema"
)

// TestMigrationTableListMatchesSchema 钉住 `migrations/0001_x1d_set_schema*.sql`
// 的表清单**不超出** `schema.TableNames()`。
//
// 为什么要有这条守卫：搬迁脚本是手写的 SQL，删表/改表名时只改 Go 侧不会报错，
// 脚本会对着一个不存在的表名空跑或误搬。
//
// 方向是「脚本 ⊆ TableNames()」而不是全等：0001 是 X1d 那一次历史搬迁的
// **冻结清单**（public → market / ingest）。X1d 之后新增的表（如 ADR-050 的
// `market.contracts` / `market.term_structure_points` / `market.clause_states`）
// 直接建在 `market`，从不经 `public`，写进 0001 反而有害——`down.sql` 会把它们
// 搬去 `public`。因此「TableNames 里有、脚本里没有」是正常态，
// 「脚本里有、TableNames 里没有」才是漂移。
func TestMigrationTableListMatchesSchema(t *testing.T) {
	owned := make(map[string]struct{}, len(schema.TableNames()))
	for _, name := range schema.TableNames() {
		owned[name] = struct{}{}
	}

	for _, name := range []string{
		"0001_x1d_set_schema.sql",
		"0001_x1d_set_schema.down.sql",
		"0001_x1d_set_schema.verify.sql",
	} {
		path := filepath.Join("..", "..", "migrations", name)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		var unknown []string
		for _, table := range extractTableList(string(raw)) {
			if _, ok := owned[table]; !ok {
				unknown = append(unknown, table)
			}
		}
		if len(unknown) > 0 {
			t.Fatalf("%s 的表清单超出了 schema.TableNames()：%v（表被删除或改名，搬迁脚本没跟上）", name, unknown)
		}
	}
}

// extractTableList 抓 `('market', 'stocks')` 形状的字面量并排序去重。
var tablePairRE = regexp.MustCompile(`\('(market|ingest)',\s*'([a-z_]+)'\)`)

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
