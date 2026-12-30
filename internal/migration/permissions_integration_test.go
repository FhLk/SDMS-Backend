package migration_test

import (
	"testing"

	"github.com/FhLk/SDMS-Backend/internal/migration"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestRuntimePrivilegesAreScopedAndRepeatablePostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	role := "audit_runtime_" + uuid.NewString()[:8]
	quotedRole := pgx.Identifier{role}.Sanitize()
	if err := db.Exec("CREATE ROLE " + quotedRole + " NOLOGIN").Error; err != nil {
		t.Fatal(err)
	}
	var schema string
	if err := db.Raw("SELECT current_schema()").Scan(&schema).Error; err != nil {
		t.Fatal(err)
	}
	quotedSchema := pgx.Identifier{schema}.Sanitize()
	t.Cleanup(func() {
		if err := db.Exec("REVOKE ALL ON ALL TABLES IN SCHEMA " + quotedSchema + " FROM " + quotedRole).Error; err != nil {
			t.Error(err)
		}
		if err := db.Exec("REVOKE ALL ON SCHEMA " + quotedSchema + " FROM " + quotedRole).Error; err != nil {
			t.Error(err)
		}
		if err := db.Exec("DROP ROLE " + quotedRole).Error; err != nil {
			t.Error(err)
		}
	})
	if err := db.Exec("CREATE TABLE unrelated_private_data (id integer)").Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migration.RuntimePrivileges(db, role); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"accounts", "divisions", "academic_years", "topics", "topic_fields", "topic_assignees", "submissions", "files", "sessions", "login_limits", "submission_drafts", "draft_files", "notifications", "storage_deletions"} {
		var allowed bool
		if err := db.Raw("SELECT bool_and(has_table_privilege(?, ?::regclass, privilege)) FROM unnest(ARRAY['SELECT','INSERT','UPDATE','DELETE']) AS privilege", role, pgx.Identifier{schema, table}.Sanitize()).Scan(&allowed).Error; err != nil || !allowed {
			t.Fatalf("runtime access to %s: %v, %v", table, allowed, err)
		}
	}
	var auditReadInsert, auditUpdate, auditDelete, unrelated bool
	if err := db.Raw("SELECT (has_table_privilege(?, 'audit_logs','SELECT') AND has_table_privilege(?, 'audit_logs','INSERT')), has_table_privilege(?, 'audit_logs','UPDATE'), has_table_privilege(?, 'audit_logs','DELETE'), has_table_privilege(?, 'unrelated_private_data','SELECT')", role, role, role, role, role).Row().Scan(&auditReadInsert, &auditUpdate, &auditDelete, &unrelated); err != nil {
		t.Fatal(err)
	}
	if !auditReadInsert || auditUpdate || auditDelete || unrelated {
		t.Fatalf("overbroad permissions: audit read/insert=%v, update=%v, delete=%v, unrelated=%v", auditReadInsert, auditUpdate, auditDelete, unrelated)
	}
	for _, forbidden := range []string{"", "PUBLIC", "anon", "authenticated", "missing_role_" + uuid.NewString()} {
		if err := migration.RuntimePrivileges(db, forbidden); err == nil {
			t.Fatalf("accepted unsafe/missing runtime role %q", forbidden)
		}
	}
}
