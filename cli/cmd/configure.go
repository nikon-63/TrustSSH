package cmd

import (
	"fmt"
	"os"
	"time"

	"github.com/nikon-63/TrustSSH/cli/internal/config"
	"github.com/nikon-63/TrustSSH/cli/internal/sshconfig"
)

var configureOverwriteDelay = 5 * time.Second

func Configure(baseURL string) error {
	if localConfigExists() {
		fmt.Printf("Warning: %s already exists and will be overwritten, including any local settings such as default_duration_seconds and set_default_key.\n", config.ConfigPath())
		fmt.Printf("Press Ctrl+C within %d seconds to cancel.\n", int(configureOverwriteDelay/time.Second))
		time.Sleep(configureOverwriteDelay)
	}

	cfg, sourceURL, err := config.FetchRemote(baseURL)
	if err != nil {
		return err
	}

	if err := config.Save(cfg); err != nil {
		return err
	}

	fmt.Printf("Fetched config: %s\n", sourceURL)
	fmt.Printf("Config saved: %s\n", config.ConfigPath())
	return nil
}

func localConfigExists() bool {
	_, err := os.Stat(config.ConfigPath())
	return err == nil
}

func ConfigureDefaultDuration(minutesArg string) error {
	seconds, err := config.ParseMinutesToSeconds(minutesArg)
	if err != nil {
		return fmt.Errorf("invalid default duration minutes %q: %w", minutesArg, err)
	}
	if err := config.SetDefaultDurationSeconds(seconds); err != nil {
		return err
	}

	fmt.Printf("Default certificate duration set to %d minutes (%d seconds)\n", seconds/60, seconds)
	fmt.Printf("Config saved: %s\n", config.ConfigPath())
	return nil
}

func ConfigureSetDefaultKey(valueArg string) error {
	enabled, err := parseStrictBool(valueArg)
	if err != nil {
		return fmt.Errorf("invalid set-default-key value %q: %w", valueArg, err)
	}

	if err := sshconfig.SetDefaultKeyPreference(enabled); err != nil {
		return err
	}

	fmt.Printf("Set default key: %t\n", enabled)
	if enabled {
		fmt.Printf("Updated SSH config: %s\n", sshconfig.ConfigPath())
	} else {
		fmt.Printf("Removed TrustSSH default key config from: %s\n", sshconfig.ConfigPath())
	}
	fmt.Printf("Config saved: %s\n", config.ConfigPath())
	return nil
}

func parseStrictBool(valueArg string) (bool, error) {
	switch valueArg {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("must be true or false")
	}
}
