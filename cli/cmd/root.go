package cmd

import (
	"fmt"
	"strconv"
	"strings"
)

var Version = "dev"

func Execute(args []string) error {
	if len(args) == 0 {
		return usage()
	}

	switch args[0] {
	case "configure":
		if len(args) != 2 || strings.HasPrefix(args[1], "-") {
			return fmt.Errorf("usage: trustssh configure <base-url>\nUse trustssh account to manage SSH preferences and passkeys.")
		}
		return Configure(args[1])
	case "login":
		durationSeconds, err := parseLoginDuration(args[1:])
		if err != nil {
			return err
		}
		return Login(durationSeconds)
	case "logout":
		if len(args) != 1 {
			return fmt.Errorf("usage: trustssh logout")
		}
		return Logout()
	case "account":
		if len(args) != 1 {
			return fmt.Errorf("usage: trustssh account")
		}
		return Account()
	case "help", "-h", "--help":
		return usage()
	default:
		return fmt.Errorf("unknown command %q\n\n%s", args[0], usageText())
	}
}

func usage() error {
	fmt.Println(usageText())
	return nil
}

func usageText() string {
	return fmt.Sprintf(`Usage:
  trustssh configure <base-url>
  trustssh login [-d|--duration minutes]
  trustssh logout
  trustssh account

Version: %s`, Version)
}

func parseLoginDuration(args []string) (int, error) {
	if len(args) == 0 {
		return 0, nil
	}
	if len(args) != 2 {
		return 0, fmt.Errorf("usage: trustssh login [-d|--duration minutes]")
	}
	if args[0] != "-d" && args[0] != "--duration" {
		return 0, fmt.Errorf("usage: trustssh login [-d|--duration minutes]")
	}
	minutes, err := strconv.Atoi(args[1])
	if err != nil || minutes <= 0 {
		return 0, fmt.Errorf("invalid duration minutes %q: must be a positive integer", args[1])
	}
	maxInt := int(^uint(0) >> 1)
	if minutes > maxInt/60 {
		return 0, fmt.Errorf("duration minutes %q is too large", args[1])
	}
	return minutes * 60, nil
}
