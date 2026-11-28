package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadExpandsEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	content := "uri: ${TEST_URI}\ndb: ${TEST_DB:-fallback}\nport: ${TEST_PORT:-8080}\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_URI", "https://example.test")

	var cfg struct {
		URI  string `yaml:"uri"`
		DB   string `yaml:"db"`
		Port int    `yaml:"port"`
	}
	if err := Load(path, &cfg); err != nil {
		t.Fatal(err)
	}

	if cfg.URI != "https://example.test" || cfg.DB != "fallback" || cfg.Port != 8080 {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}
