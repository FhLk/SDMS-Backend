package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Prefer installed clients. With Docker, stream the password through stdin instead
// of putting it in command arguments or container configuration.
func pgTool(ctx context.Context, tool string, cfg *pgx.ConnConfig, input io.Reader, output io.Writer, args ...string) error {
	_, lookupErr := exec.LookPath(tool)
	mode := setting("BACKUP_PG_TOOLS", "auto")
	docker := mode == "docker" || (mode == "auto" && lookupErr != nil)
	if mode != "auto" && mode != "docker" && mode != "native" {
		return fmt.Errorf("invalid BACKUP_PG_TOOLS")
	}
	var env []string
	for _, v := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(v), "PG") {
			env = append(env, v)
		}
	}
	var flags []string
	if cfg != nil {
		u, _ := url.Parse(cfg.ConnString())
		host := cfg.Host
		if docker && local(host) {
			host = "host.docker.internal"
		}
		params := map[string]string{
			"PGHOST": host, "PGPORT": strconv.Itoa(int(cfg.Port)), "PGUSER": cfg.User, "PGDATABASE": cfg.Database,
			"PGSSLMODE": u.Query().Get("sslmode"), "PGCONNECT_TIMEOUT": "15",
		}
		if cert := u.Query().Get("sslrootcert"); cert != "" {
			if docker {
				return fmt.Errorf("use native PostgreSQL tools with sslrootcert")
			}
			params["PGSSLROOTCERT"] = cert
		}
		for k, v := range params {
			if v != "" {
				env = append(env, k+"="+v)
				flags = append(flags, "--env", k)
			}
		}
		if !docker {
			env = append(env, "PGPASSWORD="+cfg.Password)
		}
	}
	name := tool
	if docker {
		name = "docker"
		cli := append([]string{"run", "--rm", "-i", "--pull=never"}, flags...)
		cli = append(cli, setting("BACKUP_PG_IMAGE", "postgres:17-alpine"))
		if cfg != nil {
			cli = append(cli, "sh", "-c", `IFS= read -r PGPASSWORD || exit 1; export PGPASSWORD; exec "$@"`, "sh")
			if input == nil {
				input = strings.NewReader("")
			}
			input = io.MultiReader(strings.NewReader(cfg.Password+"\n"), input)
		}
		args = append(append(cli, tool), args...)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	var stderr bytes.Buffer
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, input, output, &stderr
	if err := cmd.Run(); err != nil {
		line, _, _ := strings.Cut(stderr.String(), "\n")
		if cfg != nil && cfg.Password != "" {
			line = strings.ReplaceAll(line, cfg.Password, "[redacted]")
		}
		return fmt.Errorf("%s: %w %.300s", tool, err, line)
	}
	return nil
}

func dumpDB(ctx context.Context, cfg *pgx.ConnConfig, id, schema string, w io.Writer) error {
	return pgTool(ctx, "pg_dump", cfg, nil, w, "--no-password", "--format=custom", "--no-owner", "--no-privileges", "--strict-names", "--schema="+schema, "--snapshot="+id, "--lock-wait-timeout=30s")
}

func restoreDB(ctx context.Context, cfg *pgx.ConnConfig, r io.Reader) error {
	args := []string{"--no-owner", "--no-privileges", "--exit-on-error", "--no-password"}
	if cfg == nil {
		// Parse and decompress the complete archive without connecting to a database.
		args = append(args, "--file=-")
	} else {
		args = append(args, "--single-transaction", "--dbname="+cfg.Database)
	}
	return pgTool(ctx, "pg_restore", cfg, r, io.Discard, args...)
}
