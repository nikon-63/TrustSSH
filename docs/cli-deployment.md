# CLI Deployment

This guide covers building, installing, and configuring the TrustSSH CLI.

## Build the Binary

> [!NOTE]  
> Dev build ```go build -o trustssh .``` does not include the version string, so the CLI will report version as `dev`.

> [!NOTE]  
> The CLI can also be installed using Homebrew. See [CLI Installation Using Homebrew](cli-brew-install.md) for instructions.

From the CLI directory:

```bash
VERSION=$(tr -d '\n' < ../VERSION)
go build -ldflags "-X github.com/nikon-63/TrustSSH/cli/cmd.Version=${VERSION}" -o trustssh .
```

Run it directly:

```bash
./trustssh configure https://trustssh.demo.com
./trustssh configure --default-duration 30
./trustssh configure --set-default-key true
./trustssh configure --passkey-add
./trustssh login
./trustssh login -d 30
./trustssh logout
./trustssh account
```

## Install on PATH

Install the binary to `~/bin` and ensure that is on your `PATH`:

```bash
mkdir -p ~/bin
VERSION=$(tr -d '\n' < ../VERSION)
go build -ldflags "-X github.com/nikon-63/TrustSSH/cli/cmd.Version=${VERSION}" -o ~/bin/trustssh .
```

Edit `~/.zshrc`:

```bash
export PATH="$HOME/bin:$PATH"
```

## CLI Config File

The CLI reads:

```text
~/.trustssh/config.json
```

Create the directory:

```bash
mkdir -p ~/.trustssh
chmod 700 ~/.trustssh
```

Recommended setup is to fetch the generated config from the deployed TrustSSH API:

```bash
trustssh configure https://trustssh.demo.com
```

This downloads:

```text
https://trustssh.demo.com/config.json
```

and saves it to:

```text
~/.trustssh/config.json
```

with `0600` permissions.

You can also create `~/.trustssh/config.json` manually from Terraform outputs:

```json
{
  "region": "eu-west-2",
  "cognito_domain": "https://trustssh-cli.auth.eu-west-2.amazoncognito.com",
  "client_id": "the-cognito-client-id",
  "redirect_uri": "http://127.0.0.1:8765/callback",
  "api_base_url": "https://trustssh.demo.com",
  "default_duration_seconds": 1800,
  "set_default_key": true
}
```

Set permissions:

```bash
chmod 600 ~/.trustssh/config.json
```

## Getting Config Values

From the Terraform directory:

```bash
terraform output -raw aws_region
terraform output -raw cognito_domain
terraform output -raw cognito_client_id
terraform output -raw callback_url
terraform output -raw api_base_url
terraform output -raw api_gateway_default_endpoint
terraform output -raw cli_config_url
```

Map them into `config.json`:

| Config field | Terraform output |
| --- | --- |
| `region` | `aws_region` |
| `cognito_domain` | `cognito_domain` |
| `client_id` | `cognito_client_id` |
| `redirect_uri` | `callback_url` |
| `api_base_url` | `api_base_url` |
| `default_duration_seconds` | `1800` |

`cli_config_url` is the static config document fetched by `trustssh configure`.

## Configure CLI Settings

The `configure` command can fetch the generated backend config and update local settings in `~/.trustssh/config.json`.

Fetch the generated config:

```bash
trustssh configure https://trustssh.demo.com
```

Set the default certificate duration. The command accepts minutes and writes seconds to `default_duration_seconds`:

```bash
trustssh configure --default-duration 45
```

This writes:

```json
{
  "default_duration_seconds": 2700
}
```

Set whether TrustSSH should make `~/.trustssh/id_ed25519` the default SSH key for normal SSH usage:

```bash
trustssh configure --set-default-key true
```

Use `false` to leave the user's default SSH key configuration unchanged:

```bash
trustssh configure --set-default-key false
```

The command writes the boolean value to:

```json
{
  "set_default_key": true
}
```

When enabled, TrustSSH adds or replaces this marked block in `~/.ssh/config`:

```sshconfig
# BEGIN TrustSSH managed block
Host *
    IdentityFile ~/.trustssh/id_ed25519
    IdentityFile ~/.ssh/id_ed25519
    IdentitiesOnly yes
    AddKeysToAgent yes
# END TrustSSH managed block
```

TrustSSH places this block at the top of `~/.ssh/config`, lists its key first, then the user's normal `~/.ssh/id_ed25519` key as a fallback. This lets SSH try the normal user key if the TrustSSH certificate is expired or not accepted. TrustSSH preserves existing SSH config outside this marked block below it. `trustssh login` reapplies the block when `set_default_key` is `true`. `trustssh logout` removes the block.

## Login Flow

Run:

```bash
trustssh login
```

To request a shorter or longer certificate (minutes):

```bash
trustssh login -d 30
```

The server enforces the maximum duration; the CLI only forwards your request.

The CLI will:

```text
1. Open Cognito managed login in your browser.
2. Receive the loopback callback on http://127.0.0.1:8765/callback.
3. Exchange the auth code for Cognito tokens using PKCE.
4. Save tokens to ~/.trustssh/tokens.json.
5. Create or reuse ~/.trustssh/id_ed25519.
6. Send ~/.trustssh/id_ed25519.pub to the TrustSSH API.
7. Save the returned certificate to ~/.trustssh/id_ed25519-cert.pub.
```

## Passkey Enrollment

To add a passkey, run:

```bash
trustssh configure --passkey-add
```

This opens the Cognito managed login passkey enrollment page using the
client ID and redirect URI from ~/.trustssh/config.json.

Expected local files:

```text
~/.trustssh/config.json
~/.trustssh/tokens.json
~/.trustssh/id_ed25519
~/.trustssh/id_ed25519.pub
~/.trustssh/id_ed25519-cert.pub
```

Expected permissions:

```text
~/.trustssh                 0700
config.json                 0600
tokens.json                 0600
id_ed25519                  0600
id_ed25519.pub              0644
id_ed25519-cert.pub         0644
```

## Account Portal

To access the account portal, run:

```bash 
trustssh account
```

Sign in through Cognito to view your account details and edit your local SSH preferences. The account portal uses the configured loopback callback address and requests the account management OAuth scope (`aws.cognito.signin.user.admin`).

The read-only account details are retrieved from Cognito whenever the account page is loaded. They include the account ID, email address, verification status and username where applicable. The portal uses the signed-in user's access token for this request.

Select **Manage passkeys** to list registered passkeys, view their registration dates, register a new passkey through Cognito managed login, or remove a passkey after confirmation. The portal returns to the passkey list after enrolment and verifies that a new credential is registered to the signed-in account.

Set the default certificate duration in minutes and choose whether to use TrustSSH as your default SSH key. Select **Save preferences** to persist these settings in `~/.trustssh/config.json`. Changing the key preference adds or removes the TrustSSH managed block in `~/.ssh/config`.

Select **Close portal** or press Ctrl+C to close the server. The portal also closes automatically after 15 minutes.

## Logout

Run:

```bash
trustssh logout
```

Logout removes:

```text
~/.trustssh/tokens.json
~/.trustssh/id_ed25519-cert.pub
TrustSSH managed block in ~/.ssh/config
```

Logout does not remove:

```text
~/.trustssh/id_ed25519
~/.trustssh/id_ed25519.pub
```

The private/public SSH key pair stays on the local machine for reuse.
