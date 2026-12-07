package schema

// ResearchStatements 返回 M0 研究协议登记面所需的 DDL（data owner：UniverseSpec）。
//
// 只建一张表：`market.universe_specs` 是 UniverseSpec 的**不可变版本账**。
// 设计口径见 `tellurion-docs:docs/design/v3-0-m0-implementation-design.md` §4.2：
//
//   - 主键 `(universe_id, version)`：同一身份可有多版本，旧版本永久可读；
//   - `content_hash` 唯一：同一内容不得挂到两个身份上（拒绝「同字节、两名字」）；
//   - `canonical TEXT` 存契约产出的规范字节，是本表唯一的内容真源；派生列
//     （registration_mode / evidence_eligibility / pit_assertion）落库只是为了
//     让「研究用途、非 PIT」在 SQL 层直接可见，读面仍以 canonical 重算为准；
//   - **没有 updated_at，没有 UPDATE 语义**：登记即冻结，修订只能新版本。
//
// `pit_assertion` 的 CHECK 把 M0 的诚实口径钉在库层：显式名单不得冒充历史
// Universe PIT 合格，能入库的只有 `not_asserted`。
func ResearchStatements() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS market.universe_specs (
			universe_id          VARCHAR(64) NOT NULL,
			version              VARCHAR(16) NOT NULL,
			content_hash         VARCHAR(64) NOT NULL,
			canonical            TEXT NOT NULL,
			registration_mode    VARCHAR(32) NOT NULL,
			evidence_eligibility VARCHAR(32) NOT NULL,
			pit_assertion        VARCHAR(32) NOT NULL,
			created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			CONSTRAINT pk_universe_specs PRIMARY KEY (universe_id, version),
			CONSTRAINT uq_universe_specs_content_hash UNIQUE (content_hash),
			CONSTRAINT ck_universe_specs_hash CHECK (content_hash ~ '^[0-9a-f]{64}$'),
			CONSTRAINT ck_universe_specs_registration CHECK (registration_mode = 'retrospective_replay'),
			CONSTRAINT ck_universe_specs_eligibility CHECK (evidence_eligibility = 'research_only'),
			CONSTRAINT ck_universe_specs_pit CHECK (pit_assertion = 'not_asserted')
		)`,
	}
}
