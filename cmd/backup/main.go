// Command backup operates outside of the API container and never starts the SDMS server.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/joho/godotenv"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 6*time.Hour)
	defer cancel()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "backup:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	for _, file := range []string{".env.backup", ".env"} {
		if err := godotenv.Load(file); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("could not read %s", file)
		}
	}
	m := snapshot{Schema: setting("DB_SCHEMA", "sdms"), Bucket: setting("R2_BUCKET", ""), Prefix: strings.Trim(setting("R2_PREFIX", "sdms"), "/") + "/", CreatedUTC: time.Now().UTC()}
	if len(args) == 1 && args[0] == "recipient" {
		key, err := readKey()
		if err != nil {
			return err
		}
		fmt.Println(key.Recipient().String())
		return nil
	}
	if len(args) == 1 && args[0] == "list-legacy" {
		names, err := legacyArchives(ctx)
		for _, name := range names {
			fmt.Println(name)
		}
		return err
	}
	if len(args) >= 1 && args[0] == "cleanup-local" {
		if len(args) != 2 && !(len(args) == 3 && args[2] == "--apply") {
			return errors.New("usage: backup cleanup-local NAME.tar.age [--apply]")
		}
		key, err := readKey()
		if err != nil {
			return err
		}
		return cleanupLocal(ctx, args[1], key, len(args) == 3)
	}
	if len(args) == 2 && (args[0] == "verify" || args[0] == "restore-db" || args[0] == "restore-r2" || args[0] == "upload") {
		key, err := readKey()
		if err != nil {
			return err
		}
		if pointName.MatchString(args[1]) && args[0] != "upload" {
			repo, err := newRepository(m, key.Recipient())
			if err != nil {
				return err
			}
			return repo.recover(ctx, args[1], args[0], key)
		}
		if !strings.HasSuffix(args[1], ".tar.age") {
			return errors.New("expected a restore point ID or a legacy .tar.age archive")
		}
		if args[0] == "upload" && strings.HasPrefix(args[1], "r2:") {
			return errors.New("upload requires an existing local archive")
		}
		legacy, err := verify(ctx, args[1], key)
		if err != nil {
			return err
		}
		switch args[0] {
		case "upload":
			return upload(ctx, args[1], legacy)
		case "restore-db":
			return restoreLegacyDatabase(ctx, args[1], key, legacy)
		case "restore-r2":
			return restoreObjects(ctx, args[1], key, legacy)
		default:
			return nil
		}
	}
	if len(args) == 1 && args[0] == "check" {
		if !schemaName.MatchString(m.Schema) {
			return errors.New("invalid DB_SCHEMA")
		}
		b, err := openBucket("", m.Prefix)
		if err != nil {
			return err
		}
		refs, dbErr := inspect(ctx, &m, nil)
		items, listErr := b.inventory(ctx, true)
		if listErr == nil && dbErr == nil {
			listErr = checkInventory(items, refs)
		}
		return errors.Join(dbErr, listErr)
	}
	if len(args) == 1 && (args[0] == "create" || args[0] == "list" || args[0] == "prune" || args[0] == "prune-preview") {
		recipient, err := age.ParseHybridRecipient(setting("BACKUP_AGE_RECIPIENT", ""))
		if err != nil {
			return errors.New("set BACKUP_AGE_RECIPIENT to the public value from the recipient command")
		}
		repo, err := newRepository(m, recipient)
		if err != nil {
			return err
		}
		switch args[0] {
		case "list":
			ids, err := repo.points(ctx)
			for _, id := range ids {
				fmt.Println(id)
			}
			return err
		case "prune", "prune-preview":
			return repo.prune(ctx, time.Now().UTC(), args[0] == "prune")
		default:
			src, err := openBucket("", m.Prefix)
			if err != nil {
				return err
			}
			if setting("R2_ACCESS_KEY_ID", "") == setting("BACKUP_R2_ACCESS_KEY_ID", "") {
				return errors.New("use separate credentials for the backup bucket")
			}
			return repo.create(ctx, src, m)
		}
	}
	return errors.New("usage: backup check | recipient | create | list | list-legacy | prune-preview | prune | verify ID | restore-db ID | restore-r2 ID | upload FILE.tar.age | cleanup-local NAME.tar.age [--apply]")
}
