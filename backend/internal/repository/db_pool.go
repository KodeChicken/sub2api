// Package repository contains persistence infrastructure helpers.
//
// DB pool lifetimes are clamped here because lib/pq starts watchCancel
// goroutines for context-aware queries. If a cloud proxy silently drops idle
// TCP without RST/FIN, those goroutines can block in Read until database/sql
// retires the connection. This is a short-term mitigation; the long-term
// follow-up is migrating PostgreSQL access to jackc/pgx/v5/stdlib.
package repository

import (
	"context"
	"database/sql"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const (
	defaultConnMaxLifetime = 30 * time.Minute
	defaultConnMaxIdleTime = 5 * time.Minute
	maxConfiguredConnAge   = 24 * time.Hour
)

type dbPoolSettings struct {
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	ConnMaxIdleTime time.Duration
}

func clampDBPoolSettings(cfg *config.Config) dbPoolSettings {
	return dbPoolSettings{
		MaxOpenConns:    cfg.Database.MaxOpenConns,
		MaxIdleConns:    cfg.Database.MaxIdleConns,
		ConnMaxLifetime: clampDBPoolDuration("database.conn_max_lifetime_minutes", cfg.Database.ConnMaxLifetimeMinutes, defaultConnMaxLifetime),
		ConnMaxIdleTime: clampDBPoolDuration("database.conn_max_idle_time_minutes", cfg.Database.ConnMaxIdleTimeMinutes, defaultConnMaxIdleTime),
	}
}

func clampDBPoolDuration(key string, minutes int, fallback time.Duration) time.Duration {
	if minutes <= 0 || minutes > int(maxConfiguredConnAge/time.Minute) {
		slog.Warn("database connection pool duration clamped",
			"key", key,
			"before", minutes,
			"after", int(fallback/time.Minute),
		)
		return fallback
	}

	return time.Duration(minutes) * time.Minute
}

func applyDBPoolSettings(db *sql.DB, cfg *config.Config) {
	settings := clampDBPoolSettings(cfg)
	db.SetMaxOpenConns(settings.MaxOpenConns)
	db.SetMaxIdleConns(settings.MaxIdleConns)
	db.SetConnMaxLifetime(settings.ConnMaxLifetime)
	db.SetConnMaxIdleTime(settings.ConnMaxIdleTime)

	slog.Info("database connection pool configured",
		slog.Group("effective",
			slog.Int("max_open", settings.MaxOpenConns),
			slog.Int("max_idle", settings.MaxIdleConns),
			slog.Duration("max_lifetime", settings.ConnMaxLifetime),
			slog.Duration("max_idle_time", settings.ConnMaxIdleTime),
		),
	)
}

func safeDBMaxOpenConns(pgMaxConnections, superuserReserved int) int {
	if pgMaxConnections <= 0 {
		return 0
	}
	if superuserReserved < 0 {
		superuserReserved = 0
	}
	available := pgMaxConnections - superuserReserved
	if available <= 1 {
		return 1
	}
	safe := available * 80 / 100
	if available-5 < safe {
		safe = available - 5
	}
	if safe < 1 {
		return 1
	}
	return safe
}

func clampDBPoolToServerLimit(ctx context.Context, db *sql.DB, cfg *config.Config) {
	if db == nil || cfg == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var maxConnRaw string
	if err := db.QueryRowContext(queryCtx, "SHOW max_connections").Scan(&maxConnRaw); err != nil {
		return
	}
	pgMax, err := strconv.Atoi(strings.TrimSpace(maxConnRaw))
	if err != nil || pgMax <= 0 {
		return
	}

	reserved := 3
	var reservedRaw string
	if err := db.QueryRowContext(queryCtx, "SHOW superuser_reserved_connections").Scan(&reservedRaw); err == nil {
		if parsed, parseErr := strconv.Atoi(strings.TrimSpace(reservedRaw)); parseErr == nil && parsed >= 0 {
			reserved = parsed
		}
	}

	safeMax := safeDBMaxOpenConns(pgMax, reserved)
	if safeMax <= 0 {
		return
	}

	configuredOpen := cfg.Database.MaxOpenConns
	if configuredOpen <= 0 || configuredOpen > safeMax {
		effectiveOpen := safeMax
		effectiveIdle := cfg.Database.MaxIdleConns
		if effectiveIdle > effectiveOpen {
			effectiveIdle = effectiveOpen
		}
		db.SetMaxOpenConns(effectiveOpen)
		db.SetMaxIdleConns(effectiveIdle)
		cfg.Database.MaxOpenConns = effectiveOpen
		cfg.Database.MaxIdleConns = effectiveIdle
		slog.Warn("database max_open_conns clamped to PostgreSQL max_connections",
			"configured_max_open", configuredOpen,
			"pg_max_connections", pgMax,
			"superuser_reserved", reserved,
			"effective_max_open", effectiveOpen,
			"effective_max_idle", effectiveIdle,
		)
	}
}
