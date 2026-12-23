package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Region                 string `json:"region"`
	CognitoDomain          string `json:"cognito_domain"`
	ClientID               string `json:"client_id"`
	RedirectURI            string `json:"redirect_uri"`
	APIBaseURL             string `json:"api_base_url"`
	DefaultDurationSeconds int    `json:"default_duration_seconds"`
	SetDefaultKey          bool   `json:"set_default_key"`
}

func Load() (Config, error) {
	if err := ensureTrustSSHDir(); err != nil {
		return Config{}, err
	}

	path := ConfigPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, fmt.Errorf("missing config file: %s\nCreate it from your Terraform outputs before running trustssh login", path)
		}
		return Config{}, fmt.Errorf("read config: %w", err)
	}

	cfg, err := Parse(data)
	if err != nil {
		return Config{}, fmt.Errorf("parse config: %w", err)
	}
	return cfg, nil
}

func FetchRemote(baseURL string) (Config, string, error) {
	configURL, err := remoteConfigURL(baseURL)
	if err != nil {
		return Config{}, "", err
	}

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Get(configURL)
	if err != nil {
		return Config{}, "", fmt.Errorf("fetch remote config: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Config{}, "", fmt.Errorf("read remote config: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return Config{}, "", fmt.Errorf("fetch remote config: status %d", resp.StatusCode)
	}

	cfg, err := Parse(body)
	if err != nil {
		return Config{}, "", fmt.Errorf("parse remote config: %w", err)
	}
	return cfg, configURL, nil
}

func Parse(data []byte) (Config, error) {
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, err
	}
	if err := cfg.normalizeAndValidate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func Save(cfg Config) error {
	if err := cfg.normalizeAndValidate(); err != nil {
		return err
	}
	if err := ensureTrustSSHDir(); err != nil {
		return err
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	if err := os.WriteFile(ConfigPath(), append(data, '\n'), 0600); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return os.Chmod(ConfigPath(), 0600)
}

func SetDefaultDurationSeconds(seconds int) error {
	if seconds <= 0 {
		return fmt.Errorf("default duration seconds must be positive")
	}
	return updateConfigValues(map[string]any{"default_duration_seconds": seconds})
}

func SetDefaultKey(enabled bool) error {
	return updateConfigValues(map[string]any{"set_default_key": enabled})
}

func SetSSHPreferences(seconds int, enabled bool) error {
	if seconds <= 0 {
		return fmt.Errorf("default duration seconds must be positive")
	}
	return updateConfigValues(map[string]any{
		"default_duration_seconds": seconds,
		"set_default_key":          enabled,
	})
}

func ParseMinutesToSeconds(minutesArg string) (int, error) {
	minutes, err := strconv.Atoi(minutesArg)
	if err != nil || minutes <= 0 {
		return 0, fmt.Errorf("must be a positive integer")
	}
	if minutes > int(^uint(0)>>1)/60 {
		return 0, fmt.Errorf("is too large")
	}
	return minutes * 60, nil
}

func updateConfigValues(updates map[string]any) error {
	if err := ensureTrustSSHDir(); err != nil {
		return err
	}

	values := map[string]json.RawMessage{}
	path := ConfigPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("read config: %w", err)
		}
	} else if len(strings.TrimSpace(string(data))) > 0 {
		if err := json.Unmarshal(data, &values); err != nil {
			return fmt.Errorf("parse config: %w", err)
		}
	}

	if values == nil {
		values = map[string]json.RawMessage{}
	}
	for key, value := range updates {
		encoded, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("encode config value: %w", err)
		}
		values[key] = encoded
	}
	updated, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	// Replace the settings file only after the complete update has been written.
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		path, err = filepath.EvalSymlinks(path)
		if err != nil {
			return fmt.Errorf("resolve config path: %w", err)
		}
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".config-*")
	if err != nil {
		return fmt.Errorf("create temporary config: %w", err)
	}
	defer os.Remove(file.Name())
	if err := file.Chmod(0600); err != nil {
		file.Close()
		return fmt.Errorf("set config permissions: %w", err)
	}
	if _, err := file.Write(append(updated, '\n')); err != nil {
		file.Close()
		return fmt.Errorf("write config: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close config: %w", err)
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}

func TrustSSHDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ".trustssh"
	}
	return filepath.Join(home, ".trustssh")
}

func ConfigPath() string {
	return filepath.Join(TrustSSHDir(), "config.json")
}

func TokensPath() string {
	return filepath.Join(TrustSSHDir(), "tokens.json")
}

func CertificatePath() string {
	return filepath.Join(TrustSSHDir(), "id_ed25519-cert.pub")
}

func ensureTrustSSHDir() error {
	if err := os.MkdirAll(TrustSSHDir(), 0700); err != nil {
		return fmt.Errorf("create trustssh directory: %w", err)
	}
	return os.Chmod(TrustSSHDir(), 0700)
}

func (c Config) validate() error {
	var missing []string
	if c.Region == "" {
		missing = append(missing, "region")
	}
	if c.CognitoDomain == "" {
		missing = append(missing, "cognito_domain")
	}
	if c.ClientID == "" {
		missing = append(missing, "client_id")
	}
	if c.RedirectURI == "" {
		missing = append(missing, "redirect_uri")
	}
	if c.APIBaseURL == "" {
		missing = append(missing, "api_base_url")
	}
	if len(missing) > 0 {
		return fmt.Errorf("config missing required field(s): %s", strings.Join(missing, ", "))
	}
	return nil
}

func (c *Config) normalizeAndValidate() error {
	if err := c.validate(); err != nil {
		return err
	}
	c.CognitoDomain = strings.TrimRight(c.CognitoDomain, "/")
	c.APIBaseURL = strings.TrimRight(c.APIBaseURL, "/")
	if c.DefaultDurationSeconds == 0 {
		c.DefaultDurationSeconds = 1800
	}
	return nil
}

func remoteConfigURL(baseURL string) (string, error) {
	if !strings.Contains(baseURL, "://") {
		baseURL = "https://" + baseURL
	}

	parsed, err := url.Parse(baseURL)
	if err != nil {
		return "", fmt.Errorf("parse base URL: %w", err)
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return "", fmt.Errorf("base URL must use https or http")
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("base URL must include a host")
	}

	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/config.json"
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}
