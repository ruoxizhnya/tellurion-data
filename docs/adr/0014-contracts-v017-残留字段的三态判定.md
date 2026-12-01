# ADR-0014 · contracts v0.17.0 残留字段的三态判定（Weight / Dividend.PayDate / MarketRegime.Sentiment）

- 状态：已裁决（2026-12-01；**决策一已被 [ADR-0015](0015-成分权重拒收零与容忍边界.md) 推翻**，其余三条仍有效）
- 决策：本仓（数据面负责人）
- 关联：contracts `v0.17.0`（CONTRACTS-REQ-02、AD-7、AD-11）、ADR-0008 §决策三（零写者挂起）、ADR-0009（参考数据形状收口）、ADR-0013（数据源模块注册表）、`docs/db-schema.md` §7/§9、台账 `DATA-CONTRACTS-PIN-V017`

## 背景

升 contracts pin 到 `v0.17.0` 时，同批「把缺失与零值分开」的字段里有三个本仓没动：`market.IndexConstituent.Weight`（仍是 `float64`）、`market.Dividend.PayDate`（改成 `*time.Time` 但本仓没有代码引用）、`domain.MarketRegime.Sentiment`（同上）。「没动」不能当作结论——要么它们确实该按三态改，要么给出可核的判定与反例。本 ADR 逐字段裁决。

> **⚠ 决策一已被 [ADR-0015](0015-成分权重拒收零与容忍边界.md) 推翻（2026-12-01）**：写面不再把 `0` 静默折成 `NULL`，改为拒收（`ErrZeroIndexWeight`），容忍只留在 adapter（缺失 ⇒ `nil`）。下面决策一的正文保留为历史记录，**不要照它实现**；决策二/三/四仍然有效。

## 决策一（已被 ADR-0015 推翻，仅存档）：`IndexConstituent.Weight` **不指针化**（本仓语义上 0 与缺失是同一件事）

**事实（可核）**：

1. contracts 对该字段的注释是 `weight in index (if available from index_weight API)` —— 契约自己承认「可用性」是有条件的一维，但没有规定 0 是否合法观测。
2. 本仓写面对 0 的处理：`internal/store/reference_write.go` 的 `nullIfZeroFloat` 把 `0` 写成 SQL `NULL`。
3. 本仓读面的处理：`internal/store/reference.go` 用 `COALESCE(weight, 0)` 把 `NULL` 读成 `0`。
4. 同步层取权重规则：`internal/sync/index_history.go` 只在 `row.Weight != 0` 时覆盖，用例 `TestDeriveIndexConstituentIntervals_KeepsLatestNonZeroWeight` 的名字就是「零观测不得抹掉上期权重」。
5. `docs/db-schema.md` §「index_constituents」把该列定义为「该区间内最后一次……观测的源端原值；源端为空 ⇒ `NULL`」。

2 与 3 合起来是本仓的既有口径：**0 与 NULL 都表示「当期没有可靠权重观测」**，读写两端对称。

**判定**：既然本仓把 `0` 定义为「不是观测」，就不存在「0 作为合法观测」的第三态。此时把类型指针化只会得到一个**永远拿不到 `&0`** 的假三态（没有任何一层会写出 0），属于「为了形式统一而改」。真正需要区分的是**源端「字段缺失」与「源端拿 0 当占位」**——那是 adapter（`internal/transport`）的归一化职责，不是领域类型的职责；让领域类型去承载源端怪癖，反而会把怪癖扩散到所有消费方。

**反例（让它成立的唯一情形）**：出现一个**能证明「0 是真实观测」**的源（例如某指数公开披露某成分权重恰为 `0.0000%`），**且**本仓出现按权重加权的消费。今天两条都不成立：v2 设计里没有「按成分权重加权」的落点（票池只用成分名单）；等权指数由 `N` 算，退出由 `out_date` 表达，不需要 `weight=0` 这个信号。

**重开条件（三条同时满足才另立单）**：① 出现能证明 0 是观测的源；② 出现按成分权重做加权计算的消费方；③ **三处一起改** —— contracts 类型（`*float64`）、同步取权重规则（`row.Weight != 0` 的跳过逻辑）、读写面（`nullIfZeroFloat` 与 `COALESCE(weight, 0)`）。**只改类型一律拒收**：守卫用例 `TestIndexConstituentWeightZeroMeansUnknown` 会红，并指向本条。

> 上面这段是当时的判定，**已被 ADR-0015 作废**（该守卫用例已删除，替换为 `TestIndexConstituentWeightZeroIsRejected`；写面 `nullIfZeroFloat` 也已删除）。保留原文只为记录「当时为什么这么想」。

**已知代价（接受）**：读面把「权重未知」呈现为 `0`。任何做半衰/加权的消费方必须按本仓口径把 `0` 读成「未知」而非「归零」；这条代价与 `market_cap` 的 AD-7 不同——后者 0 是合法观测，前者 0 已被本仓定义为无观测。

## 决策二：`Dividend.PayDate` —— 本仓真的不消费，不是「本该消费没人接」

**事实（可核）**：

1. `grep -rn "Dividend" internal/ --include=*.go` 只命中四处非消费点：`internal/httpapi/policy.go`（`legacyREV17` 里待迁移的 `POST /sync/dividends`）、`internal/schema/market.go`（DDL）、`internal/catalog/*`（数据集条目）、`internal/schema/visible_at.go`（`visible_at` 三集合清单）。**没有任何读/写代码**。
2. `market.dividends` 的写者是 core（`tellurion:pkg/storage/cache.go:280` `SaveDividendBatch`，见 `docs/db-schema.md` §7），本仓角色是「补写者」且实际未接。
3. 台账 `DATA-DIVIDENDS · dividends 零写者` 为 `⏸`（重开 = 分红/送转的消费方出现）；ADR-0008 决策三同样挂起；`docs/db-schema.md` §9 逐行标注 `⏸ 无消费者、无 connector`。
4. `POST /sync/dividends` 只出现在 `legacyREV17`（「权限表有、路由表无」的待迁移条目），不在 `routes()`，因此也无法触发任何写路径。

**「本该消费但没人接」会长什么样**（用于区分）：路由在 `routes()`、策略在 `servedPolicy`、传输层有 dividends 窄口、写面有 `UpsertDividends`，只是没接上同步腿。本仓四条以上全部不成立 ⇒ 不是漏接。

**判定**：`PayDate` 指针化对本仓**零影响**（DDL 里 `pay_date DATE` 本就可空）；不改代码、不补单、不动 DDL。重开条件沿用 `DATA-DIVIDENDS`：出现复权因子或回测现金流的消费方时，新立单补「传输窄口 + 写面 + 读面」，届时 `PayDate` 直接按 `*time.Time` 写入（NULL = 未公告付息日）。

## 决策三：`MarketRegime.Sentiment` —— 不属于本仓的限界上下文

**事实（可核）**：`grep -in "regime"` 全仓只命中台账里描述本条的那一行；没有代码、没有表、没有路由、没有任务、没有挂起单。v2 设计里 regime 是 analytics/core 的派生信号（V-15 / V-42 系列落 analytics），本仓的职责是行情与参考数据的采集与读面（ADR-0013、`docs/dataflow.md`）。

**判定**：不是「本该消费没人接」，而是**按限界上下文不归本仓**。若将来 regime 需要落库（例如给回测提供 regime 标签），那是一条**新的数据面需求**：需要单独立单定义来源（哪个计算方产出）、可见性（`visible_at` 归哪一集）、读面与保留期——不能因为契约里有这个字段就倒推本仓该存它。

## 决策四（顺带）：`BacktestResult.MaxDrawdownDate`

同批指针化字段，本仓零引用（回测结果属 core）。同上：不改、不补单；若将来本仓要做回测结果归档，再立单定义可见性与读面。

## 结论汇总

| 字段 | 判定 | 依据 | 动作 |
|---|---|---|---|
| `IndexConstituent.Weight` | ~~**不必改**（0 ≡ 无观测，非三态字段）~~ **已被 ADR-0015 推翻** | 原依据（写面 `nullIfZeroFloat`、读面 `COALESCE(weight,0)`、取权重规则三处一致）本身是「三处巧合」，不是领域语义 | 见 ADR-0015：写面拒收 `&0`、adapter 缺失 ⇒ `nil`、守卫 `TestIndexConstituentWeightZeroIsRejected` |
| `Dividend.PayDate` | **本仓不消费**（已裁决挂起） | 零读/写代码；写者归 core；`DATA-DIVIDENDS` ⏸ + ADR-0008 决策三 + db-schema §9 | 不改；重开沿用 `DATA-DIVIDENDS` |
| `MarketRegime.Sentiment` | **非本仓概念** | 全仓零引用；regime 派生归 analytics/core | 不改；若需落库另立单 |
| `BacktestResult.MaxDrawdownDate` | **非本仓产物** | 回测结果归 core | 不改 |
