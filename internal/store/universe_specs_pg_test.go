package store_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	research "github.com/ruoxizhnya/tellurion-contracts/research"

	"tellurion-data/internal/store"
	"tellurion-data/internal/universe"
)

// fixture50Parse 读取 50 票夹具并交给 contracts 的严格解析。
func fixture50Parse(t *testing.T) universe.CanonicalSpec {
	t.Helper()
	raw, err := os.ReadFile("../universe/testdata/universe_50.json")
	require.NoError(t, err)
	cs, err := universe.Parse(raw)
	require.NoError(t, err)
	return cs
}

// openFreshPool 打开一个独立连接池（模拟「另一个进程」读同一个库）。
func openFreshPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	require.NotEmpty(t, dsn, "DATABASE_URL 必须由 pgPool 前置检查")
	pool, err := pgxpool.New(context.Background(), dsn)
	require.NoError(t, err)
	require.NoError(t, pool.Ping(context.Background()))
	t.Cleanup(pool.Close)
	return pool
}

// mutatedFixture 返回一份改过单票原因、并重算 content_hash 的合法 spec。
func mutatedFixture(t *testing.T, mutation func(*research.UniverseSpec)) universe.CanonicalSpec {
	t.Helper()
	raw, err := os.ReadFile("../universe/testdata/universe_50.json")
	require.NoError(t, err)
	var spec research.UniverseSpec
	require.NoError(t, json.Unmarshal(raw, &spec))
	mutation(&spec)
	hash, err := spec.Hash()
	require.NoError(t, err)
	spec.ContentHash = hash
	mutated, err := json.Marshal(spec)
	require.NoError(t, err)
	cs, err := universe.Parse(mutated)
	require.NoError(t, err)
	return cs
}

// TestUniverseSpecStore_PG_RestartRead 是「PG 迁移 + 重启后可读」的判据：
// 登记 → 用独立连接池重新读出同一 canonical/hash（进程内对象全部丢弃）。
func TestUniverseSpecStore_PG_RestartRead(t *testing.T) {
	pool := pgPool(t)
	scratch := scratchSchema(t, pool)
	opts := store.Options{MarketSchema: scratch}
	cs := fixture50Parse(t)

	writer, err := store.NewUniverseSpecStore(store.PoolWriteDB(pool), store.PoolQuerier(pool), opts)
	require.NoError(t, err)
	rec := universe.NewRecord(cs)

	created, err := writer.Register(context.Background(), rec)
	require.NoError(t, err)
	assert.True(t, created, "首次登记必须真正插入")

	// 同一连接池读回：canonical/hash/列必须逐项一致。
	stored, err := writer.Get(context.Background(), rec.UniverseID, rec.Version)
	require.NoError(t, err)
	assert.Equal(t, cs.Canonical, stored.Canonical)
	assert.Equal(t, cs.Hash, stored.ContentHash)
	back, err := universe.ValidateRecord(stored)
	require.NoError(t, err)
	assert.Equal(t, cs.Hash, back.Hash)

	// 「重启」：新连接池 + 新 store 对象，不共享任何内存状态。
	fresh := openFreshPool(t)
	freshStore, err := store.NewUniverseSpecStore(store.PoolWriteDB(fresh), store.PoolQuerier(fresh), opts)
	require.NoError(t, err)
	restarted, err := freshStore.Get(context.Background(), rec.UniverseID, rec.Version)
	require.NoError(t, err, "PG 重启后必须还能按 (id, version) 读回")
	assert.Equal(t, cs.Canonical, restarted.Canonical)
	assert.Equal(t, cs.Hash, restarted.ContentHash)
	_, err = universe.ValidateRecord(restarted)
	require.NoError(t, err)
}

// TestUniverseSpecStore_PG_Immutable 是破坏验证：同身份换内容必须拒，
// 旧版本永久可读；重试/改内容不得覆盖已登记行。
func TestUniverseSpecStore_PG_Immutable(t *testing.T) {
	pool := pgPool(t)
	scratch := scratchSchema(t, pool)
	opts := store.Options{MarketSchema: scratch}
	wr, err := store.NewUniverseSpecStore(store.PoolWriteDB(pool), store.PoolQuerier(pool), opts)
	require.NoError(t, err)
	ctx := context.Background()

	cs := fixture50Parse(t)
	rec := universe.NewRecord(cs)
	created, err := wr.Register(ctx, rec)
	require.NoError(t, err)
	require.True(t, created)

	// 幂等：同身份同 hash ⇒ false, nil，且不改写首次 created_at。
	idem, err := wr.Register(ctx, rec)
	require.NoError(t, err)
	assert.False(t, idem)

	// 同身份异内容（合法重算 hash）⇒ ErrImmutable。
	mutated := mutatedFixture(t, func(spec *research.UniverseSpec) {
		spec.Members[0].InclusionReason = "changed after registration"
	})
	assert.Equal(t, rec.UniverseID, mutated.Spec.UniverseID)
	assert.NotEqual(t, rec.ContentHash, mutated.Hash)
	_, err = wr.Register(ctx, universe.NewRecord(mutated))
	require.ErrorIs(t, err, universe.ErrImmutable)

	// 原版本仍可读且内容未变。
	stored, err := wr.Get(ctx, rec.UniverseID, rec.Version)
	require.NoError(t, err)
	assert.Equal(t, rec.Canonical, stored.Canonical)
	assert.Equal(t, rec.ContentHash, stored.ContentHash)
}

// TestUniverseSpecStore_PG_HashConflict：同 content_hash 已挂到另一身份 ⇒ 409。
//
// 合法登记不可能产生这种行（hash 含 universe_id），所以直接 SQL 造一行，
// 模拟「手工/外部写入把登记账写坏」；登记面必须发现并拒，而不是静默幂等。
func TestUniverseSpecStore_PG_HashConflict(t *testing.T) {
	pool := pgPool(t)
	scratch := scratchSchema(t, pool)
	opts := store.Options{MarketSchema: scratch}
	wr, err := store.NewUniverseSpecStore(store.PoolWriteDB(pool), store.PoolQuerier(pool), opts)
	require.NoError(t, err)
	ctx := context.Background()
	cs := fixture50Parse(t)

	_, err = pool.Exec(ctx, `INSERT INTO `+scratch+`.universe_specs
		(universe_id, version, content_hash, canonical, registration_mode, evidence_eligibility, pit_assertion)
		VALUES ('evil-universe', 'v1', $1, $2, 'retrospective_replay', 'research_only', 'not_asserted')`,
		cs.Hash, cs.Canonical)
	require.NoError(t, err, "构造前提：库里已有一行占用该 hash")

	_, err = wr.Register(ctx, universe.NewRecord(cs))
	require.ErrorIs(t, err, universe.ErrHashConflict)
}

// TestUniverseSpecStore_PG_ChecksRejectFakePIT：库层 CHECK 拒绝把显式名单
// 写成 PIT 合格 / 预注册 / 可晋级；即使有人绕过 Go 侧直接 INSERT 也不行。
func TestUniverseSpecStore_PG_ChecksRejectFakePIT(t *testing.T) {
	pool := pgPool(t)
	scratch := scratchSchema(t, pool)
	ctx := context.Background()
	cs := fixture50Parse(t)

	for name, sql := range map[string]string{
		"pit_asserted": `INSERT INTO ` + scratch + `.universe_specs
			(universe_id, version, content_hash, canonical, registration_mode, evidence_eligibility, pit_assertion)
			VALUES ('fake-pit', 'v1', repeat('a', 64), '{}', 'retrospective_replay', 'research_only', 'pit_certified')`,
		"prospective": `INSERT INTO ` + scratch + `.universe_specs
			(universe_id, version, content_hash, canonical, registration_mode, evidence_eligibility, pit_assertion)
			VALUES ('fake-prospective', 'v1', repeat('b', 64), '{}', 'prospective_registration', 'research_only', 'not_asserted')`,
		"champion": `INSERT INTO ` + scratch + `.universe_specs
			(universe_id, version, content_hash, canonical, registration_mode, evidence_eligibility, pit_assertion)
			VALUES ('fake-champion', 'v1', repeat('c', 64), '{}', 'retrospective_replay', 'champion_eligible', 'not_asserted')`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := pool.Exec(ctx, sql)
			require.Error(t, err, "库层 CHECK 必须拒绝伪造声明")
		})
	}

	// 正向对照：同一形状的诚实行能插入（证明上面的红是 CHECK 而非别的原因）。
	_, err := pool.Exec(ctx, `INSERT INTO `+scratch+`.universe_specs
		(universe_id, version, content_hash, canonical, registration_mode, evidence_eligibility, pit_assertion)
		VALUES ('honest-universe', 'v1', $1, $2, 'retrospective_replay', 'research_only', 'not_asserted')`,
		cs.Hash, cs.Canonical)
	require.NoError(t, err)
}
