// Package config holds the crawler settings and URL rules.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/joho/godotenv"
)

// Values used when a setting is in neither the environment nor the .env file.
const (
	defaultPostgresHost = "localhost"
	defaultPostgresPort = 5432

	// The seed in the spec, https://shop.adidas.jp/men/, now redirects here.
	defaultSeedURL     = "https://www.adidas.jp/men"
	defaultWorkers     = 4
	defaultMaxProducts = 300

	defaultRequestInterval = 2 * time.Second
)

// Config holds every setting the crawler needs.
type Config struct {
	DatabaseURL string // contains the password, so never log it
	SeedURL     string // page the crawl starts from
	Workers     int    // URLs processed at the same time by this process
	MaxProducts int    // the crawl stops after saving this many products

	RequestInterval time.Duration // between requests to one site, for all workers together
	HavePermission  bool          // crawl even if robots.txt can't be read
}

// Load reads settings from the environment first, then from envFile, then from
// the defaults above. A missing envFile is fine, because the environment may
// hold everything. The error lists every problem found, not only the first.
func Load(envFile string) (Config, error) {
	file, err := godotenv.Read(envFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Config{}, fmt.Errorf("read %s: %w", envFile, err)
	}

	s := settings{file: file}
	cfg := Config{
		DatabaseURL: databaseURL(
			s.required("POSTGRES_USER"),
			s.required("POSTGRES_PASSWORD"),
			s.text("POSTGRES_HOST", defaultPostgresHost),
			s.number("POSTGRES_PORT", defaultPostgresPort),
			s.required("POSTGRES_DB"),
		),
		SeedURL:     s.text("CRAWLER_SEED_URL", defaultSeedURL),
		Workers:     s.number("CRAWLER_WORKERS", defaultWorkers),
		MaxProducts: s.number("CRAWLER_MAX_PRODUCTS", defaultMaxProducts),

		RequestInterval: s.duration("CRAWLER_REQUEST_INTERVAL", defaultRequestInterval),
		HavePermission:  s.yesNo("CRAWLER_HAVE_PERMISSION"),
	}

	if err := errors.Join(append(s.errs, cfg.Validate())...); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate reports settings that would make a crawl fail or never finish.
// Call it again after command-line flags change a value.
func (c Config) Validate() error {
	var errs []error
	seed, err := url.Parse(c.SeedURL)
	if err != nil || seed.Host == "" || (seed.Scheme != "http" && seed.Scheme != "https") {
		errs = append(errs, fmt.Errorf("seed URL %q must be a full http or https address", c.SeedURL))
	}
	if c.Workers < 1 {
		errs = append(errs, fmt.Errorf("workers must be at least 1, got %d", c.Workers))
	}
	if c.MaxProducts < 1 {
		errs = append(errs, fmt.Errorf("max products must be at least 1, got %d", c.MaxProducts))
	}
	if c.RequestInterval <= 0 {
		errs = append(errs, fmt.Errorf("request interval must be more than 0, got %s", c.RequestInterval))
	}
	return errors.Join(errs...)
}

// databaseURL builds the address with net/url, which escapes characters such as
// "@" and "/" that would otherwise break it when they appear in a password.
func databaseURL(user, password, host string, port int, name string) string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(user, password),
		Host:   net.JoinHostPort(host, strconv.Itoa(port)),
		Path:   "/" + name,
		// The local Docker database has no TLS. Change this for a remote one.
		RawQuery: "sslmode=disable",
	}
	return u.String()
}

// settings looks values up and collects problems so Load can report them all.
type settings struct {
	file map[string]string
	errs []error
}

// text returns the value of key, or fallback if it is missing or empty.
func (s *settings) text(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	if v := s.file[key]; v != "" {
		return v
	}
	return fallback
}

func (s *settings) required(key string) string {
	v := s.text(key, "")
	if v == "" {
		s.errs = append(s.errs, fmt.Errorf("%s is not set", key))
	}
	return v
}

func (s *settings) number(key string, fallback int) int {
	v := s.text(key, "")
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		s.errs = append(s.errs, fmt.Errorf("%s must be a whole number, got %q", key, v))
		return fallback
	}
	return n
}

func (s *settings) duration(key string, fallback time.Duration) time.Duration {
	v := s.text(key, "")
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		s.errs = append(s.errs, fmt.Errorf("%s must be a time such as 2s or 500ms, got %q", key, v))
		return fallback
	}
	return d
}

// yesNo returns false if key is missing.
func (s *settings) yesNo(key string) bool {
	v := s.text(key, "false")
	yes, err := strconv.ParseBool(v)
	if err != nil {
		s.errs = append(s.errs, fmt.Errorf("%s must be true or false, got %q", key, v))
	}
	return yes
}
