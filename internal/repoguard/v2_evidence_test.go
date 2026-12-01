package repoguard

// W1-00 证据门禁（`W1-00-EVIDENCE-GATE`）。
//
// 存在的理由：`go test ./internal/repoguard -run TestV2Evidence -v` 在**用例不存在**时
// 也会 exit 0 —— 那是空跑变绿，会让所有 `[R]` 类验收（D-07/D-09/D-11/D-13/D-19/D-20/
// D-21/D-22 的报告腿、R-01 的报告腿）在没有证据时也声称通过。本用例把「没有证据」
// 变成「测试失败」。
//
// 登记入口（2026-12-01 改版，治共享文件被并行会话反复卷进别人提交的病）：
//   - `reports/v2/COVERAGE.md` 只是索引，**不承载任何登记**；
//   - 每条登记写在 `reports/v2/COVERAGE.d/<会话名>.md` 里，一个会话一个文件，
//     并行施工时各写各的文件，谁也不动谁；
//   - 门禁把所有 `COVERAGE.d/*.md` 汇总起来判，所以「拆开写」不影响判定强度。
//
// 规则（R-A..R-G）：
//
//	R-A  COVERAGE.md 必须存在且指向 COVERAGE.d/，且自身不写登记条目；COVERAGE.d/ 至少一个 *.md。
//	R-B  `[R]/[Q]` 登记的每个 E-ID 必须有目录，且至少一个 *.md / *.csv / metrics.json
//	     （文件内出现该 E-ID 字样）与非空 mutation.log，否则红；
//	R-C  none 只约束**本文件**：声明时必须在同一文件写清原因，且本文件的 `[R]/[Q]` 段不得
//	     同时有条目；不同文件之间互不影响（A 会话「无产物类验收」不该拦 B 会话登记真实 `[R]`，
//	     按全仓判会逼人把真产物降级进 `[T]`，那是假账）；
//	R-D  存在 E-* 目录却没登记 ⇒ 恒红（空目录在 R-B 已先红）—— 登记可以是 `[R]/[Q]` 或 `[T]`，
//	     但 `[T]` 存量也要逐条列，别指望「扫到就算登记」；
//	R-E  mutation.log 必须同时含四要素 —— 改坏后的失败证据（非零 exit + FAIL/failing）、
//	     还原前后的两处 SHA256、逐字节一致的声明、复绿的退出码（exit 0），缺任一即红。
//	     理由：「只写一句声称通过」的破坏验证等于没有验证。确实未开工的条目走另一条出口 ——
//	     log 里写明「未执行」且同目录有合格 UNCOVERED.md（原因 + 重开条件），否则照旧红。
//	R-F  同一个 E-ID 出现在两个 COVERAGE.d 文件里 ⇒ 红（并行会话各自「认领」同一条时立刻爆炸，
//	     而不是静默合并成一条看起来正常的登记）；
//	R-G  COVERAGE.d 里出现不在设计 §3 验收矩阵里的 E-ID ⇒ 红（挡自造编号与拼错）。
//
// 施工纪律（2026-12-01 追加）：门禁的破坏验证一律在**独立 worktree 或临时副本**里做，
// 不要在共享工作树里「改坏 → 跑 → 还原」—— 并发会话会在这个窗口里看到假红，进而误判
// 是别人的改动把门禁弄破了。骨架：
//
//	git worktree add ../wt-gate HEAD && cd ../wt-gate && <改坏> && go test ./internal/repoguard \
//	  && cd - && git worktree remove ../wt-gate --force
//
// 参数（需要 `runtime.Caller(0)` 定位仓根）在 worktree 里同样成立，无需额外适配。
//
// 两条口径差异，写在这里免得后人误改：
//  1. 「存在」以 **git 索引**（`git ls-files`）为准，不看工作区草稿。原因是并发会话会在
//     工作区留下未提交的 reports/v2 草稿。若按目录扫，别人的在途产物会被当成入库证据，
//     既会假红（未登记就报），也会假绿（草稿缺产物算通过）。git 不可用时退化为扫目录，
//     宁严勿松。
//  2. `[T]` 类（纯单测证据）不要求报告产物：它们的产物是 `go test -run` 自身，强行要求
//     报告文件只会逼人写假报告；但 mutation.log 的四要素（R-E）一样要满足。

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

const (
	// v2EvidenceRoot 是证据目录在仓内的相对路径。
	v2EvidenceRoot = "reports/v2"
	// v2CoverageIndex 是索引文件（只做说明，不承载登记）。
	v2CoverageIndex = "COVERAGE.md"
	// v2CoverageDir 是每会话登记文件的目录。
	v2CoverageDir = "COVERAGE.d"
)

// v2EIDPattern 匹配证据编号（如 E-V05-1）。
var v2EIDPattern = regexp.MustCompile(`E-[A-Z][0-9]+-[0-9]+`)

// v2IndexEntryPattern 命中「索引文件里写登记条目」的形态（`- E-V05-1 …`）。
var v2IndexEntryPattern = regexp.MustCompile("(?m)^\\s*[-*]\\s*`?E-[A-Z][0-9]+-[0-9]+")

// v2NoneLinePattern 命中显式的 none 声明行，理由写在同一条破折号之后：
// `[R] none —— 本文件无产物类验收，原因：…`
var v2NoneLinePattern = regexp.MustCompile(`(?i)^\[r\]\s*none\b\s*[—\-:：]*\s*(.*)$`)

// v2EntryBulletPattern 命中一条登记条目的行首：`-`/`*`，可选 `[R]`/`[Q]`/`[T]` 前缀。
// 条目之外的任何文字（正文、续行、注释、代码块）都不算登记，见 v2EntryEID。
var v2EntryBulletPattern = regexp.MustCompile(`^[-*]\s+(?:\[[A-Z]{1,3}\]\s*)*`)

// v2StandaloneEIDPattern 只匹配「独立的」E-ID —— 前后不能是路径/文件名字符。
// 于是 `reports/v2/E-V36-1/mutation.log`、`docs/…/E-V33-3.md` 这类**指向证据的路径**
// 与 `E-V36-10` 这种更长编号都不会被当成一次登记（正文写证据路径不该被罚）。
var v2StandaloneEIDPattern = regexp.MustCompile(`(?:^|[^A-Za-z0-9_./\\-])(E-[A-Z][0-9]+-[0-9]+)(?:$|[^A-Za-z0-9_./\\-])`)

// R-E 的四个要素各自的识别式（按语义认，不绑定某一种排版：
// core 的 W0 日志写 `→ exit 1` 或 `退出码：0`，data 的日志写 `exit code : 1`，三者都算）。
var (
	v2ExitCodePattern   = regexp.MustCompile(`(?i)exit(?:\s+code|\s+status)?\s*[:=]?\s*(\d+)`)
	v2ZhExitCodePattern = regexp.MustCompile(`退出码\s*[:：]?\s*(\d+)`)
	v2ZhNonZeroPattern  = regexp.MustCompile(`退出码\s*[:：]?\s*非\s*0`)
	v2FailurePattern    = regexp.MustCompile(`(?i)FAIL|failing|失败`)
	v2SHA256Pattern     = regexp.MustCompile(`(?i)sha256`)
	v2Hex64Pattern      = regexp.MustCompile(`\b[0-9A-Fa-f]{64}\b`)
	v2IdenticalPattern  = regexp.MustCompile(`(?i)byte-identical|逐字节|一字不差|identical`)
)

// v2DesignEIDs 是设计 §3 验收矩阵登记的全部 E-ID（154 条）。
// 来源：tellurion-docs/docs/design/v2-0-implementation-design.md §3「验收矩阵」（2026-12-01 抽取）。
// 设计新增/删除 E-ID 时三仓同步改这一行：门禁用它挡「自造编号」与拼错（R-G）。
const v2DesignEIDs = `E-V01-1 E-V01-2 E-V01-3 E-V02-1 E-V02-2 E-V02-3 E-V03-1 E-V03-2 E-V03-3
E-V04-1 E-V04-2 E-V04-3 E-V04-4 E-V05-1 E-V05-2 E-V05-3 E-V06-1 E-V06-2 E-V06-3
E-V07-1 E-V07-2 E-V07-3 E-V08-1 E-V08-2 E-V08-3 E-V09-1 E-V09-2 E-V09-3 E-V09-4
E-V10-1 E-V10-2 E-V10-3 E-V11-1 E-V11-2 E-V11-3 E-V11-4 E-V12-1 E-V12-2 E-V12-3
E-V12-4 E-V12-5 E-V13-1 E-V13-2 E-V13-3 E-V13-4 E-V14-1 E-V14-2 E-V14-3 E-V15-1
E-V15-2 E-V15-3 E-V16-1 E-V16-2 E-V16-3 E-V17-1 E-V17-2 E-V17-3 E-V18-1 E-V18-2
E-V18-3 E-V19-1 E-V19-2 E-V19-3 E-V19-4 E-V20-1 E-V20-2 E-V20-3 E-V21-1 E-V21-2
E-V21-3 E-V22-1 E-V22-2 E-V22-3 E-V22-4 E-V22-5 E-V23-1 E-V23-2 E-V23-3 E-V24-1
E-V24-2 E-V24-3 E-V24-4 E-V25-1 E-V25-2 E-V25-3 E-V26-1 E-V26-2 E-V26-3 E-V27-1
E-V27-2 E-V27-3 E-V28-1 E-V28-2 E-V28-3 E-V29-1 E-V29-2 E-V29-3 E-V30-1 E-V30-2
E-V30-3 E-V31-1 E-V31-2 E-V31-3 E-V31-4 E-V32-1 E-V32-2 E-V32-3 E-V32-4 E-V33-1
E-V33-2 E-V33-3 E-V33-4 E-V33-5 E-V34-1 E-V34-2 E-V34-3 E-V35-1 E-V35-2 E-V35-3
E-V36-1 E-V36-2 E-V36-3 E-V36-4 E-V37-1 E-V37-2 E-V37-3 E-V38-1 E-V38-2 E-V38-3
E-V39-1 E-V39-2 E-V39-3 E-V39-4 E-V39-5 E-V40-1 E-V40-2 E-V40-3 E-V40-4 E-V41-1
E-V41-2 E-V41-3 E-V42-1 E-V42-2 E-V42-3 E-V42-4 E-V42-5 E-V43-1 E-V43-2 E-V43-3
E-V44-1 E-V44-2 E-V44-3 E-V44-4 E-V44-5`

// v2Merged 是全部 COVERAGE.d 文件汇总后的登记表。
type v2Merged struct {
	products []string          // `[R]/[Q]` 登记项
	tests    []string          // `[T]` 存量
	source   map[string]string // E-ID -> 登记所在的文件名（报重复时用）
	none     []v2NoneDecl      // 声明 none 的文件与理由
}

// v2NoneDecl 是一条 none 声明。
type v2NoneDecl struct {
	file     string
	reason   string
	products []string // 本文件 `[R]/[Q]` 段同时登记的条目（非空即本文件自相矛盾）
}

func TestV2Evidence(t *testing.T) {
	root := v2RepoRoot(t)
	files := v2LoadCoverage(t, root)  // R-A
	reg := v2MergeCoverage(t, files)  // 解析 + R-F 跨文件重复 + R-G 白名单
	v2CheckProducts(t, root, reg)     // R-B（含 R-E）
	v2CheckTestEvidence(t, root, reg) // `[T]`（含 R-E）
	v2CheckNoneDeclaration(t, reg)    // R-C
	v2CheckOrphanDirs(t, root, reg)   // R-D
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

// v2LoadCoverage 落实 R-A：索引文件必须是索引，登记文件必须存在。
func v2LoadCoverage(t *testing.T, root string) []v2CoverageFile {
	t.Helper()
	indexPath := filepath.Join(root, v2EvidenceRoot, v2CoverageIndex)
	index, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("R-A 失败：%s 不存在或不可读（%v）—— 每个仓都要有这份索引，指向 reports/v2/%s/", v2CoverageIndex, v2CoverageDir, err)
	}
	if !strings.Contains(string(index), v2CoverageDir) {
		t.Errorf("R-A 失败：%s 没有指向 %s/ —— 索引要说明登记写在哪里", v2CoverageIndex, v2CoverageDir)
	}
	if loc := v2IndexEntryPattern.FindString(string(index)); loc != "" {
		t.Errorf("R-A 失败：%s 里出现了登记条目 %q —— 共享文件正是被并行会话反复卷进别人提交的病根，登记必须写进 %s/<会话名>.md", v2CoverageIndex, loc, v2CoverageDir)
	}

	dir := filepath.Join(root, v2EvidenceRoot, v2CoverageDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("R-A 失败：%s/ 不存在或不可读（%v）—— 每个会话的登记写在这里", v2CoverageDir, err)
	}
	var files []v2CoverageFile
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("读登记文件 %s 失败: %v", path, err)
		}
		files = append(files, v2CoverageFile{name: e.Name(), text: string(b)})
	}
	if len(files) == 0 {
		t.Fatalf("R-A 失败：%s/ 里没有任何 *.md 登记文件 —— 未登记等于没有证据", v2CoverageDir)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })
	return files
}

// v2CoverageFile 是一个会话的登记文件。
type v2CoverageFile struct {
	name string
	text string
}

// v2MergeCoverage 汇总全部登记文件，并落实 R-F（跨文件重复）与 R-G（§3 矩阵白名单）。
func v2MergeCoverage(t *testing.T, files []v2CoverageFile) v2Merged {
	t.Helper()
	reg, issues := v2MergeIssues(files)
	for _, issue := range issues {
		t.Errorf("%s", issue)
	}
	return reg
}

// v2MergeIssues 是 v2MergeCoverage 的纯逻辑（汇总表 + R-F/R-G 问题列表）。
//
// 与上报分开的理由：TestV2EvidenceParserCounting 要用纯字符串夹具钉住「解析口径改宽
// 之后重复登记仍然报红」，不能靠往磁盘写假登记文件来验（那会把门禁自己的输入弄脏）。
func v2MergeIssues(files []v2CoverageFile) (v2Merged, []string) {
	reg := v2Merged{source: map[string]string{}}
	design := v2DesignEIDSet()
	var issues []string

	for _, f := range files {
		products, tests, none, reason := v2ParseCoverage(f.text)
		if none {
			reg.none = append(reg.none, v2NoneDecl{file: f.name, reason: reason, products: products})
		}
		for _, id := range products {
			reg.products = append(reg.products, id)
			if issue := v2RecordSource(&reg, id, f.name); issue != "" {
				issues = append(issues, issue)
			}
		}
		for _, id := range tests {
			reg.tests = append(reg.tests, id)
			if issue := v2RecordSource(&reg, id, f.name); issue != "" {
				issues = append(issues, issue)
			}
		}
	}

	for _, id := range v2UniqueSorted(append(append([]string{}, reg.products...), reg.tests...)) {
		if !design[id] {
			issues = append(issues, fmt.Sprintf("R-G 失败：%s 登记了 %s，但设计 §3 验收矩阵里没有这个编号（自造或拼错；矩阵见 tellurion-docs/docs/design/v2-0-implementation-design.md §3）", reg.source[id], id))
		}
	}

	reg.products = v2UniqueSorted(reg.products)
	reg.tests = v2UniqueSorted(reg.tests)
	return reg, issues
}

// v2RecordSource 记录 E-ID 的来源文件，第二次出现即返回 R-F 问题（空串表示首次登记）。
func v2RecordSource(reg *v2Merged, id, file string) string {
	if first, ok := reg.source[id]; ok {
		if first == file {
			return fmt.Sprintf("R-F 失败：%s 在同一个文件 %s 里登记了两次 —— 一条 E-ID 只允许一条登记", id, file)
		}
		return fmt.Sprintf("R-F 失败：%s 同时出现在 %s 与 %s（跨文件重复）—— 并行会话各自认领同一条时会静默合并成一条看起来正常的登记，必须由人裁决归属后删掉一份", id, first, file)
	}
	reg.source[id] = file
	return ""
}

// v2ParseCoverage 解析一个登记文件的小节与条目。
//
// 计数口径（2026-12-01 修正）：**只认行首的登记条目** —— `-`/`*`（可选 `[R]`/`[Q]`/`[T]`
// 前缀），且 E-ID 必须在首个 `：`/`—` 之前。续行、正文、注释、代码块、路径一律不计。
//
// 为什么要改：旧口径「整行任意位置命中 E-ID 就算一次登记」，于是条目正文里写一句
// `详见 reports/v2/E-V41-1/mutation.log` 就会被算成第二次登记 —— 门禁在惩罚**正确**
// 的写法（写证据路径是被鼓励的），而把它删掉才能消红（单据：
// tellurion-risk:docs/requests/core-repoguard-single-equity-source.md 第二条）。
func v2ParseCoverage(text string) (products, tests []string, none bool, reason string) {
	section := ""
	var reasonLines []string
	inFence := false
	inComment := false
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		// 代码块与 HTML 注释里的 E-ID 是示例/说明，不是登记。
		if strings.HasPrefix(line, "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if inComment {
			if strings.Contains(line, "-->") {
				inComment = false
			}
			continue
		}
		if strings.HasPrefix(line, "<!--") {
			inComment = !strings.Contains(line, "-->")
			continue
		}
		if strings.HasPrefix(line, "#") {
			section = v2SectionOf(line)
			continue
		}
		if line == "" {
			continue
		}
		switch section {
		case v2SecProduct:
			if m := v2NoneLinePattern.FindStringSubmatch(line); m != nil {
				none = true
				if rest := strings.TrimSpace(m[1]); rest != "" {
					reasonLines = append(reasonLines, rest)
				}
				continue
			}
			if !none && strings.EqualFold(line, "none") {
				none = true
				continue
			}
			// `none` 之后与之前同一个口径：只有行首条目算登记，其余文字算理由。
			//（理由里会行内点名 E-ID，那不算条目；同一文件里 none 与条目并存仍要能抓住。）
			if none {
				if id := v2EntryEID(line); id != "" {
					products = append(products, id)
					continue
				}
				reasonLines = append(reasonLines, line)
				continue
			}
			if id := v2EntryEID(line); id != "" {
				products = append(products, id)
			}
		case v2SecTest:
			if id := v2EntryEID(line); id != "" {
				tests = append(tests, id)
			}
		}
	}
	return products, tests, none, strings.TrimSpace(strings.Join(reasonLines, "\n"))
}

// v2EntryEID 返回这一行登记条目的 E-ID；不是条目行返回 ""。
//
// 判定顺序不可颠倒：先要求行首是条目符号，再把「标题部分」（首个 `：`/`—` 之前）
// 拿出来找独立 E-ID —— 这样「条目正文里引用路径」「pkg/risk:120-130」这类正文
// 既不会命中，也不会因为晚于分隔符而漏掉真条目（条目总是把编号写在标题里）。
func v2EntryEID(line string) string {
	loc := v2EntryBulletPattern.FindStringIndex(line)
	if loc == nil {
		return ""
	}
	head := line[loc[1]:]
	if i := strings.IndexAny(head, "：:—–"); i >= 0 {
		head = head[:i]
	}
	if m := v2StandaloneEIDPattern.FindStringSubmatch(head); m != nil {
		return m[1]
	}
	return ""
}

// v2CoverageSections 是登记文件认识的两种小节标题关键字。
const (
	v2SecProduct = "product"
	v2SecTest    = "test"
)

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

// v2DesignEIDSet 把 §3 白名单拆成集合。
func v2DesignEIDSet() map[string]bool {
	out := map[string]bool{}
	for _, id := range strings.Fields(v2DesignEIDs) {
		out[id] = true
	}
	return out
}

// v2CheckProducts 落实 R-B：登记的 `[R]/[Q]` 必须有产物 + 合格 mutation.log（R-E）。
func v2CheckProducts(t *testing.T, root string, reg v2Merged) {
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
			continue
		}
		if issues := v2MutationLogIssues(dir, id); len(issues) > 0 {
			missing = append(missing, id+"（mutation.log 缺 R-E 要素："+strings.Join(issues, "；")+"）")
		}
	}
	if len(missing) > 0 {
		t.Errorf("R-B 失败：以下 E-ID 证据不完整 —— %s\n"+
			"口径：每个登记项必须有 reports/v2/<E-ID>/ 目录 + 至少在 *.md/*.csv/metrics.json 之一个文件里出现该 E-ID + 非空 mutation.log；未覆盖时用 UNCOVERED.md（含「原因」与「重开条件」两段）替代产物。",
			strings.Join(missing, "、"))
	}
}

// v2CheckTestEvidence 校验 `[T]` 存量：目录存在 + 合格 mutation.log（R-E）。
func v2CheckTestEvidence(t *testing.T, root string, reg v2Merged) {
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
			continue
		}
		if issues := v2MutationLogIssues(dir, id); len(issues) > 0 {
			missing = append(missing, id+"（mutation.log 缺 R-E 要素："+strings.Join(issues, "；")+"）")
		}
	}
	if len(missing) > 0 {
		t.Errorf("`[T]` 存量证据不完整 —— %s\n口径：`[T]` 类的产物是 `go test -run` 自身，要求目录存在、mutation.log 非空且含 R-E 四要素。",
			strings.Join(missing, "、"))
	}
}

// v2CheckNoneDeclaration 落实 R-C，**按文件**判：none 只约束它所在的这一个文件。
func v2CheckNoneDeclaration(t *testing.T, reg v2Merged) {
	t.Helper()
	for _, issue := range v2NoneDeclarationIssues(reg) {
		t.Errorf("%s", issue)
	}
}

// v2NoneDeclarationIssues 是 R-C 的纯判定（与上报分开，便于 TestV2EvidenceNoneScope 自测规则本身）。
//
// 多个会话各写一份登记，A 会话「本文件无产物类验收」跟 B 会话有 `[R]` 证据毫不相干；
// 按全仓判会逼人把真实的 `[R]` 产物降级进 `[T]`（实例：E-V09-4），那才是假账。
func v2NoneDeclarationIssues(reg v2Merged) []string {
	var issues []string
	for _, decl := range reg.none {
		reason := decl.reason
		if reason == "" || (!strings.Contains(reason, "理由") && !strings.Contains(reason, "原因")) {
			issues = append(issues, "R-C 失败："+decl.file+
				" 声明 none 后必须写清原因 —— 用 `[R] none —— 本文件无产物类验收，原因：…` 这种显式形式，或另起一行 `理由：…`；当前为空或缺「理由/原因」标记")
		}
		if len(decl.products) > 0 {
			issues = append(issues, "R-C 失败："+decl.file+" 在同一个文件里既声明 none 又登记了 `[R]/[Q]` 条目 ["+
				strings.Join(decl.products, ",")+"] —— 单文件内二者互斥（不同文件之间互不影响）")
		}
	}
	return issues
}

// v2CheckOrphanDirs 落实 R-D：入库的 E-* 目录必须被某个登记文件认领。
func v2CheckOrphanDirs(t *testing.T, root string, reg v2Merged) {
	t.Helper()
	dirs, tracked := v2EVDirs(root)
	registered := map[string]bool{}
	for _, id := range append(append([]string{}, reg.products...), reg.tests...) {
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
	t.Errorf("R-D 失败：%s 里存在未登记的 E-* 证据目录 %v —— 不允许「有目录没登记」（否则删掉一行登记就能让门禁放过缺证据的条目）", source, orphans)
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
			if issues := v2UncoveredIssues(dir, id); len(issues) > 0 {
				notes = append(notes, strings.Join(issues, "；"))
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

// v2MutationLogIssues 落实 R-E：mutation.log 必须同时含四要素，缺哪条报哪条。
//
// 「只写一句声称通过」的破坏验证等于没有验证，所以四要素一条都不放宽：
// 改坏后的失败证据（非零 exit + FAIL/failing）、还原前后的两处 SHA256、
// 逐字节一致的声明、复绿的退出码。
//
// 未开工的条目走另一条出口：log 里没有任何改坏执行痕迹（无非零 exit、无 FAIL），
// 明确写「未执行」，且同目录 UNCOVERED.md 含「原因」与「重开条件」——空口一句
// 「未执行」不是免死金牌，没写清为什么与何时重开照样红；一旦出现改坏痕迹（声称做过），
// 四要素就一条都不能少。
func v2MutationLogIssues(dir, id string) []string {
	b, err := os.ReadFile(filepath.Join(dir, "mutation.log"))
	if err != nil {
		return []string{"mutation.log 不可读"}
	}
	log := string(b)

	var missing []string
	nonzero, zero := v2ExitCodes(log)
	if !nonzero {
		missing = append(missing, "改坏后的失败退出码（非零 exit）")
	}
	if !v2FailurePattern.MatchString(log) {
		missing = append(missing, "改坏后的失败证据（FAIL/failing/失败）")
	}
	if len(v2SHA256Pattern.FindAllString(log, -1)) < 2 || len(v2Hex64Pattern.FindAllString(log, -1)) < 2 {
		missing = append(missing, "还原前后的两处 SHA256")
	}
	if !v2IdenticalPattern.MatchString(log) {
		missing = append(missing, "逐字节一致的声明（byte-identical / 逐字节）")
	}
	if !zero {
		missing = append(missing, "复绿的退出码（exit 0）")
	}
	if len(missing) == 0 {
		return nil
	}

	// 只有「根本没跑过改坏」的条目才能走未覆盖出口：log 里一旦出现非零退出码或
	// 失败痕迹，就说明它声称做过破坏验证，此时四要素一条都不能少 —— 否则
	// 一份既写了「未执行」又写了一半记录的日志可以靠豁免混过去。
	claimsMutation := nonzero || v2FailurePattern.MatchString(log)
	if !claimsMutation && strings.Contains(log, "未执行") {
		issues := v2UncoveredIssues(dir, id)
		if len(issues) == 0 {
			return nil
		}
		return []string{"声明「未执行」但未覆盖留证不合格：" + strings.Join(issues, "；")}
	}
	return missing
}

// v2ExitCodes 读出 log 里所有 exit 码，返回是否出现过非零与零。
// 三种写法都认：`exit 1` / `exit code : 0` / `退出码：0`（含 `退出码：非 0`）。
func v2ExitCodes(log string) (nonzero, zero bool) {
	for _, m := range v2ExitCodePattern.FindAllStringSubmatch(log, -1) {
		if m[1] == "0" {
			zero = true
			continue
		}
		nonzero = true
	}
	for _, m := range v2ZhExitCodePattern.FindAllStringSubmatch(log, -1) {
		if m[1] == "0" {
			zero = true
			continue
		}
		nonzero = true
	}
	if v2ZhNonZeroPattern.MatchString(log) {
		nonzero = true
	}
	return nonzero, zero
}

// v2UncoveredIssues 校验 UNCOVERED.md 的存在与两段要素；空切片表示合格。
func v2UncoveredIssues(dir, id string) []string {
	b, err := os.ReadFile(filepath.Join(dir, "UNCOVERED.md"))
	if err != nil {
		return []string{"UNCOVERED.md 缺失"}
	}
	content := string(b)
	var issues []string
	if !strings.Contains(content, id) {
		issues = append(issues, "UNCOVERED.md 内未出现 "+id+" 字样")
	}
	if !strings.Contains(content, "原因") {
		issues = append(issues, "UNCOVERED.md 缺「原因」段")
	}
	if !strings.Contains(content, "重开条件") {
		issues = append(issues, "UNCOVERED.md 缺「重开条件」段")
	}
	return issues
}

// TestV2EvidenceNoneScope 钉住 R-C 的**文件级**范围（2026-12-01 订正）。
//
// 背景：规则原写「全仓不得同时有 `[R]/[Q]`」，W3 第一条 `[R]`（E-V17-2）落地时把 W1/W2
// 会话各自写下的「本批不含产物类」none 宣言一起判红 —— 等于让「后来有人交产物」反过来
// 惩罚早先如实的会话。订正后只查本文件内部互斥，跨文件互不牵连。
// 这里只测规则本身（纯函数 + 解析），端到端的注入验证留在 mutation.log。
func TestV2EvidenceNoneScope(t *testing.T) {
	t.Run("跨文件：A 文件 none、B 文件有 [R] 产物 ⇒ 不报", func(t *testing.T) {
		reg := v2Merged{
			products: []string{"E-V17-2"},
			none:     []v2NoneDecl{{file: "w1-00-evidence-gate.md", reason: "原因：本文件无产物类验收"}},
		}
		if issues := v2NoneDeclarationIssues(reg); len(issues) != 0 {
			t.Fatalf("跨文件的 none 不该报红，实际：%v", issues)
		}
	})

	t.Run("同文件：none 与 [R] 并存 ⇒ 必报", func(t *testing.T) {
		reg := v2Merged{
			products: []string{"E-V17-2"},
			none: []v2NoneDecl{{
				file:     "same-file.md",
				reason:   "原因：写了也不该算",
				products: []string{"E-V17-2"},
			}},
		}
		issues := v2NoneDeclarationIssues(reg)
		if len(issues) != 1 || !strings.Contains(issues[0], "互斥") {
			t.Fatalf("同文件并存必须报 1 条互斥，实际：%v", issues)
		}
	})

	t.Run("none 缺原因 ⇒ 必报", func(t *testing.T) {
		reg := v2Merged{none: []v2NoneDecl{{file: "no-reason.md"}}}
		issues := v2NoneDeclarationIssues(reg)
		if len(issues) != 1 || !strings.Contains(issues[0], "原因") {
			t.Fatalf("缺原因必须报红，实际：%v", issues)
		}
	})

	t.Run("显式 [R] none 行：解析出 none + 原因，且不算产物", func(t *testing.T) {
		products, _, none, reason := v2ParseCoverage("## [R]/[Q] 登记项\n\n[R] none —— 本文件无产物类验收，原因：本批全是单测\n")
		if !none || len(products) != 0 || !strings.Contains(reason, "单测") {
			t.Fatalf("显式 none 解析不对：none=%v products=%v reason=%q", none, products, reason)
		}
	})

	t.Run("none 之后的条目行仍按条目算（单文件矛盾抓得住）", func(t *testing.T) {
		products, _, none, _ := v2ParseCoverage("## [R]/[Q] 登记项\n\nnone\n\n- `E-V17-2` — 矛盾登记\n")
		if !none || len(products) != 1 || products[0] != "E-V17-2" {
			t.Fatalf("none 之后的条目没被识别：none=%v products=%v", none, products)
		}
	})
}

// TestV2EvidenceParserCounting 钉住 v2ParseCoverage 的**登记计数口径**（2026-12-01 修正）。
//
// 用纯字符串夹具，不落盘、不碰真实登记文件：真实 COVERAGE.d 是门禁自己的输入，
// 拿它当唯一证据等于让用例跟着文档走。正负两侧都要钉 ——
// 「负例变红」说明门禁仍在惩罚正确写法（正文里写证据路径被算成重复登记），
// 「正例变红」说明口径改宽之后真条目/重复登记被漏判，那是把门禁改坏了。
func TestV2EvidenceParserCounting(t *testing.T) {
	t.Run("正文里指向证据的路径不算登记", func(t *testing.T) {
		doc := "## [R]/[Q] 登记项\n\n" +
			"- `E-V36-1` — 熔断接管动作分级\n" +
			"\n" +
			"复开实测详见 `reports/v2/E-V36-1/mutation.log` 的「复开实测」节，对照 `docs/reports/E-V33-3.md`。\n"
		products, _, _, _ := v2ParseCoverage(doc)
		if got := strings.Join(products, ","); got != "E-V36-1" {
			t.Fatalf("正文里的证据路径被算成登记了：products=%v（旧口径会把 reports/v2/E-V36-1/… 数成第二次登记，让 R-F 假红）", products)
		}
	})

	t.Run("续行里的 E-ID 不算第二条登记", func(t *testing.T) {
		doc := "## [T] 单测证据\n\n- `E-V17-1` — 账本模型\n  续行写证据目录 `reports/v2/E-V17-1/`：破坏验证留痕\n  再续一行引用 `E-V17-1`\n"
		_, tests, _, _ := v2ParseCoverage(doc)
		if len(tests) != 1 || tests[0] != "E-V17-1" {
			t.Fatalf("续行被算成登记了：tests=%v", tests)
		}
	})

	t.Run("注释与代码块里的 E-ID 不算登记", func(t *testing.T) {
		doc := "## [R]/[Q] 登记项\n\n" +
			"<!-- 注释里写 E-V36-1 不算登记 -->\n\n" +
			"```\n- E-V36-1 — 代码块里的示例不算登记\n```\n"
		products, _, _, _ := v2ParseCoverage(doc)
		if len(products) != 0 {
			t.Fatalf("注释/代码块被算成登记了：products=%v", products)
		}
	})

	t.Run("none 理由里点名 E-ID 仍算理由", func(t *testing.T) {
		doc := "## [R]/[Q] 登记项\n\n[R] none —— 本批无产物类验收，原因：E-V31-2 / E-V32-3 的验收物就是 `go test -run` 自身\n"
		products, _, none, reason := v2ParseCoverage(doc)
		if !none || len(products) != 0 {
			t.Fatalf("none 的理由被算成登记了：none=%v products=%v", none, products)
		}
		if !strings.Contains(reason, "E-V31-2 / E-V32-3") {
			t.Fatalf("理由文本没保留（R-C 要靠它判有没有写原因）：%q", reason)
		}
	})

	t.Run("行首条目照常计（含 [R] 前缀与星号）", func(t *testing.T) {
		doc := "## [R]/[Q] 登记项\n\n- [R] `E-V36-1` — 带前缀的条目\n* E-V36-2 — 星号条目\n"
		products, _, _, _ := v2ParseCoverage(doc)
		if got := strings.Join(products, ","); got != "E-V36-1,E-V36-2" {
			t.Fatalf("行首条目漏计：products=%v", products)
		}
	})

	t.Run("同一文件两条真条目计两条并报 R-F", func(t *testing.T) {
		doc := "## [R]/[Q] 登记项\n\n- `E-V36-1` — 第一条\n- `E-V36-1` — 第二条\n"
		products, _, _, _ := v2ParseCoverage(doc)
		if len(products) != 2 {
			t.Fatalf("两条真条目漏计：products=%v", products)
		}
		_, issues := v2MergeIssues([]v2CoverageFile{{name: "dup.md", text: doc}})
		if len(issues) != 1 || !strings.Contains(issues[0], "同一个文件") {
			t.Fatalf("同文件重复必须报且只报一条 R-F，实际：%v", issues)
		}
	})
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
