package repoguard

// W1-00 证据门禁（`W1-00-EVIDENCE-GATE`）。
//
// 存在的理由：`go test ./internal/repoguard -run TestV2Evidence -v` 在**用例不存在**时
// 也会 exit 0 —— 那是空跑变绿，会让所有 `[R]` 类验收（D-07/D-09/D-11/D-13/D-19/D-20/
// D-21/D-22 的报告腿、R-01 的报告腿）在没有证据时也声称通过。本用例把「没有证据」
// 变成「测试失败」，规则四条：
//
//	R-A  reports/v2/COVERAGE.md 必须存在，否则红；
//	R-B  COVERAGE 登记的每个 E-ID 必须有目录，且至少一个 *.md / *.csv / metrics.json
//	     （文件内出现该 E-ID 字样）与非空 mutation.log，否则红；
//	R-C  声明 none 时必须在同文件写明「理由」，且不得同时登记 `[R]/[Q]` 条目；
//	     本仓任何入库的 E-* 目录都必须显式登记（`[T]` 存量也要逐条列），未登记即 R-D 红；
//	R-D  存在 E-* 目录却没登记 ⇒ 恒红（空目录在 R-B 已先红）。
//
// 两条口径差异，写在这里免得后人误改：
//  1. 「存在」以 **git 索引**（`git ls-files`）为准，不看工作区草稿。原因是并发会话会在
//     工作区留下未提交的 reports/v2 草稿（core W0 期即如此：6 个 E-* 目录未入库，
//     `*.log` 还被 .gitignore 排除）。若按目录扫，别人的在途产物会被当成入库证据，
//     既会假红（未登记就报），也会假绿（草稿缺产物算通过）。git 不可用时退化为扫目录，
//     宁严勿松。
//  2. `[T]` 类（纯单测证据）只校验目录存在 + 非空 mutation.log：它们的产物是
//     `go test -run` 自身，强行要求报告文件只会逼人写假报告。`[T]` 必须显式列在
//     COVERAGE 里，不接受「扫到就当登记」。

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// v2EvidenceRoot 是证据目录在仓内的相对路径。
const v2EvidenceRoot = "reports/v2"

// v2EIDPattern 匹配证据编号（如 E-V05-1）。
var v2EIDPattern = regexp.MustCompile(`E-[A-Z][0-9]+-[0-9]+`)

// v2Register 是 COVERAGE.md 的解析结果。
type v2Register struct {
	products     []string // `[R]/[Q]` 登记项：必须有报告产物 + mutation.log
	tests        []string // `[T]` 存量：只要求目录 + 非空 mutation.log
	noneDeclared bool
	reason       []string
}

// v2CoverageSections 是 COVERAGE.md 认识的三种小节标题关键字。
const (
	v2SecProduct = "product"
	v2SecTest    = "test"
)

func TestV2Evidence(t *testing.T) {
	root := v2RepoRoot(t)
	reg := v2ReadCoverage(t, root)       // R-A
	v2CheckProducts(t, root, reg)        // R-B + 未覆盖留证
	v2CheckTestEvidence(t, root, reg)    // `[T]` 类
	v2CheckNoneDeclaration(t, root, reg) // R-C
	v2CheckOrphanDirs(t, root, reg)      // R-D
}

// v2RepoRoot 返回仓根：本文件在 <root>/internal/repoguard/ 下。
func v2RepoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller 失败，无法定位仓根")
	}
	root, err := filepath.Abs(filepath.Join(filepath.Dir(file), "..", ".."))
	if err != nil {
		t.Fatalf("解析仓根失败: %v", err)
	}
	return root
}

// v2ReadCoverage 落实 R-A，并把 COVERAGE.md 解析成登记表。
func v2ReadCoverage(t *testing.T, root string) v2Register {
	t.Helper()
	path := filepath.Join(root, v2EvidenceRoot, "COVERAGE.md")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("R-A 失败：%s 不存在或不可读（%v）—— 每个仓都必须在 reports/v2/COVERAGE.md 登记本仓承担的 E-ID（无产物也要声明 none + 理由）", filepath.Join(v2EvidenceRoot, "COVERAGE.md"), err)
	}
	reg := v2ParseCoverage(string(b))
	reg.products = v2UniqueSorted(reg.products)
	reg.tests = v2UniqueSorted(reg.tests)
	return reg
}

// v2ParseCoverage 解析 COVERAGE.md 的小节与条目。
func v2ParseCoverage(text string) v2Register {
	var reg v2Register
	section := ""
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "#") {
			section = v2SectionOf(line)
			continue
		}
		if line == "" || section == "" {
			continue
		}
		switch section {
		case v2SecProduct:
			if !reg.noneDeclared && strings.EqualFold(line, "none") {
				reg.noneDeclared = true
				continue
			}
			// `none` 之后的一切文字都是理由（理由里会点名 E-ID，不能再当登记项）。
			if reg.noneDeclared {
				reg.reason = append(reg.reason, line)
				continue
			}
			if id := v2EIDPattern.FindString(line); id != "" {
				reg.products = append(reg.products, id)
			}
		case v2SecTest:
			if id := v2EIDPattern.FindString(line); id != "" {
				reg.tests = append(reg.tests, id)
			}
		}
	}
	return reg
}

// v2SectionOf 把小节标题映射成登记类别；不认识的标题返回空串（其下条目被忽略）。
func v2SectionOf(heading string) string {
	switch {
	case strings.Contains(heading, "[R]/[Q]"):
		return v2SecProduct
	case strings.Contains(heading, "[T]"):
		return v2SecTest
	}
	return ""
}

// v2CheckProducts 落实 R-B：登记的 `[R]/[Q]` 必须有产物 + 非空 mutation.log。
func v2CheckProducts(t *testing.T, root string, reg v2Register) {
	t.Helper()
	var missing []string
	for _, id := range reg.products {
		dir := filepath.Join(root, v2EvidenceRoot, id)
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			missing = append(missing, id+"（目录缺失）")
			continue
		}
		okProduct, notes := v2HasProduct(dir, id)
		if !okProduct {
			missing = append(missing, id+"（缺产物："+strings.Join(notes, "；")+"）")
		}
		if !v2NonEmptyFile(filepath.Join(dir, "mutation.log")) {
			missing = append(missing, id+"（mutation.log 缺失或为空）")
		}
	}
	if len(missing) > 0 {
		t.Errorf("R-B 失败：以下 E-ID 证据不完整 —— %s\n"+
			"口径：每个登记项必须有 reports/v2/<E-ID>/ 目录 + 至少在 *.md/*.csv/metrics.json 之一个文件里出现该 E-ID + 非空 mutation.log；未覆盖时用 UNCOVERED.md（含「原因」与「重开条件」两段）替代产物。",
			strings.Join(missing, "、"))
	}
}

// v2CheckTestEvidence 校验 `[T]` 存量：目录存在 + 非空 mutation.log。
func v2CheckTestEvidence(t *testing.T, root string, reg v2Register) {
	t.Helper()
	var missing []string
	for _, id := range reg.tests {
		dir := filepath.Join(root, v2EvidenceRoot, id)
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			missing = append(missing, id+"（目录缺失）")
			continue
		}
		if !v2NonEmptyFile(filepath.Join(dir, "mutation.log")) {
			missing = append(missing, id+"（mutation.log 缺失或为空）")
		}
	}
	if len(missing) > 0 {
		t.Errorf("`[T]` 存量证据不完整 —— %s\n口径：`[T]` 类的产物是 `go test -run` 自身，只要求目录存在且 mutation.log 非空。",
			strings.Join(missing, "、"))
	}
}

// v2CheckNoneDeclaration 落实 R-C：none 必须有理由，且不得同时登记条目。
func v2CheckNoneDeclaration(t *testing.T, root string, reg v2Register) {
	t.Helper()
	if !reg.noneDeclared {
		return
	}
	reason := strings.TrimSpace(strings.Join(reg.reason, "\n"))
	if reason == "" || !strings.Contains(reason, "理由") {
		t.Errorf("R-C 失败：reports/v2/COVERAGE.md 声明 none 后必须紧跟「理由：…」说明本仓为何没有 `[R]/[Q]` 产物类验收，当前为空或缺「理由」标记")
	}
	if len(reg.products) > 0 {
		t.Errorf("R-C 失败：COVERAGE.md 声明 none 的同时又登记了 E-ID %v —— 二者互斥", reg.products)
	}
}

// v2CheckOrphanDirs 落实 R-C 的「none ⇒ 无 E-* 目录」与 R-D 的「有目录没登记 ⇒ 恒红」。
func v2CheckOrphanDirs(t *testing.T, root string, reg v2Register) {
	t.Helper()
	dirs, tracked := v2EVDirs(root)
	registered := map[string]bool{}
	for _, id := range reg.products {
		registered[id] = true
	}
	for _, id := range reg.tests {
		registered[id] = true
	}
	var orphans []string
	for _, id := range dirs {
		if !registered[id] {
			orphans = append(orphans, id)
		}
	}
	if len(orphans) == 0 {
		return
	}
	source := "worktree（git 不可用，退化为扫目录）"
	if tracked {
		source = "git 索引"
	}
	if reg.noneDeclared {
		t.Errorf("R-C 失败：COVERAGE.md 声明 none，但 %s 里存在 E-* 证据目录 %v —— 写了证据就必须登记，要么补登记要么删掉", source, orphans)
		return
	}
	t.Errorf("R-D 失败：%s 里存在未登记的 E-* 证据目录 %v —— 不允许「有目录没登记」（否则删掉 COVERAGE 的一行就能让门禁放过缺证据的条目）", source, orphans)
}

// v2EVDirs 返回 reports/v2/ 下的 E-* 目录编号。
// 优先用 git 索引判定（见文件头口径 1），git 不可用时退化为扫工作区目录。
func v2EVDirs(root string) ([]string, bool) {
	if ids, ok := v2TrackedEVDirs(root); ok {
		return ids, true
	}
	entries, err := os.ReadDir(filepath.Join(root, v2EvidenceRoot))
	if err != nil {
		return nil, false
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() && v2EIDPattern.MatchString(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	sort.Strings(ids)
	return ids, false
}

// v2TrackedEVDirs 从 git 索引里读出已入库的 E-* 目录编号。
// 第二个返回值为 false 表示 git 不可用（不是 git 工作区 / 没装 git）。
func v2TrackedEVDirs(root string) ([]string, bool) {
	cmd := exec.Command("git", "-C", root, "ls-files", "-z", "--", v2EvidenceRoot)
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	seen := map[string]bool{}
	for _, path := range strings.Split(string(out), "\x00") {
		if path == "" {
			continue
		}
		for _, seg := range strings.Split(filepath.ToSlash(path), "/") {
			if v2EIDPattern.MatchString(seg) {
				seen[seg] = true
				break
			}
		}
	}
	ids := make([]string, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids, true
}

// v2HasProduct 判断目录内是否有合格的产物文件，返回不合格的原因。
func v2HasProduct(dir, id string) (bool, []string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, []string{"目录不可读"}
	}
	ok := false
	var notes []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		lower := strings.ToLower(name)
		if !strings.HasSuffix(lower, ".md") && !strings.HasSuffix(lower, ".csv") && lower != "metrics.json" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			notes = append(notes, name+" 不可读")
			continue
		}
		content := string(b)
		if !strings.Contains(content, id) {
			notes = append(notes, name+" 内未出现 "+id+" 字样")
			continue
		}
		if name == "UNCOVERED.md" {
			if !strings.Contains(content, "原因") || !strings.Contains(content, "重开条件") {
				notes = append(notes, name+" 缺「原因」或「重开条件」段")
				continue
			}
		}
		ok = true
	}
	if !ok && len(notes) == 0 {
		notes = append(notes, "无 *.md/*.csv/metrics.json 产物")
	}
	return ok, notes
}

// v2NonEmptyFile 判断文件存在且有非空白内容。
func v2NonEmptyFile(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(b)) != ""
}

// v2UniqueSorted 去重并排序，保证失败输出稳定可 diff。
func v2UniqueSorted(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
