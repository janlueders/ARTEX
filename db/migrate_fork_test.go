package db

import (
	"context"
	"database/sql"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// preSyncMigrationsFS is the migration set of the fork before sync #3: the
// upstream files through 0031, then the fork files (and the four files upstream
// later published under other numbers) under their old names.
func preSyncMigrationsFS(t *testing.T) fstest.MapFS {
	t.Helper()
	current, err := loadMigrations(migrationsFS())
	if err != nil {
		t.Fatal(err)
	}
	out := fstest.MapFS{}
	for _, m := range current {
		if m.version <= 31 {
			out[m.name] = &fstest.MapFile{Data: []byte(m.sql)}
		}
	}
	for _, renames := range []map[string]string{forkRenames, forkDuplicates} {
		for old, name := range renames {
			content, err := fs.ReadFile(migrationsFS(), name)
			if err != nil {
				t.Fatal(err)
			}
			out[old] = &fstest.MapFile{Data: content}
		}
	}
	return out
}

func preSyncDatabase(t *testing.T, dsn string) []appliedMigration {
	t.Helper()
	d, err := openWithMigrations(dsn, preSyncMigrationsFS(t))
	if err != nil {
		t.Fatalf("create pre-sync database: %v", err)
	}
	defer d.Close()
	// Only the fork migrations create these two (schema.sql does not), so
	// they come back if one of those files runs a second time.
	for _, q := range []string{`DROP TABLE task_canaries CASCADE`, `DROP TABLE finding_validations CASCADE`} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	rows := readApplied(t, d)
	if want := 31 + len(forkRenames) + len(forkDuplicates); len(rows) != want {
		t.Fatalf("pre-sync history has %d rows, want %d", len(rows), want)
	}
	return rows
}

func TestAdoptForkMigrations(t *testing.T) {
	t.Parallel()
	dsn := scratchDSN(t, "adopt_fork")
	before := preSyncDatabase(t, dsn)

	d, err := Open(dsn)
	if err != nil {
		t.Fatalf("open pre-sync database: %v", err)
	}
	after := assertEmbeddedApplied(t, d)
	plan, err := loadMigrations(migrationsFS())
	if err != nil {
		t.Fatal(err)
	}
	// Upstream's numbered files sit at their own versions, the fork files follow.
	for i, m := range plan[:lastNumberedMigration] {
		if after[i].version != m.version || after[i].name != m.name {
			t.Fatalf("row %d = %04d %s, want %04d %s", i, after[i].version, after[i].name, m.version, m.name)
		}
	}
	var carried []string
	for _, r := range before {
		if name, ok := forkRenames[r.name]; ok {
			carried = append(carried, name)
		}
	}
	for i, name := range carried {
		if got := after[lastNumberedMigration+i].name; got != name {
			t.Errorf("row %d = %s, want carried %s", lastNumberedMigration+i, got, name)
		}
	}
	for _, table := range []string{"task_canaries", "finding_validations"} {
		var exists bool
		if err := d.QueryRow(`SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists {
			t.Errorf("%s was recreated: a fork migration ran a second time", table)
		}
	}
	var archived int
	if err := d.QueryRow(`SELECT count(*) FROM schema_migrations_legacy`).Scan(&archived); err != nil {
		t.Fatal(err)
	}
	if archived != len(forkRenames)+len(forkDuplicates) {
		t.Errorf("archived rows = %d, want %d", archived, len(forkRenames)+len(forkDuplicates))
	}
	d.Close()
	assertReopenIsNoop(t, dsn, after)
}

func TestAdoptForkMigrationsLeavesAnUnknownHistoryUntouched(t *testing.T) {
	t.Parallel()
	dsn := scratchDSN(t, "adopt_fork_refused")
	preSyncDatabase(t, dsn)
	// Not Open: the pre-sync binary cannot open its own history anymore, and
	// the current one would adopt it at once.
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	d := &DB{DB: pool}
	defer d.Close()
	if _, err := d.Exec(`UPDATE schema_migrations SET checksum='edited' WHERE name='0033_bugbounty.sql'`); err != nil {
		t.Fatal(err)
	}
	before := readApplied(t, d)
	conn, err := d.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	plan, err := loadMigrations(migrationsFS())
	if err != nil {
		t.Fatal(err)
	}
	err = adoptForkMigrations(context.Background(), conn, plan)
	if err == nil || !strings.Contains(err.Error(), "0033_bugbounty.sql") {
		t.Fatalf("adopt over an edited checksum = %v, want a refusal naming the file", err)
	}
	if after := readApplied(t, d); !slices.Equal(after, before) {
		t.Fatal("a refused adoption changed the history")
	}
}
