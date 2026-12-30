// Package config loads and validates runtime configuration for the API.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	// Keep standalone binaries usable on Windows and minimal images even when
	// Go's zoneinfo.zip or the system IANA timezone database is unavailable.
	_ "time/tzdata"

	"github.com/joho/godotenv"
)

const (
	defaultServerHost         = "0.0.0.0"
	defaultServerPort         = "8081"
	defaultDatabasePort       = "5432"
	defaultDatabaseSSLMode    = "disable"
	defaultDatabaseTimeZone   = "Asia/Bangkok"
	defaultDatabaseSchema     = "sdms"
	defaultConnectTimeout     = 5 * time.Second
	defaultMaxIdleConnections = 5
	defaultMaxOpenConnections = 20
	defaultConnectionLifetime = time.Hour
	defaultConnectionIdleTime = 10 * time.Minute
	defaultSessionCookieName  = "sdms_session"
	defaultSessionTTL         = 24 * time.Hour
	defaultFileStorageDriver  = "local"
	defaultLocalUploadDir     = "uploads"
	defaultR2Prefix           = "sdms"
	defaultStagedUploadTTL    = 24 * time.Hour
	defaultUploadCleanup      = time.Hour
)

var (
	cookieNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	// ชื่อ schema รับเฉพาะ identifier ตัวพิมพ์เล็กที่ไม่ต้อง quote เพื่อให้ชื่อเดียวกัน
	// ใช้ได้ทั้งใน SQL ของแอป ใน ALTER ROLE ... SET search_path และในเอกสาร.
	schemaNamePattern = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)
)

// Config contains all settings required to start the application.
type Config struct {
	Server    ServerConfig
	Database  DatabaseConfig
	Auth      AuthConfig
	JWTSecret string `json:"-"`
	Uploads   UploadConfig
}

// ServerConfig controls which network address the HTTP server listens on.
type ServerConfig struct {
	Host string
	Port string
}

// Address returns a host:port pair and correctly handles IPv6 hosts.
func (c ServerConfig) Address() string {
	return net.JoinHostPort(c.Host, c.Port)
}

// DatabaseConfig contains the PostgreSQL DSN and database/sql pool settings.
type DatabaseConfig struct {
	DSN string
	// PreferSimpleProtocol disables pgx's implicit prepared statements. It is
	// enabled automatically for Supabase's shared transaction pooler (port 6543).
	PreferSimpleProtocol bool
	// Schema คือ PostgreSQL schema ที่ตารางของ SDMS อยู่ เช่น "sdms" เมื่อใช้ฐานข้อมูล
	// ร่วมกับระบบ check-in. แอปตรวจตอนเริ่มว่า current_schema() ตรงกับค่านี้.
	Schema          string
	ConnectTimeout  time.Duration
	MaxIdleConns    int
	MaxOpenConns    int
	ConnMaxLifetime time.Duration
	ConnMaxIdleTime time.Duration
}

// AuthConfig controls server-side session lifetime and browser cookie security.
type AuthConfig struct {
	SessionTTL    time.Duration
	CookieName    string
	CookieSecure  bool
	TrustWorkerIP bool
}

// UploadConfig กำหนดปลายทางเก็บไฟล์และรอบเวลาที่ใช้กวาดไฟล์ staged หมดอายุ.
type UploadConfig struct {
	Driver          string
	LocalDirectory  string
	R2              R2Config
	StagedTTL       time.Duration
	CleanupInterval time.Duration
}

// R2Config เก็บค่าที่ AWS SDK ใช้ลงลายเซ็นคำขอไปยัง S3-compatible API ของ Cloudflare R2.
type R2Config struct {
	AccountID       string
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
	Bucket          string
	Prefix          string
	Endpoint        string
}

// Load reads .env when present and then resolves the process environment.
// Existing environment variables take precedence over values in .env.
func Load() (Config, error) {
	return load("")
}

// LoadForMigration uses MIGRATION_DATABASE_URL when provided. Supabase
// recommends a direct connection for schema migrations while the application
// can keep using a pooled DATABASE_URL at runtime.
func LoadForMigration() (Config, error) {
	return load("MIGRATION_DATABASE_URL")
}

func load(databaseURLOverride string) (Config, error) {
	// godotenv does not overwrite variables already present in the process
	// environment, so deployment secrets take precedence over local .env values.
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("read .env: %w", err)
	}

	// PORT is supported as a fallback for hosting platforms that inject it.
	serverPort := firstNonEmpty(os.Getenv("SERVER_PORT"), os.Getenv("PORT"), defaultServerPort)
	if err := validatePort("SERVER_PORT", serverPort); err != nil {
		return Config{}, err
	}

	dsn, err := databaseDSN(databaseURLOverride)
	if err != nil {
		return Config{}, err
	}
	preferSimpleProtocol, err := boolFromEnv(
		"DB_PREFER_SIMPLE_PROTOCOL",
		isSupabaseTransactionPooler(dsn),
	)
	if err != nil {
		return Config{}, err
	}

	schema := strings.ToLower(firstNonEmpty(os.Getenv("DB_SCHEMA"), defaultDatabaseSchema))
	if err := validateSchemaName(schema); err != nil {
		return Config{}, err
	}

	connectTimeout, err := durationFromEnv("DB_CONNECT_TIMEOUT", defaultConnectTimeout)
	if err != nil {
		return Config{}, err
	}

	maxIdleConns, err := positiveIntFromEnv("DB_MAX_IDLE_CONNS", defaultMaxIdleConnections, true)
	if err != nil {
		return Config{}, err
	}

	maxOpenConns, err := positiveIntFromEnv("DB_MAX_OPEN_CONNS", defaultMaxOpenConnections, false)
	if err != nil {
		return Config{}, err
	}
	if maxIdleConns > maxOpenConns {
		return Config{}, errors.New("DB_MAX_IDLE_CONNS must not exceed DB_MAX_OPEN_CONNS")
	}

	connMaxLifetime, err := durationFromEnv("DB_CONN_MAX_LIFETIME", defaultConnectionLifetime)
	if err != nil {
		return Config{}, err
	}
	connMaxIdleTime, err := durationFromEnv("DB_CONN_MAX_IDLE_TIME", defaultConnectionIdleTime)
	if err != nil {
		return Config{}, err
	}

	sessionTTL, err := durationFromEnv("SESSION_TTL", defaultSessionTTL)
	if err != nil {
		return Config{}, err
	}
	cookieName := firstNonEmpty(os.Getenv("SESSION_COOKIE_NAME"), defaultSessionCookieName)
	if !cookieNamePattern.MatchString(cookieName) {
		return Config{}, errors.New("SESSION_COOKIE_NAME may contain only letters, numbers, underscores, and hyphens")
	}
	cookieSecure, err := boolFromEnv("SESSION_COOKIE_SECURE", false)
	if err != nil {
		return Config{}, err
	}
	trustWorkerIP, err := boolFromEnv("TRUST_WORKER_IP", false)
	if err != nil {
		return Config{}, err
	}

	uploads, err := loadUploadConfig()
	if err != nil {
		return Config{}, err
	}

	return Config{
		JWTSecret: strings.TrimSpace(os.Getenv("JWT_SECRET")),
		Server: ServerConfig{
			Host: firstNonEmpty(os.Getenv("SERVER_HOST"), defaultServerHost),
			Port: serverPort,
		},
		Database: DatabaseConfig{
			DSN:                  dsn,
			PreferSimpleProtocol: preferSimpleProtocol,
			Schema:               schema,
			ConnectTimeout:       connectTimeout,
			MaxIdleConns:         maxIdleConns,
			MaxOpenConns:         maxOpenConns,
			ConnMaxLifetime:      connMaxLifetime,
			ConnMaxIdleTime:      connMaxIdleTime,
		},
		Auth: AuthConfig{
			SessionTTL:    sessionTTL,
			CookieName:    cookieName,
			CookieSecure:  cookieSecure,
			TrustWorkerIP: trustWorkerIP,
		},
		Uploads: uploads,
	}, nil
}

// loadUploadConfig รองรับ local สำหรับพัฒนาและ Cloudflare R2 สำหรับใช้งานจริง.
// secret ของ R2 ถูกบังคับเฉพาะเมื่อเลือก driver นั้น เพื่อให้ local setup เริ่มได้ทันที.
func loadUploadConfig() (UploadConfig, error) {
	driver := strings.ToLower(firstNonEmpty(os.Getenv("FILE_STORAGE_DRIVER"), defaultFileStorageDriver))
	if driver != "local" && driver != "r2" {
		return UploadConfig{}, errors.New("FILE_STORAGE_DRIVER must be local or r2")
	}

	stagedTTL, err := durationFromEnv("STAGED_UPLOAD_TTL", defaultStagedUploadTTL)
	if err != nil {
		return UploadConfig{}, err
	}
	cleanupInterval, err := durationFromEnv("UPLOAD_CLEANUP_INTERVAL", defaultUploadCleanup)
	if err != nil {
		return UploadConfig{}, err
	}

	result := UploadConfig{
		Driver:         driver,
		LocalDirectory: firstNonEmpty(os.Getenv("LOCAL_UPLOAD_DIR"), defaultLocalUploadDir),
		R2: R2Config{
			AccountID:       strings.TrimSpace(os.Getenv("R2_ACCOUNT_ID")),
			AccessKeyID:     strings.TrimSpace(os.Getenv("R2_ACCESS_KEY_ID")),
			SecretAccessKey: strings.TrimSpace(os.Getenv("R2_SECRET_ACCESS_KEY")),
			SessionToken:    strings.TrimSpace(os.Getenv("R2_SESSION_TOKEN")),
			Bucket:          strings.TrimSpace(os.Getenv("R2_BUCKET")),
			Prefix:          firstNonEmpty(os.Getenv("R2_PREFIX"), defaultR2Prefix),
			Endpoint:        strings.TrimRight(strings.TrimSpace(os.Getenv("R2_ENDPOINT")), "/"),
		},
		StagedTTL:       stagedTTL,
		CleanupInterval: cleanupInterval,
	}
	if driver == "r2" {
		required := map[string]string{
			"R2_ACCOUNT_ID":        result.R2.AccountID,
			"R2_ACCESS_KEY_ID":     result.R2.AccessKeyID,
			"R2_SECRET_ACCESS_KEY": result.R2.SecretAccessKey,
			"R2_BUCKET":            result.R2.Bucket,
		}
		for _, key := range []string{"R2_ACCOUNT_ID", "R2_ACCESS_KEY_ID", "R2_SECRET_ACCESS_KEY", "R2_BUCKET"} {
			if required[key] == "" {
				return UploadConfig{}, fmt.Errorf("%s is required when FILE_STORAGE_DRIVER=r2", key)
			}
		}
	}
	return result, nil
}

// databaseDSN prefers a complete DATABASE_URL, which is common in production.
// For local development it safely builds the same URL from the individual DB_*
// variables and escapes credentials that contain special characters.
func databaseDSN(preferredURLKey string) (string, error) {
	urlKey := "DATABASE_URL"
	dsn := ""
	if preferredURLKey != "" {
		dsn = strings.TrimSpace(os.Getenv(preferredURLKey))
		if dsn != "" {
			urlKey = preferredURLKey
		}
	}
	if dsn == "" {
		dsn = strings.TrimSpace(os.Getenv("DATABASE_URL"))
	}
	if dsn != "" {
		parsed, err := url.Parse(dsn)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return "", fmt.Errorf("%s must be a valid PostgreSQL URL", urlKey)
		}
		if parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
			return "", fmt.Errorf("%s scheme must be postgres or postgresql", urlKey)
		}

		// Normalize an encoded timezone for the same PostgreSQL driver behavior as
		// the DB_* form below, while preserving every other query parameter.
		query := parsed.Query()
		if timeZone := query.Get("TimeZone"); timeZone != "" {
			if _, err := time.LoadLocation(timeZone); err != nil {
				return "", fmt.Errorf("%s TimeZone must be a valid IANA time zone: %w", urlKey, err)
			}
			query.Del("TimeZone")
			parsed.RawQuery = query.Encode()
			if parsed.RawQuery != "" {
				parsed.RawQuery += "&"
			}
			parsed.RawQuery += "TimeZone=" + timeZone
			dsn = parsed.String()
		}

		return dsn, nil
	}

	host, err := requiredEnv("DB_HOST")
	if err != nil {
		return "", err
	}
	user, err := requiredEnv("DB_USER")
	if err != nil {
		return "", err
	}
	databaseName, err := requiredEnv("DB_NAME")
	if err != nil {
		return "", err
	}

	port := firstNonEmpty(os.Getenv("DB_PORT"), defaultDatabasePort)
	if err := validatePort("DB_PORT", port); err != nil {
		return "", err
	}

	password := os.Getenv("DB_PASSWORD")
	credentials := url.User(user)
	if password != "" {
		credentials = url.UserPassword(user, password)
	}

	sslMode := firstNonEmpty(os.Getenv("DB_SSLMODE"), defaultDatabaseSSLMode)
	timeZone := firstNonEmpty(os.Getenv("DB_TIMEZONE"), defaultDatabaseTimeZone)
	if _, err := time.LoadLocation(timeZone); err != nil {
		return "", fmt.Errorf("DB_TIMEZONE must be a valid IANA time zone: %w", err)
	}

	// Keep the slash in an IANA timezone such as Asia/Bangkok. PostgreSQL's DSN
	// parser treats an encoded slash (%2F) as literal text instead of decoding it.
	query := "sslmode=" + url.QueryEscape(sslMode) + "&TimeZone=" + timeZone

	return (&url.URL{
		Scheme:   "postgres",
		User:     credentials,
		Host:     net.JoinHostPort(host, port),
		Path:     "/" + databaseName,
		RawQuery: query,
	}).String(), nil
}

// isSupabaseTransactionPooler recognizes the shared transaction endpoint from
// the exact URL copied from Supabase's Connect dialog. pgx must avoid implicit
// prepared statements for this mode because sessions can switch connections
// after each transaction.
func isSupabaseTransactionPooler(dsn string) bool {
	parsed, err := url.Parse(dsn)
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return parsed.Port() == "6543" && strings.HasSuffix(host, ".pooler.supabase.com")
}

// validateSchemaName กันชื่อ schema ที่ต้อง quote หรือเป็น schema ระบบของ PostgreSQL.
func validateSchemaName(schema string) error {
	if !schemaNamePattern.MatchString(schema) {
		return errors.New("DB_SCHEMA must start with a lowercase letter or underscore and contain only lowercase letters, numbers, and underscores (max 63)")
	}
	if strings.HasPrefix(schema, "pg_") || schema == "information_schema" {
		return errors.New("DB_SCHEMA must not be a PostgreSQL system schema")
	}
	return nil
}

// requiredEnv reads a value that is mandatory when using individual DB_* settings.
func requiredEnv(key string) (string, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return "", fmt.Errorf("%s is required when DATABASE_URL is not set", key)
	}
	return value, nil
}

// validatePort rejects values that cannot be valid TCP ports before startup.
func validatePort(key, value string) error {
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("%s must be a number between 1 and 65535", key)
	}
	return nil
}

// durationFromEnv parses Go duration strings such as "500ms", "5s", or "1h".
func durationFromEnv(key string, fallback time.Duration) (time.Duration, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}

	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", key)
	}
	return duration, nil
}

// positiveIntFromEnv parses connection-pool sizes and optionally permits zero.
func positiveIntFromEnv(key string, fallback int, allowZero bool) (int, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}

	number, err := strconv.Atoi(value)
	minimum := 1
	if allowZero {
		minimum = 0
	}
	if err != nil || number < minimum {
		if allowZero {
			return 0, fmt.Errorf("%s must be zero or a positive integer", key)
		}
		return 0, fmt.Errorf("%s must be a positive integer", key)
	}
	return number, nil
}

// boolFromEnv parses the boolean forms accepted by strconv.ParseBool.
func boolFromEnv(key string, fallback bool) (bool, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}

	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s must be a boolean", key)
	}
	return parsed, nil
}

// firstNonEmpty returns the first usable value, allowing simple precedence chains.
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}
