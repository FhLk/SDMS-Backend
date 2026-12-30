package config

import (
	"encoding/json"
	"strings"
)

// LocalTestDSN identifies the disposable PostgreSQL service in compose.multischool.yaml.
const LocalTestDSN = "postgres://sdms:sdms@127.0.0.1:55436/sdms_multischool_test?sslmode=disable&search_path=sdms"

// Invalid entries are unavailable for that school only. Never include the
// supplied JSON (or decoder errors containing it) in logs or responses.
func schoolBuckets(main R2Config, env []string) map[string]R2Config {
	result := map[string]R2Config{}
	owners := map[string]string{strings.ToLower(main.AccountID + "/" + main.Bucket): "main"}
	for _, entry := range env {
		name, raw, ok := strings.Cut(entry, "=")
		if !ok || !strings.HasPrefix(strings.ToUpper(name), "R2_SCHOOL_") {
			continue
		}
		code := strings.ToLower(name[len("R2_SCHOOL_"):])
		if code == "" || code == "main" {
			continue
		}
		var v struct {
			Account string `json:"account_id"`
			Bucket  string `json:"bucket"`
			ID      string `json:"access_key_id"`
			Secret  string `json:"secret_access_key"`
		}
		if json.Unmarshal([]byte(raw), &v) != nil {
			continue
		}
		cfg := R2Config{AccountID: strings.TrimSpace(v.Account), Bucket: strings.TrimSpace(v.Bucket), AccessKeyID: strings.TrimSpace(v.ID), SecretAccessKey: strings.TrimSpace(v.Secret), Prefix: defaultR2Prefix}
		if cfg.AccountID == "" || cfg.Bucket == "" || cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" {
			continue
		}
		key := strings.ToLower(cfg.AccountID + "/" + cfg.Bucket)
		if owner, used := owners[key]; used {
			delete(result, owner)
			continue
		}
		owners[key] = code
		result[code] = cfg
	}
	return result
}
