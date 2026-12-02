package main

import (
	"flag"
	"fmt"
	"strconv"

	"github.com/IniZio/moor/internal/adapter/store"
)

// bindStorage adds the flags that place the portal in a database it may share and give it settings at its first start.
func (c *config) bindStorage(fs *flag.FlagSet, getenv func(string) string) {
	fs.StringVar(&c.databaseSchema, "database-schema", getenv("PORTAL_DATABASE_SCHEMA"), "Postgres schema that holds every table and migration of the portal, made when missing (PORTAL_DATABASE_SCHEMA); without it the schema the database url selects")
	fs.StringVar(&c.seedSettingsFile, "seed-settings-file", getenv("PORTAL_SEED_SETTINGS_FILE"), "file with a whole settings document, saved as version 1 when no version exists (PORTAL_SEED_SETTINGS_FILE); it may hold real secret values")
	fs.StringVar(&c.dbMaxConnsText, "db-max-conns", orDefault(getenv("PORTAL_DB_MAX_CONNS"), strconv.Itoa(int(store.DefaultMaxConns))), "most database connections a replica holds, unless the database url names pool_max_conns (PORTAL_DB_MAX_CONNS)")
}

func (c *config) checkStorage() error {
	n, err := strconv.ParseInt(c.dbMaxConnsText, 10, 32)
	if err != nil || n < 1 {
		return fmt.Errorf("db-max-conns must be a whole number above zero, not %q", c.dbMaxConnsText)
	}
	c.dbMaxConns = int32(n)
	if err := store.CheckSchema(c.databaseSchema); err != nil {
		return fmt.Errorf("database-schema: %w", err)
	}
	return nil
}
