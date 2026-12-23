package auth

import (
	"fmt"
	"net/url"

	"github.com/nikon-63/TrustSSH/cli/internal/config"
)

func PasskeyAddURL(cfg config.Config, state string) (string, error) {
	base, err := url.Parse(cfg.CognitoDomain + "/passkeys/add")
	if err != nil {
		return "", fmt.Errorf("build passkey URL: %w", err)
	}

	query := base.Query()
	query.Set("client_id", cfg.ClientID)
	query.Set("redirect_uri", cfg.RedirectURI)
	query.Set("state", state)
	base.RawQuery = query.Encode()

	return base.String(), nil
}
