package sshconfig

import (
	"errors"
	"fmt"
	"os"

	"github.com/nikon-63/TrustSSH/cli/internal/config"
	"github.com/nikon-63/TrustSSH/cli/internal/sshkeys"
)

func SetDefaultKeyPreference(enabled bool) error {
	return updateDefaultKey(enabled, func() error {
		return config.SetDefaultKey(enabled)
	})
}

func SavePreferences(seconds int, enabled bool) error {
	if seconds <= 0 {
		return errors.New("default duration seconds must be positive")
	}
	current, err := config.Load()
	if err != nil {
		return err
	}
	if current.SetDefaultKey == enabled {
		return config.SetDefaultDurationSeconds(seconds)
	}
	return updateDefaultKey(enabled, func() error {
		return config.SetSSHPreferences(seconds, enabled)
	})
}

func updateDefaultKey(enabled bool, save func() error) error {
	path := ConfigPath()
	previous, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read SSH config: %w", err)
	}
	existed := err == nil
	if !existed {
		if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return errors.New("SSH config points to a missing file")
		}
	}
	mode := os.FileMode(0600)
	if existed {
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("stat SSH config: %w", err)
		}
		mode = info.Mode().Perm()
	}

	if enabled {
		if _, err := sshkeys.EnsureDefaultKeyPair(); err != nil {
			return err
		}
		err = EnsureDefaultKey()
	} else {
		err = RemoveDefaultKey()
	}
	if err == nil {
		err = save()
	}
	if err == nil {
		return nil
	}

	// Restore the previous OpenSSH configuration if persisting the preference fails.
	var restoreErr error
	if existed {
		restoreErr = os.WriteFile(path, previous, mode)
		if restoreErr == nil {
			restoreErr = os.Chmod(path, mode)
		}
	} else if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
		restoreErr = removeErr
	}
	if restoreErr != nil {
		return errors.Join(err, fmt.Errorf("restore SSH config: %w", restoreErr))
	}
	return err
}
