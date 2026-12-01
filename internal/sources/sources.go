// Package sources 是**数据源模块的登记处**（ADR-0013）。
//
// 新增一个数据源 = 新包（实现 `ingest.DataSourceAdapter` 并在自己的
// `Register()` 里调 `ingest.RegisterModule`）+ 在本文件加一行；再用
// `DATA_SOURCES` / `DATA_SOURCE_<NAME>_<KEY>` 挂载。`internal/ingest` 的
// 兜底链、闸门、ETL、去重、写面，以及 `cmd/dataservice` 的装配都不需要改。
//
// 为什么要有这一层而不是在 `cmd/dataservice` 里逐个 import：装配入口只
// 认这个函数，加模块时改的是「模块清单」这一个文件，而不是进程装配逻辑。
package sources

import (
	"tellurion-data/internal/sources/altfeed"
	"tellurion-data/internal/sources/mockfeed"
)

// Register 登记本进程可挂载的全部外部数据源模块。
//
// 登记 ≠ 启用：模块是否出网由它自己的配置决定，是否在链里排在前面由
// `DATA_SOURCES` 决定。登记失败（重名 / 模块本身坏）必须让启动失败。
func Register() error {
	if err := mockfeed.Register(); err != nil {
		return err
	}
	// altfeed 是「形状不同」的第二个合成源（ADR-0016 验收夹具），默认关闸。
	return altfeed.Register()
}
