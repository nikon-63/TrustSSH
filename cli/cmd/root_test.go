package cmd

import (
	"strconv"
	"strings"
	"testing"
)

func TestParseLoginDuration(t *testing.T) {
	cases := []struct {
		name        string
		args        []string
		want        int
		wantErr     bool
		errContains string
	}{
		{
			name: "no args",
			args: nil,
			want: 0,
		},
		{
			name: "short flag",
			args: []string{"-d", "30"},
			want: 1800,
		},
		{
			name: "long flag",
			args: []string{"--duration", "15"},
			want: 900,
		},
		{
			name:        "missing value short",
			args:        []string{"-d"},
			wantErr:     true,
			errContains: "usage: trustssh login [-d|--duration minutes]",
		},
		{
			name:        "missing value long",
			args:        []string{"--duration"},
			wantErr:     true,
			errContains: "usage: trustssh login [-d|--duration minutes]",
		},
		{
			name:        "unknown flag",
			args:        []string{"--dur", "10"},
			wantErr:     true,
			errContains: "usage: trustssh login [-d|--duration minutes]",
		},
		{
			name:        "non integer",
			args:        []string{"-d", "abc"},
			wantErr:     true,
			errContains: "invalid duration",
		},
		{
			name:        "zero minutes",
			args:        []string{"-d", "0"},
			wantErr:     true,
			errContains: "invalid duration",
		},
		{
			name:        "negative minutes",
			args:        []string{"-d", "-5"},
			wantErr:     true,
			errContains: "invalid duration",
		},
		{
			name:        "extra args",
			args:        []string{"-d", "10", "extra"},
			wantErr:     true,
			errContains: "usage: trustssh login [-d|--duration minutes]",
		},
		{
			name:        "overflow minutes",
			args:        []string{"-d", strconv.Itoa(int(^uint(0)>>1)/60 + 1)},
			wantErr:     true,
			errContains: "too large",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseLoginDuration(tc.args)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if tc.errContains != "" && !strings.Contains(err.Error(), tc.errContains) {
					t.Fatalf("expected error containing %q, got %q", tc.errContains, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("expected %d seconds, got %d", tc.want, got)
			}
		})
	}
}

func TestUsageTextIncludesLongDurationFlag(t *testing.T) {
	if !strings.Contains(usageText(), "trustssh login [-d|--duration minutes]") {
		t.Fatalf("usage text should include both duration flags, got: %q", usageText())
	}
}

func TestAccountUsage(t *testing.T) {
	if !strings.Contains(usageText(), "trustssh account") {
		t.Fatal("usage text is missing the account command")
	}
	if err := Execute([]string{"account", "extra"}); err == nil || err.Error() != "usage: trustssh account" {
		t.Fatalf("unexpected account usage error: %v", err)
	}
}

func TestRemovedConfigureOptions(t *testing.T) {
	for _, args := range [][]string{
		{"configure", "--default-duration", "45"},
		{"configure", "--set-default-key", "true"},
		{"configure", "--passkey-add"},
		{"configure", "--default-duration"},
		{"configure", "--set-default-key"},
		{"configure", "--unknown"},
		{"configure"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			err := Execute(args)
			if err == nil || !strings.Contains(err.Error(), "usage: trustssh configure <base-url>") || !strings.Contains(err.Error(), "trustssh account") {
				t.Fatalf("unexpected configure usage error: %v", err)
			}
		})
	}
}

func TestUsageTextOmitsRemovedConfigureOptions(t *testing.T) {
	for _, option := range []string{"--default-duration", "--set-default-key", "--passkey-add"} {
		if strings.Contains(usageText(), option) {
			t.Fatalf("usage text still contains %s", option)
		}
	}
	if !strings.Contains(usageText(), "trustssh configure <base-url>") {
		t.Fatal("usage text is missing the configure command")
	}
}

func TestOldPasskeysCommandIsRemoved(t *testing.T) {
	err := Execute([]string{"passkeys", "add"})
	if err == nil || !strings.Contains(err.Error(), `unknown command "passkeys"`) {
		t.Fatalf("expected unknown command error, got: %v", err)
	}
}
