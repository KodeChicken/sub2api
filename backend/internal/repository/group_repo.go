package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/group"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"

	entsql "entgo.io/ent/dialect/sql"
)

type sqlExecutor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

type sqlTxBeginner interface {
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
}

type groupRepository struct {
	client *dbent.Client
	sql    sqlExecutor
}

// lockLiveGroups makes account-group inserts participate in the same row-lock
// protocol as guarded group deletion. FOR SHARE conflicts with the deleter's
// FOR UPDATE lock, and READ COMMITTED rechecks deleted_at after any wait.
func lockLiveGroups(ctx context.Context, exec sqlExecutor, groupIDs []int64) error {
	if len(groupIDs) == 0 {
		return nil
	}
	unique := make(map[int64]struct{}, len(groupIDs))
	for _, id := range groupIDs {
		unique[id] = struct{}{}
	}
	rows, err := exec.QueryContext(ctx, `/* account_group_live_group_lock */
		SELECT id FROM groups
		WHERE id = ANY($1) AND deleted_at IS NULL
		ORDER BY id
		FOR SHARE`, pq.Array(groupIDs))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	locked := 0
	for rows.Next() {
		locked++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if locked != len(unique) {
		return service.ErrGroupNotFound
	}
	return nil
}

func NewGroupRepository(client *dbent.Client, sqlDB *sql.DB) service.GroupRepository {
	return newGroupRepositoryWithSQL(client, sqlDB)
}

// NewAdminGroupRepository exposes the atomic group-duplication capability as
// an explicit dependency of the admin service.
func NewAdminGroupRepository(client *dbent.Client, sqlDB *sql.DB) service.AdminGroupRepository {
	return newGroupRepositoryWithSQL(client, sqlDB)
}

func newGroupRepositoryWithSQL(client *dbent.Client, sqlq sqlExecutor) *groupRepository {
	return &groupRepository{client: client, sql: sqlq}
}

// SetTemporaryDispatch atomically installs one batch overlay. A live overlay
// cannot be silently replaced by a concurrent administrator operation.
func (r *groupRepository) SetTemporaryDispatch(ctx context.Context, groupIDs []int64, accountID int64, dispatchID string, startedAt, expiresAt time.Time) error {
	if len(groupIDs) == 0 {
		return errors.New("group ids are empty")
	}
	rows, err := r.sql.QueryContext(ctx, `
		WITH requested AS (
			SELECT DISTINCT unnest($5::bigint[]) AS id
		), eligible AS (
			SELECT g.id
			FROM groups g
			JOIN requested r ON r.id = g.id
			WHERE g.deleted_at IS NULL
			  AND (g.temporary_dispatch_account_id IS NULL
			       OR g.temporary_dispatch_expires_at IS NULL
			       OR g.temporary_dispatch_expires_at <= $3)
			FOR UPDATE
		), updated AS (
			UPDATE groups g
			SET temporary_dispatch_account_id = $1,
			    temporary_dispatch_account_ids = jsonb_build_array($1::bigint),
			    temporary_dispatch_account_deadlines = jsonb_build_object($1::text, $4),
			    temporary_dispatch_id = $2,
			    temporary_dispatch_started_at = $3,
			    temporary_dispatch_expires_at = $4,
			    temporary_dispatch_mode = 'time',
			    updated_at = NOW()
			FROM eligible e
			WHERE g.id = e.id
			  AND (SELECT COUNT(*) FROM eligible) = (SELECT COUNT(*) FROM requested)
			RETURNING g.id
		)
		SELECT COUNT(*) FROM updated
	`, accountID, dispatchID, startedAt, expiresAt, pq.Array(groupIDs))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var count int64
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return errors.New("temporary dispatch update returned no result")
	}
	if err := rows.Scan(&count); err != nil {
		return err
	}
	if count != int64(len(groupIDs)) {
		return service.ErrTemporaryDispatchConflict
	}
	return nil
}

// ClearTemporaryDispatch removes overlays without touching account_groups.
func (r *groupRepository) ClearTemporaryDispatch(ctx context.Context, groupIDs []int64) error {
	if len(groupIDs) == 0 {
		return nil
	}
	_, err := r.sql.ExecContext(ctx, `
		UPDATE groups
		SET temporary_dispatch_account_id = NULL,
		    temporary_dispatch_account_ids = '[]'::jsonb,
		    temporary_dispatch_account_deadlines = '{}'::jsonb,
		    temporary_dispatch_id = NULL,
		    temporary_dispatch_started_at = NULL,
		    temporary_dispatch_expires_at = NULL,
		    temporary_dispatch_mode = NULL,
		    temporary_dispatch_usage_metric = NULL,
		    temporary_dispatch_quota_window = NULL,
		    temporary_dispatch_baseline_percent = NULL,
		    temporary_dispatch_target_percent = NULL,
		    temporary_dispatch_current_percent = NULL,
		    temporary_dispatch_quota_reset_at = NULL,
		    updated_at = NOW()
		WHERE id = ANY($1) AND deleted_at IS NULL
	`, pq.Array(groupIDs))
	return err
}

// CreateTemporaryDispatch atomically creates the active task and installs all
// group overlays. If any requested group is missing or still has a live
// overlay, neither the task nor a partial batch is persisted.
func (r *groupRepository) CreateTemporaryDispatch(ctx context.Context, spec service.TemporaryDispatchCreateSpec) error {
	members := append([]service.TemporaryDispatchAccountSpec(nil), spec.Accounts...)
	if len(members) == 0 {
		members = []service.TemporaryDispatchAccountSpec{{
			AccountID: spec.AccountID, Position: 0, UsageMetric: spec.UsageMetric, QuotaWindow: spec.QuotaWindow,
			BaselinePercent: spec.BaselinePercent, TargetPercent: spec.TargetPercent,
			CurrentPercent: spec.CurrentPercent, QuotaResetAt: spec.QuotaResetAt,
			ExpiresAt: spec.ExpiresAt,
		}}
	}
	membersJSON, err := json.Marshal(members)
	if err != nil {
		return fmt.Errorf("marshal temporary dispatch accounts: %w", err)
	}
	accountIDs := make([]int64, 0, len(members))
	for _, member := range members {
		accountIDs = append(accountIDs, member.AccountID)
	}
	accountIDsJSON, err := json.Marshal(accountIDs)
	if err != nil {
		return fmt.Errorf("marshal temporary dispatch account ids: %w", err)
	}
	deadlines := make(map[string]time.Time, len(members))
	for _, member := range members {
		deadlines[fmt.Sprintf("%d", member.AccountID)] = member.ExpiresAt
	}
	deadlinesJSON, err := json.Marshal(deadlines)
	if err != nil {
		return fmt.Errorf("marshal temporary dispatch account deadlines: %w", err)
	}
	rows, err := r.sql.QueryContext(ctx, `
		WITH requested AS (
			SELECT DISTINCT unnest($11::bigint[]) AS id
		), eligible AS MATERIALIZED (
			SELECT g.id
			FROM groups g
			JOIN requested req ON req.id = g.id
			WHERE g.deleted_at IS NULL
			  AND (g.temporary_dispatch_account_id IS NULL
			       OR g.temporary_dispatch_expires_at IS NULL
			       OR g.temporary_dispatch_expires_at <= $10)
			FOR UPDATE
		), inserted AS (
			INSERT INTO group_temporary_dispatches (
				dispatch_id, account_id, mode, usage_metric, quota_window, baseline_percent,
				target_percent, current_percent, quota_reset_at, expires_at,
				last_checked_at, created_at
			)
			SELECT $1, $2, $3, $15, $4, $5, $6, $7, $8, $9, $10, $10
			WHERE (SELECT COUNT(*) FROM eligible) = (SELECT COUNT(*) FROM requested)
			RETURNING dispatch_id
		), inserted_members AS (
			INSERT INTO group_temporary_dispatch_accounts (
				dispatch_id, account_id, position, usage_metric, quota_window, baseline_percent,
				target_percent, current_percent, quota_reset_at, expires_at,
				last_checked_at, created_at
			)
			SELECT $1, member.account_id, member.position, member.usage_metric, member.quota_window,
			       member.baseline_percent, member.target_percent, member.current_percent,
			       member.quota_reset_at, member.expires_at, $10, $10
			FROM inserted,
			     jsonb_to_recordset($12::jsonb) AS member(
				account_id bigint, position integer, usage_metric varchar(24), quota_window varchar(2),
				baseline_percent decimal(18,6), target_percent decimal(18,6),
				current_percent decimal(18,6), quota_reset_at timestamptz,
				expires_at timestamptz
			     )
			RETURNING account_id
		), updated AS (
			UPDATE groups g
			SET temporary_dispatch_account_id = $2,
			    temporary_dispatch_account_ids = $13::jsonb,
			    temporary_dispatch_account_deadlines = $14::jsonb,
			    temporary_dispatch_id = $1,
			    temporary_dispatch_started_at = $10,
			    temporary_dispatch_expires_at = $9,
			    temporary_dispatch_mode = $3,
			    temporary_dispatch_usage_metric = $15,
			    temporary_dispatch_quota_window = $4,
			    temporary_dispatch_baseline_percent = $5,
			    temporary_dispatch_target_percent = $6,
			    temporary_dispatch_current_percent = $7,
			    temporary_dispatch_quota_reset_at = $8,
			    updated_at = NOW()
			FROM eligible e, inserted i
			WHERE g.id = e.id
			  AND (SELECT COUNT(*) FROM inserted_members) > 0
			RETURNING g.id
		)
		SELECT id FROM updated ORDER BY id
	`, spec.DispatchID, spec.AccountID, spec.Mode, nullableString(spec.QuotaWindow),
		spec.BaselinePercent, spec.TargetPercent, spec.CurrentPercent, spec.QuotaResetAt,
		spec.ExpiresAt, spec.StartedAt, pq.Array(spec.GroupIDs), membersJSON, accountIDsJSON, deadlinesJSON,
		nullableString(spec.UsageMetric))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	count := 0
	for rows.Next() {
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count != len(spec.GroupIDs) {
		return service.ErrTemporaryDispatchConflict
	}
	return nil
}

func (r *groupRepository) GetTemporaryDispatchByGroupID(ctx context.Context, groupID int64) (*service.TemporaryDispatchResult, error) {
	var result service.TemporaryDispatchResult
	var usageMetric, quotaWindow sql.NullString
	var baseline, target, current sql.NullFloat64
	var quotaReset sql.NullTime
	rows, err := r.sql.QueryContext(ctx, `
		SELECT t.dispatch_id, t.account_id, t.mode, t.usage_metric, t.quota_window,
		       t.baseline_percent, t.target_percent, t.current_percent,
		       t.quota_reset_at, t.created_at, t.expires_at
		FROM groups g
		JOIN group_temporary_dispatches t ON t.dispatch_id = g.temporary_dispatch_id
		WHERE g.id = $1 AND g.deleted_at IS NULL AND t.expires_at > NOW()
	`, groupID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, service.ErrTemporaryDispatchNotFound
	}
	if err := rows.Scan(&result.DispatchID, &result.AccountID, &result.Mode, &usageMetric, &quotaWindow,
		&baseline, &target, &current, &quotaReset, &result.StartedAt, &result.ExpiresAt); err != nil {
		return nil, err
	}
	result.UsageMetric = usageMetric.String
	result.QuotaWindow = quotaWindow.String
	if baseline.Valid {
		result.BaselinePercent = &baseline.Float64
	}
	if target.Valid {
		result.TargetPercent = &target.Float64
	}
	if current.Valid {
		result.CurrentPercent = &current.Float64
	}
	if quotaReset.Valid {
		result.QuotaResetAt = &quotaReset.Time
	}

	groupRows, err := r.sql.QueryContext(ctx, `
		SELECT id FROM groups
		WHERE deleted_at IS NULL AND temporary_dispatch_id = $1
		ORDER BY id
	`, result.DispatchID)
	if err != nil {
		return nil, err
	}
	result.GroupIDs, err = scanInt64Rows(groupRows)
	if err != nil {
		return nil, err
	}

	memberRows, err := r.sql.QueryContext(ctx, `
		SELECT account_id, usage_metric, quota_window, baseline_percent,
		       target_percent, current_percent, quota_reset_at, expires_at
		FROM group_temporary_dispatch_accounts
		WHERE dispatch_id = $1 AND expires_at > NOW()
		ORDER BY position, account_id
	`, result.DispatchID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = memberRows.Close() }()
	for memberRows.Next() {
		var member service.TemporaryDispatchAccountResult
		var memberMetric, memberWindow sql.NullString
		var memberBaseline, memberTarget, memberCurrent sql.NullFloat64
		var memberReset sql.NullTime
		if err := memberRows.Scan(&member.AccountID, &memberMetric, &memberWindow, &memberBaseline,
			&memberTarget, &memberCurrent, &memberReset, &member.ExpiresAt); err != nil {
			return nil, err
		}
		member.UsageMetric = memberMetric.String
		member.QuotaWindow = memberWindow.String
		if memberBaseline.Valid {
			member.BaselinePercent = &memberBaseline.Float64
		}
		if memberTarget.Valid {
			member.TargetPercent = &memberTarget.Float64
		}
		if memberCurrent.Valid {
			member.CurrentPercent = &memberCurrent.Float64
		}
		if memberReset.Valid {
			member.QuotaResetAt = &memberReset.Time
		}
		result.Accounts = append(result.Accounts, member)
	}
	if err := memberRows.Err(); err != nil {
		return nil, err
	}
	return &result, nil
}

func (r *groupRepository) AdjustTemporaryDispatch(ctx context.Context, input service.AdjustTemporaryDispatchInput) ([]int64, error) {
	beginner, ok := r.sql.(sqlTxBeginner)
	if !ok {
		return nil, errors.New("temporary dispatch adjustment requires a transaction")
	}
	tx, err := beginner.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var dispatchID, mode string
	err = tx.QueryRowContext(ctx, `
		SELECT t.dispatch_id, t.mode
		FROM groups g
		JOIN group_temporary_dispatches t ON t.dispatch_id = g.temporary_dispatch_id
		WHERE g.id = $1 AND g.deleted_at IS NULL AND t.expires_at > NOW()
		FOR UPDATE OF t
	`, input.GroupID).Scan(&dispatchID, &mode)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrTemporaryDispatchNotFound
	}
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	for _, adjustment := range input.Accounts {
		var metric sql.NullString
		var target sql.NullFloat64
		var current sql.NullFloat64
		var expires time.Time
		var reset sql.NullTime
		err = tx.QueryRowContext(ctx, `
			SELECT usage_metric, target_percent, current_percent, expires_at, quota_reset_at
			FROM group_temporary_dispatch_accounts
			WHERE dispatch_id = $1 AND account_id = $2 AND expires_at > $3
			FOR UPDATE
		`, dispatchID, adjustment.AccountID, now).Scan(&metric, &target, &current, &expires, &reset)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTemporaryDispatchNotFound
		}
		if err != nil {
			return nil, err
		}
		if adjustment.TargetValue != nil || adjustment.AdditionalUsage > 0 {
			if mode == service.TemporaryDispatchModeTime || !target.Valid || !metric.Valid {
				return nil, service.ErrTemporaryDispatchUsageAdjustmentUnsupported
			}
			newTarget := target.Float64 + adjustment.AdditionalUsage
			if adjustment.TargetValue != nil {
				newTarget = *adjustment.TargetValue
			}
			if metric.String == service.TemporaryDispatchUsageQuotaPercent && newTarget > 100+1e-9 {
				return nil, service.ErrTemporaryDispatchQuotaTargetOverflow
			}
			target.Float64 = newTarget
		}
		if adjustment.ExtendDurationMins > 0 {
			if mode == service.TemporaryDispatchModeUsage {
				return nil, service.ErrTemporaryDispatchDurationAdjustmentUnsupported
			}
			expires = expires.Add(time.Duration(adjustment.ExtendDurationMins) * time.Minute)
			if reset.Valid && reset.Time.Before(expires) {
				expires = reset.Time
			}
		}
		if adjustment.TargetValue != nil && current.Valid && target.Float64 <= current.Float64+1e-9 {
			if _, err = tx.ExecContext(ctx, `
				DELETE FROM group_temporary_dispatch_accounts
				WHERE dispatch_id = $1 AND account_id = $2
			`, dispatchID, adjustment.AccountID); err != nil {
				return nil, err
			}
			continue
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE group_temporary_dispatch_accounts
			SET target_percent = $3, expires_at = $4, last_checked_at = $5
			WHERE dispatch_id = $1 AND account_id = $2
		`, dispatchID, adjustment.AccountID, nullableFloat(target), expires, now)
		if err != nil {
			return nil, err
		}
	}

	_, err = tx.ExecContext(ctx, `
		WITH first_member AS (
			SELECT * FROM group_temporary_dispatch_accounts
			WHERE dispatch_id = $1
			ORDER BY position, account_id LIMIT 1
		), bounds AS (
			SELECT MAX(expires_at) AS expires_at
			FROM group_temporary_dispatch_accounts WHERE dispatch_id = $1
		)
		UPDATE group_temporary_dispatches t
		SET account_id = f.account_id, usage_metric = f.usage_metric,
		    quota_window = f.quota_window, baseline_percent = f.baseline_percent,
		    target_percent = f.target_percent, current_percent = f.current_percent,
		    quota_reset_at = f.quota_reset_at, expires_at = b.expires_at
		FROM first_member f, bounds b
		WHERE t.dispatch_id = $1
	`, dispatchID)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `
		WITH first_member AS (
			SELECT * FROM group_temporary_dispatch_accounts
			WHERE dispatch_id = $1
			ORDER BY position, account_id LIMIT 1
		), aggregate AS (
			SELECT jsonb_agg(account_id ORDER BY position, account_id) AS account_ids,
			       jsonb_object_agg(account_id::text, expires_at) AS deadlines,
			       MAX(expires_at) AS expires_at
			FROM group_temporary_dispatch_accounts WHERE dispatch_id = $1
		), updated AS (
			UPDATE groups g
			SET temporary_dispatch_account_id = f.account_id,
			    temporary_dispatch_account_ids = a.account_ids,
			    temporary_dispatch_account_deadlines = a.deadlines,
			    temporary_dispatch_expires_at = a.expires_at,
			    temporary_dispatch_usage_metric = f.usage_metric,
			    temporary_dispatch_quota_window = f.quota_window,
			    temporary_dispatch_baseline_percent = f.baseline_percent,
			    temporary_dispatch_target_percent = f.target_percent,
			    temporary_dispatch_current_percent = f.current_percent,
			    temporary_dispatch_quota_reset_at = f.quota_reset_at,
			    updated_at = NOW()
			FROM first_member f, aggregate a
			WHERE g.deleted_at IS NULL AND g.temporary_dispatch_id = $1
			RETURNING g.id
		), cleared AS (
			UPDATE groups g SET `+clearTemporaryDispatchSQL+`
			WHERE g.deleted_at IS NULL AND g.temporary_dispatch_id = $1
			  AND NOT EXISTS (SELECT 1 FROM first_member)
			RETURNING g.id
		), removed_task AS (
			DELETE FROM group_temporary_dispatches t
			WHERE t.dispatch_id = $1
			  AND NOT EXISTS (SELECT 1 FROM first_member)
			RETURNING t.dispatch_id
		)
		SELECT id FROM updated
		UNION ALL
		SELECT id FROM cleared
		ORDER BY id
	`, dispatchID)
	if err != nil {
		return nil, err
	}
	groupIDs, err := scanInt64Rows(rows)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return groupIDs, nil
}

func nullableFloat(value sql.NullFloat64) any {
	if !value.Valid {
		return nil
	}
	return value.Float64
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func runTemporaryDispatchMutation(
	ctx context.Context,
	exec sqlExecutor,
	mutation func(sqlExecutor) ([]int64, error),
) ([]int64, error) {
	beginner, ok := exec.(sqlTxBeginner)
	if !ok {
		// The executor is already transaction-bound (for example *sql.Tx).
		return mutation(exec)
	}
	tx, err := beginner.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	ids, err := mutation(tx)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ids, nil
}

func scanStringRows(rows *sql.Rows) ([]string, error) {
	defer func() { _ = rows.Close() }()
	values := make([]string, 0)
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

const clearTemporaryDispatchSQL = `
		temporary_dispatch_account_id = NULL,
		temporary_dispatch_account_ids = '[]'::jsonb,
		temporary_dispatch_account_deadlines = '{}'::jsonb,
		temporary_dispatch_id = NULL,
		temporary_dispatch_started_at = NULL,
		temporary_dispatch_expires_at = NULL,
		temporary_dispatch_mode = NULL,
		temporary_dispatch_usage_metric = NULL,
		temporary_dispatch_quota_window = NULL,
		temporary_dispatch_baseline_percent = NULL,
		temporary_dispatch_target_percent = NULL,
		temporary_dispatch_current_percent = NULL,
		temporary_dispatch_quota_reset_at = NULL,
		updated_at = NOW()`

func (r *groupRepository) StopTemporaryDispatchGroups(ctx context.Context, groupIDs []int64) ([]int64, error) {
	if len(groupIDs) == 0 {
		return nil, nil
	}
	return runTemporaryDispatchMutation(ctx, r.sql, func(exec sqlExecutor) ([]int64, error) {
		lockRows, err := exec.QueryContext(ctx, `
			SELECT t.dispatch_id
			FROM group_temporary_dispatches t
			WHERE EXISTS (
				SELECT 1 FROM groups g
				WHERE g.id = ANY($1) AND g.deleted_at IS NULL
				  AND g.temporary_dispatch_id = t.dispatch_id
			)
			ORDER BY t.dispatch_id
			FOR UPDATE OF t
		`, pq.Array(groupIDs))
		if err != nil {
			return nil, err
		}
		dispatchIDs, err := scanStringRows(lockRows)
		if err != nil {
			return nil, err
		}

		rows, err := exec.QueryContext(ctx, `
		WITH selected_tasks AS MATERIALIZED (
			SELECT unnest($2::varchar[]) AS dispatch_id
		), cleared AS (
			UPDATE groups SET `+clearTemporaryDispatchSQL+`
			WHERE id = ANY($1) AND deleted_at IS NULL AND temporary_dispatch_account_id IS NOT NULL
			RETURNING id
		), removed_tasks AS (
			DELETE FROM group_temporary_dispatches t
			USING selected_tasks s
			WHERE t.dispatch_id = s.dispatch_id
			  AND NOT EXISTS (
				SELECT 1 FROM groups g
				WHERE g.deleted_at IS NULL AND g.temporary_dispatch_id = t.dispatch_id
				  AND NOT (g.id = ANY($1))
			  )
			RETURNING t.dispatch_id
		)
		SELECT id FROM cleared ORDER BY id
		`, pq.Array(groupIDs), pq.Array(dispatchIDs))
		if err != nil {
			return nil, err
		}
		return scanInt64Rows(rows)
	})
}

func (r *groupRepository) ObserveTemporaryDispatchQuota(ctx context.Context, accountID int64, window string, usedPercent float64, observedAt time.Time) ([]int64, error) {
	return runTemporaryDispatchMutation(ctx, r.sql, func(exec sqlExecutor) ([]int64, error) {
		lockRows, err := exec.QueryContext(ctx, `
			SELECT t.dispatch_id
			FROM group_temporary_dispatches t
			WHERE EXISTS (
				SELECT 1 FROM group_temporary_dispatch_accounts m
				WHERE m.dispatch_id = t.dispatch_id
				  AND m.account_id = $1 AND m.quota_window = $2
				  AND m.usage_metric = 'quota_percent'
				  AND m.created_at <= $3 AND m.expires_at > $3
			)
			ORDER BY t.dispatch_id
			FOR UPDATE OF t
		`, accountID, window, observedAt)
		if err != nil {
			return nil, err
		}
		dispatchIDs, err := scanStringRows(lockRows)
		if err != nil || len(dispatchIDs) == 0 {
			return nil, err
		}

		rows, err := exec.QueryContext(ctx, `
		WITH matched AS MATERIALIZED (
			SELECT dispatch_id, account_id, target_percent
			FROM group_temporary_dispatch_accounts
			WHERE account_id = $1 AND quota_window = $2
			  AND usage_metric = 'quota_percent'
			  AND created_at <= $4 AND expires_at > $4
			  AND dispatch_id = ANY($5)
			FOR UPDATE
		), updated_members AS (
			UPDATE group_temporary_dispatch_accounts t
			SET current_percent = $3, last_checked_at = $4
			FROM matched m
			WHERE t.dispatch_id = m.dispatch_id AND t.account_id = m.account_id
			RETURNING t.dispatch_id, t.account_id, t.target_percent
		), completed AS MATERIALIZED (
			SELECT dispatch_id, account_id FROM updated_members WHERE target_percent <= $3
		), removed_members AS (
			DELETE FROM group_temporary_dispatch_accounts t
			USING completed c
			WHERE t.dispatch_id = c.dispatch_id AND t.account_id = c.account_id
			RETURNING t.dispatch_id
		), affected AS MATERIALIZED (
			SELECT DISTINCT dispatch_id FROM matched
		), remaining AS MATERIALIZED (
			SELECT m.dispatch_id,
			       jsonb_agg(m.account_id ORDER BY m.position, m.account_id) AS account_ids,
			       jsonb_object_agg(m.account_id::text, m.expires_at) AS account_deadlines,
			       MAX(m.expires_at) AS expires_at
			FROM group_temporary_dispatch_accounts m
			JOIN affected a ON a.dispatch_id = m.dispatch_id
			WHERE NOT EXISTS (
				SELECT 1 FROM completed c
				WHERE c.dispatch_id = m.dispatch_id AND c.account_id = m.account_id
			)
			GROUP BY m.dispatch_id
		), first_remaining AS MATERIALIZED (
			SELECT DISTINCT ON (m.dispatch_id) m.*
			FROM group_temporary_dispatch_accounts m
			JOIN affected a ON a.dispatch_id = m.dispatch_id
			WHERE NOT EXISTS (
				SELECT 1 FROM completed c
				WHERE c.dispatch_id = m.dispatch_id AND c.account_id = m.account_id
			)
			ORDER BY m.dispatch_id, m.position, m.account_id
		), updated_tasks AS (
			UPDATE group_temporary_dispatches t
			SET account_id = f.account_id, usage_metric = f.usage_metric, quota_window = f.quota_window,
			    baseline_percent = f.baseline_percent, target_percent = f.target_percent,
			    current_percent = f.current_percent, quota_reset_at = f.quota_reset_at,
			    expires_at = r.expires_at
			FROM first_remaining f JOIN remaining r USING (dispatch_id)
			WHERE t.dispatch_id = f.dispatch_id
			RETURNING t.dispatch_id
		), updated_groups AS (
			UPDATE groups g
			SET temporary_dispatch_account_id = f.account_id,
			    temporary_dispatch_account_ids = r.account_ids,
			    temporary_dispatch_account_deadlines = r.account_deadlines,
			    temporary_dispatch_expires_at = r.expires_at,
			    temporary_dispatch_usage_metric = f.usage_metric,
			    temporary_dispatch_quota_window = f.quota_window,
			    temporary_dispatch_baseline_percent = f.baseline_percent,
			    temporary_dispatch_target_percent = f.target_percent,
			    temporary_dispatch_current_percent = f.current_percent,
			    temporary_dispatch_quota_reset_at = f.quota_reset_at,
			    updated_at = NOW()
			FROM first_remaining f JOIN remaining r USING (dispatch_id)
			WHERE g.deleted_at IS NULL AND g.temporary_dispatch_id = f.dispatch_id
			RETURNING g.id
		), cleared AS (
			UPDATE groups g SET `+clearTemporaryDispatchSQL+`
			FROM affected a
			WHERE g.deleted_at IS NULL AND g.temporary_dispatch_id = a.dispatch_id
			  AND NOT EXISTS (SELECT 1 FROM remaining r WHERE r.dispatch_id = a.dispatch_id)
			RETURNING g.id
		), removed AS (
			DELETE FROM group_temporary_dispatches t
			USING affected a
			WHERE t.dispatch_id = a.dispatch_id
			  AND NOT EXISTS (SELECT 1 FROM remaining r WHERE r.dispatch_id = a.dispatch_id)
			RETURNING t.dispatch_id
		)
		SELECT id FROM updated_groups
		UNION
		SELECT id FROM cleared
		ORDER BY id
		`, accountID, window, usedPercent, observedAt, pq.Array(dispatchIDs))
		if err != nil {
			return nil, err
		}
		return scanInt64Rows(rows)
	})
}

// ObserveTemporaryDispatchCosts refreshes user-spend targets from persisted
// usage logs. Progress uses the final amount charged to users and only includes
// requests from groups in this dispatch that were served by the target account.
func (r *groupRepository) ObserveTemporaryDispatchCosts(ctx context.Context, observedAt time.Time, limit int) ([]int64, error) {
	if limit <= 0 {
		limit = 200
	}
	return runTemporaryDispatchMutation(ctx, r.sql, func(exec sqlExecutor) ([]int64, error) {
		lockRows, err := exec.QueryContext(ctx, `
			WITH candidates AS MATERIALIZED (
				SELECT DISTINCT m.dispatch_id
				FROM group_temporary_dispatch_accounts m
				WHERE m.usage_metric = 'account_cost'
				  AND m.created_at <= $1 AND m.expires_at > $1
				ORDER BY m.dispatch_id
				LIMIT $2
			)
			SELECT t.dispatch_id
			FROM group_temporary_dispatches t
			JOIN candidates c USING (dispatch_id)
			ORDER BY t.dispatch_id
			FOR UPDATE OF t SKIP LOCKED
		`, observedAt, limit)
		if err != nil {
			return nil, err
		}
		dispatchIDs, err := scanStringRows(lockRows)
		if err != nil || len(dispatchIDs) == 0 {
			return nil, err
		}

		rows, err := exec.QueryContext(ctx, `
		WITH matched AS MATERIALIZED (
			SELECT m.dispatch_id, m.account_id, m.target_percent,
			       COALESCE((
				   SELECT SUM(u.actual_cost)
				   FROM usage_logs u
				   WHERE u.account_id = m.account_id
				     AND u.created_at >= m.created_at AND u.created_at <= $1
				     AND u.actual_cost > 0
				     AND EXISTS (
				         SELECT 1
				         FROM groups g
				         WHERE g.id = u.group_id
				           AND g.temporary_dispatch_id = m.dispatch_id
				     )
			       ), 0)::decimal(18,6) AS current_cost
			FROM group_temporary_dispatch_accounts m
			WHERE m.dispatch_id = ANY($2)
			  AND m.usage_metric = 'account_cost'
			  AND m.created_at <= $1 AND m.expires_at > $1
			FOR UPDATE OF m
		), updated_members AS (
			UPDATE group_temporary_dispatch_accounts m
			SET current_percent = x.current_cost, last_checked_at = $1
			FROM matched x
			WHERE m.dispatch_id = x.dispatch_id AND m.account_id = x.account_id
			RETURNING m.dispatch_id, m.account_id, m.target_percent, m.current_percent
		), completed AS MATERIALIZED (
			SELECT dispatch_id, account_id FROM updated_members
			WHERE target_percent <= current_percent
		), removed_members AS (
			DELETE FROM group_temporary_dispatch_accounts m
			USING completed c
			WHERE m.dispatch_id = c.dispatch_id AND m.account_id = c.account_id
			RETURNING m.dispatch_id
		), affected AS MATERIALIZED (
			SELECT DISTINCT dispatch_id FROM matched
		), remaining AS MATERIALIZED (
			SELECT m.dispatch_id,
			       jsonb_agg(m.account_id ORDER BY m.position, m.account_id) AS account_ids,
			       jsonb_object_agg(m.account_id::text, m.expires_at) AS account_deadlines,
			       MAX(m.expires_at) AS expires_at
			FROM group_temporary_dispatch_accounts m
			JOIN affected a ON a.dispatch_id = m.dispatch_id
			WHERE NOT EXISTS (
				SELECT 1 FROM completed c
				WHERE c.dispatch_id = m.dispatch_id AND c.account_id = m.account_id
			)
			GROUP BY m.dispatch_id
		), first_remaining AS MATERIALIZED (
			SELECT DISTINCT ON (m.dispatch_id) m.*
			FROM group_temporary_dispatch_accounts m
			JOIN affected a ON a.dispatch_id = m.dispatch_id
			WHERE NOT EXISTS (
				SELECT 1 FROM completed c
				WHERE c.dispatch_id = m.dispatch_id AND c.account_id = m.account_id
			)
			ORDER BY m.dispatch_id, m.position, m.account_id
		), updated_tasks AS (
			UPDATE group_temporary_dispatches t
			SET account_id = f.account_id, usage_metric = f.usage_metric,
			    quota_window = f.quota_window, baseline_percent = f.baseline_percent,
			    target_percent = f.target_percent, current_percent = f.current_percent,
			    quota_reset_at = f.quota_reset_at, expires_at = r.expires_at
			FROM first_remaining f JOIN remaining r USING (dispatch_id)
			WHERE t.dispatch_id = f.dispatch_id
			RETURNING t.dispatch_id
		), updated_groups AS (
			UPDATE groups g
			SET temporary_dispatch_account_id = f.account_id,
			    temporary_dispatch_account_ids = r.account_ids,
			    temporary_dispatch_account_deadlines = r.account_deadlines,
			    temporary_dispatch_expires_at = r.expires_at,
			    temporary_dispatch_usage_metric = f.usage_metric,
			    temporary_dispatch_quota_window = f.quota_window,
			    temporary_dispatch_baseline_percent = f.baseline_percent,
			    temporary_dispatch_target_percent = f.target_percent,
			    temporary_dispatch_current_percent = f.current_percent,
			    temporary_dispatch_quota_reset_at = f.quota_reset_at,
			    updated_at = NOW()
			FROM first_remaining f JOIN remaining r USING (dispatch_id)
			WHERE g.deleted_at IS NULL AND g.temporary_dispatch_id = f.dispatch_id
			RETURNING g.id
		), cleared AS (
			UPDATE groups g SET `+clearTemporaryDispatchSQL+`
			FROM affected a
			WHERE g.deleted_at IS NULL AND g.temporary_dispatch_id = a.dispatch_id
			  AND NOT EXISTS (SELECT 1 FROM remaining r WHERE r.dispatch_id = a.dispatch_id)
			RETURNING g.id
		), removed AS (
			DELETE FROM group_temporary_dispatches t
			USING affected a
			WHERE t.dispatch_id = a.dispatch_id
			  AND NOT EXISTS (SELECT 1 FROM remaining r WHERE r.dispatch_id = a.dispatch_id)
			RETURNING t.dispatch_id
		)
		SELECT id FROM updated_groups
		UNION
		SELECT id FROM cleared
		ORDER BY id
		`, observedAt, pq.Array(dispatchIDs))
		if err != nil {
			return nil, err
		}
		return scanInt64Rows(rows)
	})
}

func (r *groupRepository) CleanupTemporaryDispatches(ctx context.Context, now time.Time, limit int) ([]int64, error) {
	if limit <= 0 {
		limit = 200
	}
	return runTemporaryDispatchMutation(ctx, r.sql, func(exec sqlExecutor) ([]int64, error) {
		lockRows, err := exec.QueryContext(ctx, `
			WITH candidates AS MATERIALIZED (
				SELECT m.dispatch_id
				FROM group_temporary_dispatch_accounts m
				WHERE m.expires_at <= $1
				   OR NOT EXISTS (
					SELECT 1 FROM accounts a
					WHERE a.id = m.account_id AND a.deleted_at IS NULL AND a.status = 'active'
					  AND a.schedulable IS TRUE
					  AND (NOT a.auto_pause_on_expired OR a.expires_at IS NULL OR a.expires_at > $1)
					  AND (a.rate_limit_reset_at IS NULL OR a.rate_limit_reset_at <= $1)
					  AND (a.overload_until IS NULL OR a.overload_until <= $1)
					  AND (a.temp_unschedulable_until IS NULL OR a.temp_unschedulable_until <= $1)
				   )
				ORDER BY m.expires_at, m.dispatch_id, m.position
				LIMIT $2
			)
			SELECT t.dispatch_id
			FROM group_temporary_dispatches t
			JOIN (SELECT DISTINCT dispatch_id FROM candidates) c USING (dispatch_id)
			ORDER BY t.dispatch_id
			FOR UPDATE OF t SKIP LOCKED
		`, now, limit)
		if err != nil {
			return nil, err
		}
		dispatchIDs, err := scanStringRows(lockRows)
		if err != nil {
			return nil, err
		}

		rows, err := exec.QueryContext(ctx, `
		WITH due_members AS MATERIALIZED (
			SELECT m.dispatch_id, m.account_id
			FROM group_temporary_dispatch_accounts m
			WHERE m.dispatch_id = ANY($3)
			  AND (m.expires_at <= $1
			   OR NOT EXISTS (
				SELECT 1 FROM accounts a
				WHERE a.id = m.account_id AND a.deleted_at IS NULL AND a.status = 'active'
				  AND a.schedulable IS TRUE
				  AND (NOT a.auto_pause_on_expired OR a.expires_at IS NULL OR a.expires_at > $1)
				  AND (a.rate_limit_reset_at IS NULL OR a.rate_limit_reset_at <= $1)
				  AND (a.overload_until IS NULL OR a.overload_until <= $1)
				  AND (a.temp_unschedulable_until IS NULL OR a.temp_unschedulable_until <= $1)
			   ))
			ORDER BY m.expires_at, m.dispatch_id, m.position
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		), removed_members AS (
			DELETE FROM group_temporary_dispatch_accounts m
			USING due_members d
			WHERE m.dispatch_id = d.dispatch_id AND m.account_id = d.account_id
			RETURNING m.dispatch_id
		), affected AS MATERIALIZED (
			SELECT DISTINCT dispatch_id FROM due_members
		), remaining AS MATERIALIZED (
			SELECT m.dispatch_id,
			       jsonb_agg(m.account_id ORDER BY m.position, m.account_id) AS account_ids,
			       jsonb_object_agg(m.account_id::text, m.expires_at) AS account_deadlines,
			       MAX(m.expires_at) AS expires_at
			FROM group_temporary_dispatch_accounts m
			JOIN affected a ON a.dispatch_id = m.dispatch_id
			WHERE NOT EXISTS (
				SELECT 1 FROM due_members d
				WHERE d.dispatch_id = m.dispatch_id AND d.account_id = m.account_id
			)
			GROUP BY m.dispatch_id
		), first_remaining AS MATERIALIZED (
			SELECT DISTINCT ON (m.dispatch_id) m.*
			FROM group_temporary_dispatch_accounts m
			JOIN affected a ON a.dispatch_id = m.dispatch_id
			WHERE NOT EXISTS (
				SELECT 1 FROM due_members d
				WHERE d.dispatch_id = m.dispatch_id AND d.account_id = m.account_id
			)
			ORDER BY m.dispatch_id, m.position, m.account_id
		), updated_tasks AS (
			UPDATE group_temporary_dispatches t
			SET account_id = f.account_id, usage_metric = f.usage_metric, quota_window = f.quota_window,
			    baseline_percent = f.baseline_percent, target_percent = f.target_percent,
			    current_percent = f.current_percent, quota_reset_at = f.quota_reset_at,
			    expires_at = r.expires_at
			FROM first_remaining f JOIN remaining r USING (dispatch_id)
			WHERE t.dispatch_id = f.dispatch_id
			RETURNING t.dispatch_id
		), updated_groups AS (
			UPDATE groups g
			SET temporary_dispatch_account_id = f.account_id,
			    temporary_dispatch_account_ids = r.account_ids,
			    temporary_dispatch_account_deadlines = r.account_deadlines,
			    temporary_dispatch_expires_at = r.expires_at,
			    temporary_dispatch_usage_metric = f.usage_metric,
			    temporary_dispatch_quota_window = f.quota_window,
			    temporary_dispatch_baseline_percent = f.baseline_percent,
			    temporary_dispatch_target_percent = f.target_percent,
			    temporary_dispatch_current_percent = f.current_percent,
			    temporary_dispatch_quota_reset_at = f.quota_reset_at,
			    updated_at = NOW()
			FROM first_remaining f JOIN remaining r USING (dispatch_id)
			WHERE g.deleted_at IS NULL AND g.temporary_dispatch_id = f.dispatch_id
			RETURNING g.id
		), cleared_tasks AS (
			UPDATE groups g SET `+clearTemporaryDispatchSQL+`
			FROM affected a
			WHERE g.deleted_at IS NULL AND g.temporary_dispatch_id = a.dispatch_id
			  AND NOT EXISTS (SELECT 1 FROM remaining r WHERE r.dispatch_id = a.dispatch_id)
			RETURNING g.id
		), removed_tasks AS (
			DELETE FROM group_temporary_dispatches t
			USING affected a
			WHERE t.dispatch_id = a.dispatch_id
			  AND NOT EXISTS (SELECT 1 FROM remaining r WHERE r.dispatch_id = a.dispatch_id)
			RETURNING t.dispatch_id
		), orphan_candidates AS MATERIALIZED (
			SELECT g.id
			FROM groups g
			WHERE g.deleted_at IS NULL
			  AND g.temporary_dispatch_account_id IS NOT NULL
			  AND (g.temporary_dispatch_expires_at IS NULL OR g.temporary_dispatch_expires_at <= $1)
			  AND (g.temporary_dispatch_id IS NULL OR NOT EXISTS (
				SELECT 1 FROM group_temporary_dispatches t WHERE t.dispatch_id = g.temporary_dispatch_id
			  ))
			ORDER BY g.id
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		), cleared_orphans AS (
			UPDATE groups g SET `+clearTemporaryDispatchSQL+`
			FROM orphan_candidates o
			WHERE g.id = o.id
			RETURNING g.id
		)
		SELECT id FROM cleared_tasks
		UNION
		SELECT id FROM updated_groups
		UNION
		SELECT id FROM cleared_orphans
		ORDER BY id
		`, now, limit, pq.Array(dispatchIDs))
		if err != nil {
			return nil, err
		}
		return scanInt64Rows(rows)
	})
}

// StopTemporaryDispatchAccount removes one unavailable account from every
// temporary pool. A dispatch is cleared only after its last member leaves.
func (r *groupRepository) StopTemporaryDispatchAccount(ctx context.Context, accountID int64) ([]int64, error) {
	if accountID <= 0 {
		return nil, nil
	}
	return runTemporaryDispatchMutation(ctx, r.sql, func(exec sqlExecutor) ([]int64, error) {
		lockRows, err := exec.QueryContext(ctx, `
			SELECT t.dispatch_id
			FROM group_temporary_dispatches t
			WHERE EXISTS (
				SELECT 1 FROM group_temporary_dispatch_accounts m
				WHERE m.dispatch_id = t.dispatch_id AND m.account_id = $1
			)
			ORDER BY t.dispatch_id
			FOR UPDATE OF t
		`, accountID)
		if err != nil {
			return nil, err
		}
		dispatchIDs, err := scanStringRows(lockRows)
		if err != nil || len(dispatchIDs) == 0 {
			return nil, err
		}

		rows, err := exec.QueryContext(ctx, `
		WITH selected_members AS MATERIALIZED (
			SELECT dispatch_id, account_id
			FROM group_temporary_dispatch_accounts
			WHERE account_id = $1 AND dispatch_id = ANY($2)
			FOR UPDATE
		), removed_members AS (
			DELETE FROM group_temporary_dispatch_accounts m
			USING selected_members s
			WHERE m.dispatch_id = s.dispatch_id AND m.account_id = s.account_id
			RETURNING m.dispatch_id
		), affected AS MATERIALIZED (
			SELECT DISTINCT dispatch_id FROM selected_members
		), remaining AS MATERIALIZED (
			SELECT m.dispatch_id,
			       jsonb_agg(m.account_id ORDER BY m.position, m.account_id) AS account_ids,
			       jsonb_object_agg(m.account_id::text, m.expires_at) AS account_deadlines,
			       MAX(m.expires_at) AS expires_at
			FROM group_temporary_dispatch_accounts m
			JOIN affected a ON a.dispatch_id = m.dispatch_id
			WHERE NOT EXISTS (
				SELECT 1 FROM selected_members s
				WHERE s.dispatch_id = m.dispatch_id AND s.account_id = m.account_id
			)
			GROUP BY m.dispatch_id
		), first_remaining AS MATERIALIZED (
			SELECT DISTINCT ON (m.dispatch_id) m.*
			FROM group_temporary_dispatch_accounts m
			JOIN affected a ON a.dispatch_id = m.dispatch_id
			WHERE NOT EXISTS (
				SELECT 1 FROM selected_members s
				WHERE s.dispatch_id = m.dispatch_id AND s.account_id = m.account_id
			)
			ORDER BY m.dispatch_id, m.position, m.account_id
		), updated_tasks AS (
			UPDATE group_temporary_dispatches t
			SET account_id = f.account_id, usage_metric = f.usage_metric, quota_window = f.quota_window,
			    baseline_percent = f.baseline_percent, target_percent = f.target_percent,
			    current_percent = f.current_percent, quota_reset_at = f.quota_reset_at,
			    expires_at = r.expires_at
			FROM first_remaining f JOIN remaining r USING (dispatch_id)
			WHERE t.dispatch_id = f.dispatch_id
			RETURNING t.dispatch_id
		), updated_groups AS (
			UPDATE groups g
			SET temporary_dispatch_account_id = f.account_id,
			    temporary_dispatch_account_ids = r.account_ids,
			    temporary_dispatch_account_deadlines = r.account_deadlines,
			    temporary_dispatch_expires_at = r.expires_at,
			    temporary_dispatch_usage_metric = f.usage_metric,
			    temporary_dispatch_quota_window = f.quota_window,
			    temporary_dispatch_baseline_percent = f.baseline_percent,
			    temporary_dispatch_target_percent = f.target_percent,
			    temporary_dispatch_current_percent = f.current_percent,
			    temporary_dispatch_quota_reset_at = f.quota_reset_at,
			    updated_at = NOW()
			FROM first_remaining f JOIN remaining r USING (dispatch_id)
			WHERE g.deleted_at IS NULL AND g.temporary_dispatch_id = f.dispatch_id
			RETURNING g.id
		), cleared AS (
			UPDATE groups g SET `+clearTemporaryDispatchSQL+`
			FROM affected a
			WHERE g.deleted_at IS NULL AND g.temporary_dispatch_id = a.dispatch_id
			  AND NOT EXISTS (SELECT 1 FROM remaining r WHERE r.dispatch_id = a.dispatch_id)
			RETURNING g.id
		), removed AS (
			DELETE FROM group_temporary_dispatches t
			USING affected a
			WHERE t.dispatch_id = a.dispatch_id
			  AND NOT EXISTS (SELECT 1 FROM remaining r WHERE r.dispatch_id = a.dispatch_id)
			RETURNING t.dispatch_id
		)
		SELECT id FROM updated_groups
		UNION
		SELECT id FROM cleared
		ORDER BY id
		`, accountID, pq.Array(dispatchIDs))
		if err != nil {
			return nil, err
		}
		return scanInt64Rows(rows)
	})
}

func (r *groupRepository) ClaimStaleTemporaryDispatchAccounts(ctx context.Context, staleBefore, claimedAt time.Time, limit int) ([]int64, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := r.sql.QueryContext(ctx, `
		WITH picked AS MATERIALIZED (
			SELECT account_id
			FROM group_temporary_dispatch_accounts
			WHERE usage_metric = 'quota_percent' AND quota_window IS NOT NULL AND expires_at > $2
			  AND (last_checked_at IS NULL OR last_checked_at <= $1)
			GROUP BY account_id
			ORDER BY MIN(last_checked_at) NULLS FIRST, account_id
			LIMIT $3
		), claimed AS (
			UPDATE group_temporary_dispatch_accounts t
			SET last_checked_at = $2
			FROM picked p
			WHERE t.account_id = p.account_id
			  AND (t.last_checked_at IS NULL OR t.last_checked_at <= $1)
			RETURNING t.account_id
		)
		SELECT DISTINCT account_id FROM claimed ORDER BY account_id
	`, staleBefore, claimedAt, limit)
	if err != nil {
		return nil, err
	}
	return scanInt64Rows(rows)
}

func scanInt64Rows(rows *sql.Rows) ([]int64, error) {
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *groupRepository) Create(ctx context.Context, groupIn *service.Group) error {
	if err := createGroupRecord(ctx, r.client, groupIn); err != nil {
		return err
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventGroupChanged, nil, &groupIn.ID, nil); err != nil {
		logger.LegacyPrintf("repository.group", "[SchedulerOutbox] enqueue group create failed: group=%d err=%v", groupIn.ID, err)
	}
	return nil
}

func createGroupRecord(ctx context.Context, client *dbent.Client, groupIn *service.Group) error {
	if groupIn == nil {
		return errors.New("group is nil")
	}
	modelPricing, err := json.Marshal(groupIn.ModelPricing)
	if err != nil {
		return fmt.Errorf("marshal group model pricing: %w", err)
	}
	builder := client.Group.Create().
		SetName(groupIn.Name).
		SetDescription(groupIn.Description).
		SetPlatform(groupIn.Platform).
		SetRateMultiplier(groupIn.RateMultiplier).
		SetSortOrder(groupIn.SortOrder).
		SetIsExclusive(groupIn.IsExclusive).
		SetIsCarpool(groupIn.IsCarpool).
		SetStatus(groupIn.Status).
		SetSubscriptionType(groupIn.SubscriptionType).
		SetNillableDailyLimitUsd(groupIn.DailyLimitUSD).
		SetNillableWeeklyLimitUsd(groupIn.WeeklyLimitUSD).
		SetNillableMonthlyLimitUsd(groupIn.MonthlyLimitUSD).
		SetAllowImageGeneration(groupIn.AllowImageGeneration).
		SetAllowBatchImageGeneration(groupIn.AllowBatchImageGeneration).
		SetImageCountBilling(groupIn.ImageCountBilling).
		SetImageRateIndependent(groupIn.ImageRateIndependent).
		SetImageRateMultiplier(groupIn.ImageRateMultiplier).
		SetNillableImagePrice1k(groupIn.ImagePrice1K).
		SetNillableImagePrice2k(groupIn.ImagePrice2K).
		SetNillableImagePrice4k(groupIn.ImagePrice4K).
		SetNillableImagePrice8k(groupIn.ImagePrice8K).
		SetBatchImageDiscountMultiplier(groupIn.BatchImageDiscountMultiplier).
		SetBatchImageHoldMultiplier(groupIn.BatchImageHoldMultiplier).
		SetVideoRateIndependent(groupIn.VideoRateIndependent).
		SetVideoRateMultiplier(groupIn.VideoRateMultiplier).
		SetNillableVideoPrice480p(groupIn.VideoPrice480P).
		SetNillableVideoPrice720p(groupIn.VideoPrice720P).
		SetNillableVideoPrice1080p(groupIn.VideoPrice1080P).
		SetVideoModelPrices(service.NormalizeVideoModelPrices(groupIn.VideoModelPrices)).
		SetNillableWebSearchPricePerCall(groupIn.WebSearchPricePerCall).
		SetNillableSearchPricePer1k(groupIn.SearchPricePer1k).
		SetNillableAudioRealtimePricePerMin(groupIn.AudioRealtimePricePerMin).
		SetNillableAudioTtsPricePerMillionChars(groupIn.AudioTTSPricePerMillionChars).
		SetNillableAudioSttPricePerHour(groupIn.AudioSTTPricePerHour).
		SetLongContextPricingEnabled(groupIn.LongContextPricingEnabled).
		SetModelPricing(modelPricing).
		SetDefaultValidityDays(groupIn.DefaultValidityDays).
		SetClaudeCodeOnly(groupIn.ClaudeCodeOnly).
		SetNillableFallbackGroupID(groupIn.FallbackGroupID).
		SetNillableFallbackGroupIDOnInvalidRequest(groupIn.FallbackGroupIDOnInvalidRequest).
		SetModelRoutingEnabled(groupIn.ModelRoutingEnabled).
		SetMcpXMLInject(groupIn.MCPXMLInject).
		SetAllowMessagesDispatch(groupIn.AllowMessagesDispatch).
		SetAllowLive(groupIn.AllowLive).
		SetForceOpenaiFast(groupIn.ForceOpenAIFast).
		SetForceOpenaiUltrafast(groupIn.ForceOpenAIUltrafast).
		SetFreeOpenaiFast(groupIn.FreeOpenAIFast).
		SetRequireOauthOnly(groupIn.RequireOAuthOnly).
		SetRequirePrivacySet(groupIn.RequirePrivacySet).
		SetDefaultMappedModel(groupIn.DefaultMappedModel).
		SetMessagesDispatchModelConfig(groupIn.MessagesDispatchModelConfig).
		SetModelAllowlist(service.DomainGroupModelAllowlist(groupIn.ModelAllowlist)).
		SetCodexModelsManifestConfig(groupIn.CodexModelsManifestConfig).
		SetRpmLimit(groupIn.RPMLimit).
		SetMaxReasoningEffort(groupIn.MaxReasoningEffort).
		SetMaxReasoningEffortOverLimit(groupIn.MaxReasoningEffortOverLimit).
		SetReasoningEffortMappings(groupIn.ReasoningEffortMappings).
		SetPeakRateEnabled(groupIn.PeakRateEnabled).
		SetPeakStart(groupIn.PeakStart).
		SetPeakEnd(groupIn.PeakEnd).
		SetPeakRateMultiplier(groupIn.PeakRateMultiplier).
		SetProfitControlEnabled(groupIn.ProfitControlEnabled).
		SetProfitMinMargin(groupIn.ProfitMinMargin).
		SetProfitSafetyBuffer(groupIn.ProfitSafetyBuffer)
	if groupIn.DuplicateOperationID != "" {
		builder = builder.SetDuplicateOperationID(groupIn.DuplicateOperationID)
	}

	// 设置模型路由配置
	if groupIn.ModelRouting != nil {
		builder = builder.SetModelRouting(groupIn.ModelRouting)
	}

	// 设置支持的模型系列（始终设置，空数组表示不限制）
	builder = builder.SetSupportedModelScopes(groupIn.SupportedModelScopes)

	if groupIn.I18n != nil {
		builder = builder.SetI18n(groupIn.I18n)
	}

	created, err := builder.Save(ctx)
	if err != nil {
		return translatePersistenceError(err, nil, service.ErrGroupExists)
	}
	groupIn.ID = created.ID
	groupIn.CreatedAt = created.CreatedAt
	groupIn.UpdatedAt = created.UpdatedAt
	return nil
}

func (r *groupRepository) FindByDuplicateOperationID(ctx context.Context, operationID string) (*service.Group, error) {
	operationID = strings.TrimSpace(operationID)
	if operationID == "" {
		return nil, nil
	}
	row, err := r.client.Group.Query().
		Where(group.DuplicateOperationIDEQ(operationID)).
		Order(dbent.Asc(group.FieldID)).
		First(ctx)
	if dbent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find group duplicate operation: %w", err)
	}
	return groupEntityToService(row), nil
}

// CreateFromSource atomically persists a copied group, clones the source
// account bindings with their exact priorities, and writes its scheduler event.
func (r *groupRepository) CreateFromSource(ctx context.Context, groupIn *service.Group, sourceGroupID int64) error {
	if groupIn == nil {
		return errors.New("group is nil")
	}
	tx, err := r.client.Tx(ctx)
	if err != nil && !errors.Is(err, dbent.ErrTxStarted) {
		return err
	}

	var txClient *dbent.Client
	if err == nil {
		defer func() { _ = tx.Rollback() }()
		txClient = tx.Client()
	} else {
		// Reuse a caller-owned transaction when this repository is already transactional.
		txClient = r.client
	}

	if err := createGroupRecord(ctx, txClient, groupIn); err != nil {
		return err
	}
	result, err := txClient.ExecContext(
		ctx,
		`INSERT INTO account_groups (account_id, group_id, priority, created_at)
		 SELECT ag.account_id, $2, ag.priority, NOW()
		 FROM account_groups ag
		 JOIN accounts a ON a.id = ag.account_id
		 WHERE ag.group_id = $1
		   AND a.deleted_at IS NULL
		   AND (NOT $3 OR a.type <> $4)
		 ON CONFLICT (account_id, group_id) DO NOTHING`,
		sourceGroupID,
		groupIn.ID,
		groupIn.RequireOAuthOnly,
		service.AccountTypeAPIKey,
	)
	if err != nil {
		return err
	}
	if count, countErr := result.RowsAffected(); countErr == nil {
		groupIn.AccountCount = count
	}
	if err := enqueueSchedulerOutbox(ctx, txClient, service.SchedulerOutboxEventGroupChanged, nil, &groupIn.ID, nil); err != nil {
		return err
	}

	if tx != nil {
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func (r *groupRepository) GetByID(ctx context.Context, id int64) (*service.Group, error) {
	out, err := r.GetByIDLite(ctx, id)
	if err != nil {
		return nil, err
	}
	counts, err := r.loadAccountCounts(ctx, []int64{out.ID})
	if err == nil {
		c := counts[out.ID]
		out.AccountCount = c.Total
		out.ActiveAccountCount = c.Active
		out.RateLimitedAccountCount = c.RateLimited
	}
	return out, nil
}

func (r *groupRepository) GetByIDLite(ctx context.Context, id int64) (*service.Group, error) {
	// AccountCount is intentionally not loaded here; use GetByID when needed.
	m, err := r.client.Group.Query().
		Where(group.IDEQ(id)).
		Only(ctx)
	if err != nil {
		return nil, translatePersistenceError(err, service.ErrGroupNotFound, nil)
	}
	return groupEntityToService(m), nil
}

func (r *groupRepository) Update(ctx context.Context, groupIn *service.Group) error {
	modelPricing, err := json.Marshal(groupIn.ModelPricing)
	if err != nil {
		return fmt.Errorf("marshal group model pricing: %w", err)
	}
	builder := r.client.Group.UpdateOneID(groupIn.ID).
		SetName(groupIn.Name).
		SetDescription(groupIn.Description).
		SetPlatform(groupIn.Platform).
		SetRateMultiplier(groupIn.RateMultiplier).
		SetIsExclusive(groupIn.IsExclusive).
		SetIsCarpool(groupIn.IsCarpool).
		SetStatus(groupIn.Status).
		SetSubscriptionType(groupIn.SubscriptionType).
		SetNillableDailyLimitUsd(groupIn.DailyLimitUSD).
		SetNillableWeeklyLimitUsd(groupIn.WeeklyLimitUSD).
		SetNillableMonthlyLimitUsd(groupIn.MonthlyLimitUSD).
		SetAllowImageGeneration(groupIn.AllowImageGeneration).
		SetAllowBatchImageGeneration(groupIn.AllowBatchImageGeneration).
		SetImageCountBilling(groupIn.ImageCountBilling).
		SetImageRateIndependent(groupIn.ImageRateIndependent).
		SetImageRateMultiplier(groupIn.ImageRateMultiplier).
		SetNillableImagePrice1k(groupIn.ImagePrice1K).
		SetNillableImagePrice2k(groupIn.ImagePrice2K).
		SetNillableImagePrice4k(groupIn.ImagePrice4K).
		SetNillableImagePrice8k(groupIn.ImagePrice8K).
		SetBatchImageDiscountMultiplier(groupIn.BatchImageDiscountMultiplier).
		SetBatchImageHoldMultiplier(groupIn.BatchImageHoldMultiplier).
		SetVideoRateIndependent(groupIn.VideoRateIndependent).
		SetVideoRateMultiplier(groupIn.VideoRateMultiplier).
		SetNillableVideoPrice480p(groupIn.VideoPrice480P).
		SetNillableVideoPrice720p(groupIn.VideoPrice720P).
		SetNillableVideoPrice1080p(groupIn.VideoPrice1080P).
		SetVideoModelPrices(service.NormalizeVideoModelPrices(groupIn.VideoModelPrices)).
		SetLongContextPricingEnabled(groupIn.LongContextPricingEnabled).
		SetModelPricing(modelPricing).
		SetDefaultValidityDays(groupIn.DefaultValidityDays).
		SetClaudeCodeOnly(groupIn.ClaudeCodeOnly).
		SetModelRoutingEnabled(groupIn.ModelRoutingEnabled).
		SetMcpXMLInject(groupIn.MCPXMLInject).
		SetAllowMessagesDispatch(groupIn.AllowMessagesDispatch).
		SetAllowLive(groupIn.AllowLive).
		SetForceOpenaiFast(groupIn.ForceOpenAIFast).
		SetForceOpenaiUltrafast(groupIn.ForceOpenAIUltrafast).
		SetFreeOpenaiFast(groupIn.FreeOpenAIFast).
		SetRequireOauthOnly(groupIn.RequireOAuthOnly).
		SetRequirePrivacySet(groupIn.RequirePrivacySet).
		SetDefaultMappedModel(groupIn.DefaultMappedModel).
		SetMessagesDispatchModelConfig(groupIn.MessagesDispatchModelConfig).
		SetModelAllowlist(service.DomainGroupModelAllowlist(groupIn.ModelAllowlist)).
		SetCodexModelsManifestConfig(groupIn.CodexModelsManifestConfig).
		SetRpmLimit(groupIn.RPMLimit).
		SetMaxReasoningEffort(groupIn.MaxReasoningEffort).
		SetMaxReasoningEffortOverLimit(groupIn.MaxReasoningEffortOverLimit).
		SetReasoningEffortMappings(groupIn.ReasoningEffortMappings).
		SetPeakRateEnabled(groupIn.PeakRateEnabled).
		SetPeakStart(groupIn.PeakStart).
		SetPeakEnd(groupIn.PeakEnd).
		SetPeakRateMultiplier(groupIn.PeakRateMultiplier).
		SetProfitControlEnabled(groupIn.ProfitControlEnabled).
		SetProfitMinMargin(groupIn.ProfitMinMargin).
		SetProfitSafetyBuffer(groupIn.ProfitSafetyBuffer)

	// 显式处理可空字段：nil 需要 clear，非 nil 需要 set。
	if groupIn.DailyLimitUSD != nil {
		builder = builder.SetDailyLimitUsd(*groupIn.DailyLimitUSD)
	} else {
		builder = builder.ClearDailyLimitUsd()
	}
	if groupIn.WeeklyLimitUSD != nil {
		builder = builder.SetWeeklyLimitUsd(*groupIn.WeeklyLimitUSD)
	} else {
		builder = builder.ClearWeeklyLimitUsd()
	}
	if groupIn.MonthlyLimitUSD != nil {
		builder = builder.SetMonthlyLimitUsd(*groupIn.MonthlyLimitUSD)
	} else {
		builder = builder.ClearMonthlyLimitUsd()
	}
	if groupIn.ImagePrice1K != nil {
		builder = builder.SetImagePrice1k(*groupIn.ImagePrice1K)
	} else {
		builder = builder.ClearImagePrice1k()
	}
	if groupIn.ImagePrice2K != nil {
		builder = builder.SetImagePrice2k(*groupIn.ImagePrice2K)
	} else {
		builder = builder.ClearImagePrice2k()
	}
	if groupIn.ImagePrice4K != nil {
		builder = builder.SetImagePrice4k(*groupIn.ImagePrice4K)
	} else {
		builder = builder.ClearImagePrice4k()
	}
	if groupIn.ImagePrice8K != nil {
		builder = builder.SetImagePrice8k(*groupIn.ImagePrice8K)
	} else {
		builder = builder.ClearImagePrice8k()
	}
	if groupIn.VideoPrice480P != nil {
		builder = builder.SetVideoPrice480p(*groupIn.VideoPrice480P)
	} else {
		builder = builder.ClearVideoPrice480p()
	}
	if groupIn.VideoPrice720P != nil {
		builder = builder.SetVideoPrice720p(*groupIn.VideoPrice720P)
	} else {
		builder = builder.ClearVideoPrice720p()
	}
	if groupIn.VideoPrice1080P != nil {
		builder = builder.SetVideoPrice1080p(*groupIn.VideoPrice1080P)
	} else {
		builder = builder.ClearVideoPrice1080p()
	}
	if groupIn.WebSearchPricePerCall != nil {
		builder = builder.SetWebSearchPricePerCall(*groupIn.WebSearchPricePerCall)
	} else {
		builder = builder.ClearWebSearchPricePerCall()
	}
	if groupIn.SearchPricePer1k != nil {
		builder = builder.SetSearchPricePer1k(*groupIn.SearchPricePer1k)
	} else {
		builder = builder.ClearSearchPricePer1k()
	}
	if groupIn.AudioRealtimePricePerMin != nil {
		builder = builder.SetAudioRealtimePricePerMin(*groupIn.AudioRealtimePricePerMin)
	} else {
		builder = builder.ClearAudioRealtimePricePerMin()
	}
	if groupIn.AudioTTSPricePerMillionChars != nil {
		builder = builder.SetAudioTtsPricePerMillionChars(*groupIn.AudioTTSPricePerMillionChars)
	} else {
		builder = builder.ClearAudioTtsPricePerMillionChars()
	}
	if groupIn.AudioSTTPricePerHour != nil {
		builder = builder.SetAudioSttPricePerHour(*groupIn.AudioSTTPricePerHour)
	} else {
		builder = builder.ClearAudioSttPricePerHour()
	}

	// 处理 FallbackGroupID：nil 时清除，否则设置
	if groupIn.FallbackGroupID != nil {
		builder = builder.SetFallbackGroupID(*groupIn.FallbackGroupID)
	} else {
		builder = builder.ClearFallbackGroupID()
	}
	// 处理 FallbackGroupIDOnInvalidRequest：nil 时清除，否则设置
	if groupIn.FallbackGroupIDOnInvalidRequest != nil {
		builder = builder.SetFallbackGroupIDOnInvalidRequest(*groupIn.FallbackGroupIDOnInvalidRequest)
	} else {
		builder = builder.ClearFallbackGroupIDOnInvalidRequest()
	}

	// 处理 ModelRouting：nil 时清除，否则设置
	if groupIn.ModelRouting != nil {
		builder = builder.SetModelRouting(groupIn.ModelRouting)
	} else {
		builder = builder.ClearModelRouting()
	}

	// 处理 SupportedModelScopes（始终设置，空数组表示不限制）
	builder = builder.SetSupportedModelScopes(groupIn.SupportedModelScopes)

	i18n := groupIn.I18n
	if i18n == nil {
		i18n = service.GroupI18n{}
	}
	builder = builder.SetI18n(i18n)

	updated, err := builder.Save(ctx)
	if err != nil {
		return translatePersistenceError(err, service.ErrGroupNotFound, service.ErrGroupExists)
	}
	groupIn.UpdatedAt = updated.UpdatedAt
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventGroupChanged, nil, &groupIn.ID, nil); err != nil {
		logger.LegacyPrintf("repository.group", "[SchedulerOutbox] enqueue group update failed: group=%d err=%v", groupIn.ID, err)
	}
	return nil
}

func (r *groupRepository) Delete(ctx context.Context, id int64) error {
	_, err := r.client.Group.Delete().Where(group.IDEQ(id)).Exec(ctx)
	if err != nil {
		return translatePersistenceError(err, service.ErrGroupNotFound, nil)
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventGroupChanged, nil, &id, nil); err != nil {
		logger.LegacyPrintf("repository.group", "[SchedulerOutbox] enqueue group delete failed: group=%d err=%v", id, err)
	}
	return nil
}

func (r *groupRepository) List(ctx context.Context, params pagination.PaginationParams) ([]service.Group, *pagination.PaginationResult, error) {
	return r.ListWithFilters(ctx, params, "", "", "", nil)
}

func (r *groupRepository) ListWithFilters(ctx context.Context, params pagination.PaginationParams, platform, status, search string, isExclusive *bool) ([]service.Group, *pagination.PaginationResult, error) {
	q := r.client.Group.Query()
	return r.listWithFiltersQuery(ctx, q, params, platform, status, search, isExclusive)
}

func (r *groupRepository) ListBindableWithFilters(ctx context.Context, params pagination.PaginationParams, platform, status, search string, isExclusive *bool) ([]service.Group, *pagination.PaginationResult, error) {
	q := r.client.Group.Query().Where(group.PlatformNEQ(service.PlatformComposite))
	return r.listWithFiltersQuery(ctx, q, params, platform, status, search, isExclusive)
}

func (r *groupRepository) listWithFiltersQuery(ctx context.Context, q *dbent.GroupQuery, params pagination.PaginationParams, platform, status, search string, isExclusive *bool) ([]service.Group, *pagination.PaginationResult, error) {

	if platform != "" {
		q = q.Where(group.PlatformEQ(platform))
	}
	if status != "" {
		q = q.Where(group.StatusEQ(status))
	}
	if search != "" {
		q = q.Where(group.Or(
			group.NameContainsFold(search),
			group.DescriptionContainsFold(search),
		))
	}
	if isExclusive != nil {
		q = q.Where(group.IsExclusiveEQ(*isExclusive))
	}

	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, nil, err
	}

	if strings.EqualFold(strings.TrimSpace(params.SortBy), "account_count") {
		return r.listWithAccountCountSort(ctx, q, params, total)
	}

	groupsQuery := q.
		Offset(params.Offset()).
		Limit(params.Limit())
	for _, order := range groupListOrder(params) {
		groupsQuery = groupsQuery.Order(order)
	}

	groups, err := groupsQuery.All(ctx)
	if err != nil {
		return nil, nil, err
	}

	groupIDs := make([]int64, 0, len(groups))
	outGroups := make([]service.Group, 0, len(groups))
	for i := range groups {
		g := groupEntityToService(groups[i])
		outGroups = append(outGroups, *g)
		groupIDs = append(groupIDs, g.ID)
	}

	counts, err := r.loadAccountCounts(ctx, groupIDs)
	if err == nil {
		for i := range outGroups {
			c := counts[outGroups[i].ID]
			outGroups[i].AccountCount = c.Total
			outGroups[i].ActiveAccountCount = c.Active
			outGroups[i].RateLimitedAccountCount = c.RateLimited
		}
	}

	return outGroups, paginationResultFromTotal(int64(total), params), nil
}

func (r *groupRepository) listWithAccountCountSort(ctx context.Context, q *dbent.GroupQuery, params pagination.PaginationParams, total int) ([]service.Group, *pagination.PaginationResult, error) {
	// 第一步：只查 ID + sort_order（轻量，不做分页 — 需要全量排序 account_count）。
	rows, err := q.Clone().
		Select(group.FieldID, group.FieldSortOrder).
		Order(dbent.Asc(group.FieldSortOrder), dbent.Asc(group.FieldID)).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}

	type sortEntry struct {
		id           int64
		sortOrder    int
		accountCount int64
	}
	entries := make([]sortEntry, 0, len(rows))
	groupIDs := make([]int64, len(rows))
	for i, r := range rows {
		groupIDs[i] = r.ID
		entries = append(entries, sortEntry{id: r.ID, sortOrder: r.SortOrder})
	}

	// 第二步：批量加载 account counts（一次 SQL）。
	counts, err := r.loadAccountCounts(ctx, groupIDs)
	if err != nil {
		return nil, nil, err
	}
	for i := range entries {
		c := counts[entries[i].id]
		if c.Total > 0 {
			entries[i].accountCount = c.Total
		}
	}

	// 第三步：Go 侧排序（数据量 = Group 总数，通常 < 200，安全）。
	sortOrder := params.NormalizedSortOrder(pagination.SortOrderDesc)
	tieCmp := func(a, b sortEntry) bool {
		if a.sortOrder == b.sortOrder {
			return a.id < b.id
		}
		return a.sortOrder < b.sortOrder
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].accountCount == entries[j].accountCount {
			return tieCmp(entries[i], entries[j])
		}
		if sortOrder == pagination.SortOrderAsc {
			return entries[i].accountCount < entries[j].accountCount
		}
		return entries[i].accountCount > entries[j].accountCount
	})

	// 第四步：分页，只加载当前页需要的完整 Group。
	page := paginateSlice(entries, params)
	if len(page) == 0 {
		return nil, paginationResultFromTotal(int64(total), params), nil
	}

	pageIDs := make([]int64, len(page))
	pageIdx := make(map[int64]int, len(page))
	for i, e := range page {
		pageIDs[i] = e.id
		pageIdx[e.id] = i
	}

	groups, err := r.client.Group.Query().
		Where(group.IDIn(pageIDs...)).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}

	outGroups := make([]service.Group, len(page))
	for i := range groups {
		g := groupEntityToService(groups[i])
		c := counts[g.ID]
		g.AccountCount = c.Total
		g.ActiveAccountCount = c.Active
		g.RateLimitedAccountCount = c.RateLimited
		if idx, ok := pageIdx[g.ID]; ok {
			outGroups[idx] = *g
		}
	}

	return outGroups, paginationResultFromTotal(int64(total), params), nil
}

func groupListOrder(params pagination.PaginationParams) []func(*entsql.Selector) {
	sortBy := strings.ToLower(strings.TrimSpace(params.SortBy))
	sortOrder := params.NormalizedSortOrder(pagination.SortOrderAsc)

	var field string
	tieField := group.FieldID
	defaultOrder := true
	switch sortBy {
	case "", "sort_order":
		field = group.FieldSortOrder
	case "name":
		field = group.FieldName
		defaultOrder = false
	case "platform":
		field = group.FieldPlatform
		defaultOrder = false
	case "billing_type", "subscription_type":
		field = group.FieldSubscriptionType
		defaultOrder = false
	case "rate_multiplier":
		field = group.FieldRateMultiplier
		defaultOrder = false
	case "is_exclusive":
		field = group.FieldIsExclusive
		defaultOrder = false
	case "status":
		field = group.FieldStatus
		defaultOrder = false
	case "created_at":
		field = group.FieldCreatedAt
		defaultOrder = false
	case "id":
		field = group.FieldID
		defaultOrder = false
		tieField = ""
	default:
		field = group.FieldSortOrder
	}

	if sortOrder == pagination.SortOrderDesc && sortBy != "" {
		if tieField == "" {
			return []func(*entsql.Selector){dbent.Desc(field)}
		}
		return []func(*entsql.Selector){dbent.Desc(field), dbent.Desc(tieField)}
	}
	if defaultOrder {
		return []func(*entsql.Selector){dbent.Asc(group.FieldSortOrder), dbent.Asc(group.FieldID)}
	}
	if tieField == "" {
		return []func(*entsql.Selector){dbent.Asc(field)}
	}
	return []func(*entsql.Selector){dbent.Asc(field), dbent.Asc(tieField)}
}

func (r *groupRepository) ListActive(ctx context.Context) ([]service.Group, error) {
	groups, err := r.client.Group.Query().
		Where(group.StatusEQ(service.StatusActive)).
		Order(dbent.Asc(group.FieldSortOrder), dbent.Asc(group.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}

	groupIDs := make([]int64, 0, len(groups))
	outGroups := make([]service.Group, 0, len(groups))
	for i := range groups {
		g := groupEntityToService(groups[i])
		outGroups = append(outGroups, *g)
		groupIDs = append(groupIDs, g.ID)
	}

	counts, err := r.loadAccountCounts(ctx, groupIDs)
	if err == nil {
		for i := range outGroups {
			c := counts[outGroups[i].ID]
			outGroups[i].AccountCount = c.Total
			outGroups[i].ActiveAccountCount = c.Active
			outGroups[i].RateLimitedAccountCount = c.RateLimited
		}
	}

	return outGroups, nil
}

func (r *groupRepository) ListActiveIDs(ctx context.Context) ([]int64, error) {
	if r.sql != nil {
		rows, err := r.sql.QueryContext(ctx, `
			SELECT id
			FROM groups
			WHERE status = $1
			  AND deleted_at IS NULL
			ORDER BY sort_order ASC, id ASC
		`, service.StatusActive)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()

		ids := make([]int64, 0)
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return ids, nil
	}

	groups, err := r.client.Group.Query().
		Where(group.StatusEQ(service.StatusActive)).
		Select(group.FieldID).
		Order(dbent.Asc(group.FieldSortOrder), dbent.Asc(group.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(groups))
	for i := range groups {
		ids = append(ids, groups[i].ID)
	}
	return ids, nil
}

func (r *groupRepository) ListActiveByPlatform(ctx context.Context, platform string) ([]service.Group, error) {
	groups, err := r.client.Group.Query().
		Where(group.StatusEQ(service.StatusActive), group.PlatformEQ(platform)).
		Order(dbent.Asc(group.FieldSortOrder), dbent.Asc(group.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}

	groupIDs := make([]int64, 0, len(groups))
	outGroups := make([]service.Group, 0, len(groups))
	for i := range groups {
		g := groupEntityToService(groups[i])
		outGroups = append(outGroups, *g)
		groupIDs = append(groupIDs, g.ID)
	}

	counts, err := r.loadAccountCounts(ctx, groupIDs)
	if err == nil {
		for i := range outGroups {
			c := counts[outGroups[i].ID]
			outGroups[i].AccountCount = c.Total
			outGroups[i].ActiveAccountCount = c.Active
			outGroups[i].RateLimitedAccountCount = c.RateLimited
		}
	}

	return outGroups, nil
}

func (r *groupRepository) ExistsByName(ctx context.Context, name string) (bool, error) {
	return r.client.Group.Query().Where(group.NameEQ(name)).Exist(ctx)
}

// ExistsByIDs 批量检查分组是否存在（仅检查未软删除记录）。
// 返回结构：map[groupID]exists。
func (r *groupRepository) ExistsByIDs(ctx context.Context, ids []int64) (map[int64]bool, error) {
	result := make(map[int64]bool, len(ids))
	if len(ids) == 0 {
		return result, nil
	}

	uniqueIDs := make([]int64, 0, len(ids))
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		uniqueIDs = append(uniqueIDs, id)
		result[id] = false
	}
	if len(uniqueIDs) == 0 {
		return result, nil
	}

	rows, err := r.sql.QueryContext(ctx, `
		SELECT id
		FROM groups
		WHERE id = ANY($1) AND deleted_at IS NULL
	`, pq.Array(uniqueIDs))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		result[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func (r *groupRepository) GetAccountCount(ctx context.Context, groupID int64) (total int64, active int64, err error) {
	var rateLimited int64
	err = scanSingleRow(ctx, r.sql,
		fmt.Sprintf(`SELECT
			COUNT(*) FILTER (WHERE a.deleted_at IS NULL),
			COUNT(*) FILTER (WHERE %s),
			COUNT(*) FILTER (WHERE %s)
		FROM account_groups ag JOIN accounts a ON a.id = ag.account_id
		WHERE ag.group_id = $1`, groupAccountAvailableSQL, groupAccountTemporarilyLimitedSQL),
		[]any{groupID}, &total, &active, &rateLimited)
	return
}

func (r *groupRepository) DeleteAccountGroupsByGroupID(ctx context.Context, groupID int64) (int64, error) {
	res, err := r.sql.ExecContext(ctx, "DELETE FROM account_groups WHERE group_id = $1", groupID)
	if err != nil {
		return 0, err
	}
	affected, _ := res.RowsAffected()
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventGroupChanged, nil, &groupID, nil); err != nil {
		logger.LegacyPrintf("repository.group", "[SchedulerOutbox] enqueue group account clear failed: group=%d err=%v", groupID, err)
	}
	return affected, nil
}

func (r *groupRepository) DeleteCascade(ctx context.Context, id int64) ([]int64, error) {
	return r.deleteCascade(ctx, id, false)
}

func (r *groupRepository) DeleteCascadeIfEmpty(ctx context.Context, id int64) ([]int64, error) {
	return r.deleteCascade(ctx, id, true)
}

func (r *groupRepository) deleteCascade(ctx context.Context, id int64, requireEmpty bool) ([]int64, error) {
	// 使用 ent 事务统一包裹：避免手工基于 *sql.Tx 构造 ent client 带来的驱动断言问题，
	// 同时保证级联删除的原子性。
	tx, err := r.client.Tx(ctx)
	if err != nil && !errors.Is(err, dbent.ErrTxStarted) {
		return nil, err
	}
	exec := r.client
	txClient := r.client
	if err == nil {
		defer func() { _ = tx.Rollback() }()
		exec = tx.Client()
		txClient = exec
	}
	// err 为 dbent.ErrTxStarted 时，复用当前 client 参与同一事务。

	// Lock the group row to avoid concurrent writes while we cascade.
	// 这里使用 exec.QueryContext 手动扫描，确保同一事务内加锁并能区分"未找到"与其他错误。
	rows, err := exec.QueryContext(ctx, "SELECT id, subscription_type FROM groups WHERE id = $1 AND deleted_at IS NULL FOR UPDATE", id)
	if err != nil {
		return nil, err
	}
	var lockedID int64
	var subscriptionType string
	if rows.Next() {
		if err := rows.Scan(&lockedID, &subscriptionType); err != nil {
			_ = rows.Close()
			return nil, err
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if lockedID == 0 {
		return nil, service.ErrGroupNotFound
	}
	if requireEmpty {
		var hasAccount bool
		if err := scanSingleRow(ctx, exec, `SELECT EXISTS (
			SELECT 1 FROM account_groups ag
			JOIN accounts a ON a.id = ag.account_id
			WHERE ag.group_id = $1 AND a.deleted_at IS NULL
		)`, []any{id}, &hasAccount); err != nil {
			return nil, err
		}
		if hasAccount {
			return nil, service.ErrGroupNotEmpty
		}
	}

	var affectedUserIDs []int64
	if subscriptionType == service.SubscriptionTypeSubscription {
		// 只查询未软删除的订阅，避免通知已取消订阅的用户
		rows, err := exec.QueryContext(ctx, "SELECT user_id FROM user_subscriptions WHERE group_id = $1 AND deleted_at IS NULL", id)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var userID int64
			if scanErr := rows.Scan(&userID); scanErr != nil {
				_ = rows.Close()
				return nil, scanErr
			}
			affectedUserIDs = append(affectedUserIDs, userID)
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}

		// 软删除订阅：设置 deleted_at 而非硬删除
		if _, err := exec.ExecContext(ctx, "UPDATE user_subscriptions SET deleted_at = NOW() WHERE group_id = $1 AND deleted_at IS NULL", id); err != nil {
			return nil, err
		}
	}

	// 2. Remove the group id from user_allowed_groups join table.
	// Legacy users.allowed_groups 列已弃用，不再同步。
	if _, err := exec.ExecContext(ctx, "DELETE FROM user_allowed_groups WHERE group_id = $1", id); err != nil {
		return nil, err
	}

	// 3. Delete account_groups join rows.
	if _, err := exec.ExecContext(ctx, "DELETE FROM account_groups WHERE group_id = $1", id); err != nil {
		return nil, err
	}

	// 4. Soft-delete composite model routes owned by this group.
	if _, err := exec.ExecContext(ctx, "UPDATE composite_model_routes SET deleted_at = NOW() WHERE group_id = $1 AND deleted_at IS NULL", id); err != nil {
		return nil, err
	}

	// 5. Soft-delete group itself.
	if _, err := txClient.Group.Delete().Where(group.IDEQ(id)).Exec(ctx); err != nil {
		return nil, err
	}
	// Lock and validate the text value before using JSONB operators. A legacy
	// malformed setting must not prevent deletion or be silently replaced.
	var moderationValue string
	err = scanSingleRow(ctx, exec, `SELECT value FROM settings WHERE key = $1 FOR UPDATE`,
		[]any{service.SettingKeyContentModerationConfig}, &moderationValue)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	// Keep the moderation scope in sync in the same transaction. Updating the
	// setting row in SQL also serializes concurrent group deletions across nodes.
	if err == nil && json.Valid([]byte(moderationValue)) {
		if _, err := exec.ExecContext(ctx, `UPDATE settings
		SET value = jsonb_set(value::jsonb, '{group_ids}',
			(SELECT COALESCE(jsonb_agg(group_id ORDER BY ord), '[]'::jsonb)
			 FROM jsonb_array_elements(value::jsonb->'group_ids') WITH ORDINALITY AS ids(group_id, ord)
			 WHERE group_id <> to_jsonb($2::bigint)))::text,
			updated_at = NOW()
		WHERE key = $1 AND jsonb_typeof(value::jsonb->'group_ids') = 'array'
			AND value::jsonb->'group_ids' @> jsonb_build_array($2::bigint)`,
			service.SettingKeyContentModerationConfig, id); err != nil {
			return nil, err
		}
	}

	if tx != nil {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventGroupChanged, nil, &id, nil); err != nil {
		logger.LegacyPrintf("repository.group", "[SchedulerOutbox] enqueue group cascade delete failed: group=%d err=%v", id, err)
	}

	return affectedUserIDs, nil
}

type groupAccountCounts struct {
	Total       int64
	Active      int64
	RateLimited int64
}

const (
	// 分组页的"可用"账号数必须与账号仓储的 ListSchedulableByGroupID 过滤口径一致。
	groupAccountAvailableSQL = `a.deleted_at IS NULL
				AND a.status = 'active'
				AND a.schedulable = true
				AND (a.expires_at IS NULL OR a.expires_at > NOW() OR a.auto_pause_on_expired = FALSE)
				AND (a.rate_limit_reset_at IS NULL OR a.rate_limit_reset_at <= NOW())
				AND (a.overload_until IS NULL OR a.overload_until <= NOW())
				AND (a.temp_unschedulable_until IS NULL OR a.temp_unschedulable_until <= NOW())`

	// 这里沿用历史字段名 RateLimitedAccountCount，但统计的是会让账号暂时退出调度的时间窗口。
	groupAccountTemporarilyLimitedSQL = `a.deleted_at IS NULL
				AND a.status = 'active'
				AND a.schedulable = true
				AND (a.expires_at IS NULL OR a.expires_at > NOW() OR a.auto_pause_on_expired = FALSE)
				AND (
					a.rate_limit_reset_at > NOW() OR
					a.overload_until > NOW() OR
					a.temp_unschedulable_until > NOW()
				)`
)

func (r *groupRepository) loadAccountCounts(ctx context.Context, groupIDs []int64) (counts map[int64]groupAccountCounts, err error) {
	counts = make(map[int64]groupAccountCounts, len(groupIDs))
	if len(groupIDs) == 0 {
		return counts, nil
	}

	rows, err := r.sql.QueryContext(
		ctx,
		fmt.Sprintf(`SELECT ag.group_id,
			COUNT(*) FILTER (WHERE a.deleted_at IS NULL) AS total,
			COUNT(*) FILTER (WHERE %s) AS active,
			COUNT(*) FILTER (WHERE %s) AS rate_limited
		FROM account_groups ag
		JOIN accounts a ON a.id = ag.account_id
		WHERE ag.group_id = ANY($1)
		GROUP BY ag.group_id`, groupAccountAvailableSQL, groupAccountTemporarilyLimitedSQL),
		pq.Array(groupIDs),
	)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
			counts = nil
		}
	}()

	for rows.Next() {
		var groupID int64
		var c groupAccountCounts
		if err = rows.Scan(&groupID, &c.Total, &c.Active, &c.RateLimited); err != nil {
			return nil, err
		}
		counts[groupID] = c
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}

	return counts, nil
}

// GetAccountIDsByGroupIDs 获取多个分组的所有账号 ID（去重）
func (r *groupRepository) GetAccountIDsByGroupIDs(ctx context.Context, groupIDs []int64) ([]int64, error) {
	if len(groupIDs) == 0 {
		return nil, nil
	}

	rows, err := r.sql.QueryContext(
		ctx,
		"SELECT DISTINCT account_id FROM account_groups WHERE group_id = ANY($1) ORDER BY account_id",
		pq.Array(groupIDs),
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var accountIDs []int64
	for rows.Next() {
		var accountID int64
		if err := rows.Scan(&accountID); err != nil {
			return nil, err
		}
		accountIDs = append(accountIDs, accountID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return accountIDs, nil
}

// BindAccountsToGroup 将多个账号绑定到指定分组（批量插入，忽略已存在的绑定）
func (r *groupRepository) BindAccountsToGroup(ctx context.Context, groupID int64, accountIDs []int64) error {
	if len(accountIDs) == 0 {
		return nil
	}

	tx, err := r.client.Tx(ctx)
	if err != nil && !errors.Is(err, dbent.ErrTxStarted) {
		return err
	}
	exec := sqlExecutor(r.client)
	if tx != nil {
		defer func() { _ = tx.Rollback() }()
		exec = tx.Client()
	}
	if err := lockLiveGroups(ctx, exec, []int64{groupID}); err != nil {
		return err
	}

	// 使用 INSERT ... ON CONFLICT DO NOTHING 忽略已存在的绑定
	_, err = exec.ExecContext(
		ctx,
		`INSERT INTO account_groups (account_id, group_id, priority, created_at)
		 SELECT unnest($1::bigint[]), $2, 50, NOW()
		 ON CONFLICT (account_id, group_id) DO NOTHING`,
		pq.Array(accountIDs),
		groupID,
	)
	if err != nil {
		return err
	}
	if tx != nil {
		if err := tx.Commit(); err != nil {
			return err
		}
	}

	// 发送调度器事件
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventGroupChanged, nil, &groupID, nil); err != nil {
		logger.LegacyPrintf("repository.group", "[SchedulerOutbox] enqueue bind accounts to group failed: group=%d err=%v", groupID, err)
	}

	return nil
}

// UpdateSortOrders 批量更新分组排序
func (r *groupRepository) UpdateSortOrders(ctx context.Context, updates []service.GroupSortOrderUpdate) error {
	if len(updates) == 0 {
		return nil
	}

	// 去重后保留最后一次排序值，避免重复 ID 造成 CASE 分支冲突。
	sortOrderByID := make(map[int64]int, len(updates))
	groupIDs := make([]int64, 0, len(updates))
	for _, u := range updates {
		if u.ID <= 0 {
			continue
		}
		if _, exists := sortOrderByID[u.ID]; !exists {
			groupIDs = append(groupIDs, u.ID)
		}
		sortOrderByID[u.ID] = u.SortOrder
	}
	if len(groupIDs) == 0 {
		return nil
	}

	// 与旧实现保持一致：任何不存在/已删除的分组都返回 not found，且不执行更新。
	var existingCount int
	if err := scanSingleRow(
		ctx,
		r.sql,
		`SELECT COUNT(*) FROM groups WHERE deleted_at IS NULL AND id = ANY($1)`,
		[]any{pq.Array(groupIDs)},
		&existingCount,
	); err != nil {
		return err
	}
	if existingCount != len(groupIDs) {
		return service.ErrGroupNotFound
	}

	args := make([]any, 0, len(groupIDs)*2+1)
	caseClauses := make([]string, 0, len(groupIDs))
	placeholder := 1
	for _, id := range groupIDs {
		caseClauses = append(caseClauses, fmt.Sprintf("WHEN $%d THEN $%d", placeholder, placeholder+1))
		args = append(args, id, sortOrderByID[id])
		placeholder += 2
	}
	args = append(args, pq.Array(groupIDs))

	query := fmt.Sprintf(`
		UPDATE groups
		SET sort_order = CASE id
			%s
			ELSE sort_order
		END
		WHERE deleted_at IS NULL AND id = ANY($%d)
	`, strings.Join(caseClauses, "\n\t\t\t"), placeholder)

	result, err := r.sql.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected != int64(len(groupIDs)) {
		return service.ErrGroupNotFound
	}

	for _, id := range groupIDs {
		if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventGroupChanged, nil, &id, nil); err != nil {
			logger.LegacyPrintf("repository.group", "[SchedulerOutbox] enqueue group sort update failed: group=%d err=%v", id, err)
		}
	}
	return nil
}
