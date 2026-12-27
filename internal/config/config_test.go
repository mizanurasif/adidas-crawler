package config

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const database = "POSTGRES_USER=u\nPOSTGRES_PASSWORD=p\nPOSTGRES_DB=d\n"

// load writes content to a temporary .env file and loads it. It first clears
// the real environment so the machine running the test can't affect the result.
func load(t *testing.T, content string, env map[string]string) (Config, error) {
	t.Helper()
	for _, key := range []string{
		"POSTGRES_USER", "POSTGRES_PASSWORD", "POSTGRES_HOST", "POSTGRES_PORT", "POSTGRES_DB",
		"CRAWLER_SEED_URL", "CRAWLER_WORKERS", "CRAWLER_MAX_PRODUCTS",
		"CRAWLER_REQUEST_INTERVAL", "CRAWLER_HAVE_PERMISSION",
	} {
		t.Setenv(key, env[key])
	}
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func TestLoadDefaults(t *testing.T) {
	got, err := load(t, database, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		DatabaseURL: "postgres://u:p@localhost:5432/d?sslmode=disable",
		SeedURL:     "https://www.adidas.jp/men",
		Workers:     4,
		MaxProducts: 300,

		RequestInterval: 2 * time.Second,
	}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestLoadEnvironmentBeatsFile(t *testing.T) {
	got, err := load(t, database+"CRAWLER_WORKERS=2\nCRAWLER_MAX_PRODUCTS=50\n",
		map[string]string{"CRAWLER_WORKERS": "9"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Workers != 9 || got.MaxProducts != 50 {
		t.Errorf("got workers=%d max=%d, want 9 and 50", got.Workers, got.MaxProducts)
	}
}

func TestLoadWithoutFile(t *testing.T) {
	t.Setenv("POSTGRES_USER", "u")
	t.Setenv("POSTGRES_PASSWORD", "p")
	t.Setenv("POSTGRES_DB", "d")
	if _, err := Load(filepath.Join(t.TempDir(), "missing.env")); err != nil {
		t.Errorf("a missing file should be fine, got %v", err)
	}
}

func TestLoadEscapesPassword(t *testing.T) {
	const password = "p@ss/w:rd#1?"
	got, err := load(t, database, map[string]string{"POSTGRES_PASSWORD": password})
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(got.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := u.User.Password(); p != password || u.Host != "localhost:5432" {
		t.Errorf("got password %q and host %q", p, u.Host)
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	_, err := load(t, "POSTGRES_USER=u\nCRAWLER_SEED_URL=adidas\nCRAWLER_WORKERS=many\nCRAWLER_MAX_PRODUCTS=0\nCRAWLER_REQUEST_INTERVAL=2\nCRAWLER_HAVE_PERMISSION=maybe\n", nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"POSTGRES_PASSWORD", "POSTGRES_DB", "seed URL", "CRAWLER_WORKERS", "max products", "CRAWLER_REQUEST_INTERVAL", "CRAWLER_HAVE_PERMISSION"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s:\n%v", want, err)
		}
	}
}
