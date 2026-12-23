package repository

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"

	_ "github.com/lib/pq"
)

func TestClampDBPoolSettings(t *testing.T) {
	tests := []struct {
		name                string
		connMaxLifetime     int
		connMaxIdleTime     int
		wantMaxLifetime     time.Duration
		wantConnMaxIdleTime time.Duration
	}{
		{
			name:                "zero values fall back to safe defaults",
			connMaxLifetime:     0,
			connMaxIdleTime:     0,
			wantMaxLifetime:     30 * time.Minute,
			wantConnMaxIdleTime: 5 * time.Minute,
		},
		{
			name:                "negative values fall back to safe defaults",
			connMaxLifetime:     -1,
			connMaxIdleTime:     -5,
			wantMaxLifetime:     30 * time.Minute,
			wantConnMaxIdleTime: 5 * time.Minute,
		},
		{
			name:                "reasonable values pass through",
			connMaxLifetime:     15,
			connMaxIdleTime:     3,
			wantMaxLifetime:     15 * time.Minute,
			wantConnMaxIdleTime: 3 * time.Minute,
		},
		{
			name:                "values over twenty four hours fall back to safe defaults",
			connMaxLifetime:     24*60 + 1,
			connMaxIdleTime:     24*60 + 1,
			wantMaxLifetime:     30 * time.Minute,
			wantConnMaxIdleTime: 5 * time.Minute,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.Config{
				Database: config.DatabaseConfig{
					MaxOpenConns:           50,
					MaxIdleConns:           10,
					ConnMaxLifetimeMinutes: tt.connMaxLifetime,
					ConnMaxIdleTimeMinutes: tt.connMaxIdleTime,
				},
			}

			settings := clampDBPoolSettings(cfg)
			require.Equal(t, 50, settings.MaxOpenConns)
			require.Equal(t, 10, settings.MaxIdleConns)
			require.Equal(t, tt.wantMaxLifetime, settings.ConnMaxLifetime)
			require.Equal(t, tt.wantConnMaxIdleTime, settings.ConnMaxIdleTime)
		})
	}
}

func TestApplyDBPoolSettings(t *testing.T) {
	cfg := &config.Config{
		Database: config.DatabaseConfig{
			MaxOpenConns:           40,
			MaxIdleConns:           8,
			ConnMaxLifetimeMinutes: 15,
			ConnMaxIdleTimeMinutes: 3,
		},
	}

	db, err := sql.Open("postgres", "host=127.0.0.1 port=5432 user=postgres sslmode=disable")
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = db.Close()
	})

	applyDBPoolSettings(db, cfg)
	stats := db.Stats()
	require.Equal(t, 40, stats.MaxOpenConnections)
}

func TestSafeDBMaxOpenConns(t *testing.T) {
	tests := []struct {
		name              string
		pgMaxConnections  int
		superuserReserved int
		want              int
	}{
		{name: "100/3", pgMaxConnections: 100, superuserReserved: 3, want: 77},
		{name: "200/3", pgMaxConnections: 200, superuserReserved: 3, want: 157},
		{name: "400/3", pgMaxConnections: 400, superuserReserved: 3, want: 317},
		{name: "10/3", pgMaxConnections: 10, superuserReserved: 3, want: 2},
		{name: "0/3", pgMaxConnections: 0, superuserReserved: 3, want: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, safeDBMaxOpenConns(tt.pgMaxConnections, tt.superuserReserved))
		})
	}
}

func TestClampDBPoolToServerLimit(t *testing.T) {
	t.Run("clamps max_open and max_idle when configured exceeds safe limit", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() })
		db.SetMaxOpenConns(256)
		db.SetMaxIdleConns(128)

		cfg := &config.Config{
			Database: config.DatabaseConfig{
				MaxOpenConns: 256,
				MaxIdleConns: 128,
			},
		}

		mock.ExpectQuery("SHOW max_connections").
			WillReturnRows(sqlmock.NewRows([]string{"max_connections"}).AddRow("100"))
		mock.ExpectQuery("SHOW superuser_reserved_connections").
			WillReturnRows(sqlmock.NewRows([]string{"superuser_reserved_connections"}).AddRow("3"))

		clampDBPoolToServerLimit(context.Background(), db, cfg)

		require.Equal(t, 77, db.Stats().MaxOpenConnections)
		require.Equal(t, 77, cfg.Database.MaxOpenConns)
		require.Equal(t, 77, cfg.Database.MaxIdleConns)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("keeps configured values when pg max_connections has headroom", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() })
		db.SetMaxOpenConns(256)
		db.SetMaxIdleConns(128)

		cfg := &config.Config{
			Database: config.DatabaseConfig{
				MaxOpenConns: 256,
				MaxIdleConns: 128,
			},
		}

		mock.ExpectQuery("SHOW max_connections").
			WillReturnRows(sqlmock.NewRows([]string{"max_connections"}).AddRow("400"))
		mock.ExpectQuery("SHOW superuser_reserved_connections").
			WillReturnRows(sqlmock.NewRows([]string{"superuser_reserved_connections"}).AddRow("3"))

		clampDBPoolToServerLimit(context.Background(), db, cfg)

		require.Equal(t, 256, db.Stats().MaxOpenConnections)
		require.Equal(t, 256, cfg.Database.MaxOpenConns)
		require.Equal(t, 128, cfg.Database.MaxIdleConns)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("keeps configured values when already below safe limit", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() })
		db.SetMaxOpenConns(50)
		db.SetMaxIdleConns(10)

		cfg := &config.Config{
			Database: config.DatabaseConfig{
				MaxOpenConns: 50,
				MaxIdleConns: 10,
			},
		}

		mock.ExpectQuery("SHOW max_connections").
			WillReturnRows(sqlmock.NewRows([]string{"max_connections"}).AddRow("100"))
		mock.ExpectQuery("SHOW superuser_reserved_connections").
			WillReturnRows(sqlmock.NewRows([]string{"superuser_reserved_connections"}).AddRow("3"))

		clampDBPoolToServerLimit(context.Background(), db, cfg)

		require.Equal(t, 50, db.Stats().MaxOpenConnections)
		require.Equal(t, 50, cfg.Database.MaxOpenConns)
		require.Equal(t, 10, cfg.Database.MaxIdleConns)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("leaves configured values unchanged when query fails", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() })
		db.SetMaxOpenConns(256)
		db.SetMaxIdleConns(128)

		cfg := &config.Config{
			Database: config.DatabaseConfig{
				MaxOpenConns: 256,
				MaxIdleConns: 128,
			},
		}

		mock.ExpectQuery("SHOW max_connections").WillReturnError(errors.New("permission denied"))

		clampDBPoolToServerLimit(context.Background(), db, cfg)

		require.Equal(t, 256, db.Stats().MaxOpenConnections)
		require.Equal(t, 256, cfg.Database.MaxOpenConns)
		require.Equal(t, 128, cfg.Database.MaxIdleConns)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}
