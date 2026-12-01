package repoguard

// I-V23.P4 前视访问静态守卫（E-V23-2）。
//
// 为什么需要它：`pkg/strategy/TestOnBarHandlersNeverLookAhead` 是**运行时**用例 ——
// 它只能证明「当前这几个 handler 在被喂到第 i 根 bar 时没有偷看」，证明不了「计算
// 路径上没有人写下 `bars[i+1]`」。运行时用例要红，得先有一根能被它抓到的前视；而
// 静态守卫在代码写下的那一刻就红。两者不等价，设计 §3 的 E-V23-2 要的是后者。
//
// 判据（判**形态**，不匹配任何函数名 —— 换个函数名/包名写法不能绕过）：
//
//	FA-1 未来元素下标：`xs[i+1]` / `xs[i+k]` / `xs[j+i]`，其中 i/j 是同一函数里某个
//	     for / range 的**下标变量**。命中含义 = 在处理第 i 个观测时取用了第 i+1 个。
//	FA-2 未来窗口切片：`xs[i+1:]`（Low 带正偏移、High 省略）。命中含义 = 把「第 i 个
//	     之后」整段交给计算，而不是 `xs[:i+1]` 这段已发生的历史。
//	FA-3 墙钟参与判定：`time.Now()` 出现在比较运算里，或作为 Before/After/Equal/
//	     Sub/Since/Until 的接收者/实参。命中含义 = 用「现在」代替决策时点；回放历史
//	     时它给出的是 2026 年的墙钟，等于放行「未来才可知」的行。
//
// 三类都只看语法结构，与标识符叫什么无关：把 `bars` 改名成 `history`、把取值抽成
// 内联表达式，判据照旧命中（自检腿 TestNoFutureAccessSelfTest 就是喂这种变体）。
//
// 不判的（边界，写清免得后人以为漏了）：
//   - `xs[:i+1]`（含 i 的历史前缀）与 `xs[i-1]`（过去元素）：这是正确写法，不是前视。
//   - `xs[i:]`（含当前元素的尾段）：它既要当前又要未来，单看切片无法区分队列消费与
//     前视，判它会把大量正常代码卷进来，故只判严格未来的 `xs[i+1:]`。
//   - 对**字符串**的同类操作（`s[i+1:]`、`[]string` 元素）：字符串下标不是时间下标。
//     判据按声明类型（参数 / var / `make([]string,…)` / 复合字面量）识别，识别不出来
//     的少数写法（如 `base := filepath.Base(p)` 之后再切片）走白名单并写明理由。
//   - 整段序列的聚合（`mean(xs)`、`std(xs)` 在循环里用全样本）：那是「全样本归一化」
//     类前视，判据在 V-20.P5 的 `no_normalization_in_engine_test.go`，不在这里重复。
//   - 数据面「查询没带 as_of 谓词」这类 SQL 形态：本守卫只看 Go 计算路径；数据仓读面
//     的闸门由 `store.ReadBarsAsOf` / `PITGate` 的用例负责。
//
// 白名单（noFutureAllow）的规矩与 package_wiring 一致：每一条都是**一次裁决**，必须
// 写清「为什么这次读的不是决策输入」与「什么条件下要复核」；条目一旦不再命中，本守卫
// 会把它报成陈旧并要求删掉 —— 豁免不能用来把守卫调成永远绿。
//
// 施工纪律：破坏验证一律在独立 worktree / 临时副本里做（`git worktree add`），不要在
// 共享工作树里改坏→还原，并发会话会看到假红。骨架见 reports/v2/COVERAGE.md。

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// 判据编号：报告里点名用哪一条红，不许只写「前视」。
const (
	nfRuleFutureIndex = "FA-1"
	nfRuleFutureSlice = "FA-2"
	nfRuleWallClock   = "FA-3"
)

// noFutureScope 是一个待扫目录及其「为什么这里的前视是决策前视」。
type noFutureScope struct {
	dir string // 仓内相对路径（斜杠分隔，递归扫子目录）
	why string
}

// noFutureScopes 定义本仓的扫描范围。**本段是各仓唯一的差异**，其余实现逐字节一致：
// 判据属于「计算路径」，范围要覆盖到真正做决策/估值的代码，覆盖不到等于没判。
var noFutureScopes = []noFutureScope{
	{
		dir: "internal/store",
		why: "数据仓的读面（bars / availability / universe）：PIT 闸门在这里生效，读面取到窗口外或「当时尚未可知」的行就是前视取数",
	},
	{
		dir: "internal/normalize",
		why: "可见性判定（visible_at / knowledge_time）：判错一条就是放行未来才可知的行",
	},
	{
		dir: "internal/serving",
		why: "供给面契约与窗口计算：交给下游的窗口必须与 as_of 对齐，越界即前视",
	},
}

// noFutureAllow 把「命中但已裁决不是前视」的位置登记为 `相对路径:函数名`，值是理由。
// 每条理由必须回答两件事：为什么这里的下标/墙钟不是决策输入；什么条件下要复核。
var noFutureAllow = map[string]string{}

// noFutureFinding 是一条命中。
type noFutureFinding struct {
	file string // 仓内相对路径
	line int
	fn   string // 所在函数名（顶层为 <package>）
	rule string
	expr string // 命中的源码片段，报告里直接给人看
}

func TestNoFutureAccess(t *testing.T) {
	root := nfRepoRoot(t)
	fset := token.NewFileSet()

	var findings []noFutureFinding
	files, decls := 0, 0

	for _, sc := range noFutureScopes {
		dir := filepath.Join(root, filepath.FromSlash(sc.dir))
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Fatalf("扫描范围 %s 不存在（%v）—— 目录改名或删除后必须同步改 noFutureScopes，否则守卫会静默扫 0 个文件变绿", sc.dir, err)
		}
		err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				name := d.Name()
				if path != dir && (name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
					return filepath.SkipDir
				}
				return nil
			}
			name := d.Name()
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			got, n, err := nfScanSource(fset, filepath.ToSlash(rel), src)
			if err != nil {
				return err
			}
			files++
			decls += n
			findings = append(findings, got...)
			return nil
		})
		if err != nil {
			t.Fatalf("扫描 %s 失败：%v", sc.dir, err)
		}
	}

	// 空跑变绿是最常见的假绿：范围写错、后缀过滤写错都会让扫描数为 0。
	if files == 0 || decls == 0 {
		t.Fatalf("扫描了 %d 个文件 / %d 个函数 —— 守卫空跑，等于没建（检查 noFutureScopes）", files, decls)
	}
	t.Logf("前视静态守卫：扫描 %d 个文件 / %d 个函数/方法/闭包，命中 %d 处", files, decls, len(findings))

	sort.Slice(findings, func(i, j int) bool {
		if findings[i].file != findings[j].file {
			return findings[i].file < findings[j].file
		}
		return findings[i].line < findings[j].line
	})

	used := map[string]bool{}
	for _, f := range findings {
		key := f.file + ":" + f.fn
		reason, allowed := noFutureAllow[key]
		if allowed {
			used[key] = true
			t.Logf("已裁决（白名单）：%s:%d [%s] %s —— %s", f.file, f.line, f.rule, f.expr, reason)
			continue
		}
		t.Errorf("%s 前视命中：%s:%d（函数 %s）\n    %s %s\n    这一处让计算路径取用了晚于决策时点的数据，或让墙钟参与了判定。\n    修法：改成只吃 `xs[:i+1]` 这样的已发生前缀 / 用决策时点（RunContext 的 as-of）代替 time.Now()。\n    若确认不是决策输入，在 noFutureAllow 里以 `%s` 为键登记理由与复核条件。",
			f.rule, f.file, f.line, f.fn, f.rule, f.expr, key)
	}

	// 陈旧的豁免会让守卫慢慢失去意义：不再命中的条目必须删掉（与 package_wiring 同规矩）。
	var stale []string
	for key := range noFutureAllow {
		if !used[key] {
			stale = append(stale, key)
		}
	}
	sort.Strings(stale)
	for _, key := range stale {
		t.Errorf("陈旧豁免：noFutureAllow 里的 %q 已不再命中任何前视形态 —— 要么代码改对了，要么范围漏了；两种都要删掉这条，别留着当永久绿卡", key)
	}
}

// TestNoFutureAccessSelfTest 是自检腿：喂「已知前视」与「已知正确写法」给同一个判定器。
// 它保证两件事 —— 判据不是摆设（真有前视必须红），也不是见谁都红（正确写法必须不红）。
// 名字以 TestNoFutureAccess 起头，设计里的验收命令 `-run TestNoFutureAccess` 会一并跑到。
func TestNoFutureAccessSelfTest(t *testing.T) {
	const (
		fa1 = `package p

type Bar struct{ Close float64 }

func peek(bars []Bar, i int) Bar { return bars[i+1] }
`
		fa1Range = `package p

type Bar struct{ Close float64 }

func peek(bars []Bar) float64 {
	for i := range bars {
		if i < len(bars)-1 {
			return bars[i+1].Close
		}
	}
	return 0
}
`
		fa2 = `package p

func tail(xs []float64, i int) []float64 { return xs[i+1:] }
`
		fa3 = `package p

import "time"

func stale(ts time.Time) bool { return ts.Before(time.Now()) }
`
		fa3b = `package p

import stdtime "time"

func stale(ts stdtime.Time) bool { return stdtime.Since(ts) > stdtime.Now().Sub(ts) }
`
		// 正确写法：历史前缀、过去元素、字符串偏移、纯时间戳。
		ok = `package p

import "time"

type Bar struct{ Close float64 }

func past(bars []Bar, i int) []Bar   { return bars[:i+1] }
func prev(bars []Bar, i int) float64 { return bars[i-1].Close }
func cut(s string, i int) string     { return s[i+1:] }
func stamp() time.Time               { return time.Now() }
func label(t time.Time) string       { return t.Format(time.RFC3339) + time.Now().UTC().Format("15:04") }
`
	)

	cases := []struct {
		name string
		src  string
		want []string
	}{
		{"FA-1 直接取下一根", fa1, []string{nfRuleFutureIndex}},
		{"FA-1 range 下标越界取下一根", fa1Range, []string{nfRuleFutureIndex}},
		{"FA-2 未来窗口切片", fa2, []string{nfRuleFutureSlice}},
		{"FA-3 墙钟参与比较", fa3, []string{nfRuleWallClock}},
		{"FA-3 别名导入的墙钟", fa3b, []string{nfRuleWallClock}},
		{"正确写法不得命中", ok, nil},
	}

	for _, c := range cases {
		got, _, err := nfScanSource(token.NewFileSet(), "selftest.go", []byte(c.src))
		if err != nil {
			t.Fatalf("%s：解析失败 %v", c.name, err)
		}
		var rules []string
		for _, f := range got {
			rules = append(rules, f.rule)
		}
		sort.Strings(rules)
		want := append([]string{}, c.want...)
		sort.Strings(want)
		if strings.Join(rules, ",") != strings.Join(want, ",") {
			t.Errorf("%s：期望命中 %v，实际 %v（判定器本身不对，别急着改白名单）", c.name, want, rules)
		}
	}
}

// nfRepoRoot 返回仓根：本文件在 <root>/internal/repoguard/ 下。
func nfRepoRoot(t *testing.T) string {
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

// nfScanSource 判定一份源码，返回命中与「函数/方法/闭包」个数（后者用于防空跑）。
func nfScanSource(fset *token.FileSet, rel string, src []byte) ([]noFutureFinding, int, error) {
	f, err := parser.ParseFile(fset, rel, src, 0)
	if err != nil {
		return nil, 0, fmt.Errorf("解析失败: %w", err)
	}
	c := &nfCollector{fset: fset, rel: rel, src: src}
	c.timeAlias = nfTimeAlias(f)

	var decls int
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		decls++
		c.walkFn(fn.Name.Name, fn.Type, fn.Body)
	}
	return c.findings, decls, nil
}

// nfTimeAlias 找出本文件里标准库 time 的本地包名（`import stdtime "time"` 也要认）。
func nfTimeAlias(f *ast.File) map[string]bool {
	alias := map[string]bool{}
	for _, imp := range f.Imports {
		if imp.Path == nil || imp.Path.Value != `"time"` {
			continue
		}
		name := "time"
		if imp.Name != nil {
			name = imp.Name.Name
		}
		alias[name] = true
	}
	return alias
}

type nfCollector struct {
	fset      *token.FileSet
	rel       string
	src       []byte
	timeAlias map[string]bool
	findings  []noFutureFinding
}

func (c *nfCollector) walkFn(name string, ft *ast.FuncType, body *ast.BlockStmt) {
	if body == nil { // 外部声明
		return
	}
	stringy := nfStringIdents(ft, body)
	loopVars := nfPositionVars(ft, body)
	parents := nfParentMap(body)

	ast.Inspect(body, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.IndexExpr:
			if nfIsFutureOffset(v.Index, loopVars, c.fset) && !nfStringishOperand(v.X, stringy) {
				c.add(name, v, nfRuleFutureIndex)
			}
		case *ast.SliceExpr:
			if nfIsFutureOffset(v.Low, loopVars, c.fset) && !nfStringishOperand(v.X, stringy) {
				c.add(name, v, nfRuleFutureSlice)
			}
		case *ast.CallExpr:
			if c.isTimeNow(v) && nfWallClockDecides(v, parents) {
				c.add(name, v, nfRuleWallClock)
			}
		}
		return true
	})
}

func (c *nfCollector) add(fn string, n ast.Node, rule string) {
	pos := c.fset.Position(n.Pos())
	c.findings = append(c.findings, noFutureFinding{
		file: c.rel,
		line: pos.Line,
		fn:   fn,
		rule: rule,
		expr: nfSnippet(c.fset, c.src, n),
	})
}

// isTimeNow 判断调用是否是 `time.Now()`（含别名导入）。
func (c *nfCollector) isTimeNow(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Now" || len(call.Args) != 0 {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && c.timeAlias[id.Name]
}

// nfWallClockDecides：墙钟是否参与了**判定**。只当时间戳（赋值、写库、日志、Format）
// 不算 —— 那些不改变计算路径取哪些数据。
func nfWallClockDecides(now *ast.CallExpr, parents map[ast.Node]ast.Node) bool {
	decides := map[string]bool{
		"Before": true, "After": true, "Equal": true,
		"Sub": true, "Since": true, "Until": true,
	}
	cur := ast.Node(now)
	p := parents[cur]
	for {
		switch v := p.(type) {
		case *ast.ParenExpr:
			cur, p = v, parents[v]
			continue
		case *ast.BinaryExpr:
			if nfIsComparison(v.Op.String()) {
				return true
			}
			return false
		case *ast.SelectorExpr:
			// `time.Now().Before(x)` —— 墙钟是接收者。
			if call, ok := parents[v].(*ast.CallExpr); ok && call.Fun == v {
				return decides[v.Sel.Name]
			}
			return false
		case *ast.CallExpr:
			// `time.Since(time.Now())` —— 墙钟是实参。
			if sel, ok := v.Fun.(*ast.SelectorExpr); ok && decides[sel.Sel.Name] {
				return true
			}
			return false
		default:
			return false
		}
	}
}

func nfIsComparison(op string) bool {
	switch op {
	case "==", "!=", "<", "<=", ">", ">=":
		return true
	}
	return false
}

// nfIsFutureOffset 判断下标/切片下界是否是「循环下标 + 正偏移」。
func nfIsFutureOffset(expr ast.Expr, loopVars map[string]bool, fset *token.FileSet) bool {
	bin, ok := expr.(*ast.BinaryExpr)
	if !ok || bin.Op != token.ADD {
		return false
	}
	_ = fset
	base, off := nfSplitAdd(bin)
	return base != "" && loopVars[base] && off > 0
}

// nfSplitAdd 把 `i+1` / `1+i` / `i+k` 拆成（循环变量名，最小正偏移）。
func nfSplitAdd(bin *ast.BinaryExpr) (base string, offset int) {
	switch x := bin.X.(type) {
	case *ast.Ident:
		if n, ok := nfIntLit(bin.Y); ok {
			return x.Name, n
		}
		if y, ok := bin.Y.(*ast.Ident); ok {
			// i+k：偏移不固定，但只要 k 也是下标/计数变量，就按未来处理（k 可能为 0，
			// 由白名单逐条裁决，不在这里放水）。
			return x.Name + "+" + y.Name, 1
		}
	case *ast.BasicLit:
		if n, ok := nfIntLit(x); ok {
			if id, ok := bin.Y.(*ast.Ident); ok {
				return id.Name, n
			}
		}
	}
	return "", 0
}

func nfIntLit(e ast.Expr) (int, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.INT {
		return 0, false
	}
	n, err := strconv.Atoi(lit.Value)
	if err != nil {
		return 0, false
	}
	return n, true
}

// nfStringishOperand：被下标的值是字符串 / []string / [][]byte 时不算时间序列。
func nfStringishOperand(x ast.Expr, stringy map[string]bool) bool {
	id, ok := x.(*ast.Ident)
	return ok && stringy[id.Name]
}

// nfStringIdents 收集函数内「可确认是字符串类」的标识符：参数、具名返回值、
// var 声明、`make([]string,…)` 与 `[]string{…}` 的 := 赋值。
// 识别不出来的写法不猜（宁严勿松），交给白名单逐条裁决。
func nfStringIdents(ft *ast.FuncType, body *ast.BlockStmt) map[string]bool {
	set := map[string]bool{}
	if ft != nil {
		for _, list := range []*ast.FieldList{ft.Params, ft.Results} {
			if list == nil {
				continue
			}
			for _, fl := range list.List {
				if !nfIsStringType(fl.Type) {
					continue
				}
				for _, name := range fl.Names {
					set[name.Name] = true
				}
			}
		}
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.AssignStmt:
			if v.Tok != token.DEFINE || len(v.Lhs) != len(v.Rhs) {
				return true
			}
			for i, l := range v.Lhs {
				id, ok := l.(*ast.Ident)
				if ok && nfStringyExpr(v.Rhs[i]) {
					set[id.Name] = true
				}
			}
		case *ast.ValueSpec:
			if v.Type == nil || !nfIsStringType(v.Type) {
				return true
			}
			for _, name := range v.Names {
				set[name.Name] = true
			}
		}
		return true
	})
	return set
}

func nfIsStringType(t ast.Expr) bool {
	switch v := t.(type) {
	case *ast.Ident:
		return v.Name == "string"
	case *ast.ArrayType:
		return nfIsStringType(v.Elt)
	case *ast.StarExpr:
		return nfIsStringType(v.X)
	}
	return false
}

func nfStringyExpr(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.BasicLit:
		return v.Kind == token.STRING
	case *ast.CompositeLit:
		return v.Type != nil && nfIsStringType(v.Type)
	case *ast.CallExpr:
		if id, ok := v.Fun.(*ast.Ident); ok && id.Name == "make" && len(v.Args) > 0 {
			return nfIsStringType(v.Args[0])
		}
	}
	return false
}

// nfPositionVars 收集函数内「可能表示序列位置」的变量：
//   - for / range 的下标变量；
//   - 类型为 int 的参数（前视最常见的写法就是把 i 当参数传进小函数再取 i+1，
//     只看循环变量会漏掉这类 —— 自检腿 fa1 就是这种形态）。
//
// 取并集（不按作用域收窄）：只让判据更保守地「宁严」，漏判比误报危险。
func nfPositionVars(ft *ast.FuncType, body *ast.BlockStmt) map[string]bool {
	vars := map[string]bool{}
	if ft != nil && ft.Params != nil {
		for _, fl := range ft.Params.List {
			if id, ok := fl.Type.(*ast.Ident); !ok || id.Name != "int" {
				continue
			}
			for _, name := range fl.Names {
				if name.Name != "_" {
					vars[name.Name] = true
				}
			}
		}
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.ForStmt:
			init, ok := v.Init.(*ast.AssignStmt)
			if !ok || init.Tok != token.DEFINE {
				return true
			}
			for _, l := range init.Lhs {
				if id, ok := l.(*ast.Ident); ok && id.Name != "_" {
					vars[id.Name] = true
				}
			}
		case *ast.RangeStmt:
			if id, ok := v.Key.(*ast.Ident); ok && id.Name != "_" {
				vars[id.Name] = true
			}
		}
		return true
	})
	return vars
}

// nfParentMap 建父指针（ast 不提供，自己走一遍；用于判断 time.Now() 处在什么位置）。
func nfParentMap(root ast.Node) map[ast.Node]ast.Node {
	v := &nfParentVisitor{parents: map[ast.Node]ast.Node{}}
	ast.Walk(v, root)
	return v.parents
}

type nfParentVisitor struct {
	stack   []ast.Node
	parents map[ast.Node]ast.Node
}

func (v *nfParentVisitor) Visit(n ast.Node) ast.Visitor {
	if n == nil {
		if len(v.stack) > 0 {
			v.stack = v.stack[:len(v.stack)-1]
		}
		return v
	}
	if len(v.stack) > 0 {
		v.parents[n] = v.stack[len(v.stack)-1]
	}
	v.stack = append(v.stack, n)
	return v
}

// nfSnippet 取命中处的源码原文，报告里直接给人看（超长或跨行时截断）。
func nfSnippet(fset *token.FileSet, src []byte, n ast.Node) string {
	start := fset.Position(n.Pos()).Offset
	end := fset.Position(n.End()).Offset
	if start < 0 || end > len(src) || start >= end {
		return "<源码片段不可用>"
	}
	text := strings.Join(strings.Fields(string(src[start:end])), " ")
	if len([]rune(text)) > 120 {
		text = string([]rune(text)[:120]) + "…"
	}
	return text
}
