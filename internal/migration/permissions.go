package migration

import (
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"gorm.io/gorm"
)

// Keep private application tables inaccessible to the public Data API roles.
func revokePublicAccess(tx *gorm.DB, tables ...string) error {
	var roles []string
	if err := tx.Raw("SELECT rolname FROM pg_roles WHERE rolname IN ('anon','authenticated')").Scan(&roles).Error; err != nil {
		return err
	}
	grantees := []string{"PUBLIC"}
	for _, role := range roles {
		grantees = append(grantees, pgx.Identifier{role}.Sanitize())
	}
	var names []string
	for _, table := range tables {
		names = append(names, pgx.Identifier{table}.Sanitize())
	}
	return tx.Exec("REVOKE ALL ON TABLE " + strings.Join(names, ", ") + " FROM " + strings.Join(grantees, ", ")).Error
}

// RuntimePrivileges grants only the permissions used by the private Go API.
// Explicit role selection avoids granting application data to Data API users.
// Run with a migration connection that owns the tables or can grant privileges.
func RuntimePrivileges(db *gorm.DB, role string) error {
	role = strings.TrimSpace(role)
	switch strings.ToLower(role) {
	case "", "public", "anon", "authenticated":
		return fmt.Errorf("runtime role must be an explicitly named private application role")
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var exists bool
		if err := tx.Raw("SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = ?)", role).Scan(&exists).Error; err != nil {
			return fmt.Errorf("check runtime role: %w", err)
		}
		if !exists {
			return fmt.Errorf("runtime role %q does not exist", role)
		}
		var schema string
		if err := tx.Raw("SELECT current_schema()").Scan(&schema).Error; err != nil {
			return fmt.Errorf("resolve runtime schema: %w", err)
		}
		if schema == "" {
			return fmt.Errorf("runtime schema is missing; initialize the database before granting privileges")
		}
		quotedRole := pgx.Identifier{role}.Sanitize()
		if err := tx.Exec("GRANT USAGE ON SCHEMA " + pgx.Identifier{schema}.Sanitize() + " TO " + quotedRole).Error; err != nil {
			return fmt.Errorf("grant runtime schema usage: %w", err)
		}
		mutable := make([]string, 0, len(SchemaModels())-1)
		for _, value := range SchemaModels() {
			statement := &gorm.Statement{DB: tx}
			if err := statement.Parse(value); err != nil {
				return fmt.Errorf("resolve runtime table: %w", err)
			}
			if statement.Table == "schools" {
				if err := tx.Exec("GRANT SELECT ON TABLE " + pgx.Identifier{schema, "schools"}.Sanitize() + " TO " + quotedRole).Error; err != nil {
					return err
				}
				continue
			}
			if statement.Table != "audit_logs" {
				mutable = append(mutable, pgx.Identifier{schema, statement.Table}.Sanitize())
			}
		}
		if err := tx.Exec("GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE " + strings.Join(mutable, ", ") + " TO " + quotedRole).Error; err != nil {
			return fmt.Errorf("grant runtime table access: %w", err)
		}
		if err := tx.Exec("GRANT SELECT, INSERT ON TABLE " + pgx.Identifier{schema, "audit_logs"}.Sanitize() + " TO " + quotedRole).Error; err != nil {
			return fmt.Errorf("grant runtime audit access: %w", err)
		}
		return nil
	})
}
