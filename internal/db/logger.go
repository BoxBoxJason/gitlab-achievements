package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// slowQueryThreshold is how long a statement may take before it is reported
// as slow. It matches gorm's own default.
const slowQueryThreshold = 200 * time.Millisecond

// gormLogger routes gorm's logging through zap.L(), never including bound
// values in the logged SQL.
type gormLogger struct {
	level logger.LogLevel
}

// newGormLogger returns the logger every connection is opened with.
func newGormLogger() *gormLogger {
	return &gormLogger{level: logger.Warn}
}

// LogMode returns a copy of the logger at level, which is how gorm's
// Session(&gorm.Session{Logger: ...}) and Debug() adjust it.
func (*gormLogger) LogMode(level logger.LogLevel) logger.Interface {
	return &gormLogger{level: level}
}

// Info forwards a gorm informational message.
func (l *gormLogger) Info(_ context.Context, msg string, args ...any) {
	if l.level >= logger.Info {
		zap.L().Info(fmt.Sprintf(msg, args...), zap.String("component", "gorm"))
	}
}

// Warn forwards a gorm warning.
func (l *gormLogger) Warn(_ context.Context, msg string, args ...any) {
	if l.level >= logger.Warn {
		zap.L().Warn(fmt.Sprintf(msg, args...), zap.String("component", "gorm"))
	}
}

// Error forwards a gorm error message.
func (l *gormLogger) Error(_ context.Context, msg string, args ...any) {
	if l.level >= logger.Error {
		zap.L().Error(fmt.Sprintf(msg, args...), zap.String("component", "gorm"))
	}
}

// Trace logs a statement that ran slow at warn level, and a failed one at
// debug level (callers report their own errors). Record-not-found errors
// are not failures.
func (l *gormLogger) Trace(_ context.Context, begin time.Time, statement func() (string, int64), err error) {
	if l.level <= logger.Silent {
		return
	}

	elapsed := time.Since(begin)

	failed := err != nil && !errors.Is(err, gorm.ErrRecordNotFound)

	switch {
	case elapsed > slowQueryThreshold && l.level >= logger.Warn:
		sql, rows := statement()
		fields := []zap.Field{
			zap.String("component", "gorm"),
			zap.String("sql", sql),
			zap.Int64("rows", rows),
			zap.Duration("elapsed", elapsed),
			zap.Duration("threshold", slowQueryThreshold),
		}

		if failed {
			fields = append(fields, zap.Error(err))
		}

		zap.L().Warn("slow database statement", fields...)
	case failed && l.level >= logger.Error:
		sql, rows := statement()
		zap.L().Debug("database statement failed",
			zap.String("component", "gorm"),
			zap.String("sql", sql),
			zap.Int64("rows", rows),
			zap.Duration("elapsed", elapsed),
			zap.Error(err),
		)
	case l.level >= logger.Info:
		sql, rows := statement()
		zap.L().Debug("database statement",
			zap.String("component", "gorm"),
			zap.String("sql", sql),
			zap.Int64("rows", rows),
			zap.Duration("elapsed", elapsed),
		)
	default:
	}
}

// ParamsFilter drops a statement's bound values, so gorm never interpolates
// them into logged SQL.
//
//nolint:gocritic // unnamedResult: the signature is gorm's ParamsFilter interface
func (*gormLogger) ParamsFilter(_ context.Context, sql string, _ ...any) (string, []any) {
	return sql, nil
}
