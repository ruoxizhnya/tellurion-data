package schema

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestContractModel 是 `I-V16.P1` / `E-V16-2` 的判据
// （`go test ./internal/schema -run TestContractModel -v`）。
//
// 三条腿与 ADR-050 §3 的可证伪验收一一对应：
//   - 四类型可构造且必填字段校验生效（缺必填即拒绝）；
//   - 同 ID 不同语义迁移返回错误（§D3 四条冲突各一例）；
//   - `MarketStatements()` 两次调用逐字节相同，且包含新表/新列。
func TestContractModel(t *testing.T) {
	t.Run("four types construct with required fields only", func(t *testing.T) {
		model := goldenModel()
		require.NoError(t, model.Validate())
	})

	t.Run("missing required field is refused field by field", func(t *testing.T) {
		cases := []struct {
			name  string
			model ContractModel
			field string
		}{
			{"instrument", ContractModel{Instruments: []Instrument{{Symbol: "600000.SH", Name: "浦发银行",
				Exchange: "SSE", AssetClass: AssetClassEquity, Currency: "CNY", Status: InstrumentActive}}}, "instrument.instrument_id"},
			{"contract", ContractModel{Contracts: []Contract{{InstrumentID: "SSE:600000", ContractType: ContractTypeOption,
				Multiplier: 10000, Currency: "CNY", MaturityDate: day(2026, 12, 31)}}}, "contract.contract_id"},
			{"term_structure", ContractModel{TermStructures: []TermStructure{{CurveID: "treasury_cn_ytm",
				InstrumentID: "SSE:600000", AsOf: day(2026, 1, 2), Tenor: "3M", ValueKind: ValueKindYield}}}, "term_structure.source"},
			{"clause_state", ContractModel{ClauseStates: []ClauseState{{ClauseType: ClauseConversion,
				State: ClausePhaseAnnounced, AsOf: day(2026, 1, 2), Version: 1}}}, "clause_state.contract_id"},
		}
		for _, c := range cases {
			err := c.model.Validate()
			require.Error(t, err, "%s：缺必填必须拒收", c.name)
			assert.ErrorIs(t, err, ErrMissingRequiredField, "%s", c.name)
			assert.Contains(t, err.Error(), c.field, "%s：错误必须点名字段", c.name)
		}
	})

	t.Run("field vocabularies are fail-closed", func(t *testing.T) {
		badTenor := goldenModel()
		badTenor.TermStructures[0].Tenor = "3m"
		assert.ErrorIs(t, badTenor.Validate(), ErrInvalidFieldValue, "tenor 词表外取值必须拒收（R3）")

		badExpiry := goldenModel()
		badExpiry.TermStructures[0].Tenor = "expiry:2026-02-30"
		assert.ErrorIs(t, badExpiry.Validate(), ErrInvalidFieldValue, "expiry 必须是可解析日期")

		badContractID := goldenModel()
		badContractID.Contracts[0].ContractID = "10006000"
		assert.ErrorIs(t, badContractID.Validate(), ErrInvalidFieldValue, "contract_id 必须带交易所前缀（R2）")

		badMultiplier := goldenModel()
		badMultiplier.Contracts[0].Multiplier = 0
		assert.ErrorIs(t, badMultiplier.Validate(), ErrInvalidFieldValue, "乘数必须 > 0")

		badCurrency := goldenModel()
		badCurrency.Instruments[0].Currency = "JPY"
		assert.ErrorIs(t, badCurrency.Validate(), ErrInvalidFieldValue, "币种必须在 ADR-050 允许集合内")

		optionOnly := goldenModel()
		optionOnly.Contracts[0].ContractType = ContractTypeConvertibleBond
		optionOnly.Contracts[0].Strike = floatPtr(12.5)
		assert.ErrorIs(t, optionOnly.Validate(), ErrInvalidFieldValue, "strike/exercise_style 仅期权（ADR-050 §D2）")

		noEvidence := goldenModel()
		noEvidence.ClauseStates[0].State = ClausePhaseTriggered
		noEvidence.ClauseStates[0].EvidenceRef = ""
		err := noEvidence.Validate()
		assert.ErrorIs(t, err, ErrMissingRequiredField)
		assert.Contains(t, err.Error(), "evidence_ref", "触发及之后必须带证据（R4）")
	})

	t.Run("same id different semantics refuses migration", func(t *testing.T) {
		existing := goldenModel()

		cases := []struct {
			name   string
			mutate func(*ContractModel)
			want   string
		}{
			{"instrument asset_class", func(m *ContractModel) {
				m.Instruments[0].AssetClass = AssetClassETF
			}, "asset_class"},
			{"contract multiplier", func(m *ContractModel) {
				m.Contracts[0].Multiplier = 100
			}, "multiplier"},
			{"term_structure value", func(m *ContractModel) {
				m.TermStructures[0].Value = floatPtr(9.99)
			}, "term_structure"},
			{"clause_state at same as_of", func(m *ContractModel) {
				m.ClauseStates[0].State = ClausePhasePending
			}, "clause_state"},
		}
		for _, c := range cases {
			incoming := goldenModel()
			c.mutate(&incoming)
			err := CheckMigration(existing, incoming)
			require.Error(t, err, "%s：同 ID 不同语义必须拒绝迁移", c.name)
			assert.ErrorIs(t, err, ErrModelConflict, "%s", c.name)
			assert.Contains(t, err.Error(), c.want, "%s：错误必须点名冲突维度", c.name)
		}

		// 同 ID 同语义是幂等重放，不是冲突（否则每次重跑都会炸）。
		assert.NoError(t, CheckMigration(existing, goldenModel()))
	})

	t.Run("clause version must advance along the five-state path", func(t *testing.T) {
		existing := goldenModel()

		next := goldenModel()
		next.ClauseStates = []ClauseState{{
			ContractID: "SSE:110001", ClauseType: ClauseConversion,
			State: ClausePhaseExercised, AsOf: day(2026, 3, 2), Version: 2, EvidenceRef: "ann-0002",
		}}
		err := CheckMigration(existing, next)
		require.Error(t, err, "announced → exercised 不是允许的迁移路径（R4）")
		assert.ErrorIs(t, err, ErrInvalidFieldValue)

		legal := goldenModel()
		legal.ClauseStates = []ClauseState{{
			ContractID: "SSE:110001", ClauseType: ClauseConversion,
			State: ClausePhaseTriggered, AsOf: day(2026, 3, 2), Version: 2, EvidenceRef: "ann-0002",
		}}
		assert.NoError(t, CheckMigration(existing, legal), "announced → triggered 必须放行")
	})

	t.Run("market statements contain the new shape and are byte stable", func(t *testing.T) {
		first := strings.Join(MarketStatements(), "\n")
		second := strings.Join(MarketStatements(), "\n")
		require.Equal(t, first, second, "MarketStatements() 两次调用必须逐字节相同")

		for _, want := range []string{
			"CREATE TABLE IF NOT EXISTS market.contracts",
			"CREATE TABLE IF NOT EXISTS market.term_structure_points",
			"CREATE TABLE IF NOT EXISTS market.clause_states",
			"ALTER TABLE IF EXISTS market.stocks ADD COLUMN IF NOT EXISTS asset_class",
			"ALTER TABLE IF EXISTS market.stocks ADD COLUMN IF NOT EXISTS currency",
			"ALTER TABLE IF EXISTS market.stocks ADD COLUMN IF NOT EXISTS board",
			"ALTER TABLE IF EXISTS market.stocks ADD COLUMN IF NOT EXISTS lot_size",
		} {
			assert.Contains(t, first, want, "MarketStatements() 缺：%s", want)
		}

		for _, table := range []string{"market.contracts", "market.term_structure_points", "market.clause_states"} {
			assert.Contains(t, TableNames(), table, "TableNames() 必须登记 %s", table)
		}
	})
}

// goldenModel 是四类型的合法样本：改成用的最小行集，避免每处用例重复拼装。
func goldenModel() ContractModel {
	return ContractModel{
		Instruments: []Instrument{{
			InstrumentID: "SSE:600000", Symbol: "600000.SH", Name: "浦发银行",
			Exchange: "SSE", AssetClass: AssetClassEquity, Currency: "CNY",
			Status: InstrumentActive, Board: "main", LotSize: intPtr(100),
		}},
		Contracts: []Contract{{
			ContractID: "SSE:10006000", InstrumentID: "SSE:600000",
			ContractType: ContractTypeOption, Multiplier: 10000, Currency: "CNY",
			MaturityDate: day(2026, 12, 23), Strike: floatPtr(12.5), ExerciseStyle: "european",
		}},
		TermStructures: []TermStructure{{
			CurveID: "treasury_cn_ytm", InstrumentID: "SSE:600000", AsOf: day(2026, 1, 2),
			Tenor: "3M", Value: floatPtr(1.85), ValueKind: ValueKindYield, Source: "tushare",
		}},
		ClauseStates: []ClauseState{{
			ContractID: "SSE:110001", ClauseType: ClauseConversion,
			State: ClausePhaseAnnounced, AsOf: day(2026, 1, 2), Version: 1, EvidenceRef: "ann-0001",
		}},
	}
}

func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func floatPtr(v float64) *float64 { return &v }

func intPtr(v int) *int { return &v }
