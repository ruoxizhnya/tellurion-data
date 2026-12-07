package store

// universe_specs.go 是 `market.universe_specs` 的登记/读回 port
// （V3 M0 `UniverseSpec` owner；设计 `v3-0-m0-implementation-design.md` §4.2）。
//
// 纪律：
//   - **只插不改**：没有 UPDATE/DELETE 方法，登记即冻结，修订只能新版本；
//   - 同 `(universe_id, version)` 异内容 ⇒ `universe.ErrImmutable`；
//     同 `content_hash` 异身份 ⇒ `universe.ErrHashConflict`；
//   - 同身份同 hash 的重复提交 = 幂等 no-op（返回 inserted=false）；
//   - 读回把 canonical 原样交给调用方，不做任何「按最新版本补齐」。
//
// 本文件不 import contracts：canonical/hash 的校验在 `internal/universe`，
// store 只负责把一行不可变地放进去 / 取出来。

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"tellurion-data/internal/universe"
)

// UniverseSpecStore 是 UniverseSpec 的 PG 登记面。
type UniverseSpecStore struct {
	db     WriteDB
	q      Querier
	prefix string
}

// NewUniverseSpecStore 构造登记面。db 必须支持写事务；q 用于读回。
func NewUniverseSpecStore(db WriteDB, q Querier, opts Options) (*UniverseSpecStore, error) {
	if db == nil {
		return nil, fmt.Errorf("store: nil universe spec write db")
	}
	if q == nil {
		return nil, fmt.Errorf("store: nil universe spec querier")
	}
	prefix := strings.TrimSpace(opts.MarketSchema)
	if prefix == "" {
		prefix = "public"
	}
	if strings.Contains(prefix, ".") {
		return nil, fmt.Errorf("store: market schema %q must not contain a dot", prefix)
	}
	return &UniverseSpecStore{db: db, q: q, prefix: prefix}, nil
}

// table 返回带 schema 前缀的表名（与 `Store.table` 同口径）。
func (s *UniverseSpecStore) table(name string) string { return s.prefix + "." + name }

// Register 不可变登记一条 UniverseSpec，返回是否真正插入。
//
// 返回 (false, nil) 仅表示「同身份同 hash 已存在」的幂等命中；其它冲突
// （同身份异内容 / 同 hash 异身份）都是错误，不覆盖、不改写。
func (s *UniverseSpecStore) Register(ctx context.Context, rec universe.Record) (bool, error) {
	// 先做契约级完整性校验：store 不信任调用方「已经校验过」。
	if _, err := universe.ValidateRecord(rec); err != nil {
		return false, err
	}

	insertSQL := `INSERT INTO ` + s.table("universe_specs") + `
		(universe_id, version, content_hash, canonical, registration_mode, evidence_eligibility, pit_assertion, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
		ON CONFLICT DO NOTHING`
	selectIdentitySQL := `SELECT content_hash FROM ` + s.table("universe_specs") + `
		WHERE universe_id = $1 AND version = $2`
	selectHashSQL := `SELECT universe_id, version FROM ` + s.table("universe_specs") + `
		WHERE content_hash = $1`

	tx, err := s.db.BeginTx(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, insertSQL,
		rec.UniverseID, rec.Version, rec.ContentHash, rec.Canonical,
		rec.RegistrationMode, rec.EvidenceEligibility, rec.PITAssertion)
	if err != nil {
		return false, fmt.Errorf("store: insert universe spec %s/%s: %w", rec.UniverseID, rec.Version, err)
	}
	if tag.RowsAffected() == 1 {
		if err := tx.Commit(ctx); err != nil {
			return false, err
		}
		return true, nil
	}

	// ON CONFLICT 未插入：要么幂等命中，要么撞上唯一键。逐条诊断，不猜。
	var existingHash string
	err = tx.QueryRow(ctx, selectIdentitySQL, rec.UniverseID, rec.Version).Scan(&existingHash)
	switch {
	case err == nil:
		if existingHash == rec.ContentHash {
			return false, nil // 幂等命中：保留首次登记与首次 created_at
		}
		return false, fmt.Errorf("%w: %s/%s already registered as %s, refused %s",
			universe.ErrImmutable, rec.UniverseID, rec.Version, existingHash, rec.ContentHash)
	case errors.Is(err, pgx.ErrNoRows):
		var existingID, existingVersion string
		hashErr := tx.QueryRow(ctx, selectHashSQL, rec.ContentHash).Scan(&existingID, &existingVersion)
		switch {
		case hashErr == nil:
			return false, fmt.Errorf("%w: %s belongs to %s/%s, refused %s/%s",
				universe.ErrHashConflict, rec.ContentHash, existingID, existingVersion, rec.UniverseID, rec.Version)
		case errors.Is(hashErr, pgx.ErrNoRows):
			return false, fmt.Errorf("store: universe spec insert conflicted but no conflicting row is readable (id=%s version=%s hash=%s)",
				rec.UniverseID, rec.Version, rec.ContentHash)
		default:
			return false, classifyDependency(hashErr)
		}
	default:
		return false, classifyDependency(err)
	}
}

// Get 按 (universe_id, version) 读回一条登记；不存在 ⇒ universe.ErrNotFound。
//
// 不提供「按 hash 模糊查」或「取最新版本」：引用必须显式给 id+version，
// 设计 §3.4 禁止隐式解析。
func (s *UniverseSpecStore) Get(ctx context.Context, universeID, version string) (universe.Record, error) {
	sql := `SELECT universe_id, version, content_hash, canonical,
			registration_mode, evidence_eligibility, pit_assertion, created_at
		FROM ` + s.table("universe_specs") + `
		WHERE universe_id = $1 AND version = $2`
	rows, err := s.q.Query(ctx, sql, universeID, version)
	if err != nil {
		return universe.Record{}, classifyDependency(err)
	}
	defer rows.Close()

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return universe.Record{}, classifyDependency(err)
		}
		return universe.Record{}, fmt.Errorf("%w: %s/%s", universe.ErrNotFound, universeID, version)
	}
	var rec universe.Record
	if err := rows.Scan(&rec.UniverseID, &rec.Version, &rec.ContentHash, &rec.Canonical,
		&rec.RegistrationMode, &rec.EvidenceEligibility, &rec.PITAssertion, &rec.CreatedAt); err != nil {
		return universe.Record{}, fmt.Errorf("store: scan universe spec: %w", err)
	}
	// 主键保证至多一行；多出来就是库被破坏，不能当成「读到了」。
	if rows.Next() {
		return universe.Record{}, fmt.Errorf("store: multiple universe specs for %s/%s", universeID, version)
	}
	if err := rows.Err(); err != nil {
		return universe.Record{}, classifyDependency(err)
	}
	return rec, nil
}
