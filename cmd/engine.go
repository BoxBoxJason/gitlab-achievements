package cmd

import (
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/engine"
)

// newEngine builds the engine every subcommand evaluates activity with,
// reading activity days in the process's time zone.
func newEngine(conn *gorm.DB, filter engine.Filter) *engine.Engine {
	location := time.Local //nolint:gosmopolitan // TZ is how operators choose the zone

	return engine.New(conn, engine.WithFilter(filter), engine.WithLocation(location))
}
