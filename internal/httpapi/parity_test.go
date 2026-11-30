package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/serving"
)

// DATA-V2-DATASET-HASH-PARITY（data 腿，路线 B）：core 从 `/datasets/resolve`
// 的 `metadata` 里取 `adjustment_basis` 与 `calendar_hash` 填进身份。
//
// 本仓要证明的不是「两处各算一遍碰巧相等」，而是：**回显的就是真正进
// `Dataset.Digest` / `dataset_snapshot_hash` 的那两个值**——口径由本仓唯一
// 产出，core 只搬运。三条断言对应三个失效模式：
//  1. `adjustment_basis` 被本仓追加锚点后缀（core 的历史口径 `qfq+unpinned`）；
//  2. `calendar_hash` 是另算一份（例如拿窗口日历 vs 取数日历各算一次）；
//  3. 六分量任意一项被改写后 hash 不再相等（逐字节对拍本体）。
func TestDatasetHashParity_ResolveEchoIsIdentityInput(t *testing.T) {
	for _, adjustment := range []string{"qfq", "hfq", "none"} {
		t.Run(adjustment, func(t *testing.T) {
			srv := newServer(newTestAggregator(t, []string{"600519.SH"}))
			rec := httptest.NewRecorder()
			query := strings.Replace(resolveQuery, "adjustment=qfq", "adjustment="+adjustment, 1)
			srv.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, query, nil))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

			var dataSide struct {
				Hash     string           `json:"dataset_hash"`
				Metadata serving.Metadata `json:"metadata"`
			}
			require.NoError(t, jsonUnmarshal(rec.Body.Bytes(), &dataSide))
			echo := dataSide.Metadata

			from := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
			to := time.Date(2026, 1, 9, 0, 0, 0, 0, time.UTC)
			calendar, err := fakeCalendar{}.TradingDays(context.Background(), from, to)
			require.NoError(t, err)

			// ① 裸口径：逐字节等于请求值，不带 `+unpinned` / `+snapshot@…` 之类后缀。
			require.Equal(t, adjustment, echo.AdjustmentBasis,
				"adjustment_basis 必须是裸口径（路线 B 的唯一真相在本仓），实为 %q", echo.AdjustmentBasis)
			require.NotContains(t, echo.AdjustmentBasis, "+", "锚点摘要不进 dataset 身份")

			// ② 日历：回显的 hash 必须由真正参与哈希的那份日历算出（同源，不另算）。
			require.Equal(t, contracts.CalendarHash(calendar), echo.CalendarHash,
				"calendar_hash 必须与真正进 hash 的日历同源：echo=%s actual=%s",
				echo.CalendarHash, contracts.CalendarHash(calendar))

			// ③ core 的构造方式：六分量全部取自 resolve 回显，日历用 data 回显的 hash
			//    所对应的同一份轴；算出的 hash 必须与 data 回的逐字节相等。
			core := contracts.DatasetSnapshotInput{
				Universe:        echo.Universe,
				Window:          contracts.DateRange{Start: echo.WindowStart, End: echo.WindowEnd},
				Frequency:       echo.Frequency,
				DataVersion:     echo.DataVersion,
				Calendar:        calendar,
				AdjustmentBasis: echo.AdjustmentBasis,
			}
			coreHash := core.Hash()
			require.Equal(t, dataSide.Hash, coreHash,
				"dataset_snapshot_hash 必须逐字节相等\n%s", identityDiff(core, dataSide.Hash))

			// ④ 可复现的强判据：换掉任意一个回显分量，hash 必变（防止「两侧都错且错得一样」）。
			shifted := core
			shifted.AdjustmentBasis = echo.AdjustmentBasis + "x"
			require.NotEqual(t, coreHash, shifted.Hash(), "identity 必须对 adjustment_basis 敏感")
			shifted = core
			shifted.Calendar = calendar[1:]
			require.NotEqual(t, coreHash, shifted.Hash(), "identity 必须对交易日轴敏感")
		})
	}
}

// 同一数据集连续两次 run（core 每次传新的 `as_of=now`）必须都成功且身份不变：
// `as_of` 是求值坐标、不进身份（DATA-V2-SNAPSHOT-ASOF-NOT-IDENTITY）。
// 这条是 2026-11-30 真栈联跑暴露的 500（`snapshot_mismatch`）的回归判据。
func TestResolve_ConsecutiveRunsWithNewAsOfBothSucceed(t *testing.T) {
	srv := newServer(newTestAggregator(t, []string{"600519.SH"}))

	first := httptest.NewRecorder()
	srv.Routes().ServeHTTP(first, httptest.NewRequest(http.MethodGet, resolveQuery, nil))
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())

	later := strings.Replace(resolveQuery, "as_of=2026-01-10T00:00:00Z", "as_of=2026-01-10T06:30:00Z", 1)
	second := httptest.NewRecorder()
	srv.Routes().ServeHTTP(second, httptest.NewRequest(http.MethodGet, later, nil))
	require.Equal(t, http.StatusOK, second.Code, "as_of 推进不是身份变化，第二次 resolve 不许 500：%s", second.Body.String())

	var a, b struct {
		Hash     string           `json:"dataset_hash"`
		Metadata serving.Metadata `json:"metadata"`
	}
	require.NoError(t, jsonUnmarshal(first.Body.Bytes(), &a))
	require.NoError(t, jsonUnmarshal(second.Body.Bytes(), &b))
	require.Equal(t, a.Hash, b.Hash, "内容未变 ⇒ dataset_snapshot_hash 不变")
	require.True(t, b.Metadata.AsOf.Equal(a.Metadata.AsOf),
		"快照 as_of 记录首次物化坐标，仍可追溯")
}

// identityDiff 输出 core 侧六分量与两侧 hash，破坏验证时用于指出漂移分量。
func identityDiff(core contracts.DatasetSnapshotInput, dataHash string) string {
	return fmt.Sprintf("data_hash=%s\ncore_hash=%s\ncomponents: %s", dataHash, core.Hash(), components(core))
}

func components(in contracts.DatasetSnapshotInput) string {
	return fmt.Sprintf("universe_hash=%s window_start=%s window_end=%s frequency=%s data_version=%q calendar_hash=%s adjustment_basis=%q",
		contracts.UniverseHash(in.Universe),
		in.Window.Start.UTC().Format(time.RFC3339Nano),
		in.Window.End.UTC().Format(time.RFC3339Nano),
		in.Frequency,
		in.DataVersion,
		contracts.CalendarHash(in.Calendar),
		in.AdjustmentBasis,
	)
}
