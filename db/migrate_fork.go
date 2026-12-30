package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// Before sync #3 this fork numbered its own migrations 0032-0053. Upstream has
// since published other files at those numbers, and treats everything up to
// lastNumberedMigration as a permanent identity. The fork files now carry
// numbers from 0060 (identity is the file name there); this moves the history of
// an existing database over without running any fork migration a second time.
// Upstream's migrate.go calls adoptForkMigrations once and is otherwise unchanged.

var forkRenames = map[string]string{
	"0032_llm_cyber_access_program.sql":      "0060_fork_llm_cyber_access_program.sql",
	"0033_bugbounty.sql":                     "0061_fork_bugbounty.sql",
	"0034_reports.sql":                       "0062_fork_reports.sql",
	"0035_task_artifact_traps.sql":           "0063_fork_task_artifact_traps.sql",
	"0036_task_credential_target_source.sql": "0064_fork_task_credential_target_source.sql",
	"0037_bounty_research_tasks.sql":         "0065_fork_bounty_research_tasks.sql",
	"0038_bounty_approved_host.sql":          "0066_fork_bounty_approved_host.sql",
	"0039_bounty_gate_required.sql":          "0067_fork_bounty_gate_required.sql",
	"0040_bounty_automation_queue.sql":       "0068_fork_bounty_automation_queue.sql",
	"0041_quartex.sql":                       "0069_fork_quartex.sql",
	"0042_quartex_qrt.sql":                   "0070_fork_quartex_qrt.sql",
	"0043_quartex_qdt.sql":                   "0071_fork_quartex_qdt.sql",
	"0044_qdt_exposure_register.sql":         "0072_fork_qdt_exposure_register.sql",
	"0045_token_intelligence.sql":            "0073_fork_token_intelligence.sql",
	"0046_opsec_ueba.sql":                    "0074_fork_opsec_ueba.sql",
	"0051_task_canaries.sql":                 "0075_fork_task_canaries.sql",
	"0052_finding_validations.sql":           "0076_fork_finding_validations.sql",
	"0053_finding_canary.sql":                "0077_fork_finding_canary.sql",
}

// Fork rows that duplicate a file upstream has published under another number.
var forkDuplicates = map[string]string{
	"0047_dreamer_candidates.sql":              "0032_dreamer_candidates.sql",
	"0048_coverage_frontier_asset_index.sql":   "0033_coverage_frontier_asset_index.sql",
	"0049_dreamer_background.sql":              "0034_dreamer_background.sql",
	"0050_dreamer_controls.sql":                "0035_dreamer_controls.sql",
}

// adoptForkMigrations rewrites a pre-sync-3 history in one transaction: the old
// rows from 0032 on are archived, upstream 0032 up to lastNumberedMigration are
// recorded (applying those the database has not seen), and the fork rows follow
// under their new names. A database without such rows is left untouched.
func adoptForkMigrations(ctx context.Context, conn *sql.Conn, plan []migration) error {
	type row struct {
		version        int
		name, checksum string
	}
	rows, err := conn.QueryContext(ctx, `SELECT version, COALESCE(name,''), COALESCE(checksum,'') FROM schema_migrations WHERE version >= 32 ORDER BY version`)
	if err != nil {
		return fmt.Errorf("read schema_migrations: %w", err)
	}
	var history []row
	legacy := false
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.version, &r.name, &r.checksum); err != nil {
			rows.Close()
			return fmt.Errorf("read schema_migrations: %w", err)
		}
		_, renamed := forkRenames[r.name]
		_, duplicate := forkDuplicates[r.name]
		legacy = legacy || renamed || duplicate
		history = append(history, r)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("read schema_migrations: %w", err)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read schema_migrations: %w", err)
	}
	if !legacy {
		return nil
	}

	byName := map[string]migration{}
	numbered := map[int]migration{}
	for _, m := range plan {
		byName[m.name] = m
		if m.version <= lastNumberedMigration {
			numbered[m.version] = m
		}
	}

	// Validate the whole history before writing: an unknown file or a changed
	// checksum must leave the database as it was.
	applied := map[string]bool{}
	var carried []migration
	for _, r := range history {
		name := r.name
		if n, ok := forkRenames[name]; ok {
			name = n
		} else if n, ok := forkDuplicates[name]; ok {
			name = n
		}
		m, ok := byName[name]
		if !ok {
			return fmt.Errorf("migration %04d (%s) is applied in the database but missing from this binary", r.version, r.name)
		}
		if m.checksum != r.checksum {
			return fmt.Errorf("migration %04d (%s): checksum does not match %s", r.version, r.name, m.name)
		}
		applied[m.name] = true
		if strings.Contains(m.name, "_fork_") {
			carried = append(carried, m)
		}
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations_legacy (
		version INTEGER NOT NULL,
		name TEXT NOT NULL,
		checksum TEXT NOT NULL,
		applied_at TIMESTAMPTZ,
		archived_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		PRIMARY KEY (version, name, checksum)
	)`); err != nil {
		return fmt.Errorf("create migration archive: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations_legacy(version,name,checksum,applied_at)
		SELECT version,name,checksum,applied_at FROM schema_migrations WHERE version >= 32
		ON CONFLICT (version,name,checksum) DO NOTHING`); err != nil {
		return fmt.Errorf("archive migrations: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version >= 32`); err != nil {
		return fmt.Errorf("remove fork migration records: %w", err)
	}
	record := func(version int, m migration) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, name, checksum) VALUES ($1, $2, $3)`, version, m.name, m.checksum); err != nil {
			return fmt.Errorf("record %s: %w", m.name, err)
		}
		return nil
	}
	for v := 32; v <= lastNumberedMigration; v++ {
		m, ok := numbered[v]
		if !ok {
			return fmt.Errorf("migration %04d is missing from this binary", v)
		}
		if !applied[m.name] {
			if _, err := tx.ExecContext(ctx, m.sql); err != nil {
				return fmt.Errorf("migration %04d (%s): %w", v, m.name, err)
			}
		}
		if err := record(v, m); err != nil {
			return err
		}
	}
	for i, m := range carried {
		if err := record(lastNumberedMigration+1+i, m); err != nil {
			return err
		}
	}
	return tx.Commit()
}
