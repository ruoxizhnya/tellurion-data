package catalog

// 数据分层（V-05.P2，`I-V05.P2`）：P0 价量/交易状态 → P1 财务/估值 →
// P2 宏观/情绪 → P3 外盘/衍生品 → P4 另类。
//
// 分层回答的是「这一类数据凭什么占用采集与维护预算」：分层的排序依据是
// 边际贡献，不是清单顺序（vision §V-05「按边际贡献排序，不按清单顺序铺开」）。
// 本文件在 `I-V05.P1` 只落**形状**（类型 + 合法值），规则（默认值、生产准入、
// 非法值拒绝）在 `I-V05.P2` 补齐 —— 两步分开是为了让目录矩阵可以先独立验收。
type Tier string

const (
	// TierP0 是价量与交易状态（日线/分钟线/快照/日历），生产必备。
	TierP0 Tier = "P0"
	// TierP1 是财务与估值（财报/每日估值/分红/成分）。
	TierP1 Tier = "P1"
	// TierP2 是宏观与情绪（宏观序列/板块/龙虎榜/公告新闻热搜）。
	TierP2 Tier = "P2"
	// TierP3 是外盘与衍生品（境外日线/汇率/美债/期权/可转债/国债期货）。
	TierP3 Tier = "P3"
	// TierP4 是另类（治理名单等边际贡献未证的数据）。
	TierP4 Tier = "P4"
)

// knownTiers 是分层从高到低的登记顺序（渲染与校验共用，保证可复现）。
var knownTiers = []Tier{TierP0, TierP1, TierP2, TierP3, TierP4}

// KnownTiers 返回分层清单（拷贝，从 P0 到 P4）。
func KnownTiers() []Tier { return append([]Tier(nil), knownTiers...) }

// Valid 判定分层是否合法（空值与 P5 一类都非法）。
func (t Tier) Valid() bool {
	for _, k := range knownTiers {
		if t == k {
			return true
		}
	}
	return false
}
